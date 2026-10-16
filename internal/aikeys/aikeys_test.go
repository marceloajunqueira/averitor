package aikeys

import (
	"bytes"
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/averitor/averitor/internal/areas"
	"github.com/averitor/averitor/internal/db"
	"github.com/averitor/averitor/internal/db/dbtest"
	"github.com/averitor/averitor/internal/recipes"
	"github.com/averitor/averitor/internal/secrets"
)

type fakeValidator struct {
	calls int
	err   error
}

func (f *fakeValidator) Validate(context.Context, AI, string) error { f.calls++; return f.err }

func newSvc(t *testing.T, v Validator) (*Service, *db.DB, string) {
	t.Helper()
	d := dbtest.Open(t)
	org := dbtest.SeedOrg(t, d)
	sl, err := secrets.New(bytes.Repeat([]byte{3}, 32))
	if err != nil {
		t.Fatal(err)
	}
	return New(d, sl, v), d, org
}

func input(name, key string) Input {
	return Input{Name: name, AI: AI{BaseURL: "https://llm.acme.com/v1/", Model: "gpt-x", SupportsImages: true}, APIKey: key}
}

func TestCreateNormalizesValidatesAndNeverStoresPlainKey(t *testing.T) {
	val := &fakeValidator{}
	s, d, org := newSvc(t, val)
	ctx := context.Background()
	k, err := s.Create(ctx, org, input(" Principal ", "sk-segredo"))
	if err != nil {
		t.Fatal(err)
	}
	if k.Name != "Principal" || k.BaseURL != "https://llm.acme.com/v1" || k.ContextWindow != 128000 || !k.SupportsImages || val.calls != 1 {
		t.Fatalf("key = %+v calls=%d", k, val.calls)
	}
	ai, secret, err := s.Resolve(ctx, org, k.ID)
	if err != nil || secret != "sk-segredo" || ai.Model != "gpt-x" {
		t.Fatalf("resolve = %+v %q %v", ai, secret, err)
	}
	var stored []byte
	_ = d.Read.QueryRow(`SELECT api_key_enc FROM ai_keys WHERE id=?`, k.ID).Scan(&stored)
	if bytes.Contains(stored, []byte("sk-segredo")) {
		t.Fatal("a chave está em claro no banco")
	}
}

func TestCreateRejectsBadInputAndRefusedKey(t *testing.T) {
	s, _, org := newSvc(t, &fakeValidator{})
	ctx := context.Background()
	for name, in := range map[string]Input{
		"sem nome":  {AI: AI{BaseURL: "https://x.io"}, APIKey: "k"},
		"url ruim":  {Name: "a", AI: AI{BaseURL: "ftp://x"}, APIKey: "k"},
		"sem chave": {Name: "a", AI: AI{BaseURL: "https://x.io"}},
	} {
		if _, err := s.Create(ctx, org, in); !errors.Is(err, ErrInvalid) {
			t.Errorf("%s: err = %v", name, err)
		}
	}
	s2, _, org2 := newSvc(t, &fakeValidator{err: ErrKeyRejected})
	if _, err := s2.Create(ctx, org2, input("a", "ruim")); !errors.Is(err, ErrKeyRejected) {
		t.Fatalf("err = %v", err)
	}
	if list, _ := s2.List(ctx, org2); len(list) != 0 {
		t.Fatalf("nada deveria ter sido gravado: %+v", list)
	}
}

func TestUpdateKeepsSecretAndRevalidatesOnlyWhenNeeded(t *testing.T) {
	val := &fakeValidator{}
	s, _, org := newSvc(t, val)
	ctx := context.Background()
	k, _ := s.Create(ctx, org, input("a", "k1"))
	in := input("renomeada", "")
	if _, err := s.Update(ctx, org, k.ID, in); err != nil || val.calls != 1 {
		t.Fatalf("renomear não revalida: %v %d", err, val.calls)
	}
	if _, secret, _ := s.Resolve(ctx, org, k.ID); secret != "k1" {
		t.Fatalf("segredo = %q", secret)
	}
	in.Model = "outro"
	if _, err := s.Update(ctx, org, k.ID, in); err != nil || val.calls != 2 {
		t.Fatalf("trocar o modelo revalida: %v %d", err, val.calls)
	}
	in.APIKey = "k2"
	if _, err := s.Update(ctx, org, k.ID, in); err != nil || val.calls != 3 {
		t.Fatalf("trocar o segredo revalida: %v %d", err, val.calls)
	}
	if _, secret, _ := s.Resolve(ctx, org, k.ID); secret != "k2" {
		t.Fatalf("segredo = %q", secret)
	}
}

func TestNameIsUniqueAndDeleteBlockedWhileInUse(t *testing.T) {
	s, d, org := newSvc(t, &fakeValidator{})
	ctx := context.Background()
	k, _ := s.Create(ctx, org, input("a", "k"))
	if _, err := s.Create(ctx, org, input("a", "k")); !errors.Is(err, ErrNameUsed) {
		t.Fatalf("duplicada: %v", err)
	}
	conn := db.NewID()
	if _, err := d.Write.Exec(`INSERT INTO connections (id, org_id, kind, provider, name) VALUES (?, ?, 'repo', 'gitea', 'g')`, conn, org); err != nil {
		t.Fatal(err)
	}
	area, _ := areas.NewRepo(d).Create(ctx, org, "Financeiro")
	rec, ver, err := recipes.NewRepo(d).Create(ctx, org, "R", recipes.VersionSpec{RepoConnectionID: conn, PublisherConnectionID: conn})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := d.Write.Exec(`INSERT INTO apps (id, org_id, area_id, recipe_id, recipe_version_id, name, created_at, ai_key_id) VALUES ('app1',?,?,?,?,'x',?,?)`,
		org, area.ID, rec.ID, ver.ID, db.Now(), k.ID); err != nil {
		t.Fatal(err)
	}
	if got, _ := s.Get(ctx, org, k.ID); got.Apps != 1 {
		t.Fatalf("apps = %d", got.Apps)
	}
	if err := s.Delete(ctx, org, k.ID); !errors.Is(err, ErrInUse) {
		t.Fatalf("em uso: %v", err)
	}
	if probes, err := s.InUse(ctx); err != nil || len(probes) != 1 || probes[0].Secret != "k" {
		t.Fatalf("InUse = %+v %v", probes, err)
	}
	_, _ = d.Write.Exec(`DELETE FROM apps`)
	if err := s.Delete(ctx, org, k.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Get(ctx, org, k.ID); !errors.Is(err, ErrNotFound) {
		t.Fatalf("após excluir: %v", err)
	}
}

func TestHTTPValidator(t *testing.T) {
	var lastAuth string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		lastAuth = r.Header.Get("Authorization")
		switch {
		case r.URL.Path == "/v1/models" && lastAuth == "Bearer boa":
			w.WriteHeader(200)
		case r.URL.Path == "/v1/models":
			w.WriteHeader(401)
		default:
			w.WriteHeader(404)
		}
	}))
	defer srv.Close()
	v := HTTPValidator{}
	ctx := context.Background()
	if err := v.Validate(ctx, AI{BaseURL: srv.URL + "/v1"}, "boa"); err != nil || lastAuth != "Bearer boa" {
		t.Fatalf("chave boa: %v", err)
	}
	if err := v.Validate(ctx, AI{BaseURL: srv.URL + "/v1"}, "ruim"); !errors.Is(err, ErrKeyRejected) {
		t.Fatalf("chave ruim: %v", err)
	}
	if err := v.Validate(ctx, AI{BaseURL: "http://127.0.0.1:1/v1"}, "x"); !errors.Is(err, ErrUnreachable) {
		t.Fatalf("inalcançável: %v", err)
	}
}

func TestHTTPValidatorFallsBackToCompletion(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/chat/completions" && r.Method == http.MethodPost {
			w.WriteHeader(200)
			return
		}
		w.WriteHeader(404)
	}))
	defer srv.Close()
	if err := (HTTPValidator{}).Validate(context.Background(), AI{BaseURL: srv.URL, Model: "m"}, "k"); err != nil {
		t.Fatal(err)
	}
}

func TestAzureAddressesAreRecognizedAndGetTheV1Path(t *testing.T) {
	for in, want := range map[string]bool{
		"https://meu-recurso.openai.azure.com":             true,
		"https://meu-recurso.cognitiveservices.azure.com/": true,
		"https://meu-hub.services.ai.azure.com":            true,
		"https://api.openai.com/v1":                        false,
		"https://llm.acme.com":                             false,
		"https://openai.azure.com.evil.com":                false,
	} {
		if IsAzure(in) != want {
			t.Errorf("IsAzure(%q) esperava %v", in, want)
		}
	}
	for in, want := range map[string]string{
		"https://r.openai.azure.com":            "https://r.openai.azure.com/openai/v1",
		"https://r.openai.azure.com/":           "https://r.openai.azure.com/openai/v1",
		"https://r.openai.azure.com/openai":     "https://r.openai.azure.com/openai/v1",
		"https://r.openai.azure.com/openai/v1/": "https://r.openai.azure.com/openai/v1",
	} {
		if got := AzureV1URL(in); got != want {
			t.Errorf("AzureV1URL(%q) = %q, esperava %q", in, got, want)
		}
	}
}

func TestAzureKeysAreCheckedOnTheV1PathWithTheApiKeyHeader(t *testing.T) {
	var path, apiKey string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		path, apiKey = r.URL.Path, r.Header.Get("api-key")
		if apiKey != "boa" {
			w.WriteHeader(401)
			return
		}
		w.WriteHeader(200)
	}))
	defer srv.Close()
	v := HTTPValidator{AssumeAzure: true}
	// o cadastro guarda só o endereço do recurso, sem /openai/v1
	if err := v.Validate(context.Background(), AI{BaseURL: srv.URL}, "boa"); err != nil || path != "/openai/v1/models" || apiKey != "boa" {
		t.Fatalf("chave boa: %v (caminho %q, api-key %q)", err, path, apiKey)
	}
	if err := v.Validate(context.Background(), AI{BaseURL: srv.URL}, "ruim"); !errors.Is(err, ErrKeyRejected) {
		t.Fatalf("chave ruim: %v", err)
	}
}

func TestPricesAndPromptCachePersistAndRejectNegatives(t *testing.T) {
	s, _, org := newSvc(t, &fakeValidator{})
	ctx := context.Background()
	in := input("Precos", "sk-1")
	in.InputPrice, in.OutputPrice, in.CacheReadsPrice, in.CacheWritesPrice, in.SupportsPromptCache = 3, 15, 0.3, 3.75, true
	k, err := s.Create(ctx, org, in)
	if err != nil {
		t.Fatal(err)
	}
	if k.InputPrice != 3 || k.OutputPrice != 15 || k.CacheReadsPrice != 0.3 || k.CacheWritesPrice != 3.75 || !k.SupportsPromptCache {
		t.Fatalf("preços não gravados: %+v", k)
	}
	in.OutputPrice, in.SupportsPromptCache = 20, false
	in.APIKey = ""
	if k, err = s.Update(ctx, org, k.ID, in); err != nil || k.OutputPrice != 20 || k.SupportsPromptCache {
		t.Fatalf("alteração: %+v %v", k, err)
	}
	ai, _, err := s.Resolve(ctx, org, k.ID)
	if err != nil || ai.InputPrice != 3 || ai.OutputPrice != 20 {
		t.Fatalf("Resolve deve trazer os preços: %+v %v", ai, err)
	}
	bad := input("Negativo", "sk-2")
	bad.InputPrice = -1
	if _, err := s.Create(ctx, org, bad); !errors.Is(err, ErrInvalid) {
		t.Fatalf("preço negativo deveria ser inválido: %v", err)
	}
}

func TestKindClassifiesTheEndpoint(t *testing.T) {
	for url, want := range map[string]string{
		"https://api.openai.com/v1":                 KindOpenAI,
		"http://localhost:11434/v1":                 KindOpenAI,
		"https://llm.interno.com/v1":                KindOpenAI,
		"https://acme.openai.azure.com":             KindAzure,
		"https://acme.cognitiveservices.azure.com/": KindAzure,
		"https://ACME.Services.AI.Azure.com/models": KindFoundry,
		"https://acme.services.ai.azure.com":        KindFoundry,
		"https://openai.azure.com.evil.example/v1":  KindOpenAI,
		"::não é url":                               KindOpenAI,
	} {
		if got := Kind(url); got != want {
			t.Errorf("Kind(%q) = %q, esperava %q", url, got, want)
		}
	}
	for _, url := range []string{"https://acme.openai.azure.com", "https://acme.services.ai.azure.com", "https://x.cognitiveservices.azure.com"} {
		if !IsAzure(url) {
			t.Errorf("IsAzure(%q) deveria continuar verdadeiro", url)
		}
	}
}

func TestKeysLinkedToAreas(t *testing.T) {
	s, d, org := newSvc(t, &fakeValidator{})
	ctx := context.Background()
	ar := areas.NewRepo(d)
	fin, _ := ar.Create(ctx, org, "Financeiro")
	mkt, _ := ar.Create(ctx, org, "Marketing")

	in := input("a", "k1")
	in.AreaIDs = []string{fin.ID}
	a, err := s.Create(ctx, org, in)
	if err != nil || len(a.AreaIDs) != 1 || a.AreaIDs[0] != fin.ID {
		t.Fatalf("create = %+v %v", a, err)
	}
	b, _ := s.Create(ctx, org, input("b", "k2")) // sem áreas: só o admin usa
	if len(b.AreaIDs) != 0 || b.AreaIDs == nil {
		t.Fatalf("sem áreas deve ser lista vazia: %#v", b.AreaIDs)
	}

	list, err := s.ListForAreas(ctx, org, []string{fin.ID})
	if err != nil || len(list) != 1 || list[0].ID != a.ID {
		t.Fatalf("ListForAreas(fin) = %+v %v", list, err)
	}
	if list, _ := s.ListForAreas(ctx, org, []string{mkt.ID}); len(list) != 0 {
		t.Fatalf("ListForAreas(mkt) = %+v", list)
	}
	if ok, _ := s.UsableInArea(ctx, a.ID, fin.ID); !ok {
		t.Fatal("a chave deve servir à área ligada")
	}
	if ok, _ := s.UsableInArea(ctx, b.ID, fin.ID); ok {
		t.Fatal("chave sem áreas não serve a nenhuma")
	}

	up := input("a", "")
	up.AreaIDs = []string{fin.ID, mkt.ID}
	if k, err := s.Update(ctx, org, a.ID, up); err != nil || len(k.AreaIDs) != 2 {
		t.Fatalf("update = %+v %v", k, err)
	}
	keep := input("a", "")
	if k, err := s.Update(ctx, org, a.ID, keep); err != nil || len(k.AreaIDs) != 2 {
		t.Fatalf("sem areaIds mantém as áreas: %+v %v", k, err)
	}
	clear := input("a", "")
	clear.AreaIDs = []string{}
	if k, err := s.Update(ctx, org, a.ID, clear); err != nil || len(k.AreaIDs) != 0 {
		t.Fatalf("lista vazia tira as áreas: %+v %v", k, err)
	}
	bad := input("a", "")
	bad.AreaIDs = []string{"nao-existe"}
	if _, err := s.Update(ctx, org, a.ID, bad); !errors.Is(err, ErrInvalid) {
		t.Fatalf("área inexistente: %v", err)
	}
}
