package alerts

import (
	"context"
	"testing"

	"github.com/averitor/averitor/internal/db/dbtest"
	"github.com/averitor/averitor/internal/users"
)

func TestCreateListUnreadAndMarkRead(t *testing.T) {
	d := dbtest.Open(t)
	org := dbtest.SeedOrg(t, d)
	s := New(d)
	ctx := context.Background()
	admin, _ := users.New(d).Create(ctx, org, "a@x.com", "", users.RoleAdmin)

	if err := s.Create(ctx, Alert{OrgID: org, Kind: KindCapacityFull, MessageKey: "alerts.capacity_full", Params: map[string]any{"max": 20}}); err != nil {
		t.Fatal(err)
	}
	if err := s.Create(ctx, Alert{OrgID: org, Kind: KindAIKeyInvalid, Severity: SeverityHigh, MessageKey: "alerts.ai_key_invalid"}); err != nil {
		t.Fatal(err)
	}
	if n, _ := s.UnreadCount(ctx, org); n != 2 {
		t.Fatalf("UnreadCount = %d", n)
	}
	list, _ := s.List(ctx, org, true, 10)
	if len(list) != 2 || list[0].Kind != KindAIKeyInvalid || list[1].Params["max"].(float64) != 20 || list[1].Severity != SeverityMedium {
		t.Fatalf("List = %+v", list)
	}
	if err := s.MarkRead(ctx, org, list[0].ID, admin.ID); err != nil {
		t.Fatal(err)
	}
	if n, _ := s.UnreadCount(ctx, org); n != 1 {
		t.Fatalf("UnreadCount após leitura = %d", n)
	}
	if all, _ := s.List(ctx, org, false, 10); len(all) != 2 {
		t.Fatalf("List sem filtro = %d", len(all))
	}
}

func TestCreateDoesNotRepeatUnreadAlert(t *testing.T) {
	d := dbtest.Open(t)
	org := dbtest.SeedOrg(t, d)
	s := New(d)
	ctx := context.Background()
	for i := 0; i < 3; i++ {
		_ = s.Create(ctx, Alert{OrgID: org, Kind: KindCapacityFull, MessageKey: "k"})
	}
	if n, _ := s.UnreadCount(ctx, org); n != 1 {
		t.Fatalf("alertas iguais não lidos não devem se repetir: %d", n)
	}
	list, _ := s.List(ctx, org, true, 10)
	_ = s.MarkRead(ctx, org, list[0].ID, "")
	_ = s.Create(ctx, Alert{OrgID: org, Kind: KindCapacityFull, MessageKey: "k"})
	if n, _ := s.UnreadCount(ctx, org); n != 1 {
		t.Fatalf("depois de lido, um novo alerta deve ser criado: %d", n)
	}
}
