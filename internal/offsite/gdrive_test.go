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
	"sort"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"
)

// fakeDrive imita o trecho da API do Drive que o Averitor usa.
type fakeDrive struct {
	mu       sync.Mutex
	srv      *httptest.Server
	files    map[string]*fakeFile
	next     int
	tokens   int
	auth     []string
	quota    bool
	grant    string
	moves    int
	noDelete bool // DELETE responde 404 aos arquivos existentes (conta sem permissão de apagar)
	trashed  []string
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
			if strings.Contains(q, "name='") && !strings.Contains(q, "name='"+fl.Name+"'") {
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
				out = append(out, map[string]any{"id": fl.ID, "name": fl.Name, "size": strconv.Itoa(len(fl.Data)), "mimeType": fl.Mime, "parents": []string{fl.Parent}, "appProperties": fl.Props})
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
		_ = json.NewEncoder(w).Encode(map[string]any{"id": fl.ID, "mimeType": fl.Mime, "capabilities": map[string]bool{"canDelete": !f.noDelete, "canTrash": true}})
	case r.Method == http.MethodPost && p == "/drive/v3/files":
		var m struct {
			Name, MimeType string
			Parents        []string
			AppProperties  map[string]string
		}
		_ = json.NewDecoder(r.Body).Decode(&m)
		id := f.newID()
		f.files[id] = &fakeFile{ID: id, Name: m.Name, Mime: m.MimeType, Parent: m.Parents[0], Props: m.AppProperties}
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
			_, _ = w.Write([]byte(`{"error":{"message":"Service Accounts do not have storage quota. Leverage shared drives.","errors":[{"reason":"storageQuotaExceeded"}]}}`))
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
	case r.Method == http.MethodPatch && strings.HasPrefix(p, "/drive/v3/files/"):
		fl := f.files[strings.TrimPrefix(p, "/drive/v3/files/")]
		if fl == nil {
			w.WriteHeader(http.StatusNotFound)
			return
		}
		var m struct {
			Name    string
			Trashed bool
		}
		_ = json.NewDecoder(r.Body).Decode(&m)
		if m.Trashed {
			f.trashed = append(f.trashed, fl.ID)
			delete(f.files, fl.ID)
		}
		if m.Name != "" {
			fl.Name = m.Name
		}
		if add := r.URL.Query().Get("addParents"); add != "" {
			if fl.Parent != r.URL.Query().Get("removeParents") {
				w.WriteHeader(http.StatusBadRequest)
				return
			}
			fl.Parent = add
			f.moves++
		}
		_, _ = w.Write([]byte(`{"id":"` + fl.ID + `"}`))
	case r.Method == http.MethodDelete && strings.HasPrefix(p, "/drive/v3/files/"):
		if _, ok := f.files[strings.TrimPrefix(p, "/drive/v3/files/")]; ok && f.noDelete {
			w.WriteHeader(http.StatusNotFound)
			_, _ = w.Write([]byte(`{"error":{"message":"File not found: x."}}`))
			return
		}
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
	if n := countFiles(f, false); n != 0 {
		t.Fatalf("o teste não pode deixar o arquivo de prova: %d", n)
	}
	ctx = WithLabel(ctx, "Orçamento")
	if err := d.Put(ctx, "app12345", "20260701T030000Z-auto.tar.gz", 5, strings.NewReader("zip-1")); err != nil {
		t.Fatal(err)
	}
	if err := d.Put(ctx, "app12345", "20260702T030000Z-manual.tar.gz", 5, strings.NewReader("zip-2")); err != nil {
		t.Fatal(err)
	}
	if err := d.Put(WithLabel(context.Background(), "Estoque"), "outroapp1", "20260702T030000Z-manual.tar.gz", 5, strings.NewReader("zip-3")); err != nil {
		t.Fatal(err)
	}
	// a pasta indicada é usada como está (sem subpasta "Averitor backups") e cada app ganha a sua, com o nome dele
	var names []string
	for _, fl := range f.files {
		if fl.Mime == folderMIME && fl.ID != "pasta-compartilhada" {
			if fl.Parent != "pasta-compartilhada" {
				t.Fatalf("a pasta de %q deveria ficar direto na pasta indicada: %+v", fl.Name, fl)
			}
			names = append(names, fl.Name)
		}
	}
	sort.Strings(names)
	if strings.Join(names, ",") != "Estoque,Orçamento" {
		t.Fatalf("pastas = %v", names)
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

func countFiles(f *fakeDrive, folders bool) int {
	n := 0
	for _, fl := range f.files {
		if (fl.Mime == folderMIME) == folders && fl.ID != "pasta-compartilhada" {
			n++
		}
	}
	return n
}

func TestDriveReusesTheAppFolder(t *testing.T) {
	ctx := WithLabel(context.Background(), "Orçamento")
	f := newFakeDrive(t)
	for i := 0; i < 2; i++ {
		d := f.drive(t, oauthCreds, "pasta-compartilhada") // instâncias novas: a pasta vem da busca, não da memória
		name := "2026070" + strconv.Itoa(i+1) + "T030000Z-auto.tar.gz"
		if err := d.Put(ctx, "app12345", name, 3, strings.NewReader("zip")); err != nil {
			t.Fatal(err)
		}
	}
	if n := countFiles(f, true); n != 1 {
		t.Fatalf("pastas do app = %d", n)
	}
	d := f.drive(t, oauthCreds, "pasta-compartilhada")
	if l, err := d.List(ctx, "app12345"); err != nil || len(l) != 2 {
		t.Fatalf("lista = %+v %v", l, err)
	}
	if l, err := d.List(ctx, "semnada1"); err != nil || len(l) != 0 {
		t.Fatalf("app sem pasta = %+v %v", l, err)
	}
	if n := countFiles(f, true); n != 1 {
		t.Fatal("listar não pode criar pasta")
	}
}

func TestDriveWithoutAFolderUsesAveritorBackupsInTheRoot(t *testing.T) {
	ctx := context.Background()
	f := newFakeDrive(t)
	d := f.drive(t, oauthCreds, "")
	if err := d.Put(ctx, "app12345", "20260701T030000Z-auto.tar.gz", 3, strings.NewReader("zip")); err != nil {
		t.Fatal(err)
	}
	var root *fakeFile
	for _, fl := range f.files {
		if fl.Name == RootFolderName {
			root = fl
		}
	}
	if root == nil || root.Parent != "root" {
		t.Fatalf("a pasta %q deveria nascer na raiz: %+v", RootFolderName, root)
	}
	// sem pasta de app com label, o nome da pasta é o id do app
	found := false
	for _, fl := range f.files {
		if fl.Mime == folderMIME && fl.Parent == root.ID && fl.Name == "app12345" {
			found = true
		}
	}
	if !found {
		t.Fatal("a pasta do app deveria ficar dentro de Averitor backups")
	}
}

func TestDriveListAndDeleteLegacyRootFilesWithoutProperties(t *testing.T) {
	ctx := context.Background()
	f := newFakeDrive(t)
	d := f.drive(t, oauthCreds, "pasta-compartilhada")
	f.files["legacy1"] = &fakeFile{
		ID:     "legacy1",
		Name:   "app12345--20260701T030000Z-auto.tar.gz",
		Mime:   "application/gzip",
		Parent: "pasta-compartilhada",
		Data:   []byte("zip-legacy"),
	}

	list, err := d.List(ctx, "app12345")
	if err != nil || len(list) != 1 || list[0].Name != "20260701T030000Z-auto.tar.gz" {
		t.Fatalf("lista do legado = %+v %v", list, err)
	}
	all, err := d.List(ctx, "")
	if err != nil || len(all) != 1 || all[0].AppID != "app12345" {
		t.Fatalf("lista geral do legado = %+v %v", all, err)
	}
	rc, err := d.Open(ctx, "app12345", "20260701T030000Z-auto.tar.gz")
	if err != nil {
		t.Fatalf("abertura do legado = %v", err)
	}
	if b, _ := io.ReadAll(rc); string(b) != "zip-legacy" {
		t.Fatalf("conteúdo legado = %q", b)
	}
	rc.Close()
	if err := d.Delete(ctx, "app12345", "20260701T030000Z-auto.tar.gz"); err != nil {
		t.Fatalf("remoção do legado = %v", err)
	}
	if _, ok := f.files["legacy1"]; ok {
		t.Fatal("arquivo legado deveria ter sido apagado")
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
	if !errors.Is(err, ErrServiceAccountQuota) || !strings.Contains(err.Error(), "storage quota") {
		t.Fatalf("cota = %v", err)
	}
	// o teste da conexão pega o problema antes do primeiro backup (criar pasta funciona; guardar arquivo não)
	if err := d.Test(ctx); !errors.Is(err, ErrServiceAccountQuota) {
		t.Fatalf("Test com conta de serviço sem espaço = %v", err)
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

func TestDriveDeleteFindsDuplicateAppFoldersAndFilesWithoutProperties(t *testing.T) {
	ctx := context.Background()
	f := newFakeDrive(t)
	d := f.drive(t, oauthCreds, "pasta-compartilhada")
	for _, id := range []string{"dir1", "dir2"} {
		f.files[id] = &fakeFile{ID: id, Name: "App", Mime: folderMIME, Parent: "pasta-compartilhada", Props: map[string]string{propApp: "app1"}}
	}
	n := "20260701T030000Z-auto.avpub"
	f.files["a"] = &fakeFile{ID: "a", Name: n, Mime: "application/gzip", Parent: "dir2", Data: []byte("x")}
	f.files["b"] = &fakeFile{ID: "b", Name: n, Mime: "application/gzip", Parent: "dir1", Props: map[string]string{propApp: "app1", propName: n}, Data: []byte("x")}

	if list, err := d.List(ctx, ""); err != nil || len(list) != 1 {
		t.Fatalf("lista = %+v %v", list, err)
	}
	if err := d.Delete(ctx, "app1", n); err != nil {
		t.Fatal(err)
	}
	if _, ok := f.files["a"]; ok {
		t.Fatal("cópia sem appProperties na segunda pasta deveria ter sido apagada")
	}
	if _, ok := f.files["b"]; ok {
		t.Fatal("cópia com appProperties deveria ter sido apagada")
	}
}

func TestDriveDeleteFallsBackToTrashWhenTheAccountCannotDelete(t *testing.T) {
	ctx := context.Background()
	f := newFakeDrive(t)
	d := f.drive(t, oauthCreds, "pasta-compartilhada")
	f.files["dir1"] = &fakeFile{ID: "dir1", Name: "App", Mime: folderMIME, Parent: "pasta-compartilhada", Props: map[string]string{propApp: "app1"}}
	n := "20260701T030000Z-auto.avpub"
	f.files["a"] = &fakeFile{ID: "a", Name: n, Mime: "application/gzip", Parent: "dir1", Props: map[string]string{propApp: "app1", propName: n}}
	f.noDelete = true
	f.files["b"] = &fakeFile{ID: "b", Name: "x", Mime: "application/gzip", Parent: "dir1"}
	defer func() {
		if len(f.trashed) != 2 {
			t.Fatalf("o segundo arquivo deveria ir direto à lixeira: %v", f.trashed)
		}
	}()
	if err := d.Delete(ctx, "app1", n); err != nil {
		t.Fatal(err)
	}
	if len(f.trashed) != 1 || f.trashed[0] != "a" {
		t.Fatalf("deveria ir para a lixeira: %v", f.trashed)
	}
	if err := d.deleteFile(ctx, "b"); err != nil || !d.top().trashOnly.Load() {
		t.Fatalf("depois da primeira negativa vai direto à lixeira: %v", err)
	}
	// arquivo que já não existe: não é erro
	if err := d.deleteFile(ctx, "inexistente"); err != nil {
		t.Fatalf("arquivo ausente = %v", err)
	}
}
