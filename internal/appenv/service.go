package appenv

import (
	"context"
	"errors"
	"fmt"
	"sort"
	"strings"

	"github.com/averitor/averitor/internal/alerts"
	"github.com/averitor/averitor/internal/audit"
	"github.com/averitor/averitor/internal/providers"
	"github.com/averitor/averitor/internal/publications"
)

// composeFiles são os nomes procurados na raiz do repositório, na ordem.
var composeFiles = []string{"compose.yaml", "compose.yml", "docker-compose.yaml", "docker-compose.yml"}

// MissingError indica variáveis obrigatórias sem valor.
type MissingError struct{ Names []string }

func (e *MissingError) Error() string {
	return "faltam valores de variáveis obrigatórias: " + strings.Join(e.Names, ", ")
}

// Service é a gestão das variáveis de um app: leitura das declaradas, edição, aplicação no destino e deriva.
type Service struct {
	Repo    *Repo
	Targets *publications.Resolver
	Pubs    *publications.Service
	Audit   *audit.Recorder
	Alerts  *alerts.Service
	// Gate (opcional) recusa aplicar as variáveis (que reinicia o app) quando os dados passaram do limite de volumes (spec 007).
	Gate publications.VolumeGate
}

// VarView é uma variável como a API a mostra: segredo nunca traz o valor.
type VarView struct {
	Name     string  `json:"name"`
	IsSecret bool    `json:"isSecret"`
	Required bool    `json:"required"`
	Source   string  `json:"source"`
	State    string  `json:"state"`
	Pending  bool    `json:"pending"`
	Set      bool    `json:"set"`
	Value    *string `json:"value,omitempty"`
	// RemovedOnApply: a variável será removida do destino na próxima aplicação.
	RemovedOnApply bool `json:"removedOnApply,omitempty"`
}

func (s *Service) audit(ctx context.Context, orgID, actorID, action, appID string, details map[string]any) {
	if s.Audit != nil {
		_ = s.Audit.Record(ctx, audit.Entry{OrgID: orgID, ActorID: actorID, Action: action, TargetType: "app", TargetID: appID, Details: details})
	}
}

// Detect lê o compose.yaml do ramo publicado e atualiza as variáveis declaradas. Sem repositório ou sem compose.yaml,
// não faz nada. Devolve os nomes das variáveis novas.
func (s *Service) Detect(ctx context.Context, orgID, appID string) ([]string, error) {
	t, err := s.Targets.Resolve(ctx, orgID, appID)
	if err != nil {
		if errors.Is(err, publications.ErrNoPublication) {
			return nil, nil
		}
		return nil, err
	}
	if t.Repo == nil {
		return nil, nil
	}
	var raw []byte
	for _, name := range composeFiles {
		raw, err = t.Repo.ReadFile(ctx, t.RemoteRepo, t.PublishedBranch, name)
		if err == nil {
			break
		}
		if providers.CodeOf(err) != providers.CodeNotFound {
			return nil, err
		}
	}
	if raw == nil {
		return nil, nil
	}
	declared, err := ParseCompose(raw)
	if err != nil {
		return nil, err
	}
	added, err := s.Repo.SyncDeclared(ctx, orgID, appID, declared)
	if err != nil {
		return nil, err
	}
	s.alertMissing(ctx, orgID, t.App.ID, t.App.Name)
	return added, nil
}

// alertMissing avisa o admin quando há variável sem valor (obrigatória, ou nova e ainda vazia).
func (s *Service) alertMissing(ctx context.Context, orgID, appID, appName string) {
	if s.Alerts == nil {
		return
	}
	rows, err := s.Repo.List(ctx, appID)
	if err != nil {
		return
	}
	var names []string
	for _, v := range rows {
		if v.Source == SourceDeclared && v.State == StateDeclared && !v.HasValue {
			names = append(names, v.Name)
		}
	}
	if len(names) == 0 {
		return
	}
	shown := names
	if len(shown) > 5 {
		shown = append(append([]string{}, names[:5]...), "…")
	}
	_ = s.Alerts.Create(ctx, alerts.Alert{OrgID: orgID, Kind: alerts.KindEnvMissing, AppID: appID, Severity: alerts.SeverityMedium,
		MessageKey: "alert.env_missing", Params: map[string]any{"app": appName, "names": strings.Join(shown, ", ")}})
}

// View devolve as variáveis do app e quantas têm mudança pendente. Em apps anteriores à gestão pelo portal, importa antes
// as variáveis que já existem no destino.
func (s *Service) View(ctx context.Context, orgID, appID string) ([]VarView, int, error) {
	if err := s.importLegacy(ctx, orgID, appID); err != nil {
		return nil, 0, err
	}
	rows, err := s.Repo.List(ctx, appID)
	if err != nil {
		return nil, 0, err
	}
	out := make([]VarView, 0, len(rows))
	pending := 0
	for _, r := range rows {
		v := VarView{Name: r.Name, IsSecret: r.IsSecret, Required: r.Required, Source: r.Source, State: r.State,
			Pending: r.Pending(), Set: r.HasValue, RemovedOnApply: r.PendingRemove()}
		if v.Pending {
			pending++
		}
		if r.HasValue && !r.IsSecret {
			if val, ok, err := s.Repo.OpenValue(ctx, appID, r.Name); err == nil && ok {
				v.Value = &val
			}
		}
		out = append(out, v)
	}
	return out, pending, nil
}

// PendingCount diz quantas variáveis têm mudança a aplicar (sem consultar o destino).
func (s *Service) PendingCount(ctx context.Context, appID string) (int, error) {
	rows, err := s.Repo.List(ctx, appID)
	if err != nil {
		return 0, err
	}
	n := 0
	for _, r := range rows {
		if r.Pending() {
			n++
		}
	}
	return n, nil
}

// importLegacy traz as variáveis atuais do destino na primeira abertura de um app sem registro (visibilidade
// "unmanaged"), já contadas como aplicadas.
func (s *Service) importLegacy(ctx context.Context, orgID, appID string) error {
	t, err := s.Targets.Resolve(ctx, orgID, appID)
	if err != nil {
		if errors.Is(err, publications.ErrNoPublication) {
			return nil
		}
		return err
	}
	if t.App.Visibility != "unmanaged" || !t.Publisher.Capabilities().Envs {
		return nil
	}
	rows, err := s.Repo.List(ctx, appID)
	if err != nil || len(rows) > 0 {
		return err
	}
	remote, err := t.Publisher.ListEnv(ctx, t.Remote)
	if err != nil {
		return err
	}
	vars := make(map[string]string, len(remote))
	for _, v := range remote {
		vars[v.Name] = v.Value
	}
	return s.Repo.ImportApplied(ctx, orgID, appID, vars)
}

// Create cria uma variável manual.
func (s *Service) Create(ctx context.Context, orgID, actorID, appID, name, value string, isSecret bool) error {
	if err := s.Repo.Create(ctx, orgID, appID, actorID, name, value, isSecret); err != nil {
		return err
	}
	s.audit(ctx, orgID, actorID, "env.set", appID, map[string]any{"name": name, "masked": isSecret, "created": true})
	return nil
}

// Set altera valor e/ou indicador de segredo.
func (s *Service) Set(ctx context.Context, orgID, actorID, appID, name string, value *string, isSecret *bool) error {
	if err := s.Repo.Update(ctx, appID, actorID, name, value, isSecret); err != nil {
		return err
	}
	d := map[string]any{"name": name}
	if value != nil {
		d["cleared"] = *value == ""
	}
	if isSecret != nil {
		d["masked"] = *isSecret
	}
	s.audit(ctx, orgID, actorID, "env.set", appID, d)
	return nil
}

// Delete exclui a variável (ver Repo.Delete).
func (s *Service) Delete(ctx context.Context, orgID, actorID, appID, name string) error {
	if err := s.Repo.Delete(ctx, appID, name); err != nil {
		return err
	}
	s.audit(ctx, orgID, actorID, "env.delete", appID, map[string]any{"name": name})
	return nil
}

// MissingRequired devolve os nomes das variáveis obrigatórias ainda sem valor.
func (s *Service) MissingRequired(ctx context.Context, appID string) ([]string, error) {
	rows, err := s.Repo.List(ctx, appID)
	if err != nil {
		return nil, err
	}
	var names []string
	for _, r := range rows {
		if r.Required && !r.HasValue && r.State != StateUnused {
			names = append(names, r.Name)
		}
	}
	return names, nil
}

// Preflight recusa publicar enquanto faltam variáveis obrigatórias (publications.Service.Preflight).
func (s *Service) Preflight(ctx context.Context, appID string) error {
	missing, err := s.MissingRequired(ctx, appID)
	if err != nil {
		return err
	}
	if len(missing) > 0 {
		return &MissingError{Names: missing}
	}
	return nil
}

// Apply envia ao destino as mudanças pendentes e reinicia o app. Devolve nil, nil quando não há nada pendente.
func (s *Service) Apply(ctx context.Context, orgID, actorID, appID string) (*publications.Publication, error) {
	t, err := s.Targets.Resolve(ctx, orgID, appID)
	if err != nil {
		return nil, err
	}
	caps := t.Publisher.Capabilities()
	if !caps.Envs {
		return nil, publications.ErrCapability
	}
	if missing, err := s.MissingRequired(ctx, appID); err != nil {
		return nil, err
	} else if len(missing) > 0 {
		return nil, &MissingError{Names: missing}
	}
	if caps.Restart && s.Gate != nil {
		if err := s.Gate.Check(ctx, appID); err != nil {
			return nil, err
		}
	}
	rows, err := s.Repo.List(ctx, appID)
	if err != nil {
		return nil, err
	}
	var set []providers.EnvVar
	var remove, names []string
	applied := map[string]string{}
	for _, r := range rows {
		switch {
		case r.PendingSet():
			val, ok, err := s.Repo.OpenValue(ctx, appID, r.Name)
			if err != nil {
				return nil, err
			}
			if ok {
				set = append(set, providers.EnvVar{Name: r.Name, Value: val, IsSecret: r.IsSecret})
				applied[r.Name] = r.ValueHash
				names = append(names, r.Name)
			}
		case r.PendingRemove():
			remove = append(remove, r.Name)
			names = append(names, r.Name)
		}
	}
	if len(set) == 0 && len(remove) == 0 {
		return nil, nil
	}
	pub, err := s.Pubs.Begin(ctx, publications.Publication{OrgID: orgID, AppID: appID, Source: publications.SourceEnvApply, CreatedBy: actorID}, false)
	if err != nil {
		return nil, err
	}
	if err := t.Publisher.SyncEnv(ctx, t.Remote, set, remove); err != nil {
		s.Pubs.Fail(ctx, pub, providers.StageStarting, "Não foi possível enviar as variáveis ao destino de publicação: "+providers.Redact(err.Error()))
		return nil, err
	}
	if err := s.Repo.MarkApplied(ctx, appID, applied, remove); err != nil {
		return nil, err
	}
	if caps.Restart {
		if err := t.Publisher.Restart(ctx, t.Remote); err != nil {
			s.Pubs.Fail(ctx, pub, providers.StageStarting, "As variáveis foram enviadas, mas o reinício falhou: "+providers.Redact(err.Error()))
			return nil, err
		}
	}
	sort.Strings(names)
	s.audit(ctx, orgID, actorID, "env.apply", appID, map[string]any{"names": names, "publicationId": pub.ID})
	s.Pubs.Start(t, pub, true)
	return pub, nil
}

// DriftItem é uma diferença entre o Averitor e o destino.
type DriftItem struct {
	Name string `json:"name"`
	Kind string `json:"kind"` // missing (falta no destino), changed (valor diferente) ou extra (só existe no destino)
}

// Drift compara as variáveis aplicadas com as que o destino tem agora. Diferença vira o alerta "drift".
func (s *Service) Drift(ctx context.Context, orgID, appID string) ([]DriftItem, error) {
	t, err := s.Targets.Resolve(ctx, orgID, appID)
	if err != nil {
		return nil, err
	}
	if !t.Publisher.Capabilities().Envs {
		return nil, publications.ErrCapability
	}
	remote, err := t.Publisher.ListEnv(ctx, t.Remote)
	if err != nil {
		return nil, err
	}
	rows, err := s.Repo.List(ctx, appID)
	if err != nil {
		return nil, err
	}
	mine := make(map[string]Row, len(rows))
	for _, r := range rows {
		mine[r.Name] = r
	}
	dest := make(map[string]string, len(remote))
	for _, v := range remote {
		dest[v.Name] = v.Value
	}
	var items []DriftItem
	for _, r := range rows {
		if r.AppliedHex == "" {
			continue
		}
		val, ok := dest[r.Name]
		switch {
		case !ok:
			items = append(items, DriftItem{Name: r.Name, Kind: "missing"})
		case HashOf(r.Name, val) != r.AppliedHex:
			items = append(items, DriftItem{Name: r.Name, Kind: "changed"})
		}
	}
	for name := range dest {
		if _, ok := mine[name]; !ok && !reserved(name) {
			items = append(items, DriftItem{Name: name, Kind: "extra"})
		}
	}
	if pin := t.App.PinnedCommit; pin != "" {
		if deps, err := t.Publisher.ListDeployments(ctx, t.Remote, 1); err == nil && len(deps) > 0 && deps[0].State == "success" &&
			deps[0].Commit != "" && !strings.HasPrefix(deps[0].Commit, pin) && !strings.HasPrefix(pin, deps[0].Commit) {
			items = append(items, DriftItem{Name: "commit", Kind: "changed"})
		}
	}
	sort.Slice(items, func(i, j int) bool { return items[i].Name < items[j].Name })
	if len(items) > 0 && s.Alerts != nil {
		_ = s.Alerts.Create(ctx, alerts.Alert{OrgID: orgID, Kind: alerts.KindDrift, AppID: appID, Severity: alerts.SeverityLow,
			MessageKey: "alert.drift", Params: map[string]any{"app": t.App.Name}})
	}
	return items, nil
}

// String ajuda na depuração sem expor valores.
func (r Row) String() string { return fmt.Sprintf("%s[%s/%s]", r.Name, r.Source, r.State) }
