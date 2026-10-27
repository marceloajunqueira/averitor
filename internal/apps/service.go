package apps

import (
	"context"
	"errors"
	"fmt"
	"regexp"
	"strconv"
	"strings"
	"unicode"

	"github.com/averitor/averitor/internal/aikeys"
	"github.com/averitor/averitor/internal/api/apierr"
	"github.com/averitor/averitor/internal/areas"
	"github.com/averitor/averitor/internal/audit"
	"github.com/averitor/averitor/internal/recipes"
)

var nameRe = regexp.MustCompile(`^[a-z0-9][a-z0-9_-]{0,62}$`)

// ErrNameInvalid indica um nome fora do padrão; Suggestion traz um nome válido próximo do digitado.
type ErrNameInvalid struct{ Suggestion string }

func (e *ErrNameInvalid) Error() string { return "nome de app inválido" }
func (e *ErrNameInvalid) APIError() *apierr.Error {
	return apierr.BadRequest(apierr.CodeAppNameInvalid, map[string]any{"suggestion": e.Suggestion})
}

// ErrNameTakenSuggest é ErrNameTaken com uma sugestão de nome livre.
type ErrNameTakenSuggest struct{ Suggestion string }

func (e *ErrNameTakenSuggest) Error() string { return ErrNameTaken.Error() }
func (e *ErrNameTakenSuggest) Unwrap() error { return ErrNameTaken }
func (e *ErrNameTakenSuggest) APIError() *apierr.Error {
	return apierr.Conflict(apierr.CodeAppNameTaken, map[string]any{"suggestion": e.Suggestion})
}

// ValidateName confere o padrão do nome: minúsculas, números, hífen e underscore, até 63 caracteres.
func ValidateName(name string) error {
	if !nameRe.MatchString(name) {
		return &ErrNameInvalid{Suggestion: SuggestName(name)}
	}
	return nil
}

var accents = strings.NewReplacer(
	"á", "a", "à", "a", "â", "a", "ã", "a", "ä", "a", "é", "e", "è", "e", "ê", "e", "ë", "e",
	"í", "i", "ì", "i", "î", "i", "ï", "i", "ó", "o", "ò", "o", "ô", "o", "õ", "o", "ö", "o",
	"ú", "u", "ù", "u", "û", "u", "ü", "u", "ç", "c", "ñ", "n",
)

// SuggestName transforma um texto qualquer em um nome válido (sem acentos, minúsculas, com hífens).
func SuggestName(input string) string {
	s := accents.Replace(strings.ToLower(strings.TrimSpace(input)))
	var b strings.Builder
	lastDash := false
	for _, r := range s {
		switch {
		case r < unicode.MaxASCII && (unicode.IsLower(r) || unicode.IsDigit(r)):
			b.WriteRune(r)
			lastDash = false
		case r == '_':
			b.WriteRune(r)
			lastDash = false
		default:
			if b.Len() > 0 && !lastDash {
				b.WriteRune('-')
				lastDash = true
			}
		}
	}
	out := strings.Trim(b.String(), "-_")
	if len(out) > 63 {
		out = strings.Trim(out[:63], "-_")
	}
	if out == "" {
		return "meu-app"
	}
	return out
}

// PublicHost devolve o endereço do app: nome.sufixo (underscore vira hífen, pois não vale em domínio).
// Com o sufixo começando por hífen ("-instancia.exemplo.com") não há ponto: nome-instancia.exemplo.com.
func PublicHost(name, suffix string) string {
	host, suffix := strings.ReplaceAll(name, "_", "-"), strings.Trim(suffix, ".")
	if strings.HasPrefix(suffix, "-") {
		return host + suffix
	}
	return host + "." + suffix
}

func hostKey(name string) string { return strings.ReplaceAll(name, "_", "-") }

// Starter inicia o provisionamento (implementado por provisioning.Engine).
type Starter interface {
	Start(ctx context.Context, orgID, appID, kind string) (string, error)
}

// AIKeys confere se a chave de IA escolhida existe na organização.
type AIKeys interface {
	Get(ctx context.Context, orgID, id string) (*aikeys.Key, error)
}

// Service aplica as regras de criação de apps.
type Service struct {
	Repo    *Repo
	Areas   *areas.Repo
	Recipes *recipes.Repo
	AIKeys  AIKeys // opcional
	// DefaultImage é a imagem do ambiente das Receitas que não definem a própria; ImageFor (opcional) escolhe a do agente.
	DefaultImage string
	ImageFor     func(suffix string) string
	Starter      Starter
	Audit        *audit.Recorder
	// DefaultVisibility (opcional) escolhe a visibilidade dos apps novos; vazio = protegido.
	DefaultVisibility func(ctx context.Context, orgID string) string
	// Limits (opcional, multi-tenant) admite a criação pela cota do tenant: AdmitCreate devolve release, executado depois de o app ser
	// gravado (o bloqueio por tenant cobre a contagem e a gravação).
	Limits CreateLimiter
}

// CreateLimiter recusa a criação de apps acima da cota do tenant ou durante a manutenção dele.
type CreateLimiter interface {
	AdmitCreate(ctx context.Context, tenantID string) (release func(), err error)
}

// CreateInput é o que o admin informa.
type CreateInput struct {
	Name     string
	AreaID   string
	RecipeID string
	FolderID string
	AIKeyID  string // opcional
}

// SetAIKey troca a chave de IA de um app (vazio tira a IA); vale a partir da próxima vez que o ambiente ligar.
func (s *Service) SetAIKey(ctx context.Context, orgID, actorID, appID, aiKeyID string) error {
	app, err := s.Repo.Get(ctx, orgID, appID)
	if err != nil {
		return err
	}
	if err := s.checkAIKey(ctx, orgID, aiKeyID); err != nil {
		return err
	}
	if err := s.Repo.SetAIKey(ctx, app.ID, aiKeyID); err != nil {
		return err
	}
	if s.Audit != nil {
		_ = s.Audit.Record(ctx, audit.Entry{OrgID: orgID, ActorID: actorID, Action: "app.ai_key", TargetType: "app", TargetID: app.ID,
			Details: map[string]any{"aiKeyId": aiKeyID}})
	}
	return nil
}

func (s *Service) checkAIKey(ctx context.Context, orgID, id string) error {
	if id == "" || s.AIKeys == nil {
		return nil
	}
	_, err := s.AIKeys.Get(ctx, orgID, id)
	return err
}

// Created é o app novo com a execução de provisionamento.
type Created struct {
	App   *App
	RunID string
}

// freeName procura um nome livre parecido com base (base-2, base-3...).
func (s *Service) freeName(ctx context.Context, orgID, base string) string {
	taken := map[string]bool{}
	list, _ := s.Repo.List(ctx, orgID)
	for _, a := range list {
		taken[hostKey(a.Name)] = true
	}
	for i := 2; i < 1000; i++ {
		c := base + "-" + strconv.Itoa(i)
		if len(c) <= 63 && !taken[c] {
			return c
		}
	}
	return base
}

// NameAvailable confere o nome e a unicidade antes de iniciar qualquer etapa.
func (s *Service) NameAvailable(ctx context.Context, orgID, name string) error {
	if err := ValidateName(name); err != nil {
		return err
	}
	list, err := s.Repo.List(ctx, orgID)
	if err != nil {
		return err
	}
	for _, a := range list {
		if hostKey(a.Name) == hostKey(name) {
			return &ErrNameTakenSuggest{Suggestion: s.freeName(ctx, orgID, hostKey(name))}
		}
	}
	return nil
}

// Create valida, grava o app e o workspace (preparando) e inicia o provisionamento.
func (s *Service) Create(ctx context.Context, orgID, actorID string, in CreateInput) (*Created, error) {
	if err := s.NameAvailable(ctx, orgID, in.Name); err != nil {
		return nil, err
	}
	if err := s.checkAIKey(ctx, orgID, in.AIKeyID); err != nil {
		return nil, err
	}
	area, err := s.Areas.Get(ctx, orgID, in.AreaID)
	if err != nil {
		return nil, err
	}
	rec, err := s.Recipes.Get(ctx, orgID, in.RecipeID)
	if err != nil {
		return nil, err
	}
	avail, err := s.Recipes.ForArea(ctx, orgID, area.ID)
	if err != nil {
		return nil, err
	}
	ok := false
	for _, r := range avail {
		ok = ok || r.ID == rec.ID
	}
	if !ok {
		return nil, ErrRecipeUnavailable
	}
	ver, err := s.Recipes.LatestVersion(ctx, rec.ID)
	if err != nil {
		return nil, err
	}

	if s.Limits != nil {
		release, err := s.Limits.AdmitCreate(ctx, orgID)
		if err != nil {
			return nil, err
		}
		defer release() // vale até o app estar gravado (a função inteira é curta: o provisionamento roda em segundo plano)
	}

	app := &App{
		OrgID: orgID, AreaID: area.ID, FolderID: in.FolderID, AIKeyID: in.AIKeyID, RecipeID: rec.ID, RecipeVersionID: ver.ID,
		Name: in.Name, RepoRef: "{}", PublisherRef: "{}", CreatedBy: actorID,
	}
	if s.DefaultVisibility != nil {
		app.Visibility = s.DefaultVisibility(ctx, orgID)
	}
	if err := s.Repo.Create(ctx, app); err != nil {
		if errors.Is(err, ErrNameTaken) {
			return nil, &ErrNameTakenSuggest{Suggestion: s.freeName(ctx, orgID, hostKey(in.Name))}
		}
		return nil, err
	}
	ws := &Workspace{OrgID: orgID, AppID: app.ID, DataPath: "/data/workspaces/" + app.ID, State: StatePreparing, ImageVersion: ver.ImageFor(s.DefaultImage, s.ImageFor)}
	if err := s.Repo.CreateWorkspace(ctx, ws); err != nil {
		_ = s.Repo.Delete(ctx, orgID, app.ID)
		return nil, err
	}
	runID, err := s.Starter.Start(ctx, orgID, app.ID, "create")
	if err != nil {
		_ = s.Repo.Delete(ctx, orgID, app.ID)
		return nil, fmt.Errorf("iniciar provisionamento: %w", err)
	}
	if s.Audit != nil {
		_ = s.Audit.Record(ctx, audit.Entry{OrgID: orgID, ActorID: actorID, Action: "app.create", TargetType: "app", TargetID: app.ID,
			Details: map[string]any{"name": app.Name, "area": area.Slug, "recipe": rec.Name}})
	}
	return &Created{App: app, RunID: runID}, nil
}
