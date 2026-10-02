package areas

import (
	"context"
	"database/sql"
	"errors"
	"strings"

	"github.com/craftero/craftero/internal/db"
)

var (
	ErrFolderNotFound  = errors.New("pasta não encontrada")
	ErrFolderNameTaken = errors.New("já existe uma pasta com esse nome na área")
)

// Folder é uma pasta dentro de uma área para agrupar apps.
type Folder struct {
	ID        string
	OrgID     string
	AreaID    string
	Name      string
	CreatedAt string
}

const folderCols = `id, org_id, area_id, name, created_at`

func scanFolder(row interface{ Scan(...any) error }) (*Folder, error) {
	var f Folder
	if err := row.Scan(&f.ID, &f.OrgID, &f.AreaID, &f.Name, &f.CreatedAt); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, ErrFolderNotFound
		}
		return nil, err
	}
	return &f, nil
}

// CreateFolder cria a pasta na área; o nome é único dentro da área.
func (r *Repo) CreateFolder(ctx context.Context, orgID, areaID, name string) (*Folder, error) {
	name = strings.TrimSpace(name)
	if name == "" || len(name) > 80 {
		return nil, ErrInvalidName
	}
	if _, err := r.Get(ctx, orgID, areaID); err != nil {
		return nil, err
	}
	f := &Folder{ID: db.NewID(), OrgID: orgID, AreaID: areaID, Name: name, CreatedAt: db.Now()}
	if _, err := r.db.Write.ExecContext(ctx, `INSERT INTO folders (`+folderCols+`) VALUES (?,?,?,?,?)`, f.ID, f.OrgID, f.AreaID, f.Name, f.CreatedAt); err != nil {
		if strings.Contains(err.Error(), "UNIQUE constraint failed: folders.area_id, folders.name") {
			return nil, ErrFolderNameTaken
		}
		return nil, err
	}
	return f, nil
}

// GetFolder devolve a pasta da organização.
func (r *Repo) GetFolder(ctx context.Context, orgID, id string) (*Folder, error) {
	return scanFolder(r.db.Read.QueryRowContext(ctx, `SELECT `+folderCols+` FROM folders WHERE org_id=? AND id=?`, orgID, id))
}

// Folders lista as pastas da organização, opcionalmente só as de uma área.
func (r *Repo) Folders(ctx context.Context, orgID, areaID string) ([]Folder, error) {
	q, args := `SELECT `+folderCols+` FROM folders WHERE org_id=?`, []any{orgID}
	if areaID != "" {
		q += ` AND area_id=?`
		args = append(args, areaID)
	}
	rows, err := r.db.Read.QueryContext(ctx, q+` ORDER BY name`, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Folder{}
	for rows.Next() {
		f, err := scanFolder(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, *f)
	}
	return out, rows.Err()
}

// RenameFolder troca o nome da pasta.
func (r *Repo) RenameFolder(ctx context.Context, orgID, id, name string) error {
	name = strings.TrimSpace(name)
	if name == "" || len(name) > 80 {
		return ErrInvalidName
	}
	res, err := r.db.Write.ExecContext(ctx, `UPDATE folders SET name=? WHERE org_id=? AND id=?`, name, orgID, id)
	if err != nil {
		if strings.Contains(err.Error(), "UNIQUE constraint failed") {
			return ErrFolderNameTaken
		}
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrFolderNotFound
	}
	return nil
}

// DeleteFolder apaga a pasta; os apps dela ficam na área, sem pasta.
func (r *Repo) DeleteFolder(ctx context.Context, orgID, id string) error {
	tx, err := r.db.Write.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if _, err := tx.ExecContext(ctx, `UPDATE apps SET folder_id=NULL WHERE org_id=? AND folder_id=?`, orgID, id); err != nil {
		return err
	}
	res, err := tx.ExecContext(ctx, `DELETE FROM folders WHERE org_id=? AND id=?`, orgID, id)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrFolderNotFound
	}
	return tx.Commit()
}
