package backups

import (
	"context"
	"errors"
	"os"
	"sort"
	"sync"
	"time"

	"github.com/averitor/averitor/internal/offsite"
	"github.com/averitor/averitor/internal/settings"
)

// Remotes monta o destino externo de uma conexão de backup (offsite.Resolver).
type Remotes interface {
	Store(ctx context.Context, orgID, connID string) (offsite.Store, error)
	Name(ctx context.Context, orgID, connID string) string
}

// DefaultDestination é o "Averitor Padrão" definido pela central: onde vai o backup de quem escolhe o Padrão. Sem ele (standalone), o
// Padrão é a pasta de backups do servidor.
type DefaultDestination interface {
	// Store devolve o destino externo do Padrão para a organização e o nome para mostrar; store nil = a pasta do servidor.
	Store(ctx context.Context, orgID string) (store offsite.Store, name string, err error)
}

// LegacyDefault (opcional) devolve o mesmo destino do Padrão como era antes do layout workspaces/ e apps/ (pasta do tenant pelo id), para
// os backups antigos continuarem visíveis até a migração (spec 007, FR-027).
type LegacyDefault interface {
	LegacyStore(ctx context.Context, orgID string) (offsite.Store, error)
}

// part é um destino externo montado: legacy é o layout antigo (nil quando não há) e current, a seção do layout novo.
type part struct {
	key     string // settings.LayoutStandard ou o id da conexão própria
	name    string
	legacy  offsite.Store
	current offsite.Store
}

// destination é onde os backups da organização ficam: o Padrão (pasta do servidor ou destino externo da central) e/ou a integração própria.
type destination struct {
	// storage é onde os arquivos vão de fato: local (só a pasta do servidor), external (só destinos externos) ou both.
	storage string
	connID  string        // integração própria escolhida nas configurações
	name    string        // nomes dos destinos externos, para a tela
	store   offsite.Store // todos os destinos externos juntos; nil quando só no servidor ou quando algum não pôde ser montado (err)
	err     error         // por que um destino externo não pôde ser montado
	parts   []part        // os destinos externos montados, um a um, para a migração do layout
}

// external diz se há destino externo configurado (mesmo que ele não tenha podido ser montado).
func (d *destination) external() bool { return d.storage != settings.StorageLocal }

// pendingLayout diz se algum destino externo ainda lê o layout antigo (há migração a fazer).
func (d *destination) pendingLayout() bool {
	for _, p := range d.parts {
		if p.legacy != nil {
			return true
		}
	}
	return false
}

// keepsLocal diz se os backups novos continuam no servidor.
func (d *destination) keepsLocal() bool { return d.storage != settings.StorageExternal }

// Destination é o destino de uma organização visto por quem guarda outro tipo de backup (apps publicados, spec 007).
type Destination struct{ d *destination }

// Storage diz onde os arquivos vão: local, external ou both.
func (x Destination) Storage() string { return x.d.storage }

// External diz se há destino externo configurado (mesmo que não tenha podido ser montado).
func (x Destination) External() bool { return x.d.external() }

// KeepsLocal diz se os arquivos novos continuam na pasta do servidor.
func (x Destination) KeepsLocal() bool { return x.d.keepsLocal() }

// Name são os nomes dos destinos externos, para a tela.
func (x Destination) Name() string { return x.d.name }

// ConnectionID é a integração própria escolhida nas configurações ("" se não há).
func (x Destination) ConnectionID() string { return x.d.connID }

// Store são todos os destinos externos juntos, já na seção pedida; nil quando só há a pasta do servidor ou quando algum não pôde ser montado.
func (x Destination) Store() offsite.Store { return x.d.store }

// Err é o motivo de um destino externo não ter podido ser montado.
func (x Destination) Err() error { return x.d.err }

// Destination monta o destino da organização para outro tipo de backup, restrito à seção (por exemplo offsite.SectionApps).
func (s *Service) Destination(ctx context.Context, orgID, section string) (Destination, error) {
	d, err := s.destinationFor(ctx, orgID, section)
	if err != nil {
		return Destination{}, err
	}
	return Destination{d}, nil
}

// destination monta o destino dos backups dos ambientes de edição (seção workspaces).
func (s *Service) destination(ctx context.Context, orgID string) (*destination, error) {
	return s.destinationFor(ctx, orgID, offsite.SectionWorkspaces)
}

// destinationFor lê as configurações e monta o destino na seção pedida; erro ao montar um destino externo vai em destination.err. Na seção
// workspaces, um destino cujo layout ainda é o antigo lê os dois layouts (offsite.NewDual) e grava só no novo.
func (s *Service) destinationFor(ctx context.Context, orgID, section string) (*destination, error) {
	d := &destination{storage: settings.StorageLocal}
	if s.Settings == nil {
		return d, nil
	}
	st, err := s.Settings.Get(ctx, orgID)
	if err != nil {
		return nil, err
	}
	var layout map[string]string
	if section == offsite.SectionWorkspaces {
		if layout, err = s.Settings.BackupLayout(ctx, orgID); err != nil {
			return nil, err
		}
	}
	// onde guardar: cada tipo de backup tem a sua configuração (os apps publicados espelham a dos ambientes até terem a própria)
	storage, connID := st.BackupStorage, st.BackupConnectionID
	if section == offsite.SectionApps {
		pb, err := s.Settings.PublishedBackup(ctx, orgID)
		if err != nil {
			return nil, err
		}
		storage, connID = pb.Storage, pb.ConnectionID
	}
	own := s.Remotes != nil && connID != "" && (storage == settings.StorageExternal || storage == settings.StorageBoth)
	// sem a integração própria (ou sem integrações), o Padrão vale sozinho
	padrao := !own || storage == settings.StorageBoth
	var stores []offsite.Named
	var errs []error
	add := func(key, name string, raw, legacy offsite.Store, err error) {
		if err != nil {
			errs = append(errs, err)
			return
		}
		current := offsite.Section(raw, section)
		p := part{key: key, name: name, current: current}
		st := current
		if section == offsite.SectionWorkspaces && layout[key] != settings.LayoutV2 {
			if legacy == nil {
				legacy = raw
			}
			p.legacy = legacy
			st = offsite.NewDual(legacy, current)
		}
		d.parts = append(d.parts, p)
		stores = append(stores, offsite.Named{Name: name, Store: st})
	}
	standardExternal := false
	if padrao && s.Default != nil {
		store, name, err := s.Default.Store(ctx, orgID)
		if err != nil || store != nil {
			standardExternal = true
			var legacy offsite.Store
			if ld, ok := s.Default.(LegacyDefault); ok && err == nil {
				if legacy, err = ld.LegacyStore(ctx, orgID); err != nil {
					legacy = nil
				}
			}
			add(settings.LayoutStandard, name, store, legacy, err)
		}
	}
	if own {
		d.connID = connID
		store, err := s.Remotes.Store(ctx, orgID, d.connID)
		add(d.connID, s.Remotes.Name(ctx, orgID, d.connID), store, nil, err)
	}
	keepsLocal := padrao && !standardExternal
	switch {
	case !own && !standardExternal:
		return d, nil
	case keepsLocal:
		d.storage = settings.StorageBoth
	default:
		d.storage = settings.StorageExternal
	}
	names := make([]string, len(stores))
	for i, n := range stores {
		names[i] = n.Name
	}
	d.name = offsite.JoinNames(names...)
	if d.err = errors.Join(errs...); d.err == nil {
		d.store = offsite.Fan(stores)
	}
	return d, nil
}

// merge junta as cópias do servidor e as do destino externo, do backup mais novo ao mais velho.
func merge(local []Info, ext []offsite.Object) []Info {
	byName := map[string]*Info{}
	out := make([]Info, 0, len(local)+len(ext))
	for _, b := range local {
		out = append(out, b)
	}
	for i := range out {
		byName[out[i].Name] = &out[i]
	}
	for _, o := range ext {
		if b, ok := byName[o.Name]; ok {
			b.External = true
			continue
		}
		kind, at, ok := parse(o.Name)
		if !ok {
			continue
		}
		out = append(out, Info{Name: o.Name, Kind: kind, CreatedAt: at.Format(time.RFC3339), SizeBytes: o.Size, External: true})
		byName[o.Name] = &out[len(out)-1]
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Name > out[j].Name })
	return out
}

// createStored gera o backup no servidor e, conforme o destino, o envia ao externo (e tira a cópia do servidor se o destino
// é só o externo). Falha no envio devolve o erro e deixa a cópia do servidor no lugar: nenhum backup se perde.
func (s *Service) createStored(ctx context.Context, dest *destination, appID, kind string) (*Info, error) {
	b, err := s.create(ctx, appID, kind)
	if err != nil {
		return nil, err
	}
	// a cópia de segurança antes de restaurar nunca sai do servidor: ela só existe para desfazer a restauração
	if !dest.external() || kind == KindPreRestore {
		return b, nil
	}
	if dest.store == nil {
		return b, dest.err
	}
	if err := s.uploadWatched(ctx, dest.store, appID, b); err != nil {
		return b, err
	}
	b.External = true
	if !dest.keepsLocal() {
		if err := s.Runtime.RemoveBackup(ctx, appID, b.Name); err != nil && !errors.Is(err, os.ErrNotExist) {
			s.log().Warn("não foi possível tirar do servidor o backup já enviado", "app", appID, "name", b.Name, "err", err)
		} else {
			b.Local = false
		}
	}
	return b, nil
}

// pruneExternal apaga do destino externo as cópias com mais de days dias, menos a de nome keep.
func (s *Service) pruneExternal(ctx context.Context, store offsite.Store, appID string, objs []offsite.Object, days int, now time.Time, keep string) error {
	cutoff := now.UTC().Add(-time.Duration(days) * 24 * time.Hour)
	var errs []error
	expired, unparsed := 0, 0
	for _, o := range objs {
		if o.Name == keep {
			continue
		}
		_, at, ok := parse(o.Name)
		if !ok {
			unparsed++
			continue
		}
		if !at.Before(cutoff) {
			continue
		}
		expired++
		if err := store.Delete(ctx, appID, o.Name); err != nil {
			errs = append(errs, err)
		}
	}
	if expired > 0 || unparsed > 0 {
		s.log().Info("retenção do backup externo", "app", appID, "dias", days, "listados", len(objs), "vencidos", expired, "falhas", len(errs), "nome_fora_do_padrao", unparsed)
	}
	return errors.Join(errs...)
}

func sumBytes(list []Info) (local, external int64) {
	for _, b := range list {
		if b.Local {
			local += b.SizeBytes
		}
		if b.External {
			external += b.SizeBytes
		}
	}
	return local, external
}

// AppSummary resume os backups de um app na página central.
type AppSummary struct {
	AppID         string `json:"appId"`
	AppName       string `json:"appName"`
	AreaID        string `json:"areaId"`
	Count         int    `json:"count"`
	LocalBytes    int64  `json:"localBytes"`
	ExternalBytes int64  `json:"externalBytes"`
	LastAt        string `json:"lastAt"`
	Busy          string `json:"busy"`
	// LastError é o motivo da última falha do app (vazio se a última operação deu certo).
	LastError string `json:"lastError"`
	// Unavailable é verdadeiro quando o servidor do ambiente não respondeu: os números do servidor ficam de fora.
	Unavailable bool `json:"unavailable"`
}

// Overview é a resposta da página central de backups.
type Overview struct {
	Storage       string       `json:"storage"`
	ConnectionID  string       `json:"connectionId"`
	ExternalName  string       `json:"externalName"`
	ExternalError bool         `json:"externalError"`
	Count         int          `json:"count"`
	LocalBytes    int64        `json:"localBytes"`
	ExternalBytes int64        `json:"externalBytes"`
	Apps          []AppSummary `json:"apps"`
}

const overviewWorkers = 4

// Overview lista todos os apps da organização com o espaço ocupado pelos backups de cada um.
func (s *Service) Overview(ctx context.Context, orgID string) (*Overview, error) {
	list, err := s.Apps.List(ctx, orgID)
	if err != nil {
		return nil, err
	}
	dest, err := s.destination(ctx, orgID)
	if err != nil {
		return nil, err
	}
	out := &Overview{Storage: dest.storage, ConnectionID: dest.connID, Apps: make([]AppSummary, len(list))}
	var byApp map[string][]offsite.Object
	if dest.external() {
		out.ExternalName = dest.name
		if dest.store == nil {
			out.ExternalError = true
		} else if all, err := dest.store.List(ctx, ""); err != nil {
			s.log().Warn("backup externo não respondeu", "err", err)
			out.ExternalError = true
		} else {
			byApp = map[string][]offsite.Object{}
			for _, o := range all {
				byApp[o.AppID] = append(byApp[o.AppID], o)
			}
		}
	}
	var wg sync.WaitGroup
	sem := make(chan struct{}, overviewWorkers)
	for i := range list {
		wg.Add(1)
		sem <- struct{}{}
		go func(i int) {
			defer wg.Done()
			defer func() { <-sem }()
			app := list[i]
			sum := AppSummary{AppID: app.ID, AppName: app.Name, AreaID: app.AreaID, Busy: s.busyOp(app.ID)}
			sum.LastError, _ = s.lastFail(app.ID)
			local, err := s.list(ctx, app.ID)
			if err != nil {
				sum.Unavailable = true
				local = nil
			}
			merged := merge(local, byApp[app.ID])
			sum.Count = len(merged)
			sum.LocalBytes, sum.ExternalBytes = sumBytes(merged)
			if len(merged) > 0 {
				sum.LastAt = merged[0].CreatedAt
			}
			out.Apps[i] = sum
		}(i)
	}
	wg.Wait()
	sort.SliceStable(out.Apps, func(i, j int) bool { return out.Apps[i].AppName < out.Apps[j].AppName })
	for _, a := range out.Apps {
		out.Count += a.Count
		out.LocalBytes += a.LocalBytes
		out.ExternalBytes += a.ExternalBytes
	}
	return out, nil
}

// hasExternal diz se o destino externo tem o backup do app (procura pelo nome).
func hasExternal(ctx context.Context, store offsite.Store, appID, name string) (bool, error) {
	objs, err := store.List(ctx, appID)
	if err != nil {
		return false, err
	}
	for _, o := range objs {
		if o.Name == name {
			return true, nil
		}
	}
	return false, nil
}
