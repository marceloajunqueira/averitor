package branding

import (
	"bytes"
	"context"
	"errors"
	"testing"

	"github.com/craftero/craftero/internal/db/dbtest"
)

var pngHeader = append([]byte{0x89, 'P', 'N', 'G', '\r', '\n', 0x1a, '\n'}, bytes.Repeat([]byte{0}, 64)...)

func TestDefaultsAndSave(t *testing.T) {
	d := dbtest.Open(t)
	s := &Service{DB: d}
	ctx, org := context.Background(), dbtest.SeedOrg(t, d)
	v, err := s.Get(ctx, org)
	if err != nil || v.Name != "Craftero" || v.LogoURL != "" || v.PrimaryColor != "" {
		t.Fatalf("padrão = %+v %v", v, err)
	}
	v, err = s.Save(ctx, org, Brand{Name: "  Acme  ", PrimaryColor: "#7FD6C9", Welcome: "Bem-vinda!", Footer: "Dúvidas: TI"})
	if err != nil || v.Name != "Acme" || v.PrimaryColor != "#7fd6c9" || v.Welcome != "Bem-vinda!" {
		t.Fatalf("save = %+v %v", v, err)
	}
	if again, _ := s.Get(ctx, org); again.Name != "Acme" {
		t.Fatalf("get após save = %+v", again)
	}
	for name, b := range map[string]Brand{
		"nome longo":  {Name: string(bytes.Repeat([]byte("a"), 200))},
		"cor ruim":    {Name: "A", PrimaryColor: "vermelho"},
		"cor curta":   {Name: "A", PrimaryColor: "#fff"},
		"texto longo": {Name: "A", Welcome: string(bytes.Repeat([]byte("a"), 501))},
	} {
		if _, err := s.Save(ctx, org, b); !errors.Is(err, ErrInvalid) {
			t.Errorf("%s: err = %v", name, err)
		}
	}
	// a tela envia só a cor: o nome volta ao padrão em vez de a gravação ser recusada
	if v, err := s.Save(ctx, org, Brand{PrimaryColor: "#ffb4ab"}); err != nil || v.PrimaryColor != "#ffb4ab" || v.Name != "Craftero" {
		t.Fatalf("só a cor: %+v %v", v, err)
	}
	if _, err := s.Save(ctx, "outra-org", Brand{Name: "X"}); err == nil {
		// org inexistente viola a chave estrangeira: nada pode ser gravado em outra organização
		t.Fatal("gravar em organização inexistente deveria falhar")
	}
}

func TestLogoValidationAndVersionedURL(t *testing.T) {
	d := dbtest.Open(t)
	s := &Service{DB: d}
	ctx, org := context.Background(), dbtest.SeedOrg(t, d)
	for name, data := range map[string][]byte{
		"vazio": nil, "texto": []byte("oi"), "svg": []byte(`<svg xmlns="http://www.w3.org/2000/svg"><script>alert(1)</script></svg>`),
		"html": []byte("<html><script>alert(1)</script></html>"), "grande": append(append([]byte{}, pngHeader...), bytes.Repeat([]byte{1}, MaxLogoBytes)...),
	} {
		if _, err := s.SetLogo(ctx, org, data); !errors.Is(err, ErrInvalidLogo) {
			t.Errorf("%s: err = %v", name, err)
		}
	}
	v, err := s.SetLogo(ctx, org, pngHeader)
	if err != nil || v.LogoURL == "" {
		t.Fatalf("PNG = %+v %v", v, err)
	}
	first := v.LogoURL
	v2, _ := s.SetLogo(ctx, org, append(pngHeader, 1))
	if v2.LogoURL == first {
		t.Fatal("a versão da URL deve mudar quando o logotipo muda (atualiza o cache do navegador)")
	}
	data, ctype, _ := s.Logo(ctx, org)
	if ctype != "image/png" || len(data) != len(pngHeader)+1 {
		t.Fatalf("logo = %s %d", ctype, len(data))
	}
	_ = s.RemoveLogo(ctx, org)
	if data, _, _ := s.Logo(ctx, org); data != nil {
		t.Fatal("logotipo removido")
	}
}
