package tenantexport

import (
	"context"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"syscall"

	"github.com/averitor/averitor/internal/orgctx"
)

// walkWorkspaces percorre workspaces/<appId> de cada app na origem, sem tocá-la, e devolve a contagem de arquivos e a soma de
// tamanhos. Um arquivo ilegível é recusado aqui, antes de qualquer gravação. Um app sem pasta (ambiente nunca ligado) conta zero.
func walkWorkspaces(srcDir string, appIDs []string) ([]WorkspaceReport, error) {
	var out []WorkspaceReport
	for _, id := range appIDs {
		root := filepath.Join(srcDir, "workspaces", id)
		rep := WorkspaceReport{AppID: id}
		if _, err := os.Lstat(root); os.IsNotExist(err) {
			out = append(out, rep)
			continue
		}
		err := filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
			if err != nil {
				return fmt.Errorf("%w: %s", ErrSourceUnreadable, p)
			}
			// socket, FIFO e dispositivo não são dados do app (sobras de processos) e a cópia não os leva; abri-los travaria ou falharia
			if d.Type()&(fs.ModeSocket|fs.ModeNamedPipe|fs.ModeDevice|fs.ModeCharDevice|fs.ModeIrregular) != 0 {
				return nil
			}
			if d.IsDir() || d.Type()&fs.ModeSymlink != 0 {
				if d.Type()&fs.ModeSymlink != 0 {
					rep.Files++
				}
				return nil
			}
			info, err := d.Info()
			if err != nil {
				return fmt.Errorf("%w: %s", ErrSourceUnreadable, p)
			}
			f, err := os.Open(p)
			if err != nil {
				return fmt.Errorf("%w: %s", ErrSourceUnreadable, p)
			}
			_ = f.Close()
			rep.Files++
			rep.Bytes += info.Size()
			return nil
		})
		if err != nil {
			return nil, err
		}
		out = append(out, rep)
	}
	return out, nil
}

// copyWorkspaces copia cada pasta de trabalho para <DataDir>/workspaces/<appId>, preservando permissões, links simbólicos e,
// quando possível, dono, e confere o resultado por contagem de arquivos e soma de tamanhos.
func (im *Importer) copyWorkspaces(srcDir string, appIDs []string, want []WorkspaceReport) error {
	byApp := map[string]WorkspaceReport{}
	for _, w := range want {
		byApp[w.AppID] = w
	}
	for _, id := range appIDs {
		from, to := filepath.Join(srcDir, "workspaces", id), filepath.Join(im.DataDir, "workspaces", id)
		if _, err := os.Lstat(from); os.IsNotExist(err) {
			continue
		}
		if err := os.RemoveAll(to); err != nil {
			return err
		}
		if err := copyTree(from, to); err != nil {
			return fmt.Errorf("copiar a pasta do app %s: %w", id, err)
		}
		got, err := walkWorkspaces(im.DataDir, []string{id})
		if err != nil {
			return err
		}
		if len(got) != 1 || got[0].Files != byApp[id].Files || got[0].Bytes != byApp[id].Bytes {
			return fmt.Errorf("%w: app %s (origem %d arquivos/%d bytes; cópia %v)", ErrWorkspaceMismatch, id, byApp[id].Files, byApp[id].Bytes, got)
		}
	}
	return nil
}

func copyTree(from, to string) error {
	return filepath.WalkDir(from, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, _ := filepath.Rel(from, p)
		dst := filepath.Join(to, rel)
		info, err := d.Info()
		if err != nil {
			return err
		}
		switch {
		case d.Type()&fs.ModeSymlink != 0:
			target, err := os.Readlink(p)
			if err != nil {
				return err
			}
			if err := os.Symlink(target, dst); err != nil {
				return err
			}
			chownLike(dst, info, true)
		case d.IsDir():
			if err := os.MkdirAll(dst, info.Mode().Perm()); err != nil {
				return err
			}
			if err := os.Chmod(dst, info.Mode().Perm()); err != nil {
				return err
			}
			chownLike(dst, info, false)
		case info.Mode().IsRegular():
			in, err := os.Open(p)
			if err != nil {
				return err
			}
			defer in.Close()
			out, err := os.OpenFile(dst, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, info.Mode().Perm())
			if err != nil {
				return err
			}
			if _, err := io.Copy(out, in); err != nil {
				out.Close()
				return err
			}
			if err := out.Close(); err != nil {
				return err
			}
			if err := os.Chmod(dst, info.Mode().Perm()); err != nil {
				return err
			}
			chownLike(dst, info, false)
		}
		return nil
	})
}

// chownLike repete o dono do original; sem permissão para isso (execução sem root) segue com o dono atual.
func chownLike(path string, info fs.FileInfo, link bool) {
	st, ok := info.Sys().(*syscall.Stat_t)
	if !ok {
		return
	}
	if link {
		_ = os.Lchown(path, int(st.Uid), int(st.Gid))
		return
	}
	_ = os.Chown(path, int(st.Uid), int(st.Gid))
}

// fixDataPaths deixa workspaces.data_path no padrão /data/workspaces/<appId> (a origem pode ter guardado outro caminho).
func (im *Importer) fixDataPaths(ctx context.Context, tenantID string) error {
	tctx := orgctx.With(ctx, tenantID)
	_, err := im.Pool.DB().Write.ExecContext(tctx, `UPDATE workspaces SET data_path = '/data/workspaces/' || app_id WHERE data_path != '/data/workspaces/' || app_id`)
	return err
}
