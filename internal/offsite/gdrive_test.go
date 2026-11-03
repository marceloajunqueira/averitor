package offsite

import (
	"context"
	"crypto/rand"
	"crypto/rsa"
	"crypto/x509"
	"encoding/json"
	"encoding/pem"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"
)

// fakeDrive imita o trecho da API do Drive que o Averitor usa.
type fakeDrive struct {
	mu     sync.Mutex
	srv    *httptest.Server
	files  map[string]*fakeFile
	next   int
	tokens int
	auth   []string
	quota  bool
	grant  string
}

type fakeFile struct {
	ID, Name, Mime, Parent string
	Props                  map[string]string
	Data                   []byte
}

func newFakeDrive(t *testing.T) *fakeDrive {
	f := &fakeDrive{files: map[string]*fakeFile{"pasta-compartilhada": {ID: "pasta-compartilhada", Name: "Backups", Mime: folderMIME}}}
	f.srv = httptest.NewServer(http.HandlerFunc(f.serve))
	t.Cleanup(f.srv.Close)
	return f
}

func (f *fakeDrive) newID() string {
	f.next++
	return "id" + strconv.Itoa(f.next)
}

func (f *fakeDrive) drive(t *testing.T, creds, folder string) *Drive {
	d, err := NewDrive(creds, folder)
	if err != nil {
		t.Fatal(err)
	}
	d.TokenURL, d.APIBase, d.UploadBase = f.srv.URL+"/token", f.srv.URL+"/drive/v3", f.srv.URL+"/upload/drive/v3"
	return d
}

var propRe = regexp.MustCompile(`key='(\w+)' and value='([^']*)'`)

func (f *fakeDrive) serve(w http.ResponseWriter, r *http.Request) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if r.URL.Path == "/token" {
		_ = r.ParseForm()
		f.tokens++
		f.grant = r.Form.Get("grant_type")
		if r.Form.Get("grant_type") == "refresh_token" && r.Form.Get("refresh_token") != "rt-ok" {
			w.WriteHeader(http.StatusBadRequest)
			_, _ = w.Write([]byte(`{"error":"invalid_grant","error_description":"Token has been expired or revoked."}`))
			return
		}
		_, _ = w.Write([]byte(`{"access_token":"tok-` + strconv.Itoa(f.tokens) + `","expires_in":3600}`))
		return
	}
	f.auth = append(f.auth, r.Header.Get("Authorization"))
	if !strings.HasPrefix(r.Header.Get("Authorization"), "Bearer tok-") {
		w.WriteHeader(http.StatusUnauthorized)
		return
	}
	p := r.URL.Path
	switch {
	case r.Method == http.MethodGet && p == "/drive/v3/files":
		q := r.URL.Query().Get("q")
		var out []map[string]any
		for _, fl := range f.files {
			if fl.Parent == "" || !strings.Contains(q, "'"+fl.Parent+"' in parents") {
				continue
			}
			if strings.Contains(q, "name='"+fl.Name+"'") != strings.HasPrefix(q, "name=") {
				continue
			}
			if strings.Contains(q, "mimeType!='"+folderMIME+"'") && fl.Mime == folderMIME {
				continue
			}
			if strings.Contains(q, "mimeType='"+folderMIME+"'") && fl.Mime != folderMIME {
				continue
			}
			ok := true
			for _, m := range propRe.FindAllStringSubmatch(q, -1) {
				if fl.Props[m[1]] != m[2] {
					ok = false
				}
			}
			if ok {
				out = append(out, map[string]any{"id": fl.ID, "name": fl.Name, "size": strconv.Itoa(len(fl.Data)), "mimeType": fl.Mime, "appProperties": fl.Props})
			}
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"files": out})
	case r.Method == http.MethodGet && strings.HasPrefix(p, "/drive/v3/files/"):
		fl := f.files[strings.TrimPrefix(p, "/drive/v3/files/")]
		if fl == nil {
			w.WriteHeader(http.StatusNotFound)
			_, _ = w.Write([]byte(`{"error":{"message":"File not found"}}`))
			return
		}
		if r.URL.Query().Get("alt") == "media" {
			_, _ = w.Write(fl.Data)
			return
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"id": fl.ID, "mimeType": fl.Mime})
	case r.Method == http.MethodPost && p == "/drive/v3/files":
		var m struct {
			Name, MimeType string
			Parents        []string
		}
		_ = json.NewDecoder(r.Body).Decode(&m)
		id := f.newID()
		f.files[id] = &fakeFile{ID: id, Name: m.Name, Mime: m.MimeType, Parent: m.Parents[0]}
		_, _ = w.Write([]byte(`{"id":"` + id + `"}`))
	case r.Method == http.MethodPost && p == "/upload/drive/v3/files":
		var m struct {
			Name          string
			Parents       []string
			AppProperties map[string]string
		}
		_ = json.NewDecoder(r.Body).Decode(&m)
		if f.quota {
			w.WriteHeader(http.StatusForbidden)
			_, _ = w.Write([]byte(`{"error":{"message":"Service Accounts do not have storage quota."}}`))
			return
		}
		id := f.newID()
		f.files[id] = &fakeFile{ID: id, Name: m.Name, Parent: m.Parents[0], Props: m.AppProperties, Mime: "application/gzip"}
		w.Header().Set("Location", f.srv.URL+"/session/"+id)
	case r.Method == http.MethodPut && strings.HasPrefix(p, "/session/"):
		fl := f.files[strings.TrimPrefix(p, "/session/")]
		b, _ := io.ReadAll(r.Body)
		if r.ContentLength != int64(len(b)) {
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		fl.Data = b
		_, _ = w.Write([]byte(`{"id":"` + fl.ID + `"}`))
	case r.Method == http.MethodDelete && strings.HasPrefix(p, "/drive/v3/files/"):
		delete(f.files, strings.TrimPrefix(p, "/drive/v3/files/"))
		w.WriteHeader(http.StatusNoContent)
	default:
		w.WriteHeader(http.StatusNotImplemented)
	}
}

const oauthCreds = `{"client_id":"cid","client_secret":"sec","refresh_token":"rt-ok"}`

func TestDriveRoundTrip(t *testing.T) {
	ctx := context.Background()
	f := newFakeDrive(t)
	d := f.drive(t, oauthCreds, "pasta-compartilhada")

	if err := d.Test(ctx); err != nil {
		t.Fatal(err)
	}
	if err := d.Put(ctx, "app12345", "20260701T030000Z-auto.tar.gz", 5, strings.NewReader("zip-1")); err != nil {
		t.Fatal(err)
	}
	if err := d.Put(ctx, "app12345", "20260702T030000Z-manual.tar.gz", 5, strings.NewReader("zip-2")); err != nil {
		t.Fatal(err)
	}
	if err := d.Put(ctx, "outroapp1", "20260702T030000Z-manual.tar.gz", 5, strings.NewReader("zip-3")); err != nil {
		t.Fatal(err)
	}

	list, err := d.List(ctx, "app12345")
	if err != nil || len(list) != 2 {
		t.Fatalf("lista do app = %+v %v", list, err)
	}
	all, err := d.List(ctx, "")
	if err != nil || len(all) != 3 {
		t.Fatalf("lista de todos = %+v %v", all, err)
	}
	if all[0].Size != 5 {
		t.Fatalf("tamanho = %d", all[0].Size)
	}

	rc, err := d.Open(ctx, "app12345", "20260701T030000Z-auto.tar.gz")
	if err != nil {
		t.Fatal(err)
	}
	b, _ := io.ReadAll(rc)
	rc.Close()
	if string(b) != "zip-1" {
		t.Fatalf("conteúdo = %q", b)
	}
	if _, err := d.Open(ctx, "app12345", "20260709T030000Z-auto.tar.gz"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("inexistente = %v", err)
	}

	// reenviar o mesmo nome troca a cópia (sem duplicar)
	if err := d.Put(ctx, "app12345", "20260701T030000Z-auto.tar.gz", 6, strings.NewReader("zip-1b")); err != nil {
		t.Fatal(err)
	}
	if l, _ := d.List(ctx, "app12345"); len(l) != 2 {
		t.Fatalf("duplicou: %+v", l)
	}

	if err := d.Delete(ctx, "app12345", "20260701T030000Z-auto.tar.gz"); err != nil {
		t.Fatal(err)
	}
	if err := d.Delete(ctx, "app12345", "20260701T030000Z-auto.tar.gz"); err != nil {
		t.Fatalf("apagar o que não existe não é erro: %v", err)
	}
	if l, _ := d.List(ctx, "app12345"); len(l) != 1 {
		t.Fatalf("depois de apagar: %+v", l)
	}
	if l, _ := d.List(ctx, "outroapp1"); len(l) != 1 {
		t.Fatalf("o outro app não pode ser afetado: %+v", l)
	}
	if f.tokens != 1 {
		t.Fatalf("o token deveria ser reaproveitado: %d pedidos", f.tokens)
	}
}

func TestDriveRootFolderIsCreatedOnceAndReused(t *testing.T) {
	ctx := context.Background()
	f := newFakeDrive(t)
	d := f.drive(t, oauthCreds, "pasta-compartilhada")
	_ = d.Test(ctx)
	d2 := f.drive(t, oauthCreds, "pasta-compartilhada")
	_ = d2.Test(ctx)
	n := 0
	for _, fl := range f.files {
		if fl.Name == RootFolderName {
			n++
		}
	}
	if n != 1 {
		t.Fatalf("pastas %q = %d", RootFolderName, n)
	}
}

func TestDriveErrors(t *testing.T) {
	ctx := context.Background()
	f := newFakeDrive(t)

	if err := f.drive(t, `{"client_id":"a","client_secret":"b","refresh_token":"errado"}`, "").Test(ctx); !errors.Is(err, ErrCredentials) || !strings.Contains(err.Error(), "revoked") {
		t.Fatalf("credencial recusada = %v", err)
	}
	if err := f.drive(t, oauthCreds, "pasta-inexistente").Test(ctx); !errors.Is(err, ErrFolder) {
		t.Fatalf("pasta inexistente = %v", err)
	}
	f.files["arquivo1"] = &fakeFile{ID: "arquivo1", Name: "x.txt", Mime: "text/plain"}
	if err := f.drive(t, oauthCreds, "arquivo1").Test(ctx); !errors.Is(err, ErrFolder) {
		t.Fatalf("não é pasta = %v", err)
	}

	f.quota = true
	d := f.drive(t, oauthCreds, "pasta-compartilhada")
	err := d.Put(ctx, "app12345", "20260701T030000Z-auto.tar.gz", 3, strings.NewReader("zip"))
	if err == nil || !strings.Contains(err.Error(), "storage quota") {
		t.Fatalf("cota = %v", err)
	}
}

func TestNewDriveRejectsBadCredentials(t *testing.T) {
	for _, c := range []string{"", "não é json", `{}`, `{"type":"service_account"}`, `{"type":"service_account","client_email":"a@b","private_key":"lixo"}`, `{"client_id":"a"}`} {
		if _, err := NewDrive(c, ""); !errors.Is(err, ErrCredentials) {
			t.Fatalf("%q: err = %v", c, err)
		}
	}
}

func TestDriveServiceAccountSignsJWT(t *testing.T) {
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	der, _ := x509.MarshalPKCS8PrivateKey(key)
	pemKey := string(pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: der}))
	creds, _ := json.Marshal(map[string]string{"type": "service_account", "client_email": "bkp@proj.iam.gserviceaccount.com", "private_key": pemKey})

	f := newFakeDrive(t)
	d := f.drive(t, string(creds), "pasta-compartilhada")
	if err := d.Test(context.Background()); err != nil {
		t.Fatal(err)
	}
	if f.grant != "urn:ietf:params:oauth:grant-type:jwt-bearer" {
		t.Fatalf("grant = %q", f.grant)
	}
	d.Now = func() time.Time { return time.Now().Add(2 * time.Hour) }
	_ = d.Put(context.Background(), "app12345", "20260701T030000Z-auto.tar.gz", 3, strings.NewReader("zip"))
	if f.tokens != 2 {
		t.Fatalf("o token vencido deveria ser renovado: %d", f.tokens)
	}
}

func TestEscQuotesQueryValues(t *testing.T) {
	if got := esc(`a'b\c`); got != `a\'b\\c` {
		t.Fatalf("esc = %q", got)
	}
}
