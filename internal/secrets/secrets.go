// Package secrets criptografa segredos em repouso com AES-256-GCM.
package secrets

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"errors"
	"io"
)

// Sealer cifra e decifra valores com uma chave mestra de 32 bytes.
type Sealer struct {
	aead cipher.AEAD
}

// New cria um Sealer; a chave deve ter exatamente 32 bytes.
func New(key []byte) (*Sealer, error) {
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
	return &Sealer{aead: aead}, nil
}

// Seal devolve nonce || texto cifrado.
func (s *Sealer) Seal(plain []byte) ([]byte, error) {
	nonce := make([]byte, s.aead.NonceSize())
	if _, err := io.ReadFull(rand.Reader, nonce); err != nil {
		return nil, err
	}
	return s.aead.Seal(nonce, nonce, plain, nil), nil
}

// Open reverte Seal e falha se o valor foi adulterado.
func (s *Sealer) Open(sealed []byte) ([]byte, error) {
	n := s.aead.NonceSize()
	if len(sealed) < n+s.aead.Overhead() {
		return nil, errors.New("secrets: valor cifrado inválido")
	}
	return s.aead.Open(nil, sealed[:n], sealed[n:], nil)
}
