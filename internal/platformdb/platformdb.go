package platformdb

import (
	"context"
	"embed"
	"path/filepath"

	"github.com/averitor/averitor/internal/db"
)

//go:embed migrations/*.sql
var migrationsFS embed.FS

// FileName é o arquivo da plataforma dentro do diretório de dados.
const FileName = "platform.db"

// Path devolve o caminho de platform.db dentro de dataDir.
func Path(dataDir string) string { return filepath.Join(dataDir, FileName) }

// Open abre platform.db em dataDir e aplica as migrações da plataforma pendentes. Os dados da plataforma são poucos, então o
// banco usa só 2 conexões de leitura e um cache pequeno.
func Open(ctx context.Context, dataDir string) (*db.DB, error) {
	return db.OpenFS(ctx, Path(dataDir), migrationsFS, "migrations", db.Options{ReadConns: 2, ReadCacheKB: 2048})
}
