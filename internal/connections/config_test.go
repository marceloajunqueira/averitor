package connections

import (
	"context"
	"encoding/json"
	"errors"
	"testing"
)

func cfgOf(t *testing.T, c *Connection) map[string]any {
	t.Helper()
	var m map[string]any
	if err := json.Unmarshal(c.Config, &m); err != nil {
		t.Fatal(err)
	}
	return m
}

func TestPublisherDomainSuffixIsNormalizedAndValidated(t *testing.T) {
	s, org, _ := newSvc(t, nil)
	ctx := context.Background()
	c, err := s.Create(ctx, org, Input{Kind: KindPublisher, Provider: "coolify", Name: "c", Config: json.RawMessage(`{"baseUrl":"https://c","domainSuffix":" .Apps.Acme.com. "}`)})
	if err != nil {
		t.Fatal(err)
	}
	if got := cfgOf(t, c)["domainSuffix"]; got != "apps.acme.com" {
		t.Fatalf("sufixo = %v", got)
	}
	var fe *FieldError
	_, err = s.Update(ctx, org, c.ID, Input{Config: json.RawMessage(`{"domainSuffix":"apps..acme"}`)})
	if !errors.As(err, &fe) || fe.Field != "domainSuffix" || !errors.Is(err, ErrInvalid) {
		t.Fatalf("sufixo inválido: %v", err)
	}
}

func TestPublisherDomainSuffixWithLeadingHyphen(t *testing.T) {
	s, org, _ := newSvc(t, nil)
	ctx := context.Background()
	c, err := s.Create(ctx, org, Input{Kind: KindPublisher, Provider: "coolify", Name: "c", Config: json.RawMessage(`{"baseUrl":"https://c","domainSuffix":" -Instancia.Acme.com "}`)})
	if err != nil {
		t.Fatal(err)
	}
	if got := cfgOf(t, c)["domainSuffix"]; got != "-instancia.acme.com" {
		t.Fatalf("sufixo = %v", got)
	}
	for _, bad := range []string{"-", "--instancia.acme.com", "-instancia-.acme.com", "-.acme.com"} {
		var fe *FieldError
		_, err := s.Update(ctx, org, c.ID, Input{Config: json.RawMessage(`{"domainSuffix":"` + bad + `"}`)})
		if !errors.As(err, &fe) || fe.Field != "domainSuffix" {
			t.Errorf("%q deveria ser recusado: %v", bad, err)
		}
	}
}

func TestIdentityConfigIsValidatedAndDomainsNormalized(t *testing.T) {
	s, org, _ := newSvc(t, nil)
	ctx := context.Background()
	var fe *FieldError
	for field, cfg := range map[string]string{
		"issuer":              `{"issuer":"gitea","clientId":"x"}`,
		"clientId":            `{"issuer":"https://id.acme.com"}`,
		"allowedEmailDomains": `{"issuer":"https://id.acme.com","clientId":"x","allowedEmailDomains":["sem ponto"]}`,
	} {
		_, err := s.Create(ctx, org, Input{Kind: KindIdentity, Provider: "oidc", Name: field, Config: json.RawMessage(cfg)})
		if !errors.As(err, &fe) || fe.Field != field {
			t.Errorf("%s: err = %v", field, err)
		}
	}
	c, err := s.Create(ctx, org, Input{Kind: KindIdentity, Provider: "oidc", Name: "ok", Credentials: "segredo",
		Config: json.RawMessage(`{"issuer":"https://id.acme.com/","clientId":"x","allowedEmailDomains":["@ACME.com"," ","filial.acme.com"]}`)})
	if err != nil {
		t.Fatal(err)
	}
	doms, _ := cfgOf(t, c)["allowedEmailDomains"].([]any)
	if len(doms) != 2 || doms[0] != "acme.com" || doms[1] != "filial.acme.com" {
		t.Fatalf("domínios = %v", doms)
	}
}

func TestGitHubAppConfigIsValidated(t *testing.T) {
	s, org, _ := newSvc(t, nil)
	ctx := context.Background()
	var fe *FieldError
	for field, cfg := range map[string]string{
		"appId":          `{"authMode":"app","org":"acme"}`,
		"installationId": `{"authMode":"app","appId":"12","installationId":"x","org":"acme"}`,
		"ownerType":      `{"authMode":"app","appId":"12","org":"acme","ownerType":"user"}`,
	} {
		_, err := s.Create(ctx, org, Input{Kind: KindRepo, Provider: "github", Name: field, Config: json.RawMessage(cfg)})
		if !errors.As(err, &fe) || fe.Field != field {
			t.Errorf("%s: err = %v", field, err)
		}
	}
	if _, err := s.Create(ctx, org, Input{Kind: KindRepo, Provider: "github", Name: "app", Config: json.RawMessage(`{"authMode":"app","appId":"12","org":"acme"}`)}); err != nil {
		t.Fatal(err)
	}
	// token pessoal continua valendo sem authMode
	if _, err := s.Create(ctx, org, Input{Kind: KindRepo, Provider: "github", Name: "pat", Config: json.RawMessage(`{"org":"acme"}`), Credentials: "ghp_x"}); err != nil {
		t.Fatal(err)
	}
}

func TestLastIdentityCannotBeDeleted(t *testing.T) {
	s, org, _ := newSvc(t, nil)
	ctx := context.Background()
	mk := func(name string) *Connection {
		c, err := s.Create(ctx, org, Input{Kind: KindIdentity, Provider: "oidc", Name: name, Config: json.RawMessage(`{"issuer":"https://id.acme.com","clientId":"x"}`)})
		if err != nil {
			t.Fatal(err)
		}
		return c
	}
	a, b := mk("a"), mk("b")
	if err := s.Delete(ctx, org, a.ID); err != nil {
		t.Fatal(err)
	}
	if err := s.Delete(ctx, org, b.ID); !errors.Is(err, ErrLastIdentity) {
		t.Fatalf("último login: %v", err)
	}
}

func TestPublisherDomainSchemeIsNormalizedAndValidated(t *testing.T) {
	s, org, _ := newSvc(t, nil)
	ctx := context.Background()
	for in, want := range map[string]string{"https://": "https", " HTTP: ": "http", "": "", "wss": "wss"} {
		c, err := s.Create(ctx, org, Input{Kind: KindPublisher, Provider: "coolify", Name: "c" + in,
			Config: json.RawMessage(`{"baseUrl":"http://coolify:8080","domainSuffix":"apps.acme.com","domainScheme":"` + in + `"}`)})
		if err != nil {
			t.Fatalf("%q: %v", in, err)
		}
		if got, _ := cfgOf(t, c)["domainScheme"].(string); got != want {
			t.Errorf("%q virou %q, esperava %q", in, got, want)
		}
	}
	_, err := s.Create(ctx, org, Input{Kind: KindPublisher, Provider: "coolify", Name: "ruim",
		Config: json.RawMessage(`{"baseUrl":"http://c","domainSuffix":"apps.acme.com","domainScheme":"ht tp"}`)})
	var fe *FieldError
	if !errors.As(err, &fe) || fe.Field != "domainScheme" {
		t.Fatalf("esquema inválido: %v", err)
	}
}

func TestCloudflareAccessKeepsTheDomainsForOpenDomainApps(t *testing.T) {
	s, org, _ := newSvc(t, nil)
	ctx := context.Background()
	acct := `"accountId":"0123456789abcdef0123456789abcdef"`
	var fe *FieldError
	if _, err := s.Create(ctx, org, Input{Kind: KindAccess, Provider: "cloudflare", Name: "ruim", Credentials: "t",
		Config: json.RawMessage(`{` + acct + `,"allowedEmailDomains":["sem ponto"]}`)}); !errors.As(err, &fe) || fe.Field != "allowedEmailDomains" {
		t.Fatalf("domínio inválido: %v", err)
	}
	c, err := s.Create(ctx, org, Input{Kind: KindAccess, Provider: "cloudflare", Name: "cf", Credentials: "t",
		Config: json.RawMessage(`{` + acct + `,"allowedEmailDomains":["@ACME.com"," ","filial.acme.com"]}`)})
	if err != nil {
		t.Fatal(err)
	}
	if doms, _ := cfgOf(t, c)["allowedEmailDomains"].([]any); len(doms) != 2 || doms[0] != "acme.com" || doms[1] != "filial.acme.com" {
		t.Fatalf("domínios = %v", doms)
	}
	// sem domínios, a integração segue válida e a lista fica vazia (a opção "Aberto para o domínio" não aparece)
	c2, err := s.Create(ctx, org, Input{Kind: KindAccess, Provider: "cloudflare", Name: "cf2", Credentials: "t", Config: json.RawMessage(`{` + acct + `}`)})
	if err != nil {
		t.Fatal(err)
	}
	if doms, _ := cfgOf(t, c2)["allowedEmailDomains"].([]any); len(doms) != 0 {
		t.Fatalf("sem domínios = %v", doms)
	}
}

func TestBackupConnectionAcceptsOnlyGoogleDriveAndAValidFolder(t *testing.T) {
	s, org, _ := newSvc(t, nil)
	ctx := context.Background()
	if _, err := s.Create(ctx, org, Input{Kind: KindBackup, Provider: "ftp", Name: "x"}); !errors.Is(err, ErrInvalid) {
		t.Fatalf("provedor desconhecido: %v", err)
	}
	var fe *FieldError
	if _, err := s.Create(ctx, org, Input{Kind: KindBackup, Provider: "gdrive", Name: "ruim", Credentials: "{}", Config: json.RawMessage(`{"folderId":"../x"}`)}); !errors.As(err, &fe) || fe.Field != "folderId" {
		t.Fatalf("pasta inválida: %v", err)
	}
	c, err := s.Create(ctx, org, Input{Kind: KindBackup, Provider: "gdrive", Name: "drive", Credentials: "{}", Config: json.RawMessage(`{"folderId":" 1AbC_dEf-GhIjKlMnOp "}`)})
	if err != nil {
		t.Fatal(err)
	}
	if cfgOf(t, c)["folderId"] != "1AbC_dEf-GhIjKlMnOp" {
		t.Fatalf("config = %s", c.Config)
	}
	if _, err := s.Create(ctx, org, Input{Kind: KindBackup, Provider: "gdrive", Name: "raiz", Credentials: "{}"}); err != nil {
		t.Fatalf("a pasta é opcional: %v", err)
	}
}

func TestS3BackupConnectionValidatesTheBucketEndpointAndKey(t *testing.T) {
	s, org, _ := newSvc(t, nil)
	ctx := context.Background()
	mk := func(name, cfg string) (*Connection, error) {
		return s.Create(ctx, org, Input{Kind: KindBackup, Provider: "s3", Name: name, Credentials: "segredo", Config: json.RawMessage(cfg)})
	}
	for field, cfg := range map[string]string{
		"bucket":      `{"bucket":"Ruim_Bucket","accessKeyId":"AKIA1234","region":"us-east-1"}`,
		"endpoint":    `{"bucket":"meu-bucket","accessKeyId":"AKIA1234","endpoint":"ftp://x"}`,
		"region":      `{"bucket":"meu-bucket","accessKeyId":"AKIA1234"}`, // AWS: a região é obrigatória
		"prefix":      `{"bucket":"meu-bucket","accessKeyId":"AKIA1234","region":"us-east-1","prefix":"a b"}`,
		"accessKeyId": `{"bucket":"meu-bucket","region":"us-east-1"}`,
	} {
		var fe *FieldError
		if _, err := mk("ruim-"+field, cfg); !errors.As(err, &fe) || fe.Field != field {
			t.Fatalf("%s: err = %v", field, err)
		}
	}
	c, err := mk("b2", `{"bucket":" Meu-Bucket ","accessKeyId":"K0041234","endpoint":"https://s3.us-west-004.backblazeb2.com/","prefix":"/averitor/prod/"}`)
	if err != nil {
		t.Fatal(err)
	}
	cfg := cfgOf(t, c)
	if cfg["bucket"] != "meu-bucket" || cfg["endpoint"] != "https://s3.us-west-004.backblazeb2.com" || cfg["prefix"] != "averitor/prod" {
		t.Fatalf("config = %v", cfg)
	}
	if _, err := mk("aws", `{"bucket":"meu-bucket","accessKeyId":"AKIA1234","region":"sa-east-1"}`); err != nil {
		t.Fatalf("AWS com região: %v", err)
	}
}
