// Package gittokens guarda o token OAuth que cada pessoa recebe ao entrar pelo Gitea e o renova. O ambiente de edição o
// usa no git por HTTPS, de modo que o envio de alterações é feito pela própria pessoa e não por uma chave do app.
package gittokens

import (
	"context"
	"database/sql"
	"errors"
	"sync"
	"time"

	"golang.org/x/oauth2"

	"github.com/averitor/averitor/internal/auth"
	"github.com/averitor/averitor/internal/db"
	"github.com/averitor/averitor/internal/secrets"
)

// renewBefore é a antecedência com que o token é renovado antes de vencer.
const renewBefore = 5 * time.Minute

// Store grava e entrega os tokens por pessoa.
type Store struct {
	DB     *db.DB
	Sealer secrets.Sealer
	Logins auth.Logins
	Conns  auth.ConnectionSource
	Now    func() time.Time

	mu sync.Mutex // serializa a renovação: o refresh token do Gitea é de uso único
}

func (s *Store) now() time.Time {
	if s.Now != nil {
		return s.Now()
	}
	return time.Now()
}

// Enabled diz se algum login da organização guarda o token da pessoa para o git.
func (s *Store) Enabled(ctx context.Context, orgID string) bool {
	return s.Conns != nil && auth.GitAccessEnabled(ctx, s.Conns, orgID)
}

// Save guarda (ou troca) o token da pessoa; connectionID é o login que o emitiu.
func (s *Store) Save(ctx context.Context, _, userID, connectionID string, tok *oauth2.Token) error {
	if tok == nil || tok.AccessToken == "" {
		return nil
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.put(ctx, userID, connectionID, tok, "")
}

func (s *Store) put(ctx context.Context, userID, connectionID string, tok *oauth2.Token, keepRefresh string) error {
	access, err := s.Sealer.Seal(ctx, []byte(tok.AccessToken))
	if err != nil {
		return err
	}
	refresh := tok.RefreshToken
	if refresh == "" {
		refresh = keepRefresh
	}
	var refreshEnc []byte
	if refresh != "" {
		if refreshEnc, err = s.Sealer.Seal(ctx, []byte(refresh)); err != nil {
			return err
		}
	}
	var exp any
	if !tok.Expiry.IsZero() {
		exp = tok.Expiry.UTC().Format(time.RFC3339Nano)
	}
	_, err = s.DB.Write.ExecContext(ctx, `INSERT INTO user_git_tokens (user_id, connection_id, access_enc, refresh_enc, expires_at, updated_at)
		VALUES (?,?,?,?,?,?)
		ON CONFLICT(user_id) DO UPDATE SET connection_id=excluded.connection_id, access_enc=excluded.access_enc,
		  refresh_enc=excluded.refresh_enc, expires_at=excluded.expires_at, updated_at=excluded.updated_at`,
		userID, connectionID, access, refreshEnc, exp, db.Now())
	return err
}

// Delete esquece o token da pessoa.
func (s *Store) Delete(ctx context.Context, userID string) error {
	_, err := s.DB.Write.ExecContext(ctx, `DELETE FROM user_git_tokens WHERE user_id = ?`, userID)
	return err
}

type row struct {
	connID  string
	access  string
	refresh string
	expires time.Time
}

func (s *Store) load(ctx context.Context, userID string) (*row, error) {
	var connID, exp sql.NullString
	var accessEnc, refreshEnc []byte
	err := s.DB.Read.QueryRowContext(ctx, `SELECT connection_id, access_enc, refresh_enc, expires_at FROM user_git_tokens WHERE user_id = ?`, userID).
		Scan(&connID, &accessEnc, &refreshEnc, &exp)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	access, err := s.Sealer.Open(ctx, accessEnc)
	if err != nil {
		return nil, err
	}
	r := &row{connID: connID.String, access: string(access)}
	if len(refreshEnc) > 0 {
		refresh, err := s.Sealer.Open(ctx, refreshEnc)
		if err != nil {
			return nil, err
		}
		r.refresh = string(refresh)
	}
	if exp.Valid {
		r.expires, _ = time.Parse(time.RFC3339Nano, exp.String)
	}
	return r, nil
}

func (r *row) fresh(now time.Time) bool {
	return r.expires.IsZero() || r.expires.After(now.Add(renewBefore))
}

// Access devolve o token de acesso da pessoa, renovando-o se estiver perto de vencer. ok é falso quando a pessoa não tem
// token (ainda não entrou depois de o recurso ser ligado) ou quando ele não pode mais ser renovado (precisa entrar de novo).
func (s *Store) Access(ctx context.Context, orgID, userID string) (token string, ok bool, err error) {
	r, err := s.load(ctx, userID)
	if err != nil || r == nil {
		return "", false, err
	}
	if r.fresh(s.now()) {
		return r.access, true, nil
	}

	s.mu.Lock()
	defer s.mu.Unlock()
	if r, err = s.load(ctx, userID); err != nil || r == nil { // outra chamada pode ter renovado enquanto esperava
		return "", false, err
	}
	if r.fresh(s.now()) {
		return r.access, true, nil
	}
	if r.refresh == "" {
		return "", false, s.Delete(ctx, userID)
	}
	idp, _, err := s.Logins.Provider(ctx, orgID, r.connID)
	if err != nil {
		return "", false, err // provedor fora do ar: tenta de novo na próxima
	}
	rf, can := idp.(auth.TokenRefresher)
	if !can {
		return "", false, s.Delete(ctx, userID)
	}
	next, err := rf.Refresh(ctx, &oauth2.Token{RefreshToken: r.refresh})
	if err != nil {
		var re *oauth2.RetrieveError
		if errors.As(err, &re) && re.Response != nil && re.Response.StatusCode >= 400 && re.Response.StatusCode < 500 {
			return "", false, s.Delete(ctx, userID) // o Gitea recusou: a autorização acabou ou foi revogada
		}
		return "", false, err
	}
	if err := s.put(ctx, userID, r.connID, next, r.refresh); err != nil {
		return "", false, err
	}
	return next.AccessToken, true, nil
}
