package wshosts

import (
	"context"
	"fmt"
	"io"
	"time"

	"github.com/averitor/averitor/internal/runtime/docker"
)

// copyError é uma falha da cópia, com a frase que a central registra (sem segredos).
type copyError struct {
	msg      string
	canceled bool
}

func (e *copyError) Error() string { return e.msg }

// AppCopy é o que a cópia conferida de um app levou: arquivos e bytes dos dados e dos backups, e o sha256 do fluxo dos dados.
type AppCopy struct {
	Files       int64
	DataBytes   int64
	BackupBytes int64
	SHA256      string
}

// copyOneKind exporta a pasta (dados ou backups) do app em src, importa para a pasta de preparo de dst e confere arquivos e bytes. A
// central conta o que sai da origem; só se o destino extraiu o mesmo, a cópia vale.
func copyOneKind(ctx context.Context, appID string, kind docker.Kind, src, dst Mover, onBytes func(n int64)) (*docker.Manifest, error) {
	counter := docker.NewCounter()
	counter.OnBytes = onBytes
	pr, pw := io.Pipe()
	exportDone := make(chan error, 1)
	go func() {
		err := src.ExportData(ctx, appID, kind, io.MultiWriter(counter, pw))
		_ = pw.CloseWithError(err)
		exportDone <- err
	}()
	got, importErr := dst.ImportData(ctx, appID, kind, pr)
	_ = pr.CloseWithError(importErr) // se a importação falhou, a exportação não fica presa escrevendo
	exportErr := <-exportDone
	want, countErr := counter.Finish(exportErr)
	if ctx.Err() != nil {
		return nil, &copyError{msg: "cancelado", canceled: true}
	}
	switch {
	case exportErr != nil:
		return nil, &copyError{msg: "falha ao ler a origem: " + safeReason(exportErr)}
	case importErr != nil:
		return nil, &copyError{msg: "falha ao gravar o destino: " + safeReason(importErr)}
	case countErr != nil:
		return nil, &copyError{msg: countErr.Error()}
	}
	if got.Files != want.Files || got.Bytes != want.Bytes {
		return nil, &copyError{msg: fmt.Sprintf("a conferência falhou: o destino tem %d arquivos e %d bytes, a origem %d e %d", got.Files, got.Bytes, want.Files, want.Bytes)}
	}
	return want, nil
}

// copyApp copia e confere a pasta de dados e a de backups do app, de src para dst, e as grava no destino (CommitImport). **Não troca a
// colocação**: a origem segue sendo a pasta viva. Em qualquer falha ou cancelamento, descarta o que foi preparado e remove do destino o
// que já tinha sido gravado, e a origem nunca é tocada. progress recebe os bytes copiados até agora (dados e depois backups).
func copyApp(ctx context.Context, appID string, src, dst Mover, progress func(done int64)) (*AppCopy, error) {
	discard := func(kinds ...docker.Kind) {
		bg, cancel := context.WithTimeout(context.WithoutCancel(ctx), time.Minute)
		defer cancel()
		for _, k := range kinds {
			_ = dst.DiscardImport(bg, appID, k)
		}
	}
	var base int64
	report := func(n int64) {
		if progress != nil {
			progress(base + n)
		}
	}
	data, err := copyOneKind(ctx, appID, docker.KindData, src, dst, report)
	if err != nil {
		discard(docker.KindData)
		return nil, err
	}
	base = data.Bytes
	backups, err := copyOneKind(ctx, appID, docker.KindBackups, src, dst, report)
	if err != nil {
		discard(docker.KindData, docker.KindBackups)
		return nil, err
	}
	if err := dst.CommitImport(ctx, appID, docker.KindData); err != nil {
		discard(docker.KindData, docker.KindBackups)
		return nil, &copyError{msg: "não foi possível concluir no destino: " + safeReason(err)}
	}
	if err := dst.CommitImport(ctx, appID, docker.KindBackups); err != nil {
		bg, cancel := context.WithTimeout(context.WithoutCancel(ctx), 10*time.Minute)
		_ = dst.RemoveDataDir(bg, appID) // a pasta de dados já gravada no destino ainda não é a viva: sai junto
		cancel()
		discard(docker.KindBackups)
		return nil, &copyError{msg: "não foi possível concluir os backups no destino: " + safeReason(err)}
	}
	return &AppCopy{Files: data.Files + backups.Files, DataBytes: data.Bytes, BackupBytes: backups.Bytes, SHA256: data.SHA256}, nil
}
