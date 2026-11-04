package api

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/averitor/averitor/internal/auth"
	"github.com/averitor/averitor/internal/connections"
	"github.com/averitor/averitor/internal/db"
	"github.com/averitor/averitor/internal/instancebackup"
	"github.com/averitor/averitor/internal/offsite"
	"github.com/averitor/averitor/internal/platform"
	"github.com/averitor/averitor/internal/platformdb"
	"github.com/averitor/averitor/internal/secrets"
)

func TestInstanceBackupInTheTenantPortalIsAdminOnly(t *testing.T) {
	e := newAdminEnv(t, fakeValidator{})
	if rr := e.call("GET", "/api/v1/instance-backups", e.user, nil); rr.Code != http.StatusForbidden {
		t.Fatalf("user = %d", rr.Code)
	}
	if rr := e.call("POST", "/api/v1/instance-backups", e.user, nil); rr.Code != http.StatusForbidden {
		t.Fatalf("user POST = %d", rr.Code)
	}
	rr := e.call("GET", "/api/v1/instance-backups", e.admin, nil)
	var l instancebackup.Listing
	if rr.Code != http.StatusOK || json.Unmarshal(rr.Body.Bytes(), &l) != nil || l.Storage != "local" || l.RetentionDays != 7 || len(l.Backups) != 0 {
		t.Fatalf("listagem = %d %s", rr.Code, rr.Body)
	}
	if rr := e.call("POST", "/api/v1/instance-backups", e.admin, nil); rr.Code != http.StatusAccepted {
		t.Fatalf("POST = %d %s", rr.Code, rr.Body)
	}
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		rr := e.call("GET", "/api/v1/instance-backups", e.admin, nil)
		_ = json.Unmarshal(rr.Body.Bytes(), &l)
		if !l.Busy && len(l.Backups) == 1 {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	if len(l.Backups) != 1 || !strings.HasSuffix(l.Backups[0].Name, "-manual.tar.gz.enc") || !l.Backups[0].Local {
		t.Fatalf("o backup manual deveria existir: %+v", l)
	}
	var n int
	if err := e.d.Read.QueryRow(`SELECT COUNT(*) FROM audit_log WHERE action='instance_backup.create'`).Scan(&n); err != nil || n != 1 {
		t.Fatalf("auditoria = %d %v", n, err)
	}
}

type centralBackupEnv struct {
	h    http.Handler
	sess string
	plat *db.DB
}

func newCentralBackupEnv(t *testing.T) *centralBackupEnv {
	t.Helper()
	ctx := context.Background()
	dir := t.TempDir()
	plat, err := platformdb.Open(ctx, dir)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = plat.Close() })
	sealer, _ := secrets.New(bytes.Repeat([]byte{6}, 32))
	conns := connections.New(plat, sealer, nil)
	store := &instancebackup.PlatformStore{DB: plat}
	svc := &instancebackup.Service{DataDir: dir, Mode: "multi-tenant", Plat: plat, Key: bytes.Repeat([]byte{5}, 32), Ctx: ctx,
		Settings: instancebackup.MultiSettings(store, &offsite.Resolver{Conns: conns})}
	a := &InstanceBackupAPI{Svc: svc, PlatformSettings: store, Conns: conns, CentralAudit: &platform.Audit{DB: plat}}
	idp := &fakeIDP{id: auth.Identity{Email: "ana@acme.com", EmailVerified: true}}
	h, _ := newCentralOn(t, plat, idp, true, []func(*http.ServeMux, func(http.Handler) http.Handler){a.MountCentral})
	return &centralBackupEnv{h: h, sess: centralLogin(t, h, "ana@acme.com"), plat: plat}
}

func (e *centralBackupEnv) call(method, path, body string) (int, map[string]any) {
	rr := centralDo(e.h, method, path, e.sess, body)
	var m map[string]any
	_ = json.Unmarshal(rr.Body.Bytes(), &m)
	return rr.Code, m
}

func TestCentralBackupHasItsOwnSettingsIntegrationsAndRun(t *testing.T) {
	e := newCentralBackupEnv(t)
	if rr := centralDo(e.h, "GET", "/api/v1/central/backup", "", ""); rr.Code != http.StatusUnauthorized {
		t.Fatalf("sem sessão da central = %d", rr.Code)
	}
	code, m := e.call("GET", "/api/v1/central/backup", "")
	st := m["settings"].(map[string]any)
	if code != 200 || st["backupRetentionDays"].(float64) != 7 || st["backupHour"].(float64) != 3 || st["backupStorage"] != "local" {
		t.Fatalf("padrões = %d %v", code, m)
	}

	// as mesmas regras das configurações dos apps
	for _, bad := range []string{`{"backupRetentionDays":366}`, `{"backupHour":24}`, `{"backupStorage":"nuvem"}`, `{"backupStorage":"external"}`, `{"backupStorage":"both","backupConnectionId":"nao-existe"}`} {
		if code, m := e.call("PUT", "/api/v1/central/backup/settings", bad); code != 400 || !strings.Contains(toJSON(m), "settings.invalid") {
			t.Fatalf("%s = %d %v", bad, code, m)
		}
	}

	// integração própria da central: só do tipo backup, sem devolver a credencial
	code, m = e.call("POST", "/api/v1/central/backup/connections", `{"kind":"repo","provider":"s3","name":"B2","config":{"bucket":"meu-bucket","accessKeyId":"K0041234","endpoint":"https://s3.us-west-004.backblazeb2.com"},"credentials":"segredo-s3"}`)
	if code != 201 || m["kind"] != "backup" || strings.Contains(toJSON(m), "segredo-s3") {
		t.Fatalf("criar = %d %v", code, m)
	}
	id := m["id"].(string)
	rr := centralDo(e.h, "GET", "/api/v1/central/backup/connections", e.sess, "")
	if rr.Code != 200 || !strings.Contains(rr.Body.String(), id) || strings.Contains(rr.Body.String(), "segredo-s3") {
		t.Fatalf("lista = %d %s", rr.Code, rr.Body)
	}
	if code, m := e.call("POST", "/api/v1/central/backup/connections", `{"provider":"gdrive","name":"Drive","credentials":"{}"}`); code != 201 {
		t.Fatalf("Drive = %d %v", code, m)
	}

	code, m = e.call("PUT", "/api/v1/central/backup/settings", `{"backupRetentionDays":14,"backupHour":5,"backupStorage":"both","backupConnectionId":"`+id+`"}`)
	if code != 200 || m["backupStorage"] != "both" {
		t.Fatalf("salvar = %d %v", code, m)
	}
	if code, m := e.call("DELETE", "/api/v1/central/backup/connections/"+id, ""); code != 409 || !strings.Contains(toJSON(m), "connection.backup_in_use") {
		t.Fatalf("apagar em uso = %d %v", code, m)
	}
	// Averitor Padrão: só aceita integração de backup da central; em uso, a conexão não pode ser excluída
	if code, m := e.call("PUT", "/api/v1/central/backup/default", `{"connectionId":"nao-existe"}`); code != 400 || !strings.Contains(toJSON(m), "settings.invalid") {
		t.Fatalf("padrão inexistente = %d %v", code, m)
	}
	if code, m := e.call("PUT", "/api/v1/central/backup/default", `{"connectionId":"`+id+`"}`); code != 200 || m["connectionId"] != id {
		t.Fatalf("definir padrão = %d %v", code, m)
	}
	if _, m := e.call("GET", "/api/v1/central/backup", ""); m["default"].(map[string]any)["connectionId"] != id {
		t.Fatalf("o GET devolve o padrão: %v", m)
	}
	if code, m := e.call("DELETE", "/api/v1/central/backup/connections/"+id, ""); code != 409 || !strings.Contains(toJSON(m), "connection.backup_in_use") {
		t.Fatalf("apagar o padrão = %d %v", code, m)
	}
	if code, _ := e.call("PUT", "/api/v1/central/backup/default", `{"connectionId":""}`); code != 200 {
		t.Fatalf("voltar à pasta do servidor = %d", code)
	}

	if code, _ := e.call("PUT", "/api/v1/central/backup/settings", `{"backupRetentionDays":14,"backupHour":5,"backupStorage":"local","backupConnectionId":"`+id+`"}`); code != 200 {
		t.Fatalf("voltar ao local = %d", code)
	}
	if code, _ := e.call("DELETE", "/api/v1/central/backup/connections/"+id, ""); code != 204 {
		t.Fatalf("apagar livre = %d", code)
	}

	// a auditoria da central registra a mudança (sem segredos)
	var n int
	if err := e.plat.Read.QueryRow(`SELECT COUNT(*) FROM platform_audit WHERE action LIKE 'instance_backup.%'`).Scan(&n); err != nil || n < 3 {
		t.Fatalf("auditoria = %d %v", n, err)
	}

	if code, _ := e.call("POST", "/api/v1/central/backup/run", ""); code != 202 {
		t.Fatalf("run = %d", code)
	}
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		_, m = e.call("GET", "/api/v1/central/backup", "")
		l := m["listing"].(map[string]any)
		if l["busy"] == false && l["backups"] != nil && len(l["backups"].([]any)) == 1 {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatalf("o backup da central não terminou: %v", m)
}
