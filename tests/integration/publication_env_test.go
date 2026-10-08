package integration

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/craftero/craftero/internal/appenv"
	"github.com/craftero/craftero/internal/audit"
	"github.com/craftero/craftero/internal/providers"
	"github.com/craftero/craftero/internal/publications"
)

const envCompose = `services:
  app:
    build: .
    expose:
      - "8501"
    environment:
      API_URL: ${API_URL}
      API_TOKEN: ${API_TOKEN:?informe o token}
`

type pubEnv struct {
	*provEnv
	envs  *appenv.Service
	pubs  *publications.Service
	app   string
	repoE *appenv.Repo
}

func newPubEnv(t *testing.T) *pubEnv {
	t.Helper()
	e := newProvEnv(t)
	e.repo.contents = map[string]string{"compose.yaml": envCompose}
	targets := &publications.Resolver{Apps: e.appsR, Recipes: e.engine.Recipes, Providers: fakeProviders{e.repo, e.pub}}
	repoE := appenv.NewRepo(e.d, e.sealer)
	pubs := &publications.Service{
		Repo: publications.NewRepo(e.d), Targets: targets, Apps: e.appsR, Audit: audit.New(e.d), Alerts: e.alerts,
		SecretValues: repoE.SecretValues, Poll: time.Millisecond, RestartWait: 5 * time.Millisecond, Timeout: time.Second, Ctx: e.ctx,
	}
	envs := &appenv.Service{Repo: repoE, Targets: targets, Pubs: pubs, Audit: audit.New(e.d), Alerts: e.alerts}
	e.deps.DetectEnv = func(ctx context.Context, orgID, appID string) error {
		_, err := envs.Detect(ctx, orgID, appID)
		return err
	}
	res, err := e.create(t, "orcamento")
	if err != nil {
		t.Fatal(err)
	}
	if err := e.engine.Process(e.ctx, res.RunID); err != nil {
		t.Fatal(err)
	}
	return &pubEnv{provEnv: e, app: res.App.ID, repoE: repoE, pubs: pubs, envs: envs}
}

func (e *pubEnv) waitFinal(t *testing.T, id string) *publications.Publication {
	t.Helper()
	for i := 0; i < 400; i++ {
		p, err := e.pubs.Repo.Get(e.ctx, e.app, id)
		if err != nil {
			t.Fatal(err)
		}
		if p.Final() {
			return p
		}
		time.Sleep(5 * time.Millisecond)
	}
	t.Fatal("a publicação não terminou")
	return nil
}

func varByName(vs []appenv.VarView, name string) appenv.VarView {
	for _, v := range vs {
		if v.Name == name {
			return v
		}
	}
	return appenv.VarView{}
}

func TestEnvDetectSetApplyAndMask(t *testing.T) {
	e := newPubEnv(t)
	ctx := context.Background()

	// o provisionamento já leu o compose.yaml (primeira_publicacao); detectar de novo não duplica
	vars, pending, err := e.envs.View(ctx, e.org, e.app)
	if err != nil || len(vars) != 2 || pending != 0 {
		t.Fatalf("declaradas depois do provisionamento: %v %+v %d", err, vars, pending)
	}
	for i := 0; i < 2; i++ {
		if _, err := e.envs.Detect(ctx, e.org, e.app); err != nil {
			t.Fatal(err)
		}
	}
	if vars, _, _ = e.envs.View(ctx, e.org, e.app); len(vars) != 2 {
		t.Fatalf("detectar de novo não duplica: %+v", vars)
	}
	tok := varByName(vars, "API_TOKEN")
	if !tok.IsSecret || !tok.Required || tok.Set || tok.State != appenv.StateDeclared {
		t.Fatalf("API_TOKEN deveria ser segredo obrigatório sem valor: %+v", tok)
	}
	if n, _ := e.alerts.UnreadCount(ctx, e.org); n == 0 {
		t.Fatal("variáveis declaradas sem valor devem gerar o alerta env_missing")
	}

	// obrigatória sem valor impede aplicar
	url := "https://api.acme.com"
	if err := e.envs.Set(ctx, e.org, "", e.app, "API_URL", &url, nil); err != nil {
		t.Fatal(err)
	}
	var miss *appenv.MissingError
	if _, err := e.envs.Apply(ctx, e.org, "", e.app); !errors.As(err, &miss) || len(miss.Names) != 1 || miss.Names[0] != "API_TOKEN" {
		t.Fatalf("faltando obrigatória: %v", err)
	}
	if len(e.pub.envs) != 0 || e.pub.restarts.Load() != 0 {
		t.Fatal("nada deve ir ao destino enquanto falta obrigatória")
	}

	secret := "s3gr3d0-do-token"
	if err := e.envs.Set(ctx, e.org, "", e.app, "API_TOKEN", &secret, nil); err != nil {
		t.Fatal(err)
	}
	vars, pending, _ = e.envs.View(ctx, e.org, e.app)
	tok, urlv := varByName(vars, "API_TOKEN"), varByName(vars, "API_URL")
	if pending != 2 || !tok.Set || tok.Value != nil || urlv.Value == nil || *urlv.Value != url {
		t.Fatalf("antes de aplicar: pendentes=%d token=%+v url=%+v", pending, tok, urlv)
	}

	pub, err := e.envs.Apply(ctx, e.org, "", e.app)
	if err != nil || pub == nil || pub.Source != publications.SourceEnvApply {
		t.Fatalf("aplicar: %v %+v", err, pub)
	}
	if got := e.pub.envs["API_TOKEN"]; got.Value != secret || !got.IsSecret {
		t.Fatalf("destino: %+v", e.pub.envs)
	}
	if e.pub.envs["API_URL"].Value != url || e.pub.restarts.Load() != 1 {
		t.Fatalf("destino: %+v restarts=%d", e.pub.envs, e.pub.restarts.Load())
	}
	if _, pending, _ = e.envs.View(ctx, e.org, e.app); pending != 0 {
		t.Fatalf("depois de aplicar não há pendência: %d", pending)
	}
	if done := e.waitFinal(t, pub.ID); done.State != publications.StateSuccess || !done.Active {
		t.Fatalf("reinício sem publicação no destino conclui com sucesso: %+v", done)
	}
	// repetir não faz nada
	if again, err := e.envs.Apply(ctx, e.org, "", e.app); err != nil || again != nil {
		t.Fatalf("sem pendência: %v %+v", err, again)
	}

	// variável manual: criar, aplicar, excluir, aplicar de novo (remove do destino)
	if err := e.envs.Create(ctx, e.org, "", e.app, "DEBUG_LEVEL", "info", false); err != nil {
		t.Fatal(err)
	}
	if err := e.envs.Create(ctx, e.org, "", e.app, "DEBUG_LEVEL", "x", false); !errors.Is(err, appenv.ErrExists) {
		t.Fatalf("duplicada: %v", err)
	}
	if err := e.envs.Create(ctx, e.org, "", e.app, "1RUIM", "x", false); !errors.Is(err, appenv.ErrInvalidName) {
		t.Fatalf("nome inválido: %v", err)
	}
	if err := e.envs.Create(ctx, e.org, "", e.app, "GRANDE", strings.Repeat("x", appenv.MaxValueBytes+1), false); !errors.Is(err, appenv.ErrValueTooLong) {
		t.Fatalf("acima de 8 KB: %v", err)
	}
	if p, err := e.envs.Apply(ctx, e.org, "", e.app); err != nil || p == nil {
		t.Fatalf("aplicar manual: %v", err)
	} else {
		e.waitFinal(t, p.ID)
	}
	if e.pub.envs["DEBUG_LEVEL"].Value != "info" {
		t.Fatalf("manual não foi ao destino: %+v", e.pub.envs)
	}
	if err := e.envs.Delete(ctx, e.org, "", e.app, "API_URL"); !errors.Is(err, appenv.ErrDeclaredInUse) {
		t.Fatalf("declarada em uso: %v", err)
	}
	if err := e.envs.Delete(ctx, e.org, "", e.app, "DEBUG_LEVEL"); err != nil {
		t.Fatal(err)
	}
	vars, pending, _ = e.envs.View(ctx, e.org, e.app)
	if d := varByName(vars, "DEBUG_LEVEL"); !d.RemovedOnApply || pending != 1 {
		t.Fatalf("remoção pendente: %+v pend=%d", d, pending)
	}
	if p, err := e.envs.Apply(ctx, e.org, "", e.app); err != nil || p == nil {
		t.Fatalf("aplicar remoção: %v", err)
	} else {
		e.waitFinal(t, p.ID)
	}
	if _, ok := e.pub.envs["DEBUG_LEVEL"]; ok {
		t.Fatal("a variável excluída deveria sair do destino")
	}
	if vars, _, _ = e.envs.View(ctx, e.org, e.app); varByName(vars, "DEBUG_LEVEL").Name != "" {
		t.Fatal("depois de aplicada a remoção a linha some")
	}

	// o segredo nunca aparece na auditoria
	rows, err := e.d.Read.Query(`SELECT action, details FROM audit_log WHERE action LIKE 'env.%'`)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	seen := map[string]bool{}
	for rows.Next() {
		var action, details string
		_ = rows.Scan(&action, &details)
		seen[action] = true
		if strings.Contains(details, secret) || strings.Contains(details, url) {
			t.Fatalf("valor na auditoria (%s): %s", action, details)
		}
	}
	if !seen["env.set"] || !seen["env.apply"] || !seen["env.delete"] {
		t.Fatalf("ações auditadas: %v", seen)
	}

	// o log mascara o valor do segredo
	e.pub.mu.Lock()
	e.pub.deployments = []providers.Deployment{{Ref: "d1", State: "failed", FailedStage: "building"}}
	e.pub.logs = map[string]string{"d1": "erro ao usar " + secret + " no build"}
	e.pub.mu.Unlock()
	p := publications.Publication{OrgID: e.org, AppID: e.app, Source: publications.SourceManual}
	started, err := e.pubs.Begin(ctx, p, false)
	if err != nil {
		t.Fatal(err)
	}
	t0, _ := e.pubs.Targets.Resolve(ctx, e.org, e.app)
	if err := e.pubs.Track(ctx, t0, started.ID, false); err != nil {
		t.Fatal(err)
	}
	failed, _ := e.pubs.Repo.Get(ctx, e.app, started.ID)
	if failed.State != publications.StateFailed || failed.FailedStage != "building" || strings.Contains(failed.LogTail, secret) || !strings.Contains(failed.LogTail, "***") {
		t.Fatalf("log guardado deve estar mascarado: %+v", failed)
	}
	page, err := e.pubs.ReadLog(ctx, e.org, e.app, failed.ID, 0)
	if err != nil || strings.Contains(page.Text, secret) || page.Source != "live" {
		t.Fatalf("log ao vivo mascarado: %v %+v", err, page)
	}
}
