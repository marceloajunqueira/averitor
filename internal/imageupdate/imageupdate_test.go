package imageupdate

import (
	"context"
	"errors"
	"testing"

	"github.com/averitor/averitor/internal/db/dbtest"
)

type fakeRuntime struct {
	updated map[string]bool
	missing map[string]bool
	failing map[string]bool
}

func (f fakeRuntime) RefreshImage(_ context.Context, ref string) (bool, bool, error) {
	switch {
	case f.missing[ref]:
		return false, false, nil
	case f.failing[ref]:
		return false, true, errors.New("registro fora do ar")
	}
	return f.updated[ref], true, nil
}

func TestCheckRecordsUpdatesSkipsMissingAndKeepsLastUpdate(t *testing.T) {
	d := dbtest.Open(t)
	ctx, org := context.Background(), dbtest.SeedOrg(t, d)
	rt := fakeRuntime{updated: map[string]bool{"ws:latest": true}, missing: map[string]bool{"oh:latest": true}, failing: map[string]bool{"oc:latest": true}}
	s := &Service{DB: d, Runtime: rt, Images: func() []string { return []string{"ws:latest", "ws:latest", "oc:latest", "oh:latest", ""} }}

	if st, err := s.Status(ctx, org); err != nil || st.CheckedAt != "" || len(st.Images) != 0 || st.Checking {
		t.Fatalf("antes de verificar: %+v %v", st, err)
	}
	if err := s.Check(ctx, org); err != nil {
		t.Fatal(err)
	}
	st, err := s.Status(ctx, org)
	if err != nil || st.CheckedAt == "" || st.UpdatedAt == "" {
		t.Fatalf("depois de verificar: %+v %v", st, err)
	}
	if len(st.Images) != 2 || st.Images[0].Image != "ws:latest" || !st.Images[0].Updated || st.Images[1].Image != "oc:latest" || st.Images[1].Error == "" {
		t.Fatalf("imagens: %+v", st.Images)
	}

	// uma verificação sem novidade não apaga a data da última atualização
	updatedAt := st.UpdatedAt
	rt.updated["ws:latest"] = false
	if err := s.Check(ctx, org); err != nil {
		t.Fatal(err)
	}
	if st, _ := s.Status(ctx, org); st.UpdatedAt != updatedAt || st.Images[0].Updated {
		t.Fatalf("sem novidade: %+v", st)
	}
}

func TestCheckRefusesWhileAnotherRuns(t *testing.T) {
	s := &Service{}
	if !s.begin("org") {
		t.Fatal("a primeira verificação deve começar")
	}
	if s.begin("org") || !errors.Is(s.Check(context.Background(), "org"), ErrBusy) || s.Trigger("org") {
		t.Fatal("com uma verificação em andamento, as outras são recusadas")
	}
	s.end("org")
}

func TestACheckInOneOrganizationDoesNotBlockAnother(t *testing.T) {
	s := &Service{}
	if !s.begin("a") || !s.begin("b") {
		t.Fatal("organizações diferentes verificam ao mesmo tempo")
	}
	if s.begin("a") {
		t.Error("a mesma organização não pode ter duas verificações")
	}
	s.end("a")
	if !s.begin("a") {
		t.Error("depois de terminar, a organização pode verificar de novo")
	}
}
