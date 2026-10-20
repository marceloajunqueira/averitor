package provisioning

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"errors"

	"github.com/averitor/averitor/internal/db"
	"github.com/averitor/averitor/internal/secrets"
	"github.com/averitor/averitor/internal/sshkeys"
)

// Tipos de chave de implantação de um app.
const (
	KeyRead  = "read"  // entregue ao destino de publicação
	KeyWrite = "write" // usada pelo ambiente de edição para o push
)

// Keys guarda os pares de chaves de cada app (parte privada criptografada).
type Keys struct {
	DB     *db.DB
	Sealer secrets.Sealer
}

// Ensure devolve o par da chave; cria e grava se ainda não existe (idempotente).
func (k *Keys) Ensure(ctx context.Context, appID, kind, comment string) (sshkeys.Pair, error) {
	if p, err := k.Get(ctx, appID, kind); err == nil {
		return p, nil
	} else if !errors.Is(err, sql.ErrNoRows) {
		return sshkeys.Pair{}, err
	}
	p, err := sshkeys.Generate(comment)
	if err != nil {
		return p, err
	}
	enc, err := k.Sealer.Seal(ctx, []byte(p.PrivatePEM))
	if err != nil {
		return p, err
	}
	_, err = k.DB.Write.ExecContext(ctx,
		`INSERT INTO app_keys (app_id, kind, public_key, private_enc, created_at) VALUES (?,?,?,?,?)
		 ON CONFLICT(app_id, kind) DO NOTHING`, appID, kind, p.Public, enc, db.Now())
	if err != nil {
		return p, err
	}
	return k.Get(ctx, appID, kind)
}

// Get lê o par; devolve sql.ErrNoRows se não existe.
func (k *Keys) Get(ctx context.Context, appID, kind string) (sshkeys.Pair, error) {
	var pub string
	var enc []byte
	err := k.DB.Read.QueryRowContext(ctx, `SELECT public_key, private_enc FROM app_keys WHERE app_id=? AND kind=?`, appID, kind).Scan(&pub, &enc)
	if err != nil {
		return sshkeys.Pair{}, err
	}
	priv, err := k.Sealer.Open(ctx, enc)
	if err != nil {
		return sshkeys.Pair{}, err
	}
	return sshkeys.Pair{PrivatePEM: string(priv), Public: pub}, nil
}

// HookSecret deriva o segredo do webhook de varredura de um app a partir da chave mestra.
func HookSecret(masterKey []byte, appID string) string {
	m := hmac.New(sha256.New, masterKey)
	m.Write([]byte("webhook:" + appID))
	return hex.EncodeToString(m.Sum(nil))
}
