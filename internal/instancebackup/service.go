// Package instancebackup faz o backup do próprio Averitor: o platform.db e o banco de cada tenant, num arquivo cifrado
// (AES-256-GCM, com chave derivada da SECRET_KEY) guardado no servidor e/ou no destino externo escolhido (Google Drive ou S3).
// Os dados dos apps têm backup próprio (pacote backups); a SECRET_KEY nunca entra no arquivo.
package instancebackup

import (
	"archive/tar"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"sync"
	"time"

	"github.com/averitor/averitor/internal/backupcrypt"
	"github.com/averitor/averitor/internal/db"
	"github.com/averitor/averitor/internal/offsite"
	"github.com/averitor/averitor/internal/settings"
)

const (
	// AppID e Label identificam o backup do Averitor no destino externo (a pasta ou o prefixo onde ele fica, ao lado dos apps).
	AppID = "averitor-instance"
	Label = "Averitor (plataforma)"

	KindAuto   = "auto"
	KindManual = "manual"

	// FormatVersion é a versão do manifesto dentro do arquivo.
	FormatVersion = 1

	dirName      = "instance-backups"
	stamp        = "20060102T150405Z"
	staleWork    = 24 * time.Hour
	uploadBudget = time.Hour
)

var nameRe = regexp.MustCompile(`^averitor-(\d{8}T\d{6}Z)-(auto|manual)\.tar\.gz\.enc$`)

// ErrBusy indica que já há um backup do Averitor em andamento.
var ErrBusy = errors.New("já há um backup do Averitor em andamento")

// Info descreve um backup guardado; Local e External dizem onde há cópia.
type Info struct {
	Name      string `json:"name"`
	Kind      string `json:"kind"`
	CreatedAt string `json:"createdAt"`
	SizeBytes int64  `json:"sizeBytes"`
	Local     bool   `json:"local"`
	External  bool   `json:"external"`
}

// Settings são as configurações vigentes do backup do Averitor e o destino externo já montado.
type Settings struct {
	RetentionDays int
	Hour          int
	Storage       string
	Store         offsite.Store // nil quando só no servidor ou quando a integração não pôde ser montada (StoreErr)
	StoreErr      error
	ExternalName  string
}

func (st *Settings) external() bool { return st.Storage != settings.StorageLocal && st.Storage != "" }
func (st *Settings) keepsLocal() bool {
	return st.Storage != settings.StorageExternal
}

// Listing é a resposta da listagem.
type Listing struct {
	Backups       []Info `json:"backups"`
	Busy          bool   `json:"busy"`
	Storage       string `json:"storage"`
	ExternalName  string `json:"externalName"`
	ExternalError bool   `json:"externalError"`
	LocalBytes    int64  `json:"localBytes"`
	ExternalBytes int64  `json:"externalBytes"`
	RetentionDays int    `json:"retentionDays"`
	Hour          int    `json:"hour"`
	LastError     string `json:"lastError"`
	LastErrorAt   string `json:"lastErrorAt"`
}

// Service cria, lista e poda os backups do Averitor.
type Service struct {
	DataDir string
	// Mode é "standalone" ou "multi-tenant" (vai no manifesto).
	Mode string
	Plat *db.DB
	// TenantDB abre o banco do tenant; só é chamado para tenants com o arquivo no disco.
	TenantDB func(id string) *db.DB
	// Key é a chave da plataforma (Keyring.PlatformKey); dela vem a chave de cada arquivo.
	Key []byte
	// Settings devolve as configurações e o destino externo (cada modo lê de um lugar).
	Settings func(ctx context.Context) (*Settings, error)
	// OnFailure avisa o admin (alerta) de uma falha do backup automático ou manual.
	OnFailure func(ctx context.Context, err error)
	// Ctx é o contexto do processo: o backup manual segue depois que a requisição termina.
	Ctx context.Context
	Log *slog.Logger
	Now func() time.Time

	mu      sync.Mutex
	busy    bool
	lastErr string
	lastAt  time.Time
}

func (s *Service) now() time.Time {
	if s.Now != nil {
		return s.Now()
	}
	return time.Now()
}

func (s *Service) log() *slog.Logger {
	if s.Log != nil {
		return s.Log
	}
	return slog.Default()
}

func (s *Service) dir() string { return filepath.Join(s.DataDir, dirName) }

func (s *Service) begin() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.busy {
		return false
	}
	s.busy = true
	return true
}

func (s *Service) end() {
	s.mu.Lock()
	s.busy = false
	s.mu.Unlock()
}

func (s *Service) setErr(err error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if err == nil {
		s.lastErr = ""
		return
	}
	msg := err.Error()
	if r := []rune(msg); len(r) > 400 {
		msg = string(r[:400]) + "…"
	}
	s.lastErr, s.lastAt = msg, s.now()
}

type manifestFile struct {
	Path   string `json:"path"`
	Bytes  int64  `json:"bytes"`
	SHA256 string `json:"sha256"`
}

// Manifest descreve o conteúdo do arquivo; fica por último no tar e é conferido na restauração.
type Manifest struct {
	Format    int            `json:"format"`
	CreatedAt string         `json:"createdAt"`
	Mode      string         `json:"mode"`
	Files     []manifestFile `json:"files"`
}

type snapFile struct{ rel, abs string }

// vacuumInto grava um instantâneo consistente do banco em dest; tenta pela conexão de leitura (não bloqueia as escritas) e cai
// para a de escrita se o SQLite recusar.
func vacuumInto(ctx context.Context, d *db.DB, dest string) error {
	if err := os.MkdirAll(filepath.Dir(dest), 0o700); err != nil {
		return err
	}
	if _, err := d.Read.ExecContext(ctx, `VACUUM INTO ?`, dest); err == nil {
		return nil
	}
	_ = os.Remove(dest)
	_, err := d.Write.ExecContext(ctx, `VACUUM INTO ?`, dest)
	return err
}

func (s *Service) tenantIDs(ctx context.Context) ([]string, error) {
	rows, err := s.Plat.Read.QueryContext(ctx, `SELECT id FROM tenants ORDER BY id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var ids []string
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		ids = append(ids, id)
	}
	return ids, rows.Err()
}

func (s *Service) snapshot(ctx context.Context, work string) ([]snapFile, error) {
	files := []snapFile{{rel: "platform.db", abs: filepath.Join(work, "platform.db")}}
	if err := vacuumInto(ctx, s.Plat, files[0].abs); err != nil {
		return nil, fmt.Errorf("instantâneo do platform.db: %w", err)
	}
	ids, err := s.tenantIDs(ctx)
	if err != nil {
		return nil, err
	}
	for _, id := range ids {
		if _, err := os.Stat(filepath.Join(s.DataDir, "tenants", id, "tenant.db")); err != nil {
			continue // tenant removido ou ainda sem banco
		}
		f := snapFile{rel: "tenants/" + id + "/tenant.db", abs: filepath.Join(work, "tenants", id, "tenant.db")}
		if err := vacuumInto(ctx, s.TenantDB(id), f.abs); err != nil {
			return nil, fmt.Errorf("instantâneo do tenant %s: %w", id, err)
		}
		files = append(files, f)
	}
	return files, nil
}

// writeArchive grava tar.gz cifrado em path (primeiro num temporário, para não sobrar arquivo pela metade).
func (s *Service) writeArchive(path string, files []snapFile) (err error) {
	tmp := filepath.Join(filepath.Dir(path), "."+filepath.Base(path)+".tmp")
	f, err := os.OpenFile(tmp, os.O_WRONLY|os.O_CREATE|os.O_TRUNC, 0o600)
	if err != nil {
		return err
	}
	defer func() {
		if err != nil {
			_ = os.Remove(tmp)
		}
	}()
	enc, err := backupcrypt.NewEncryptWriter(f, s.Key, backupcrypt.Instance)
	if err != nil {
		f.Close()
		return err
	}
	gz := gzip.NewWriter(enc)
	tw := tar.NewWriter(gz)
	man := Manifest{Format: FormatVersion, CreatedAt: s.now().UTC().Format(time.RFC3339), Mode: s.Mode}
	now := s.now()
	for _, sf := range files {
		src, oerr := os.Open(sf.abs)
		if oerr != nil {
			f.Close()
			return oerr
		}
		fi, _ := src.Stat()
		if err = tw.WriteHeader(&tar.Header{Name: sf.rel, Mode: 0o600, Size: fi.Size(), ModTime: now, Typeflag: tar.TypeReg}); err != nil {
			src.Close()
			f.Close()
			return err
		}
		h := sha256.New()
		n, cerr := io.Copy(io.MultiWriter(tw, h), src)
		src.Close()
		if cerr != nil {
			f.Close()
			return cerr
		}
		man.Files = append(man.Files, manifestFile{Path: sf.rel, Bytes: n, SHA256: hex.EncodeToString(h.Sum(nil))})
	}
	raw, _ := json.MarshalIndent(man, "", "  ")
	if err = tw.WriteHeader(&tar.Header{Name: "manifest.json", Mode: 0o600, Size: int64(len(raw)), ModTime: now, Typeflag: tar.TypeReg}); err == nil {
		_, err = tw.Write(raw)
	}
	for _, c := range []func() error{tw.Close, gz.Close, enc.Close, f.Sync, f.Close} {
		if cerr := c(); err == nil {
			err = cerr
		}
	}
	if err != nil {
		return err
	}
	return os.Rename(tmp, path)
}

// Create faz o backup agora e, conforme o destino, o envia ao externo (e tira a cópia do servidor se o destino é só o externo).
// Falha no envio devolve o erro e deixa a cópia do servidor: nenhum backup se perde.
func (s *Service) Create(ctx context.Context, kind string) (*Info, error) {
	st, err := s.Settings(ctx)
	if err != nil {
		return nil, err
	}
	if err := os.MkdirAll(s.dir(), 0o700); err != nil {
		return nil, err
	}
	work, err := os.MkdirTemp(s.dir(), ".work-")
	if err != nil {
		return nil, err
	}
	defer os.RemoveAll(work)
	files, err := s.snapshot(ctx, work)
	if err != nil {
		return nil, err
	}
	at := s.now().UTC()
	name := "averitor-" + at.Format(stamp) + "-" + kind + ".tar.gz.enc"
	path := filepath.Join(s.dir(), name)
	if err := s.writeArchive(path, files); err != nil {
		return nil, fmt.Errorf("gerar o arquivo do backup: %w", err)
	}
	fi, err := os.Stat(path)
	if err != nil {
		return nil, err
	}
	info := &Info{Name: name, Kind: kind, CreatedAt: at.Format(time.RFC3339), SizeBytes: fi.Size(), Local: true}
	if !st.external() {
		return info, nil
	}
	if st.Store == nil {
		return info, errors.Join(errors.New("destino externo indisponível"), st.StoreErr)
	}
	if err := s.upload(ctx, st.Store, path, info); err != nil {
		return info, fmt.Errorf("envio ao destino externo: %w", err)
	}
	info.External = true
	if !st.keepsLocal() {
		if err := os.Remove(path); err != nil {
			s.log().Warn("não foi possível tirar do servidor o backup do Averitor já enviado", "name", name, "err", err)
		} else {
			info.Local = false
		}
	}
	return info, nil
}

func (s *Service) upload(ctx context.Context, store offsite.Store, path string, info *Info) error {
	f, err := os.Open(path)
	if err != nil {
		return err
	}
	defer f.Close()
	uctx, cancel := context.WithTimeout(offsite.WithLabel(ctx, Label), uploadBudget)
	defer cancel()
	s.log().Info("enviando o backup do Averitor ao destino externo", "name", info.Name, "bytes", info.SizeBytes)
	return store.Put(uctx, AppID, info.Name, info.SizeBytes, f)
}

func parse(name string) (kind string, at time.Time, ok bool) {
	m := nameRe.FindStringSubmatch(name)
	if m == nil {
		return "", time.Time{}, false
	}
	at, err := time.Parse(stamp, m[1])
	if err != nil {
		return "", time.Time{}, false
	}
	return m[2], at, true
}

func (s *Service) localList() ([]Info, error) {
	entries, err := os.ReadDir(s.dir())
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var out []Info
	for _, e := range entries {
		kind, at, ok := parse(e.Name())
		if !ok || e.IsDir() {
			continue
		}
		fi, err := e.Info()
		if err != nil {
			continue
		}
		out = append(out, Info{Name: e.Name(), Kind: kind, CreatedAt: at.Format(time.RFC3339), SizeBytes: fi.Size(), Local: true})
	}
	return out, nil
}

func merge(local []Info, ext []offsite.Object) []Info {
	byName := map[string]*Info{}
	out := append([]Info(nil), local...)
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

// List devolve os backups (do servidor e do destino externo), do mais novo ao mais velho, e o estado da rotina.
func (s *Service) List(ctx context.Context) (*Listing, error) {
	st, err := s.Settings(ctx)
	if err != nil {
		return nil, err
	}
	local, err := s.localList()
	if err != nil {
		return nil, err
	}
	out := &Listing{Storage: st.Storage, ExternalName: st.ExternalName, RetentionDays: st.RetentionDays, Hour: st.Hour}
	var objs []offsite.Object
	if st.external() {
		if st.Store == nil {
			out.ExternalError = true
		} else if objs, err = st.Store.List(ctx, AppID); err != nil {
			s.log().Warn("backup externo do Averitor não respondeu", "err", err)
			out.ExternalError, objs = true, nil
		}
	}
	out.Backups = merge(local, objs)
	for _, b := range out.Backups {
		if b.Local {
			out.LocalBytes += b.SizeBytes
		}
		if b.External {
			out.ExternalBytes += b.SizeBytes
		}
	}
	s.mu.Lock()
	out.Busy, out.LastError = s.busy, s.lastErr
	if s.lastErr != "" {
		out.LastErrorAt = s.lastAt.UTC().Format(time.RFC3339)
	}
	s.mu.Unlock()
	return out, nil
}

// prune apaga os backups com mais de days dias, no servidor e no externo, menos o mais recente (se os novos falharem, o último bom fica).
func (s *Service) prune(ctx context.Context, st *Settings, list []Info, days int, now time.Time) error {
	if len(list) == 0 {
		return nil
	}
	if entries, err := os.ReadDir(s.dir()); err == nil {
		for _, e := range entries {
			if fi, err := e.Info(); err == nil && len(e.Name()) > 1 && e.Name()[0] == '.' && now.Sub(fi.ModTime()) > staleWork {
				_ = os.RemoveAll(filepath.Join(s.dir(), e.Name()))
			}
		}
	}
	keep := list[0].Name
	cutoff := now.UTC().Add(-time.Duration(days) * 24 * time.Hour)
	var errs []error
	for _, b := range list {
		at, err := time.Parse(time.RFC3339, b.CreatedAt)
		if b.Name == keep || err != nil || !at.Before(cutoff) {
			continue
		}
		if b.Local {
			if err := os.Remove(filepath.Join(s.dir(), b.Name)); err != nil && !errors.Is(err, os.ErrNotExist) {
				errs = append(errs, err)
			}
		}
		if b.External && st.Store != nil {
			if err := st.Store.Delete(ctx, AppID, b.Name); err != nil {
				errs = append(errs, err)
			}
		}
	}
	return errors.Join(errs...)
}

func hasAutoOn(list []Info, now time.Time) bool {
	y, m, d := now.Date()
	for _, b := range list {
		if b.Kind != KindAuto {
			continue
		}
		at, err := time.Parse(time.RFC3339, b.CreatedAt)
		if err != nil {
			continue
		}
		by, bm, bd := at.In(now.Location()).Date()
		if by == y && bm == m && bd == d {
			return true
		}
	}
	return false
}

func (s *Service) fail(ctx context.Context, err error) {
	s.log().Error("backup do Averitor falhou", "err", err)
	s.setErr(err)
	if s.OnFailure != nil {
		s.OnFailure(ctx, err)
	}
}

// RunDaily é a tarefa do agendador (a cada hora): a partir da hora configurada, faz o backup automático do dia, se ainda não há, e
// apaga os que passaram do prazo. Prazo 0 desliga.
func (s *Service) RunDaily(ctx context.Context) error {
	st, err := s.Settings(ctx)
	if err != nil {
		return err
	}
	if st.RetentionDays <= 0 {
		return nil
	}
	if !s.begin() {
		return nil
	}
	defer s.end()
	now := s.now()
	local, err := s.localList()
	if err != nil {
		return err
	}
	var objs []offsite.Object
	canCreate := true // sem a lista do externo não dá para saber o que já existe: não cria (duplicaria), mas a retenção local roda
	if st.external() {
		if st.Store == nil {
			s.fail(ctx, errors.Join(errors.New("destino externo indisponível"), st.StoreErr))
			canCreate = false
		} else if objs, err = st.Store.List(ctx, AppID); err != nil {
			s.fail(ctx, fmt.Errorf("listar o destino externo: %w", err))
			canCreate, objs = false, nil
		}
	}
	list := merge(local, objs)
	if canCreate && now.Hour() >= st.Hour && !hasAutoOn(list, now) {
		info, err := s.Create(ctx, KindAuto)
		if err != nil {
			s.fail(ctx, err)
		} else {
			s.setErr(nil)
		}
		if info != nil {
			local2, _ := s.localList()
			if info.External {
				objs = append(objs, offsite.Object{Name: info.Name, Size: info.SizeBytes})
			}
			list = merge(local2, objs)
		}
	}
	if err := s.prune(ctx, st, list, st.RetentionDays, now); err != nil {
		s.fail(ctx, fmt.Errorf("apagar backups vencidos: %w", err))
	}
	return nil
}

// StartRetention aplica agora a retenção configurada aos backups do Averitor, sem criar backup novo. Volta logo; a poda corre em
// segundo plano. ErrBusy se houver backup ou poda em andamento.
func (s *Service) StartRetention() error {
	if !s.begin() {
		return ErrBusy
	}
	base := s.Ctx
	if base == nil {
		base = context.Background()
	}
	go func() {
		defer s.end()
		ctx, cancel := context.WithTimeout(base, time.Hour)
		defer cancel()
		st, err := s.Settings(ctx)
		if err != nil || st.RetentionDays <= 0 {
			return
		}
		local, err := s.localList()
		if err != nil {
			s.log().Error("retenção manual do backup do Averitor falhou", "err", err)
			return
		}
		var objs []offsite.Object
		if st.external() && st.Store != nil {
			if objs, err = st.Store.List(ctx, AppID); err != nil {
				s.fail(ctx, fmt.Errorf("listar o destino externo: %w", err))
				return
			}
		}
		if err := s.prune(ctx, st, merge(local, objs), st.RetentionDays, s.now()); err != nil {
			s.fail(ctx, fmt.Errorf("apagar backups vencidos: %w", err))
		}
	}()
	return nil
}

// StartNow começa um backup manual e volta na hora; o andamento aparece em List (Busy e LastError).
func (s *Service) StartNow() error {
	if !s.begin() {
		return ErrBusy
	}
	base := s.Ctx
	if base == nil {
		base = context.Background()
	}
	go func() {
		defer s.end()
		if _, err := s.Create(base, KindManual); err != nil {
			s.fail(base, err)
			return
		}
		s.setErr(nil)
	}()
	return nil
}
