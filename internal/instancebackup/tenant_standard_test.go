package instancebackup

import (
	"context"
	"io"
	"testing"

	"github.com/averitor/averitor/internal/offsite"
	"github.com/averitor/averitor/internal/platformdb"
)

// literalStore imita um destino de caminhos literais (S3): a pasta do tenant é o nome escolhido, não a chave.
type literalStore struct {
	folder, key, label string
	root               *literalStore
}

func (s *literalStore) Test(context.Context) error                                  { return nil }
func (s *literalStore) Put(context.Context, string, string, int64, io.Reader) error { return nil }
func (s *literalStore) List(context.Context, string) ([]offsite.Object, error)      { return nil, nil }
func (s *literalStore) Open(context.Context, string, string) (io.ReadCloser, error) {
	return nil, offsite.ErrNotFound
}
func (s *literalStore) Delete(context.Context, string, string) error { return nil }
func (s *literalStore) Scope(key, label string) offsite.Store {
	return &literalStore{key: key, label: label, folder: key, root: s}
}
func (s *literalStore) ScopeFolder(key, label, folder string) offsite.Store {
	return &literalStore{key: key, label: label, folder: folder, root: s}
}

// driveLikeStore imita o Drive: a pasta é achada pela chave e pode ser renomeada.
type driveLikeStore struct {
	literalStore
	renames *[]string
}

func (s *driveLikeStore) Scope(key, label string) offsite.Store {
	return &driveLikeStore{literalStore: literalStore{key: key, label: label}, renames: s.renames}
}
func (s *driveLikeStore) ScopeFolder(key, label, _ string) offsite.Store { return s.Scope(key, label) }
func (s *driveLikeStore) RenameScope(_ context.Context, label string) error {
	*s.renames = append(*s.renames, label)
	return nil
}

type oneRemote struct{ store offsite.Store }

func (r oneRemote) Store(context.Context, string, string) (offsite.Store, error) { return r.store, nil }
func (oneRemote) Name(context.Context, string, string) string                    { return "Destino da central" }

func tenantStandardEnv(t *testing.T, store offsite.Store) (*TenantStandard, *PlatformStore) {
	t.Helper()
	ctx := context.Background()
	plat, err := platformdb.Open(ctx, t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = plat.Close() })
	if _, err := plat.Write.ExecContext(ctx, `INSERT INTO tenants (id, slug, name, state, created_at) VALUES ('t1', 'acme', 'Acme Ltda', 'active', 't')`); err != nil {
		t.Fatal(err)
	}
	ps := &PlatformStore{DB: plat}
	if err := ps.SaveDefault(ctx, DefaultSettings{ConnectionID: "c1"}); err != nil {
		t.Fatal(err)
	}
	return &TenantStandard{Settings: ps, Remotes: oneRemote{store}, Plat: plat}, ps
}

func TestTenantStandardUsesTheSlugAsAFixedFolderOnLiteralDestinations(t *testing.T) {
	ctx := context.Background()
	ts, _ := tenantStandardEnv(t, &literalStore{})
	st, name, err := ts.Store(ctx, "t1")
	if err != nil || name != StandardName {
		t.Fatalf("Store: %v %q", err, name)
	}
	got := st.(*literalStore)
	if got.key != "t1" || got.folder != "acme" || got.label != "acme" {
		t.Fatalf("pasta do tenant: %+v", got)
	}
	var folder string
	if err := ts.Plat.Read.QueryRowContext(ctx, `SELECT backup_folder FROM tenants WHERE id='t1'`).Scan(&folder); err != nil || folder != "acme" {
		t.Fatalf("backup_folder = %q %v", folder, err)
	}
	// o slug muda: a pasta literal continua a mesma, para nunca perder o acesso aos backups
	if _, err := ts.Plat.Write.ExecContext(ctx, `UPDATE tenants SET slug='acme-novo' WHERE id='t1'`); err != nil {
		t.Fatal(err)
	}
	st, _, _ = ts.Store(ctx, "t1")
	if got = st.(*literalStore); got.folder != "acme" || got.label != "acme-novo" {
		t.Fatalf("depois de renomear: %+v", got)
	}
	// o layout antigo: pasta pelo id do tenant
	legacy, err := ts.LegacyStore(ctx, "t1")
	if err != nil {
		t.Fatal(err)
	}
	if lg := legacy.(*literalStore); lg.folder != "t1" || lg.key != "t1" {
		t.Fatalf("legado: %+v", lg)
	}
}

func TestTenantStandardRenamesTheDriveFolderWhenTheSlugChanges(t *testing.T) {
	ctx := context.Background()
	var renames []string
	ts, _ := tenantStandardEnv(t, &driveLikeStore{renames: &renames})
	for i := 0; i < 3; i++ { // chamadas repetidas só renomeiam uma vez
		if _, _, err := ts.Store(ctx, "t1"); err != nil {
			t.Fatal(err)
		}
	}
	if len(renames) != 1 || renames[0] != "acme" {
		t.Fatalf("renomeações = %v", renames)
	}
	if _, err := ts.Plat.Write.ExecContext(ctx, `UPDATE tenants SET slug='acme-novo' WHERE id='t1'`); err != nil {
		t.Fatal(err)
	}
	ts.Sync(ctx, "t1") // o que a central chama depois de renomear
	ts.Sync(ctx, "t1")
	if len(renames) != 2 || renames[1] != "acme-novo" {
		t.Fatalf("renomeações = %v", renames)
	}
}

func TestTenantStandardWithoutADefaultConnectionHasNoExternalDestination(t *testing.T) {
	ctx := context.Background()
	ts, ps := tenantStandardEnv(t, &literalStore{})
	if err := ps.SaveDefault(ctx, DefaultSettings{}); err != nil {
		t.Fatal(err)
	}
	if st, _, err := ts.Store(ctx, "t1"); err != nil || st != nil {
		t.Fatalf("Store = %v %v", st, err)
	}
	if st, err := ts.LegacyStore(ctx, "t1"); err != nil || st != nil {
		t.Fatalf("LegacyStore = %v %v", st, err)
	}
}
