package appenv

import (
	"reflect"
	"testing"
)

func TestParseComposeFindsReferencesAndEnvironmentEntries(t *testing.T) {
	raw := `
# ${COMENTARIO} não conta
services:
  app:
    build: .
    image: ${REGISTRY:-docker.io}/app:${TAG}
    expose:
      - "8501"
    environment:
      API_URL: ${API_URL}
      API_TOKEN: ${API_TOKEN:?informe o token}
      EMPTY_MAP:
      LITERAL: "valor-fixo"
      ESCAPADO: "preço $$5 e $${NAO_E_VARIAVEL}"
      COMPOSTO: "${DB_USER}:${DB_PASSWORD}@host/$DB_NAME"
      COOLIFY_FQDN: ${COOLIFY_FQDN}
      SERVICE_URL_APP: ${SERVICE_URL_APP}
    labels:
      - "x=${LABEL_VAR}"
  worker:
    environment:
      - SMTP_PASSWORD
      - FIXO=1
      - LOG_LEVEL=${LOG_LEVEL:-info}
      - "1INVALIDO"
`
	got, err := ParseCompose([]byte(raw))
	if err != nil {
		t.Fatal(err)
	}
	type item struct {
		Required, Secret bool
	}
	have := map[string]item{}
	for _, d := range got {
		have[d.Name] = item{d.Required, d.Secret}
	}
	want := map[string]item{
		"REGISTRY": {}, "TAG": {}, "API_URL": {}, "API_TOKEN": {true, true}, "EMPTY_MAP": {},
		"DB_USER": {}, "DB_PASSWORD": {false, true}, "DB_NAME": {}, "LABEL_VAR": {},
		"SMTP_PASSWORD": {false, true}, "LOG_LEVEL": {},
	}
	if !reflect.DeepEqual(have, want) {
		t.Fatalf("variáveis = %v\nesperado = %v", have, want)
	}
	for i := 1; i < len(got); i++ {
		if got[i-1].Name > got[i].Name {
			t.Fatal("o resultado deve vir ordenado por nome")
		}
	}
}

func TestParseComposeRejectsInvalidYAML(t *testing.T) {
	if _, err := ParseCompose([]byte("services: [\n  - : :")); err == nil {
		t.Fatal("YAML inválido deve falhar")
	}
	if got, err := ParseCompose([]byte("services:\n  app:\n    image: nginx\n")); err != nil || len(got) != 0 {
		t.Fatalf("sem variáveis: %v %v", got, err)
	}
}

func TestInferSecretAndNamePattern(t *testing.T) {
	for _, n := range []string{"API_KEY", "db_password", "GITHUB_TOKEN", "CLIENT_SECRET", "PRIVATE_URL"} {
		if !InferSecret(n) {
			t.Fatalf("%s deveria ser segredo", n)
		}
	}
	for _, n := range []string{"API_URL", "LOG_LEVEL", "PORT"} {
		if InferSecret(n) {
			t.Fatalf("%s não deveria ser segredo", n)
		}
	}
	for n, ok := range map[string]bool{"A": true, "_x1": true, "1A": false, "A-B": false, "": false, "ÁB": false} {
		if NamePattern.MatchString(n) != ok {
			t.Fatalf("NamePattern(%q) = %v", n, !ok)
		}
	}
	long := make([]byte, 129)
	for i := range long {
		long[i] = 'A'
	}
	if NamePattern.MatchString(string(long)) || !NamePattern.MatchString(string(long[:128])) {
		t.Fatal("limite de 128 caracteres")
	}
}
