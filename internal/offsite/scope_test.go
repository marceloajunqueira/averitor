package offsite

import (
	"context"
	"errors"
	"io"
	"strings"
	"sync"
	"testing"
)

type memStore struct {
	mu    sync.Mutex
	files map[string]string
	putEr error
}

func newMem() *memStore { return &memStore{files: map[string]string{}} }

func (m *memStore) Test(context.Context) error { return nil }
func (m *memStore) Put(_ context.Context, app, name string, _ int64, r io.Reader) error {
	b, err := io.ReadAll(r)
	if m.putEr != nil {
		return m.putEr
	}
	if err != nil {
		return err
	}
	m.mu.Lock()
	m.files[app+"/"+name] = string(b)
	m.mu.Unlock()
	return nil
}
func (m *memStore) List(_ context.Context, app string) ([]Object, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	out := []Object{}
	for k, v := range m.files {
		a, n, _ := strings.Cut(k, "/")
		if app == "" || a == app {
			out = append(out, Object{AppID: a, Name: n, Size: int64(len(v))})
		}
	}
	return out, nil
}
func (m *memStore) Open(_ context.Context, app, name string) (io.ReadCloser, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	v, ok := m.files[app+"/"+name]
	if !ok {
		return nil, ErrNotFound
	}
	return io.NopCloser(strings.NewReader(v)), nil
}
func (m *memStore) Delete(_ context.Context, app, name string) error {
	m.mu.Lock()
	delete(m.files, app+"/"+name)
	m.mu.Unlock()
	return nil
}

func TestFanWritesEverywhereAndIsolatesFailures(t *testing.T) {
	ctx := context.Background()
	a, b := newMem(), newMem()
	f := Fan([]Named{{"padrão", a}, {"B2", b}})
	data := strings.Repeat("x", 300_000) // maior que o buffer de cópia: força vários blocos
	if err := f.Put(ctx, "app1", "n1", int64(len(data)), strings.NewReader(data)); err != nil {
		t.Fatal(err)
	}
	if a.files["app1/n1"] != data || b.files["app1/n1"] != data {
		t.Fatal("os dois destinos deveriam ter o arquivo inteiro")
	}
	if l, err := f.List(ctx, ""); err != nil || len(l) != 1 {
		t.Fatalf("a união não pode duplicar: %+v %v", l, err)
	}
	_ = b.Delete(ctx, "app1", "n1")
	if rc, err := f.Open(ctx, "app1", "n1"); err != nil {
		t.Fatalf("abre do que tiver: %v", err)
	} else {
		rc.Close()
	}
	if _, err := f.Open(ctx, "app1", "nao"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("inexistente = %v", err)
	}

	// um destino falha: o outro recebe o arquivo inteiro e o erro cita o que falhou
	b.putEr = errors.New("cota cheia")
	err := f.Put(ctx, "app1", "n2", int64(len(data)), strings.NewReader(data))
	if err == nil || !strings.Contains(err.Error(), "B2: cota cheia") || strings.Contains(err.Error(), "padrão") {
		t.Fatalf("erro = %v", err)
	}
	if a.files["app1/n2"] != data {
		t.Fatal("o destino sadio deveria ter o arquivo")
	}
	if err := f.Delete(ctx, "app1", "n1"); err != nil || len(a.files) != 1 {
		t.Fatalf("apagar = %v %v", err, a.files)
	}
	if one := Fan([]Named{{"a", a}}); one != Store(a) {
		t.Fatal("com um destino só, devolve ele mesmo")
	}
}

func TestS3ScopeSeparatesTenants(t *testing.T) {
	ctx := context.Background()
	f := newFakeS3(t)
	f.region = "us-east-1"
	base := f.store(t, "backups")
	acme, beta := Scoped(base, "t-acme", "Acme"), Scoped(base, "t-beta", "Beta")
	for _, s := range []Store{acme, beta} {
		if err := s.Put(ctx, "app1", "20260701T030000Z-auto.tar.gz", 1, strings.NewReader("z")); err != nil {
			t.Fatal(err)
		}
	}
	if _, ok := f.objects["backups/t-acme/app1/20260701T030000Z-auto.tar.gz"]; !ok {
		t.Fatalf("chaves = %v", f.objects)
	}
	if l, err := acme.List(ctx, ""); err != nil || len(l) != 1 || l[0].AppID != "app1" {
		t.Fatalf("o tenant só enxerga o dele: %+v %v", l, err)
	}
	if l, _ := base.List(ctx, ""); len(l) != 0 {
		t.Fatalf("a raiz não mistura as pastas dos tenants: %+v", l)
	}
	if err := acme.Delete(ctx, "app1", "20260701T030000Z-auto.tar.gz"); err != nil {
		t.Fatal(err)
	}
	if l, _ := beta.List(ctx, "app1"); len(l) != 1 {
		t.Fatal("apagar de um tenant não pode afetar o outro")
	}
}

func TestDriveScopeCreatesOneFolderPerTenantAndSharesTheToken(t *testing.T) {
	ctx := context.Background()
	f := newFakeDrive(t)
	base := f.drive(t, oauthCreds, "pasta-compartilhada")
	acme := Scoped(base, "t-acme", "Acme").(*Drive)
	beta := Scoped(base, "t-beta", "Beta")
	for _, s := range []Store{acme, beta} {
		if err := s.Put(WithLabel(ctx, "Orçamento"), "app1", "20260701T030000Z-auto.tar.gz", 1, strings.NewReader("z")); err != nil {
			t.Fatal(err)
		}
	}
	// pasta do tenant (nome legível) > pasta do app > arquivo
	var scopes []*fakeFile
	for _, fl := range f.files {
		if fl.Props[propScope] != "" {
			scopes = append(scopes, fl)
			if fl.Parent != "pasta-compartilhada" {
				t.Fatalf("a pasta do tenant fica na pasta indicada: %+v", fl)
			}
		}
	}
	if len(scopes) != 2 {
		t.Fatalf("pastas de tenant = %d", len(scopes))
	}
	if l, err := acme.List(ctx, ""); err != nil || len(l) != 1 {
		t.Fatalf("lista do tenant = %+v %v", l, err)
	}
	if l, _ := base.List(ctx, ""); len(l) != 0 {
		t.Fatalf("a raiz não lista o conteúdo dos tenants: %+v", l)
	}
	// segunda gravação do mesmo tenant reaproveita as pastas
	if err := acme.Put(WithLabel(ctx, "Orçamento"), "app1", "20260702T030000Z-auto.tar.gz", 1, strings.NewReader("z")); err != nil {
		t.Fatal(err)
	}
	if n := countFiles(f, true); n != 2+2 { // 2 pastas de tenant + 2 de app (sem contar a compartilhada)
		t.Fatalf("pastas = %d", n)
	}
	if f.tokens != 1 {
		t.Fatalf("os escopos usam o token do Drive base: %d pedidos", f.tokens)
	}
	if rc, err := acme.Open(ctx, "app1", "20260701T030000Z-auto.tar.gz"); err != nil {
		t.Fatal(err)
	} else {
		rc.Close()
	}
}
