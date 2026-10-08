package pushes

import (
	"context"
	"errors"
	"strings"

	"github.com/craftero/craftero/internal/db"
)

// ErrDuplicate indica uma entrega de aviso já registrada.
var ErrDuplicate = errors.New("aviso de push já registrado")

// Origens do envio.
const (
	OriginEditor   = "editor"
	OriginExternal = "external"
)

// Record é um push registrado.
type Record struct {
	ID              string
	OrgID           string
	AppID           string
	DeliveryID      string
	ReceivedAt      string
	Ref             string
	Branch          string
	PublishedBranch bool
	PusherLogin     string
	PusherUserID    string
	Origin          string
	AuthorName      string
	AuthorEmail     string
	CommitCount     int
	HeadSHA         string
	HeadMessage     string
	PublicationID   string
}

// Repo acessa repo_pushes.
type Repo struct{ db *db.DB }

func NewRepo(d *db.DB) *Repo { return &Repo{db: d} }

func nullable(s string) any {
	if s == "" {
		return nil
	}
	return s
}

func boolInt(b bool) int {
	if b {
		return 1
	}
	return 0
}

// Insert grava o push; entrega repetida (mesmo delivery_id no app) devolve ErrDuplicate.
func (r *Repo) Insert(ctx context.Context, rec *Record) error {
	if rec.ID == "" {
		rec.ID = db.NewID()
	}
	if rec.ReceivedAt == "" {
		rec.ReceivedAt = db.Now()
	}
	_, err := r.db.Write.ExecContext(ctx, `INSERT INTO repo_pushes
		(id, org_id, app_id, delivery_id, received_at, ref, branch, published_branch, pusher_login, pusher_user_id, origin,
		 author_name, author_email, commit_count, head_sha, head_message)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		rec.ID, rec.OrgID, rec.AppID, rec.DeliveryID, rec.ReceivedAt, rec.Ref, rec.Branch, boolInt(rec.PublishedBranch), rec.PusherLogin,
		nullable(rec.PusherUserID), rec.Origin, rec.AuthorName, rec.AuthorEmail, rec.CommitCount, rec.HeadSHA, rec.HeadMessage)
	if err != nil && strings.Contains(err.Error(), "UNIQUE constraint failed: repo_pushes.app_id, repo_pushes.delivery_id") {
		return ErrDuplicate
	}
	return err
}

// SetPublication liga o push à publicação que ele disparou.
func (r *Repo) SetPublication(ctx context.Context, id, publicationID string) error {
	_, err := r.db.Write.ExecContext(ctx, `UPDATE repo_pushes SET publication_id = ? WHERE id = ?`, nullable(publicationID), id)
	return err
}

// Get devolve o push de um app.
func (r *Repo) Get(ctx context.Context, appID, id string) (*Record, error) {
	var rec Record
	var pub, user string
	var published int
	err := r.db.Read.QueryRowContext(ctx, `SELECT id, org_id, app_id, delivery_id, received_at, ref, branch, published_branch, pusher_login,
		COALESCE(pusher_user_id, ''), origin, author_name, author_email, commit_count, head_sha, head_message, COALESCE(publication_id, '')
		FROM repo_pushes WHERE app_id = ? AND id = ?`, appID, id).Scan(&rec.ID, &rec.OrgID, &rec.AppID, &rec.DeliveryID, &rec.ReceivedAt,
		&rec.Ref, &rec.Branch, &published, &rec.PusherLogin, &user, &rec.Origin, &rec.AuthorName, &rec.AuthorEmail, &rec.CommitCount,
		&rec.HeadSHA, &rec.HeadMessage, &pub)
	if err != nil {
		return nil, err
	}
	rec.PublishedBranch, rec.PusherUserID, rec.PublicationID = published != 0, user, pub
	return &rec, nil
}

// Purge apaga os pushes anteriores a before (retenção igual à da auditoria).
func (r *Repo) Purge(ctx context.Context, orgID, before string) (int64, error) {
	res, err := r.db.Write.ExecContext(ctx, `DELETE FROM repo_pushes WHERE org_id = ? AND received_at < ?`, orgID, before)
	if err != nil {
		return 0, err
	}
	return res.RowsAffected()
}
