package instancebackup

import (
	"archive/tar"
	"compress/gzip"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	"github.com/averitor/averitor/internal/backupcrypt"
)

var tenantPathRe = regexp.MustCompile(`^tenants/([A-Za-z0-9_-]{4,64})/tenant\.db$`)

// Restore abre o backup cifrado em src, confere o conteúdo (tamanho e sha256 de cada banco, pelo manifesto) e coloca platform.db e os
// tenant.db em dataDir. Feito para rodar com o servidor parado. Se já existem bancos no destino, recusa; com force, move cada um para
// "<nome>.pre-restore-<data>" em vez de apagá-lo.
func Restore(src, dataDir string, key []byte, force bool, now time.Time) (*Manifest, error) {
	f, err := os.Open(src)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	dec, err := backupcrypt.NewDecryptReader(f, key, backupcrypt.Instance)
	if err != nil {
		return nil, err
	}
	gz, err := gzip.NewReader(dec)
	if err != nil {
		return nil, backupcrypt.ErrBadBackup
	}
	if err := os.MkdirAll(dataDir, 0o750); err != nil {
		return nil, err
	}
	stage, err := os.MkdirTemp(dataDir, ".restore-")
	if err != nil {
		return nil, err
	}
	defer os.RemoveAll(stage)

	got := map[string]manifestFile{}
	var man *Manifest
	tr := tar.NewReader(gz)
	for {
		h, err := tr.Next()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return nil, fmt.Errorf("%w: %v", backupcrypt.ErrBadBackup, err)
		}
		switch {
		case h.Name == "manifest.json":
			raw, err := io.ReadAll(io.LimitReader(tr, 1<<20))
			if err != nil {
				return nil, backupcrypt.ErrBadBackup
			}
			man = &Manifest{}
			if err := json.Unmarshal(raw, man); err != nil || man.Format != FormatVersion {
				return nil, fmt.Errorf("manifesto inválido ou de uma versão que esta instalação não entende")
			}
		case h.Name == "platform.db" || tenantPathRe.MatchString(h.Name):
			dst := filepath.Join(stage, filepath.FromSlash(h.Name))
			if err := os.MkdirAll(filepath.Dir(dst), 0o700); err != nil {
				return nil, err
			}
			out, err := os.OpenFile(dst, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
			if err != nil {
				return nil, err
			}
			hash := sha256.New()
			n, cerr := io.Copy(io.MultiWriter(out, hash), tr)
			if err := errors.Join(cerr, out.Close()); err != nil {
				return nil, err
			}
			got[h.Name] = manifestFile{Path: h.Name, Bytes: n, SHA256: hex.EncodeToString(hash.Sum(nil))}
		default:
			return nil, fmt.Errorf("o backup traz um arquivo inesperado: %q", h.Name)
		}
	}
	if man == nil {
		return nil, errors.New("o backup não tem manifesto (cortado ou incompleto)")
	}
	if len(man.Files) != len(got) {
		return nil, errors.New("o conteúdo do backup não bate com o manifesto")
	}
	for _, mf := range man.Files {
		g, ok := got[mf.Path]
		if !ok || g.Bytes != mf.Bytes || g.SHA256 != mf.SHA256 {
			return nil, fmt.Errorf("o arquivo %s não bate com o manifesto (corrompido)", mf.Path)
		}
	}
	if _, ok := got["platform.db"]; !ok {
		return nil, errors.New("o backup não traz o platform.db")
	}

	suffix := ".pre-restore-" + now.UTC().Format("20060102T150405Z")
	for _, mf := range man.Files {
		target := filepath.Join(dataDir, filepath.FromSlash(mf.Path))
		for _, ext := range []string{"", "-wal", "-shm"} {
			p := target + ext
			if _, err := os.Stat(p); err == nil {
				if !force {
					return nil, fmt.Errorf("já existe %s: restaure numa pasta de dados vazia ou use --force (os bancos atuais são guardados como %s)", p, strings.TrimPrefix(suffix, "."))
				}
				if err := os.Rename(p, p+suffix); err != nil {
					return nil, err
				}
			}
		}
	}
	for _, mf := range man.Files {
		target := filepath.Join(dataDir, filepath.FromSlash(mf.Path))
		if err := os.MkdirAll(filepath.Dir(target), 0o750); err != nil {
			return nil, err
		}
		if err := os.Rename(filepath.Join(stage, filepath.FromSlash(mf.Path)), target); err != nil {
			return nil, err
		}
	}
	return man, nil
}
