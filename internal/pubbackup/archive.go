package pubbackup

import (
	"archive/tar"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"regexp"
	"strings"
	"time"

	"github.com/averitor/averitor/internal/backupcrypt"
	"github.com/averitor/averitor/internal/providers"
)

// Arquivo do backup de um app publicado (.avpub): AES-256-GCM em blocos (backupcrypt.Published) sobre um tar com, nesta ordem,
// manifest.json, env.json e volumes/{n}.tar (um por montagem). O manifesto vem antes dos dados para a restauração poder planejar e
// conferir sem ler tudo; cada volume leva o sha256, conferido ao escrever e ao ler.
const (
	manifestVersion  = 1
	manifestName     = "manifest.json"
	envName          = "env.json"
	maxManifestBytes = 1 << 20
	maxEnvBytes      = 8 << 20
	maxVolumes       = 64
	maxEnvVars       = 5000
)

// ErrCorrupt indica um arquivo que não é um backup de app publicado deste tenant, está cortado, adulterado ou com conteúdo inválido.
var ErrCorrupt = errors.New("o arquivo não é um backup de app publicado deste tenant, ou está corrompido")

// VolumeEntry descreve um volume dentro do arquivo: a montagem é identificada pelo caminho dentro do contêiner (estável entre
// recriações do app; o nome do volume muda).
type VolumeEntry struct {
	Mount  string `json:"mount"`
	Type   string `json:"type"` // volume ou bind
	Name   string `json:"name,omitempty"`
	Bytes  int64  `json:"bytes"`
	SHA256 string `json:"sha256"`
	File   string `json:"file"`
}

// Manifest é o manifest.json do arquivo.
type Manifest struct {
	Version   int           `json:"version"`
	AppID     string        `json:"appId"`
	CreatedAt string        `json:"createdAt"`
	Kind      string        `json:"kind"`
	Publisher string        `json:"publisher"`
	Volumes   []VolumeEntry `json:"volumes"`
	EnvCount  int           `json:"envCount"`
}

// EnvEntry é uma variável em env.json (a lista exata de Publisher.ListEnv).
type EnvEntry struct {
	Name     string `json:"name"`
	Value    string `json:"value"`
	IsSecret bool   `json:"isSecret"`
}

// VolumeFile é um volume já copiado para um arquivo tar temporário, pronto para entrar no arquivo.
type VolumeFile struct {
	Mount providers.Mount
	Path  string
}

func volumeFileName(i int) string { return fmt.Sprintf("volumes/%d.tar", i) }

// HashFile devolve o sha256 (hex) e o tamanho do arquivo.
func HashFile(path string) (sum string, size int64, err error) {
	f, err := os.Open(path)
	if err != nil {
		return "", 0, err
	}
	defer f.Close()
	h := sha256.New()
	size, err = io.Copy(h, f)
	if err != nil {
		return "", 0, err
	}
	return hex.EncodeToString(h.Sum(nil)), size, nil
}

func writeJSONEntry(tw *tar.Writer, name string, v any, now time.Time) error {
	b, err := json.Marshal(v)
	if err != nil {
		return err
	}
	if err := tw.WriteHeader(&tar.Header{Name: name, Mode: 0o600, Size: int64(len(b)), ModTime: now, Typeflag: tar.TypeReg}); err != nil {
		return err
	}
	_, err = tw.Write(b)
	return err
}

// WriteArchive escreve o arquivo cifrado em w. m traz app, instante, tipo e destino; os volumes e a contagem de variáveis são preenchidos aqui
// (cada volume é lido duas vezes: uma para o sha256 do manifesto e outra para a cópia, porque o manifesto vai na frente).
func WriteArchive(w io.Writer, key []byte, m Manifest, env []providers.EnvVar, vols []VolumeFile) error {
	m.Version, m.EnvCount = manifestVersion, len(env)
	m.Volumes = make([]VolumeEntry, 0, len(vols))
	for i, v := range vols {
		sum, size, err := HashFile(v.Path)
		if err != nil {
			return err
		}
		m.Volumes = append(m.Volumes, VolumeEntry{Mount: v.Mount.Destination, Type: v.Mount.Type, Name: v.Mount.Name, Bytes: size, SHA256: sum, File: volumeFileName(i)})
	}
	if err := validateManifest(&m); err != nil {
		return err
	}
	entries := make([]EnvEntry, len(env))
	for i, e := range env {
		entries[i] = EnvEntry{Name: e.Name, Value: e.Value, IsSecret: e.IsSecret}
	}
	enc, err := backupcrypt.NewEncryptWriter(w, key, backupcrypt.Published)
	if err != nil {
		return err
	}
	tw := tar.NewWriter(enc)
	now := time.Now().UTC()
	if err := writeJSONEntry(tw, manifestName, m, now); err != nil {
		return err
	}
	if err := writeJSONEntry(tw, envName, entries, now); err != nil {
		return err
	}
	for i, v := range vols {
		f, err := os.Open(v.Path)
		if err != nil {
			return err
		}
		e := m.Volumes[i]
		err = tw.WriteHeader(&tar.Header{Name: e.File, Mode: 0o600, Size: e.Bytes, ModTime: now, Typeflag: tar.TypeReg})
		if err == nil {
			var n int64
			if n, err = io.Copy(tw, f); err == nil && n != e.Bytes {
				err = fmt.Errorf("o volume %s mudou durante a gravação do backup", e.Mount)
			}
		}
		_ = f.Close()
		if err != nil {
			return err
		}
	}
	if err := tw.Close(); err != nil {
		return err
	}
	return enc.Close()
}

var (
	sha256Re = regexp.MustCompile(`^[0-9a-f]{64}$`)
	fileRe   = regexp.MustCompile(`^volumes/(0|[1-9][0-9]{0,2})\.tar$`)
)

// validateManifest confere o que a restauração vai usar para decidir onde gravar: nada vindo de dentro do arquivo é confiado.
func validateManifest(m *Manifest) error {
	if m.Version != manifestVersion {
		return fmt.Errorf("%w: versão %d do manifesto", ErrCorrupt, m.Version)
	}
	if len(m.Volumes) > maxVolumes {
		return fmt.Errorf("%w: volumes demais", ErrCorrupt)
	}
	seen := map[string]bool{}
	for i, v := range m.Volumes {
		switch {
		case !providers.ValidMountPath(v.Mount), seen[v.Mount]:
			return fmt.Errorf("%w: caminho de montagem inválido", ErrCorrupt)
		case v.Type != providers.MountVolume && v.Type != providers.MountBind:
			return fmt.Errorf("%w: tipo de montagem inválido", ErrCorrupt)
		case v.Name != "" && !providers.ValidVolumeName(v.Name):
			return fmt.Errorf("%w: nome de volume inválido", ErrCorrupt)
		case v.Bytes < 0, !sha256Re.MatchString(v.SHA256), v.File != volumeFileName(i), !fileRe.MatchString(v.File):
			return fmt.Errorf("%w: entrada de volume inválida", ErrCorrupt)
		}
		seen[v.Mount] = true
	}
	return nil
}

func validEnvName(n string) bool {
	return n != "" && len(n) <= 512 && !strings.ContainsAny(n, "=\x00")
}

// Reader lê um arquivo de backup de app publicado. Manifest e Env estão disponíveis logo depois de OpenArchive; os volumes vêm em ordem.
type Reader struct {
	Manifest Manifest
	Env      []EnvEntry

	src  io.Reader
	tr   *tar.Reader
	next int
}

func corrupt(err error) error {
	if errors.Is(err, backupcrypt.ErrBadBackup) || errors.Is(err, ErrCorrupt) {
		return ErrCorrupt
	}
	return fmt.Errorf("%w: %v", ErrCorrupt, err)
}

func readEntry(tr *tar.Reader, name string, max int64, into any) error {
	h, err := tr.Next()
	if err != nil || h.Name != name || h.Typeflag != tar.TypeReg || h.Size < 0 || h.Size > max {
		return ErrCorrupt
	}
	b, err := io.ReadAll(io.LimitReader(tr, max+1))
	if err != nil || int64(len(b)) != h.Size {
		return ErrCorrupt
	}
	if err := json.Unmarshal(b, into); err != nil {
		return ErrCorrupt
	}
	return nil
}

// OpenArchive abre o arquivo cifrado com a chave do tenant e lê o manifesto e as variáveis. Chave de outro tenant, arquivo cortado ou
// adulterado e conteúdo inválido viram ErrCorrupt.
func OpenArchive(r io.Reader, key []byte) (*Reader, error) {
	dec, err := backupcrypt.NewDecryptReader(r, key, backupcrypt.Published)
	if err != nil {
		return nil, corrupt(err)
	}
	a := &Reader{src: dec, tr: tar.NewReader(dec)}
	if err := readEntry(a.tr, manifestName, maxManifestBytes, &a.Manifest); err != nil {
		return nil, corrupt(err)
	}
	if err := validateManifest(&a.Manifest); err != nil {
		return nil, err
	}
	if err := readEntry(a.tr, envName, maxEnvBytes, &a.Env); err != nil {
		return nil, corrupt(err)
	}
	if len(a.Env) > maxEnvVars || len(a.Env) != a.Manifest.EnvCount {
		return nil, ErrCorrupt
	}
	for _, e := range a.Env {
		if !validEnvName(e.Name) {
			return nil, ErrCorrupt
		}
	}
	return a, nil
}

// NextVolume copia o próximo volume (um tar) para dst, conferindo o tamanho e o sha256 do manifesto; devolve io.EOF depois do último, depois
// de conferir que o arquivo termina onde deve (cortes e adulterações no fim também viram erro).
func (a *Reader) NextVolume(dst io.Writer) (*VolumeEntry, error) {
	if a.next >= len(a.Manifest.Volumes) {
		if _, err := a.tr.Next(); err != io.EOF {
			return nil, ErrCorrupt
		}
		if _, err := io.Copy(io.Discard, a.src); err != nil {
			return nil, corrupt(err)
		}
		return nil, io.EOF
	}
	e := a.Manifest.Volumes[a.next]
	h, err := a.tr.Next()
	if err != nil || h.Name != e.File || h.Typeflag != tar.TypeReg || h.Size != e.Bytes {
		return nil, ErrCorrupt
	}
	a.next++
	hash := sha256.New()
	n, err := io.Copy(io.MultiWriter(dst, hash), a.tr)
	if err != nil {
		return nil, corrupt(err)
	}
	if n != e.Bytes || hex.EncodeToString(hash.Sum(nil)) != e.SHA256 {
		return nil, ErrCorrupt
	}
	return &e, nil
}

// Verify lê o arquivo inteiro conferindo cada volume e o fim do arquivo (integridade ao terminar o backup, FR-018).
func (a *Reader) Verify() error {
	for {
		if _, err := a.NextVolume(io.Discard); err != nil {
			if err == io.EOF {
				return nil
			}
			return err
		}
	}
}
