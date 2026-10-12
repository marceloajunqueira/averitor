package api

import (
	"bytes"
	"context"
	"net/http"
	"testing"
	"time"

	"github.com/craftero/craftero/internal/auth"
	"github.com/craftero/craftero/internal/db/dbtest"
	"github.com/craftero/craftero/internal/orgctx"
	"github.com/craftero/craftero/internal/settings"
	"github.com/craftero/craftero/internal/users"
)

// Um login recém-cadastrado que nunca funcionou não pode trancar a instalação: o token segue valendo até alguém entrar.
func TestSetupStaysOpenUntilALoginProviderWorksOnce(t *testing.T) {
	token := "um-token-bem-longo-123"
	d := dbtest.Open(t)
	org := dbtest.SeedOrg(t, d)
	set := settings.New(d)
	h := Router(Deps{
		PublicURL: "https://craftero.test", BootstrapMail: "admin@acme.com", Org: orgctx.Single{OrgID: org},
		Logins:     noLogins{opts: []auth.LoginOption{{ID: "gh", Name: "GitHub"}}},
		SetupToken: token, Sessions: auth.NewSessions(d, bytes.Repeat([]byte{7}, 32), time.Hour), Users: users.New(d), Settings: set,
	})
	if rr := do(h, "GET", "/auth/setup"); rr.Code != http.StatusOK || rr.Body.String() != "{\"available\":true}\n" {
		t.Fatalf("status antes de alguém entrar = %d %s", rr.Code, rr.Body)
	}
	if rr := postJSON(h, "/auth/setup", `{"token":"`+token+`"}`); rr.Code != http.StatusNoContent {
		t.Fatalf("token com provedor nunca usado = %d", rr.Code)
	}
	if err := set.SetFlag(context.Background(), org, flagLoginProven); err != nil {
		t.Fatal(err)
	}
	if rr := do(h, "GET", "/auth/setup"); rr.Body.String() != "{\"available\":false}\n" {
		t.Fatalf("status depois de um login = %s", rr.Body)
	}
	if rr := postJSON(h, "/auth/setup", `{"token":"`+token+`"}`); rr.Code != http.StatusNotFound {
		t.Fatalf("token depois de um login = %d", rr.Code)
	}
}
