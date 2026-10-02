package secrets

import (
	"bytes"
	"testing"
)

func TestSealOpenRoundTrip(t *testing.T) {
	s, err := New(bytes.Repeat([]byte{7}, 32))
	if err != nil {
		t.Fatal(err)
	}
	sealed, err := s.Seal([]byte("sk-segredo"))
	if err != nil {
		t.Fatal(err)
	}
	if bytes.Contains(sealed, []byte("sk-segredo")) {
		t.Fatal("o texto claro não pode aparecer no valor cifrado")
	}
	plain, err := s.Open(sealed)
	if err != nil || string(plain) != "sk-segredo" {
		t.Fatalf("Open = %q, %v", plain, err)
	}
}

func TestSealUsesFreshNonce(t *testing.T) {
	s, _ := New(bytes.Repeat([]byte{1}, 32))
	a, _ := s.Seal([]byte("x"))
	b, _ := s.Seal([]byte("x"))
	if bytes.Equal(a, b) {
		t.Fatal("dois Seal do mesmo valor devem diferir")
	}
}

func TestOpenRejectsTamperedAndWrongKey(t *testing.T) {
	s, _ := New(bytes.Repeat([]byte{2}, 32))
	sealed, _ := s.Seal([]byte("valor"))
	sealed[len(sealed)-1] ^= 0xff
	if _, err := s.Open(sealed); err == nil {
		t.Fatal("valor adulterado deve falhar")
	}
	other, _ := New(bytes.Repeat([]byte{3}, 32))
	good, _ := s.Seal([]byte("valor"))
	if _, err := other.Open(good); err == nil {
		t.Fatal("chave errada deve falhar")
	}
	if _, err := s.Open([]byte("curto")); err == nil {
		t.Fatal("valor curto deve falhar")
	}
}

func TestNewRejectsBadKeySize(t *testing.T) {
	if _, err := New(make([]byte, 16)); err == nil {
		t.Fatal("esperava erro para chave de 16 bytes")
	}
}
