// Package offsite guarda cópias dos backups fora do servidor, em serviços externos escolhidos numa conexão do tipo "backup"
// (por ora, o Google Drive).
package offsite

import (
	"context"
	"errors"
	"io"
)

// ErrNotFound indica que a cópia externa não existe.
var ErrNotFound = errors.New("backup externo não encontrado")

// ErrCredentials indica credenciais ausentes, mal formadas ou recusadas pelo serviço.
var ErrCredentials = errors.New("credenciais de backup externo inválidas")

// ErrServiceAccountQuota indica que o Google recusou o arquivo porque contas de serviço não têm espaço próprio: só guardam arquivos num Drive
// compartilhado (ou com credenciais OAuth de uma conta com espaço).
var ErrServiceAccountQuota = errors.New("o Google não deixa conta de serviço guardar arquivos fora de um Drive compartilhado")

// ErrBucket indica que o bucket do S3 não existe ou não está acessível às credenciais.
var ErrBucket = errors.New("bucket de backup externo inacessível")

// ErrFolder indica que a pasta configurada não existe, não é pasta ou não está acessível às credenciais.
var ErrFolder = errors.New("pasta de backup externo inacessível")

// Object é uma cópia guardada no serviço externo.
type Object struct {
	AppID string
	// Name é o nome do arquivo de backup (como no servidor), sem o prefixo do app.
	Name string
	Size int64
}

// Store é um destino externo de backups. As cópias são separadas por app; o mesmo nome em apps diferentes não se mistura.
type Store interface {
	// Test confere as credenciais e a permissão de gravar no destino.
	Test(ctx context.Context) error
	// Put grava (ou troca) a cópia; size é o tamanho de r.
	Put(ctx context.Context, appID, name string, size int64, r io.Reader) error
	// List devolve as cópias do app; appID vazio lista as de todos os apps.
	List(ctx context.Context, appID string) ([]Object, error)
	// Open devolve o conteúdo da cópia; ErrNotFound se não existe.
	Open(ctx context.Context, appID, name string) (io.ReadCloser, error)
	// Delete apaga a cópia; apagar o que não existe não é erro.
	Delete(ctx context.Context, appID, name string) error
}
