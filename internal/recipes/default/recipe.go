// Package defaultrecipe define a Receita padrão criada na instalação: AGENTS.md em português para
// pessoas leigas, arquivos iniciais Streamlit e política de aprovação safe.
package defaultrecipe

import (
	"context"
	"embed"
	"encoding/json"
	"io/fs"
	"path"
	"sort"

	"github.com/craftero/craftero/internal/recipes"
)

//go:embed agents.md
var agentsMD string

//go:embed initial_files
var initialFS embed.FS

// Name é o nome da Receita semeada.
const Name = "Padrão"

// StartCommand e PreviewPort dizem como iniciar o app inicial (Streamlit) para a prévia; a migração 0014 aplica os mesmos valores
// às Receitas padrão já criadas.
const (
	StartCommand = "streamlit run app.py --server.port={{preview.port}} --server.address=0.0.0.0 --server.headless=true"
	PreviewPort  = 8501
)

// File é um arquivo inicial do repositório; AGENTS.md nunca aparece aqui (vem só da Receita).
type File struct {
	Path    string `json:"path"`
	Content string `json:"content"`
}

// Files devolve os arquivos iniciais em ordem estável.
func Files() ([]File, error) {
	var out []File
	err := fs.WalkDir(initialFS, "initial_files", func(p string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		b, err := initialFS.ReadFile(p)
		if err != nil {
			return err
		}
		out = append(out, File{Path: path.Base(p), Content: string(b)})
		return nil
	})
	sort.Slice(out, func(i, j int) bool { return out[i].Path < out[j].Path })
	return out, err
}

// Spec monta a versão 1 da Receita padrão para as conexões informadas.
func Spec(repoConnID, publisherConnID string) (recipes.VersionSpec, error) {
	files, err := Files()
	if err != nil {
		return recipes.VersionSpec{}, err
	}
	raw, err := json.Marshal(files)
	if err != nil {
		return recipes.VersionSpec{}, err
	}
	return recipes.VersionSpec{
		RepoConnectionID: repoConnID, PublisherConnectionID: publisherConnID,
		AgentsMD: agentsMD, InitialFiles: string(raw), ApprovalPolicy: recipes.ApprovalSafe,
		StartCommand: StartCommand, PreviewPort: PreviewPort,
	}, nil
}

// Connections localiza conexões já cadastradas (implementado por connections.Service).
type Connections interface {
	FirstID(ctx context.Context, orgID, kind string) (string, error)
}

// Flags guarda a marca "já semeada" (implementado por settings.Service).
type Flags interface {
	Flag(ctx context.Context, orgID, key string) (bool, error)
	SetFlag(ctx context.Context, orgID, key string) error
}

const seededFlag = "default_recipe_seeded"

// Seeder cria a Receita padrão uma única vez; a marca fica registrada para que uma exclusão feita pelo admin seja respeitada.
type Seeder struct {
	Recipes *recipes.Service
	Conns   Connections
	Flags   Flags
}

// EnsureDefault semeia a Receita padrão quando já existem uma conexão de repositório e uma de publicação.
func (s *Seeder) EnsureDefault(ctx context.Context, orgID string) (bool, error) {
	if done, err := s.Flags.Flag(ctx, orgID, seededFlag); err != nil || done {
		return false, err
	}
	repoID, err := s.Conns.FirstID(ctx, orgID, "repo")
	if err != nil || repoID == "" {
		return false, err
	}
	pubID, err := s.Conns.FirstID(ctx, orgID, "publisher")
	if err != nil || pubID == "" {
		return false, err
	}
	spec, err := Spec(repoID, pubID)
	if err != nil {
		return false, err
	}
	if _, _, err := s.Recipes.Create(ctx, orgID, "", Name, spec, nil); err != nil {
		return false, err
	}
	return true, s.Flags.SetFlag(ctx, orgID, seededFlag)
}
