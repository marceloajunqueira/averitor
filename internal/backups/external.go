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

// destination é onde os backups da organização ficam: o Padrão (pasta do servidor ou destino externo da central) e/ou a integração própria.
type destination struct {
	// storage é onde os arquivos vão de fato: local (só a pasta do servidor), external (só destinos externos) ou both.
	storage string
	connID  string        // integração própria escolhida nas configurações
	name    string        // nomes dos destinos externos, para a tela
	store   offsite.Store // todos os destinos externos juntos; nil quando só no servidor ou quando algum não pôde ser montado (err)
	err     error         // por que um destino externo não pôde ser montado
}

// external diz se há destino externo configurado (mesmo que ele não tenha podido ser montado).
func (d *destination) external() bool { return d.storage != settings.StorageLocal }

// keepsLocal diz se os backups novos continuam no servidor.
func (d *destination) keepsLocal() bool { return d.storage != settings.StorageExternal }

// destination lê as configurações e monta o destino; erro ao montar um destino externo vai em destination.err.
func (s *Service) destination(ctx context.Context, orgID string) (*destination, error) {
	d := &destination{storage: settings.StorageLocal}
	if s.Settings == nil {
		return d, nil
	}
	st, err := s.Settings.Get(ctx, orgID)
	if err != nil {
		return nil, err
	}
	own := s.Remotes != nil && st.BackupConnectionID != "" && (st.BackupStorage == settings.StorageExternal || st.BackupStorage == settings.StorageBoth)
	// sem a integração própria (ou sem integrações), o Padrão vale sozinho
	padrao := !own || st.BackupStorage == settings.StorageBoth
	var stores []offsite.Named
	var errs []error
	add := func(name string, store offsite.Store, err error) {
		if err != nil {
			errs = append(errs, err)
			return
		}
		stores = append(stores, offsite.Named{Name: name, Store: store})
	}
	standardExternal := false
	if padrao && s.Default != nil {
		store, name, err := s.Default.Store(ctx, orgID)
		if err != nil || store != nil {
			standardExternal = true
			add(name, store, err)
		}
	}
	if own {
		d.connID = st.BackupConnectionID
		store, err := s.Remotes.Store(ctx, orgID, d.connID)
		add(s.Remotes.Name(ctx, orgID, d.connID), store, err)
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
	for _, o := range objs {
		if o.Name == keep {
			continue
		}
		_, at, ok := parse(o.Name)
		if !ok || !at.Before(cutoff) {
			continue
		}
		if err := store.Delete(ctx, appID, o.Name); err != nil {
			return err
		}
	}
	return nil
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
