package publications

import (
	"strings"
	"testing"
)

func TestMaskerHidesKnownSecretsAndCommonFormats(t *testing.T) {
	m := NewMasker([]string{"s3gr3d0-longo", "s3gr3d0", "abc", "", "s3gr3d0-longo"})
	in := strings.Join([]string{
		"API_TOKEN=s3gr3d0-longo",
		"usando s3gr3d0 no build",
		"abc continua visível por ser curto",
		"curl -H 'Authorization: Bearer eyJhbGciOi.payload.sig' https://x",
		"git clone https://user:p4ss@host/repo.git",
		"chave AKIAABCDEFGHIJKLMNOP e ghp_" + strings.Repeat("a", 36),
		"-----BEGIN OPENSSH PRIVATE KEY-----\nMIIB\n-----END OPENSSH PRIVATE KEY-----",
	}, "\n")
	out := m.Mask(in)
	for _, leaked := range []string{"s3gr3d0", "eyJhbGciOi", "p4ss", "AKIAABCDEFGHIJKLMNOP", strings.Repeat("a", 36), "MIIB"} {
		if strings.Contains(out, leaked) {
			t.Fatalf("%q vazou: %s", leaked, out)
		}
	}
	if !strings.Contains(out, "abc continua visível") || !strings.Contains(out, "API_TOKEN=***") || !strings.Contains(out, "Authorization: Bearer ***") ||
		!strings.Contains(out, "://user:***@host") {
		t.Fatalf("o texto comum deve ser preservado: %s", out)
	}
}

func TestMaskerEmptyInput(t *testing.T) {
	if got := NewMasker(nil).Mask(""); got != "" {
		t.Fatalf("got %q", got)
	}
}

func TestMaskHidesAPrivateKeyPrintedAsBase64(t *testing.T) {
	got := NewMasker(nil).Mask("echo 'LS0tLS1CRUdJTiBPUEVOU1NIIFBSSVZBVEUgS0VZLS0tLS0KYjNCbGJu' | base64 -d")
	if strings.Contains(got, "LS0tLS1CRUdJTi") || !strings.Contains(got, "| base64 -d") {
		t.Fatalf("mask = %s", got)
	}
}
