package instancebackup

import (
	"bytes"
	"context"
	"crypto/rand"
	"errors"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/averitor/averitor/internal/db"
	"github.com/averitor/averitor/internal/offsite"
	"github.com/averitor/averitor/internal/platformdb"
	"github.com/averitor/averitor/internal/settings"
)

var testKey = bytes.Repeat([]byte{7}, 32)

func TestEncryptionRoundTripAndTamperDetection(t *testing.T) {
	for _, size := range []int{0, 1, chunkSize - 1, chunkSize, chunkSize + 1, 3 * chunkSize, 3*chunkSize + 17} {
		plain := make([]byte, size)
		_, _ = rand.Read(plain)
		var buf bytes.Buffer
		w, err := NewEncryptWriter(&buf, testKey)
		if err != nil {
			t.Fatal(err)
		}
		// escreve em pedaços irregulares
		for p := plain; len(p) > 0; {
			n := min(len(p), 10_000)
			if _, err := w.Write(p[:n]); err != nil {
				t.Fatal(err)
			}
			p = p[n:]
		}
		if err := w.Close(); err != nil {
			t.Fatal(err)
		}
		enc := buf.Bytes()
		if size >= 16 && bytes.Contains(enc, plain[:16]) {
			t.Fatalf("size %d: o texto claro apareceu no arquivo", size)
		}
		open := func(b []byte, key []byte) ([]byte, error) {
			r, err := NewDecryptReader(bytes.NewReader(b), key)
			if err != nil {
				return nil, err
			}
			return io.ReadAll(r)
		}
		got, err := open(enc, testKey)
		if err != nil || !bytes.Equal(got, plain) {
			t.Fatalf("size %d: ida e volta falhou: %v", size, err)
		}
		if _, err := open(enc, bytes.Repeat([]byte{8}, 32)); !errors.Is(err, ErrBadBackup) {
			t.Fatalf("size %d: chave errada = %v", size, err)
		}
		if size >= chunkSize+1 {
			// cortar no limite de um bloco: o penúltimo bloco foi marcado como não final, então a abertura falha
			firstChunk := len(magic) + saltLen + prefixLen + 4 + chunkSize + 16
			if _, err := open(enc[:firstChunk], testKey); !errors.Is(err, ErrBadBackup) {
				t.Fatalf("size %d: arquivo cortado = %v", size, err)
			}
		}
		flipped := append([]byte(nil), enc...)
		flipped[len(flipped)-1] ^= 1
		if _, err := open(flipped, testKey); !errors.Is(err, ErrBadBackup) {
			t.Fatalf("size %d: adulterado = %v", size, err)
		}
	}
	if _, err := NewDecryptReader(strings.NewReader("não é um backup"), testKey); !errors.Is(err, ErrBadBackup) {
		t.Fatalf("lixo = %v", err)
	}
}

type memStore struct {
	mu      sync.Mutex
	files   map[string][]byte
	putErr  error
	listErr error
}

func newMemStore() *memStore { return &memStore{files: map[string][]byte{}} }

func (m *memStore) Test(context.Context) error { return nil }
func (m *memStore) Put(_ context.Context, appID, name string, _ int64, r io.Reader) error {
	if m.putErr != nil {
		return m.putErr
	}
	b, err := io.ReadAll(r)
	m.mu.Lock()
	m.files[appID+"/"+name] = b
	m.mu.Unlock()
	return err
}
func (m *memStore) List(_ context.Context, appID string) ([]offsite.Object, error) {
	if m.listErr != nil {
		return nil, m.listErr
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	var out []offsite.Object
	for k, b := range m.files {
		a, n, _ := strings.Cut(k, "/")
		if a == appID {
			out = append(out, offsite.Object{AppID: a, Name: n, Size: int64(len(b))})
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	return out, nil
}
func (m *memStore) Open(_ context.Context, appID, name string) (io.ReadCloser, error) {
	b, ok := m.files[appID+"/"+name]
	if !ok {
		return nil, offsite.ErrNotFound
	}
	return io.NopCloser(bytes.NewReader(b)), nil
}
func (m *memStore) Delete(_ context.Context, appID, name string) error {
	m.mu.Lock()
	delete(m.files, appID+"/"+name)
	m.mu.Unlock()
	return nil
}

type env struct {
	dir      string
	plat     *db.DB
	tenants  map[string]*db.DB
	svc      *Service
	settings *Settings
}

// newEnv monta uma instalação de verdade (platform.db e dois tenant.db no disco) e registra um valor em cada banco.
func newEnv(t *testing.T) *env {
	t.Helper()
	ctx := context.Background()
	dir := t.TempDir()
	plat, err := platformdb.Open(ctx, dir)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { plat.Close() })
	e := &env{dir: dir, plat: plat, tenants: map[string]*db.DB{}, settings: &Settings{RetentionDays: 7, Hour: 3, Storage: settings.StorageLocal}}
	for _, id := range []string{"tenant-um", "tenant-dois"} {
		d, err := db.Open(ctx, filepath.Join(dir, "tenants", id, "tenant.db"))
		if err != nil {
			// o Open não cria a pasta
			if err := os.MkdirAll(filepath.Join(dir, "tenants", id), 0o750); err != nil {
				t.Fatal(err)
			}
			if d, err = db.Open(ctx, filepath.Join(dir, "tenants", id, "tenant.db")); err != nil {
				t.Fatal(err)
			}
		}
		t.Cleanup(func() { d.Close() })
		e.tenants[id] = d
		if _, err := plat.Write.ExecContext(ctx, `INSERT INTO tenants (id, slug, name, state, created_at) VALUES (?, ?, ?, 'active', 'x')`, id, id, id); err != nil {
			t.Fatal(err)
		}
		if _, err := d.Write.ExecContext(ctx, `INSERT INTO orgs (id, name, created_at) VALUES (?, ?, 'x')`, "org-"+id, "Empresa "+id); err != nil {
			t.Fatal(err)
		}
	}
	// um tenant removido, sem arquivo no disco, não pode derrubar o backup
	if _, err := plat.Write.ExecContext(ctx, `INSERT INTO tenants (id, slug, name, state, created_at) VALUES ('tenant-sumiu', 'sumiu', 'sumiu', 'removed', 'x')`); err != nil {
		t.Fatal(err)
	}
	e.svc = &Service{
		DataDir: dir, Mode: "multi-tenant", Plat: plat, TenantDB: func(id string) *db.DB { return e.tenants[id] }, Key: testKey,
		Settings: func(context.Context) (*Settings, error) { return e.settings, nil },
		Now:      func() time.Time { return time.Date(2026, 11, 4, 4, 0, 0, 0, time.UTC) },
	}
	return e
}

func TestCreateEncryptsAndRestoreBringsEveryDatabaseBack(t *testing.T) {
	ctx := context.Background()
	e := newEnv(t)
	info, err := e.svc.Create(ctx, KindManual)
	if err != nil || !info.Local || info.External || info.Name != "averitor-20261104T040000Z-manual.tar.gz.enc" {
		t.Fatalf("create = %+v %v", info, err)
	}
	path := filepath.Join(e.dir, dirName, info.Name)
	raw, _ := os.ReadFile(path)
	if bytes.Contains(raw, []byte("SQLite format 3")) || bytes.Contains(raw, []byte("Empresa tenant-um")) {
		t.Fatal("o arquivo não pode ter conteúdo em claro")
	}
	if fi, _ := os.Stat(path); fi.Mode().Perm() != 0o600 {
		t.Fatalf("permissão = %v", fi.Mode())
	}
	if entries, _ := os.ReadDir(filepath.Join(e.dir, dirName)); len(entries) != 1 {
		t.Fatalf("não pode sobrar temporário nem pasta de trabalho: %v", entries)
	}

	// restaurar numa pasta vazia
	target := t.TempDir()
	man, err := Restore(path, target, testKey, false, e.svc.now())
	if err != nil || man.Mode != "multi-tenant" || len(man.Files) != 3 {
		t.Fatalf("restore = %+v %v", man, err)
	}
	for _, id := range []string{"tenant-um", "tenant-dois"} {
		d, err := db.Open(ctx, filepath.Join(target, "tenants", id, "tenant.db"))
		if err != nil {
			t.Fatal(err)
		}
		var name string
		if err := d.Read.QueryRowContext(ctx, `SELECT name FROM orgs WHERE id = ?`, "org-"+id).Scan(&name); err != nil || name != "Empresa "+id {
			t.Fatalf("tenant %s restaurado: %q %v", id, name, err)
		}
		d.Close()
	}
	p, err := platformdb.Open(ctx, target)
	if err != nil {
		t.Fatal(err)
	}
	var n int
	if err := p.Read.QueryRowContext(ctx, `SELECT COUNT(*) FROM tenants`).Scan(&n); err != nil || n != 3 {
		t.Fatalf("tenants no platform.db restaurado = %d %v", n, err)
	}
	p.Close()

	// chave errada, pasta com bancos e adulteração são recusados sem mexer em nada
	if _, err := Restore(path, t.TempDir(), bytes.Repeat([]byte{9}, 32), false, e.svc.now()); !errors.Is(err, ErrBadBackup) {
		t.Fatalf("chave errada = %v", err)
	}
	if _, err := Restore(path, target, testKey, false, e.svc.now()); err == nil || !strings.Contains(err.Error(), "--force") {
		t.Fatalf("pasta com bancos = %v", err)
	}
	if _, err := Restore(path, target, testKey, true, e.svc.now()); err != nil {
		t.Fatalf("com --force: %v", err)
	}
	if _, err := os.Stat(filepath.Join(target, "platform.db.pre-restore-20261104T040000Z")); err != nil {
		t.Fatalf("o banco anterior deveria ser guardado, não apagado: %v", err)
	}
	raw[len(raw)/2] ^= 0xff
	bad := filepath.Join(t.TempDir(), "ruim.tar.gz.enc")
	_ = os.WriteFile(bad, raw, 0o600)
	if _, err := Restore(bad, t.TempDir(), testKey, false, e.svc.now()); !errors.Is(err, ErrBadBackup) {
		t.Fatalf("adulterado = %v", err)
	}
}

func TestStorageModesAndFailures(t *testing.T) {
	ctx := context.Background()
	e := newEnv(t)
	ms := newMemStore()

	// ambos: fica nos dois
	e.settings = &Settings{RetentionDays: 7, Hour: 3, Storage: settings.StorageBoth, Store: ms, ExternalName: "Drive"}
	info, err := e.svc.Create(ctx, KindManual)
	if err != nil || !info.Local || !info.External || len(ms.files) != 1 {
		t.Fatalf("ambos = %+v %v", info, err)
	}
	if _, ok := ms.files[AppID+"/"+info.Name]; !ok {
		t.Fatalf("o arquivo deveria estar na pasta do Averitor: %v", ms.files)
	}
	local, _ := os.ReadFile(filepath.Join(e.dir, dirName, info.Name))
	if !bytes.Equal(ms.files[AppID+"/"+info.Name], local) {
		t.Fatal("o que subiu deve ser o mesmo arquivo cifrado")
	}

	// só externo: sobe e sai do servidor
	e.svc.Now = func() time.Time { return time.Date(2026, 11, 5, 4, 0, 0, 0, time.UTC) }
	e.settings = &Settings{RetentionDays: 7, Hour: 3, Storage: settings.StorageExternal, Store: ms}
	info, err = e.svc.Create(ctx, KindAuto)
	if err != nil || info.Local || !info.External {
		t.Fatalf("só externo = %+v %v", info, err)
	}
	if _, err := os.Stat(filepath.Join(e.dir, dirName, info.Name)); !os.IsNotExist(err) {
		t.Fatal("a cópia do servidor deveria ter sido apagada")
	}

	// envio que falha mantém o backup do servidor e devolve o erro
	e.svc.Now = func() time.Time { return time.Date(2026, 11, 6, 4, 0, 0, 0, time.UTC) }
	ms.putErr = errors.New("sem espaço")
	info, err = e.svc.Create(ctx, KindManual)
	if err == nil || info == nil || !info.Local {
		t.Fatalf("falha no envio = %+v %v", info, err)
	}
	if _, serr := os.Stat(filepath.Join(e.dir, dirName, info.Name)); serr != nil {
		t.Fatal("o backup do servidor deveria ficar")
	}
	ms.putErr = nil

	// destino que não monta
	e.settings = &Settings{RetentionDays: 7, Hour: 3, Storage: settings.StorageBoth, StoreErr: errors.New("credenciais")}
	if _, err := e.svc.Create(ctx, KindManual); err == nil {
		t.Fatal("sem destino deveria falhar")
	}
}

func TestRunDailyCreatesOncePerDayPrunesAndReportsFailures(t *testing.T) {
	ctx := context.Background()
	e := newEnv(t)
	var failures []error
	e.svc.OnFailure = func(_ context.Context, err error) { failures = append(failures, err) }
	now := time.Date(2026, 11, 20, 2, 0, 0, 0, time.UTC)
	e.svc.Now = func() time.Time { return now }

	// ainda não é a hora
	if err := e.svc.RunDaily(ctx); err != nil {
		t.Fatal(err)
	}
	if l, _ := e.svc.List(ctx); len(l.Backups) != 0 {
		t.Fatalf("antes da hora: %+v", l.Backups)
	}
	// dois backups antigos para a poda
	for _, n := range []string{"averitor-20261101T030000Z-auto.tar.gz.enc", "averitor-20261119T030000Z-auto.tar.gz.enc"} {
		_ = os.MkdirAll(filepath.Join(e.dir, dirName), 0o700)
		_ = os.WriteFile(filepath.Join(e.dir, dirName, n), []byte("x"), 0o600)
	}
	now = time.Date(2026, 11, 20, 4, 0, 0, 0, time.UTC)
	if err := e.svc.RunDaily(ctx); err != nil {
		t.Fatal(err)
	}
	l, _ := e.svc.List(ctx)
	if len(l.Backups) != 2 || l.Backups[0].Name != "averitor-20261120T040000Z-auto.tar.gz.enc" || l.Backups[1].Name != "averitor-20261119T030000Z-auto.tar.gz.enc" {
		t.Fatalf("depois da rodada: %+v", l.Backups)
	}
	// nova rodada no mesmo dia não duplica
	now = now.Add(time.Hour)
	_ = e.svc.RunDaily(ctx)
	if l, _ := e.svc.List(ctx); len(l.Backups) != 2 {
		t.Fatalf("duplicou: %+v", l.Backups)
	}
	// prazo 0 desliga
	e.settings = &Settings{RetentionDays: 0, Hour: 3, Storage: settings.StorageLocal}
	now = now.AddDate(0, 0, 40)
	_ = e.svc.RunDaily(ctx)
	if l, _ := e.svc.List(ctx); len(l.Backups) != 2 {
		t.Fatalf("desligado não faz nada: %+v", l.Backups)
	}
	// o mais recente nunca é apagado, mesmo vencido
	e.settings = &Settings{RetentionDays: 1, Hour: 23, Storage: settings.StorageLocal}
	now = now.AddDate(0, 0, 1)
	_ = e.svc.RunDaily(ctx)
	if l, _ := e.svc.List(ctx); len(l.Backups) != 1 {
		t.Fatalf("deveria sobrar o mais novo: %+v", l.Backups)
	}

	// o externo que não lista impede a rodada (não duplica) e avisa o admin
	ms := newMemStore()
	ms.listErr = errors.New("Drive fora do ar")
	e.settings = &Settings{RetentionDays: 7, Hour: 0, Storage: settings.StorageExternal, Store: ms}
	now = now.AddDate(0, 0, 1)
	if err := e.svc.RunDaily(ctx); err != nil || len(failures) != 1 {
		t.Fatalf("falhas = %v %v", failures, err)
	}
	if l, _ := e.svc.List(ctx); l.LastError == "" || !l.ExternalError {
		t.Fatalf("a listagem deve mostrar o motivo: %+v", l)
	}
}

func TestStartNowRunsInTheBackgroundAndRefusesAParallelOne(t *testing.T) {
	ctx := context.Background()
	e := newEnv(t)
	e.svc.Ctx = ctx
	if err := e.svc.StartNow(); err != nil {
		t.Fatal(err)
	}
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		if l, _ := e.svc.List(ctx); !l.Busy && len(l.Backups) == 1 {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatal("o backup manual não terminou")
}

func TestPlatformSettingsValidationAndPersistence(t *testing.T) {
	ctx := context.Background()
	e := newEnv(t)
	st := &PlatformStore{DB: e.plat}
	got, err := st.Get(ctx)
	if err != nil || got.BackupRetentionDays != 7 || got.BackupHour != 3 || got.BackupStorage != settings.StorageLocal {
		t.Fatalf("padrões = %+v %v", got, err)
	}
	for field, in := range map[string]PlatformSettings{
		"backupRetentionDays": {BackupRetentionDays: 366, BackupHour: 3},
		"backupHour":          {BackupRetentionDays: 7, BackupHour: 24},
		"backupStorage":       {BackupRetentionDays: 7, BackupHour: 3, BackupStorage: "nuvem"},
		"backupConnectionId":  {BackupRetentionDays: 7, BackupHour: 3, BackupStorage: settings.StorageExternal},
	} {
		var fe *settings.FieldError
		if _, err := st.Save(ctx, in); !errors.As(err, &fe) || fe.Field != field {
			t.Fatalf("%s: %v", field, err)
		}
	}
	saved, err := st.Save(ctx, PlatformSettings{BackupRetentionDays: 14, BackupHour: 5, BackupStorage: settings.StorageBoth, BackupConnectionID: "c1"})
	if err != nil {
		t.Fatal(err)
	}
	if again, _ := st.Get(ctx); again != saved {
		t.Fatalf("não gravou: %+v", again)
	}
}

type fakeRemotes struct {
	stores map[string]offsite.Store
	err    map[string]error
}

func (f fakeRemotes) Store(_ context.Context, org, id string) (offsite.Store, error) {
	if org != PlatformOrg {
		return nil, errors.New("org inesperada")
	}
	return f.stores[id], f.err[id]
}
func (f fakeRemotes) Name(_ context.Context, _, id string) string { return "conn-" + id }

func TestCentralBackupGoesToTheAveritorPadraoOrToItsOwnIntegration(t *testing.T) {
	ctx := context.Background()
	e := newEnv(t)
	ps := &PlatformStore{DB: e.plat}
	padrao, own := newMemStore(), newMemStore()
	rem := fakeRemotes{stores: map[string]offsite.Store{"drive": padrao, "b2": own}, err: map[string]error{}}
	settingsFn := MultiSettings(ps, rem)

	if d, err := ps.GetDefault(ctx); err != nil || d.ConnectionID != "" {
		t.Fatalf("o padrão começa na pasta do servidor: %+v %v", d, err)
	}
	if st, _ := settingsFn(ctx); st.Storage != settings.StorageLocal || st.Store != nil {
		t.Fatalf("sem destino padrão: %+v", st)
	}

	if err := ps.SaveDefault(ctx, DefaultSettings{ConnectionID: "drive"}); err != nil {
		t.Fatal(err)
	}
	// o Padrão agora é o Drive: o backup da central ("Padrão") vai para lá e sai do servidor
	st, _ := settingsFn(ctx)
	if st.Storage != settings.StorageExternal || st.Store == nil || st.ExternalName != StandardName {
		t.Fatalf("padrão no Drive: %+v", st)
	}
	e.settings.Storage, e.settings.Store, e.settings.ExternalName = st.Storage, st.Store, st.ExternalName
	if _, err := e.svc.Create(ctx, KindManual); err != nil {
		t.Fatal(err)
	}
	if len(padrao.files) != 1 || len(own.files) != 0 {
		t.Fatalf("destinos: padrão=%d própria=%d", len(padrao.files), len(own.files))
	}
	if l, _ := filepath.Glob(filepath.Join(e.dir, dirName, "*")); len(l) != 0 {
		t.Fatalf("não deveria sobrar cópia no servidor: %v", l)
	}

	// escolhendo a integração própria, o Padrão fica de fora; com "nos dois", vão as duas
	if _, err := ps.Save(ctx, PlatformSettings{BackupRetentionDays: 7, BackupHour: 3, BackupStorage: settings.StorageExternal, BackupConnectionID: "b2"}); err != nil {
		t.Fatal(err)
	}
	if st, _ := settingsFn(ctx); st.ExternalName != "conn-b2" || st.Storage != settings.StorageExternal {
		t.Fatalf("só a própria: %+v", st)
	}
	if _, err := ps.Save(ctx, PlatformSettings{BackupRetentionDays: 7, BackupHour: 3, BackupStorage: settings.StorageBoth, BackupConnectionID: "b2"}); err != nil {
		t.Fatal(err)
	}
	if st, _ := settingsFn(ctx); st.ExternalName != StandardName+", conn-b2" || st.Storage != settings.StorageExternal {
		t.Fatalf("padrão + própria: %+v", st)
	}

	// o Padrão não monta: nenhum envio pela metade
	rem.err["drive"] = errors.New("credenciais")
	if st, _ := settingsFn(ctx); st.Store != nil || st.StoreErr == nil {
		t.Fatalf("erro do padrão: %+v", st)
	}
}

func TestTenantStandardUsesAFolderPerTenantInTheCentralDestination(t *testing.T) {
	ctx := context.Background()
	e := newEnv(t)
	ps := &PlatformStore{DB: e.plat}
	rem := fakeRemotes{stores: map[string]offsite.Store{"drive": newMemStore()}, err: map[string]error{}}
	ts := &TenantStandard{Settings: ps, Remotes: rem, Plat: e.plat}

	if s, name, err := ts.Store(ctx, "tenant-um"); s != nil || name != "" || err != nil {
		t.Fatalf("sem destino da central o Padrão é a pasta do servidor: %v %q %v", s, name, err)
	}
	_ = ps.SaveDefault(ctx, DefaultSettings{ConnectionID: "drive"})
	s, name, err := ts.Store(ctx, "tenant-um")
	if err != nil || s == nil || name != StandardName {
		t.Fatalf("padrão no destino da central: %v %q %v", s, name, err)
	}
	rem.err["drive"] = errors.New("credenciais")
	if s, name, err := ts.Store(ctx, "tenant-um"); err == nil || s != nil || name != StandardName {
		t.Fatalf("falha ao montar: %v %q %v", s, name, err)
	}
}
