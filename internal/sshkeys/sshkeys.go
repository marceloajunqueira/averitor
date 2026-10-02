// Package sshkeys gera pares de chaves ed25519 no formato OpenSSH para as chaves de implantação.
package sshkeys

import (
	"crypto/ed25519"
	"crypto/rand"
	"encoding/pem"
	"strings"

	"golang.org/x/crypto/ssh"
)

// Pair é uma chave privada (PEM OpenSSH) e a pública (linha authorized_keys).
type Pair struct {
	PrivatePEM string
	Public     string
}

// Generate cria um par novo; comment identifica a chave (por exemplo, craftero-app-nome).
func Generate(comment string) (Pair, error) {
	pub, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		return Pair{}, err
	}
	block, err := ssh.MarshalPrivateKey(priv, comment)
	if err != nil {
		return Pair{}, err
	}
	sshPub, err := ssh.NewPublicKey(pub)
	if err != nil {
		return Pair{}, err
	}
	line := strings.TrimSpace(string(ssh.MarshalAuthorizedKey(sshPub)))
	if comment != "" {
		line += " " + comment
	}
	return Pair{PrivatePEM: string(pem.EncodeToMemory(block)), Public: line}, nil
}
