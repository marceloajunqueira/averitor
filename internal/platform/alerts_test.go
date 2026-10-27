package platform

import (
	"context"
	"testing"
	"time"
)

func TestAlertsDeduplicateUnreadAndMarkRead(t *testing.T) {
	ctx := context.Background()
	now := time.Date(2026, 10, 27, 10, 0, 0, 0, time.UTC)
	a := &Alerts{DB: openPlatform(t), Now: func() time.Time { return now }}

	al := Alert{Kind: "host_unavailable", Severity: "high", MessageKey: "alert.host_unavailable", Params: map[string]any{"host": "h1"}}
	if ok, err := a.Create(ctx, al); err != nil || !ok {
		t.Fatalf("primeiro alerta: %v %v", ok, err)
	}
	if ok, _ := a.Create(ctx, al); ok {
		t.Fatal("o mesmo alerta não lido não pode se repetir em 24 h")
	}
	other := al
	other.Params = map[string]any{"host": "h2"}
	if ok, _ := a.Create(ctx, other); !ok {
		t.Fatal("parâmetros diferentes são outro alerta")
	}

	list, err := a.List(ctx, true, 10)
	if err != nil || len(list) != 2 || list[0].Params["host"] == nil {
		t.Fatalf("lista = %+v %v", list, err)
	}
	if err := a.MarkRead(ctx, list[0].ID); err != nil {
		t.Fatal(err)
	}
	if unread, _ := a.List(ctx, true, 10); len(unread) != 1 {
		t.Fatalf("depois de ler restam %d não lidos", len(unread))
	}
	if ok, _ := a.Create(ctx, al); ok && list[0].Params["host"] != "h1" {
		t.Fatal("um alerta ainda não lido continua bloqueando o igual")
	}

	now = now.Add(25 * time.Hour)
	if ok, _ := a.Create(ctx, other); !ok {
		t.Fatal("depois de 24 h o alerta pode se repetir")
	}
}
