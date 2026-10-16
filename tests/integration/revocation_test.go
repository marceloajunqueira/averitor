package integration

import (
	"context"
	"testing"
	"time"

	"github.com/averitor/averitor/internal/apps"
	"github.com/averitor/averitor/internal/areas"
	"github.com/averitor/averitor/internal/providers"
	"github.com/averitor/averitor/internal/users"
	"github.com/averitor/averitor/internal/workspaces"
)

// teamSyncer liga o Syncer ao provedor de mentira.
type teamSyncer struct{ repo *fakeRepo }

func (t teamSyncer) SyncTeam(ctx context.Context, _, _, org, team string, emails []string) error {
	m := make([]providers.Member, 0, len(emails))
	for _, e := range emails {
		m = append(m, providers.Member{Email: e})
	}
	return t.repo.SyncMembers(ctx, providers.RemoteArea{Org: org, TeamID: team}, m)
}

func TestRemovingFromAreaRemovesTeamMemberAtTheProvider(t *testing.T) {
	e := newProvEnv(t)
	res, _ := e.create(t, "orcamento")
	if err := e.engine.Process(e.ctx, res.RunID); err != nil {
		t.Fatal(err)
	}
	if len(e.repo.members) != 1 {
		t.Fatalf("provisionamento sincronizou %d membros", len(e.repo.members))
	}
	ar := areas.NewRepo(e.engine.DB)
	us := users.New(e.engine.DB)
	syncer := &areas.Syncer{Areas: ar, Users: us, Mirrors: e.appsR, Repos: teamSyncer{e.repo}}

	joao, _ := us.Create(e.ctx, e.org, "joao@acme.com", "João", users.RoleUser)
	_ = ar.AddMember(e.ctx, e.area.ID, joao.ID)
	if err := syncer.SyncArea(e.ctx, e.org, e.area.ID); err != nil {
		t.Fatal(err)
	}
	if len(e.repo.members) != 2 {
		t.Fatalf("membros no provedor = %v", e.repo.members)
	}

	// remover da área e reconciliar: a equipe no provedor perde a pessoa
	_ = ar.RemoveMember(e.ctx, e.area.ID, joao.ID)
	if err := syncer.SyncArea(e.ctx, e.org, e.area.ID); err != nil {
		t.Fatal(err)
	}
	if len(e.repo.members) != 1 || e.repo.members[0].Email != "maria@acme.com" {
		t.Fatalf("depois da remoção: %v", e.repo.members)
	}

	// área sem apps não tem espelho: nada a fazer, sem erro
	empty, _ := ar.Create(e.ctx, e.org, "Vazia")
	if err := syncer.SyncArea(e.ctx, e.org, empty.ID); err != nil {
		t.Fatal(err)
	}
	calls := e.repo.calls["SyncMembers"]
	if err := syncer.SyncAll(e.ctx, func(context.Context) ([]string, error) { return []string{e.org}, nil }); err != nil {
		t.Fatal(err)
	}
	if e.repo.calls["SyncMembers"] <= calls {
		t.Fatal("o reconciliador deve sincronizar as áreas com espelho")
	}
}

func TestRemovedUserLosesEditorWindowAndLock(t *testing.T) {
	e := newWSEnv(t)
	ar := areas.NewRepo(e.d)
	res, _ := e.svc.Open(e.ctx, e.maria, e.app.ID)

	_ = ar.RemoveMember(e.ctx, e.area.ID, e.maria.ID)
	// o reconciliador do agendador (a cada 15 s) encerra a janela e libera o bloqueio, bem antes de 5 minutos
	e.advance(20 * time.Second)
	e.heartbeatAll()
	if err := e.svc.Sweep(e.ctx); err != nil {
		t.Fatal(err)
	}
	st, err := e.win.Heartbeat(e.ctx, res.WindowID, e.maria.ID, true)
	if err != nil || st.Open || st.Reason != workspaces.ReasonRevoked {
		t.Fatalf("janela após revogação: %+v %v", st, err)
	}
	if h, _ := e.lock.Current(e.ctx, e.ws.ID); h != nil {
		t.Fatalf("o bloqueio da pessoa removida deve ser liberado: %+v", h)
	}
	if _, err := e.svc.Open(e.ctx, e.maria, e.app.ID); err != workspaces.ErrNoAccess {
		t.Fatalf("Maria não pode mais abrir: %v", err)
	}
	if _, err := e.svc.Open(e.ctx, e.joao, e.app.ID); err != nil {
		t.Fatalf("João entra normalmente: %v", err)
	}
	if e.state(t).State != apps.StateRunning {
		t.Fatal("o ambiente continua ligado para os demais")
	}

	// remoção explícita pelo serviço (chamada ao tirar da área) também encerra na hora
	res2, _ := e.svc.Open(e.ctx, e.joao, e.app.ID)
	if err := e.svc.RevokeUser(e.ctx, e.org, e.area.ID, e.joao.ID); err != nil {
		t.Fatal(err)
	}
	if st, _ := e.win.Heartbeat(e.ctx, res2.WindowID, e.joao.ID, false); st.Open || st.Reason != workspaces.ReasonRevoked {
		t.Fatalf("RevokeUser: %+v", st)
	}
}
