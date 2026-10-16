package integration

import (
	"encoding/json"
	"net/http"
	"testing"
	"time"

	"github.com/averitor/averitor/internal/publications"
	"github.com/averitor/averitor/internal/workspaces"
)

type auditPush struct {
	Actor   string
	Details map[string]any
}

func (h *hookEnv) auditPushes(t *testing.T) []auditPush {
	t.Helper()
	rows, err := h.d.Read.Query(`SELECT COALESCE(actor_user_id, ''), details FROM audit_log WHERE action = 'repo.push' AND target_id = ? ORDER BY ts, id`, h.app.ID)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	var out []auditPush
	for rows.Next() {
		var p auditPush
		var raw string
		if err := rows.Scan(&p.Actor, &raw); err != nil {
			t.Fatal(err)
		}
		_ = json.Unmarshal([]byte(raw), &p.Details)
		out = append(out, p)
	}
	return out
}

func TestPushAuditNamesKnownUsersAndOutsiders(t *testing.T) {
	h := newHookEnv(t)
	h.successAt("d1", "x")
	maria, err := h.userRepo.GetByEmail(h.ctx, h.org, "maria@acme.com")
	if err != nil {
		t.Fatal(err)
	}

	// conta do repositório com o e-mail de uma pessoa do Averitor: aparece o nome dela
	if rr := h.push("gitea", "", "push", "", map[string]string{"pusher": "maria-gh", "email": "Maria@Acme.com", "msg": "feat: tela\n\ncorpo longo"}); rr.Code != http.StatusAccepted {
		t.Fatalf("push = %d", rr.Code)
	}
	// conta sem correspondência: login do repositório, marcado como "fora do Averitor"
	if rr := h.push("gitea", "", "push", "", map[string]string{"pusher": "visitante", "email": "v@outra.com"}); rr.Code != http.StatusAccepted {
		t.Fatalf("push = %d", rr.Code)
	}
	waitUntil(t, func() bool { return len(h.auditPushes(t)) == 2 })
	got := h.auditPushes(t)
	known, outsider := got[0], got[1]
	if known.Actor != maria.ID || known.Details["pusherUser"] != "Maria" || known.Details["origin"] != "external" || known.Details["outsideAveritor"] != false ||
		known.Details["message"] != "feat: tela" || known.Details["branch"] != "main" || known.Details["published"] != true || known.Details["authorEmail"] != "autor@acme.com" {
		t.Fatalf("conta conhecida: %+v", known)
	}
	if outsider.Actor != "" || outsider.Details["pusherUser"] != "visitante" || outsider.Details["outsideAveritor"] != true {
		t.Fatalf("conta de fora: %+v", outsider)
	}
	waitUntil(t, func() bool { return h.appStatus() == "success" })
}

func TestPushFromEditorIsAttributedToLockHolder(t *testing.T) {
	h := newHookEnv(t)
	h.successAt("d1", "x")
	h.bot = "averitor-bot"
	maria, _ := h.userRepo.GetByEmail(h.ctx, h.org, "maria@acme.com")
	ws, err := h.appsR.WorkspaceByApp(h.ctx, h.app.ID)
	if err != nil {
		t.Fatal(err)
	}
	if err := (&workspaces.Lock{DB: h.d}).Acquire(h.ctx, ws.ID, maria.ID); err != nil {
		t.Fatal(err)
	}
	// o provedor só enxerga a conta técnica; a autoria é de quem detém o editor
	if rr := h.push("github", "", "push", "", map[string]string{"pusher": "averitor-bot"}); rr.Code != http.StatusAccepted {
		t.Fatalf("push = %d", rr.Code)
	}
	waitUntil(t, func() bool { return len(h.auditPushes(t)) == 1 })
	p := h.auditPushes(t)[0]
	if p.Actor != maria.ID || p.Details["origin"] != "editor" || p.Details["pusherUser"] != "Maria" || p.Details["pusher"] != "averitor-bot" {
		t.Fatalf("envio do editor: %+v", p)
	}
	waitUntil(t, func() bool { return h.appStatus() == "success" })
}

func TestPushDuplicateOtherBranchAndPinnedAreRecordedWithoutPublishing(t *testing.T) {
	h := newHookEnv(t)
	h.successAt("d1", "x")

	// entrega repetida: um só registro, uma só auditoria, uma só varredura
	if rr := h.push("github", "", "push", "entrega-fixa", nil); rr.Code != http.StatusAccepted {
		t.Fatalf("push = %d", rr.Code)
	}
	waitUntil(t, func() bool { return h.appStatus() == "success" })
	if rr := h.push("github", "", "push", "entrega-fixa", nil); rr.Code != http.StatusAccepted {
		t.Fatalf("repetido = %d", rr.Code)
	}
	time.Sleep(50 * time.Millisecond)
	if n := len(h.auditPushes(t)); n != 1 || h.scans.Load() != 1 {
		t.Fatalf("auditorias=%d varreduras=%d", n, h.scans.Load())
	}
	if list, _ := h.pubs.Repo.List(h.ctx, h.app.ID, 10); len(list) != 1 {
		t.Fatalf("publicações = %d", len(list))
	}
	deploys := h.pub.deploys.Load()

	// outro ramo: registrado, sem publicar
	if rr := h.push("github", "", "push", "", map[string]string{"ref": "refs/heads/feature-x"}); rr.Code != http.StatusAccepted {
		t.Fatalf("push = %d", rr.Code)
	}
	waitUntil(t, func() bool { return len(h.auditPushes(t)) == 2 })
	if last := h.auditPushes(t)[1]; last.Details["branch"] != "feature-x" || last.Details["published"] != false {
		t.Fatalf("outro ramo: %+v", last)
	}
	if h.pub.deploys.Load() != deploys {
		t.Fatal("outro ramo não pode pedir publicação")
	}

	// versão fixada: o push fica registrado, mas não publica
	if err := h.appsR.SetPinnedCommit(h.ctx, h.app.ID, "abc1234"); err != nil {
		t.Fatal(err)
	}
	if rr := h.push("github", "", "push", "", nil); rr.Code != http.StatusAccepted {
		t.Fatalf("push = %d", rr.Code)
	}
	waitUntil(t, func() bool { return len(h.auditPushes(t)) == 3 })
	time.Sleep(50 * time.Millisecond)
	if h.pub.deploys.Load() != deploys {
		t.Fatal("versão fixada não pode pedir publicação")
	}
	list, _ := h.pubs.Repo.List(h.ctx, h.app.ID, 10)
	if len(list) != 1 {
		t.Fatalf("só a primeira publicou: %d", len(list))
	}
	if list[0].State != publications.StateSuccess {
		t.Fatalf("estado: %+v", list[0])
	}
}
