// Package secrets criptografa segredos em repouso com AES-256-GCM. A chave mestra da instalação (SECRET_KEY) não cifra nada
// diretamente no multi-tenant: cada tenant (e a plataforma) usa uma chave própria derivada dela por HKDF (Keyring).
package secrets

import (
	"context"
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"errors"
	"io"
)

// ErrForeignKey indica um valor cifrado com outra chave (de outro tenant, de outra instalação) ou adulterado.
var ErrForeignKey = errors.New("secrets: valor cifrado com outra chave ou adulterado")

// ErrNoScope indica uma chamada sem tenant nem escopo de plataforma no contexto.
var ErrNoScope = errors.New("secrets: contexto sem tenant")

// Sealer cifra e decifra segredos. O contexto diz de quem é o segredo (o tenant do contexto, ou a plataforma); as
// implementações de chave única o ignoram.
type Sealer interface {
	Seal(ctx context.Context, plain []byte) ([]byte, error)
	Open(ctx context.Context, sealed []byte) ([]byte, error)
}

// Box cifra e decifra valores com uma chave de 32 bytes. Implementa Sealer ignorando o contexto.
type Box struct {
	aead cipher.AEAD
}

// New cria um Box; a chave deve ter exatamente 32 bytes.
func New(key []byte) (*Box, error) {
	if len(key) != 32 {
		return nil, errors.New("secrets: a chave deve ter 32 bytes")
	}
	block, err := aes.NewCipher(key)
	if err != nil {
		return nil, err
	}
	aead, err := cipher.NewGCM(block)
	if err != nil {
		return nil, err
	}
	return &Box{aead: aead}, nil
}

// Seal devolve nonce || texto cifrado.
func (b *Box) Seal(_ context.Context, plain []byte) ([]byte, error) {
	nonce := make([]byte, b.aead.NonceSize())
	if _, err := io.ReadFull(rand.Reader, nonce); err != nil {
		return nil, err
	}
	return b.aead.Seal(nonce, nonce, plain, nil), nil
}

// Open reverte Seal e falha com ErrForeignKey se o valor foi adulterado ou é de outra chave.
func (b *Box) Open(_ context.Context, sealed []byte) ([]byte, error) {
	n := b.aead.NonceSize()
	if len(sealed) < n+b.aead.Overhead() {
		return nil, errors.New("secrets: valor cifrado inválido")
	}
	plain, err := b.aead.Open(nil, sealed[:n], sealed[n:], nil)
	if err != nil {
		return nil, ErrForeignKey
	}
	return plain, nil
}
