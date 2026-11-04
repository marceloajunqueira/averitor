package offsite

import (
	"context"
	"errors"
	"fmt"
	"io"
	"strings"
	"sync"
)

// Scoper é o destino que sabe guardar tudo numa subpasta (ou prefixo) própria.
type Scoper interface {
	Scope(key, label string) Store
}

// Scoped separa os backups de um dono (um tenant) num destino compartilhado: key é estável e label só dá nome à pasta.
func Scoped(s Store, key, label string) Store {
	if sc, ok := s.(Scoper); ok && key != "" {
		return sc.Scope(key, label)
	}
	return s
}

// FolderScoper é o destino em que o nome da pasta pode ser diferente da chave: o S3 usa folder como parte do caminho; o Drive acha a pasta
// pela chave (estável) e a nomeia pelo rótulo, então ignora folder.
type FolderScoper interface {
	ScopeFolder(key, label, folder string) Store
}

// ScopedFolder separa os backups de um dono (um tenant) como Scoped, mas com o nome de pasta de folder nos destinos de caminho literal.
func ScopedFolder(s Store, key, label, folder string) Store {
	if sc, ok := s.(FolderScoper); ok && key != "" {
		return sc.ScopeFolder(key, label, folder)
	}
	return Scoped(s, key, label)
}

// FolderMover é o destino que sabe mover a pasta de um app para outro destino do mesmo serviço sem copiar dados (Drive). Devolve false, sem
// alterar nada, quando não consegue.
type FolderMover interface {
	MoveApp(ctx context.Context, dst Store, appID string) (bool, error)
}

// ServerCopier é o destino que sabe copiar uma cópia para outro destino do mesmo serviço sem baixar nem enviar o arquivo (S3). Devolve
// false, sem alterar nada, quando não consegue.
type ServerCopier interface {
	CopyTo(ctx context.Context, dst Store, appID, name string) (bool, error)
}

// ScopeRenamer é o destino de escopo cuja pasta pode ser renomeada (Drive, quando o slug do tenant muda).
type ScopeRenamer interface {
	RenameScope(ctx context.Context, label string) error
}

// Named é um destino com o nome que aparece nos erros.
type Named struct {
	Name  string
	Store Store
}

// Fan junta destinos: grava em todos de uma vez (o arquivo é lido uma só vez), lista a união, abre do primeiro que tiver e apaga de todos.
// Com um destino só, devolve ele mesmo.
func Fan(stores []Named) Store {
	if len(stores) == 1 {
		return stores[0].Store
	}
	return fan(stores)
}

type fan []Named

func (f fan) Test(ctx context.Context) error {
	var errs []error
	for _, n := range f {
		if err := n.Store.Test(ctx); err != nil {
			errs = append(errs, fmt.Errorf("%s: %w", n.Name, err))
		}
	}
	return errors.Join(errs...)
}

// Put envia a todos em paralelo; um destino que falha não derruba o envio aos outros, e o erro de cada um é devolvido.
func (f fan) Put(ctx context.Context, appID, name string, size int64, r io.Reader) error {
	writers := make([]io.Writer, len(f))
	pipes := make([]*io.PipeWriter, len(f))
	errs := make([]error, len(f))
	var wg sync.WaitGroup
	for i, n := range f {
		pr, pw := io.Pipe()
		pipes[i], writers[i] = pw, pw
		wg.Add(1)
		go func() {
			defer wg.Done()
			errs[i] = n.Store.Put(ctx, appID, name, size, pr)
			if errs[i] != nil {
				_, _ = io.Copy(io.Discard, pr) // segue consumindo para os demais destinos continuarem
			}
			_ = pr.Close()
		}()
	}
	_, copyErr := io.Copy(io.MultiWriter(writers...), r)
	for _, pw := range pipes {
		_ = pw.CloseWithError(copyErr)
	}
	wg.Wait()
	var out []error
	if copyErr != nil {
		out = append(out, copyErr)
	}
	for i, err := range errs {
		if err != nil {
			out = append(out, fmt.Errorf("%s: %w", f[i].Name, err))
		}
	}
	return errors.Join(out...)
}

// List devolve a união das cópias; só falha se nenhum destino respondeu.
func (f fan) List(ctx context.Context, appID string) ([]Object, error) {
	seen := map[string]bool{}
	out := []Object{}
	var errs []error
	for _, n := range f {
		objs, err := n.Store.List(ctx, appID)
		if err != nil {
			errs = append(errs, fmt.Errorf("%s: %w", n.Name, err))
			continue
		}
		for _, o := range objs {
			if k := o.AppID + "\x00" + o.Name; !seen[k] {
				seen[k] = true
				out = append(out, o)
			}
		}
	}
	if len(errs) == len(f) {
		return nil, errors.Join(errs...)
	}
	return out, nil
}

func (f fan) Open(ctx context.Context, appID, name string) (io.ReadCloser, error) {
	var last error
	for _, n := range f {
		rc, err := n.Store.Open(ctx, appID, name)
		if err == nil {
			return rc, nil
		}
		if last == nil || !errors.Is(err, ErrNotFound) {
			last = err
		}
	}
	if last == nil {
		last = ErrNotFound
	}
	return nil, last
}

func (f fan) Delete(ctx context.Context, appID, name string) error {
	var errs []error
	for _, n := range f {
		if err := n.Store.Delete(ctx, appID, name); err != nil {
			errs = append(errs, fmt.Errorf("%s: %w", n.Name, err))
		}
	}
	return errors.Join(errs...)
}

// ScopeFolder separa cada destino do fan como ScopedFolder.
func (f fan) ScopeFolder(key, label, folder string) Store {
	out := make(fan, len(f))
	for i, n := range f {
		out[i] = Named{Name: n.Name, Store: ScopedFolder(n.Store, key, label, folder)}
	}
	return out
}

// Scope separa cada destino do fan numa subpasta (seção ou tenant); um destino que não sabe se separar fica como está.
func (f fan) Scope(key, label string) Store {
	out := make(fan, len(f))
	for i, n := range f {
		out[i] = Named{Name: n.Name, Store: Scoped(n.Store, key, label)}
	}
	return out
}

// JoinNames junta os nomes para mostrar na tela.
func JoinNames(names ...string) string {
	var out []string
	for _, n := range names {
		if n != "" {
			out = append(out, n)
		}
	}
	return strings.Join(out, ", ")
}
