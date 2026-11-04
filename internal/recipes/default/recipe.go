// Package defaultrecipe define a Receita padrão criada na instalação: stack Streamlit, perfil leigo, fluxo de publicação
// direto e política de aprovação full (a IA age sem pedir; o público é leigo e não distingue os comandos).
package defaultrecipe

import (
	"context"
	"encoding/json"

	"github.com/averitor/averitor/internal/prompts"
	"github.com/averitor/averitor/internal/recipes"
)

// Name é o nome da Receita semeada.
const Name = "Padrão"

// StackID é a stack do app inicial; arquivos, comando e porta da prévia vêm dela.
const StackID = "streamlit"

// File é um arquivo inicial do repositório; AGENTS.md nunca aparece aqui (vem só da Receita).
type File = prompts.File

// Files devolve os arquivos iniciais da stack em ordem estável.
func Files() ([]File, error) {
	st, err := prompts.StackByID(StackID)
	return st.Files, err
}

// Spec monta a versão 1 da Receita padrão para as conexões informadas.
func Spec(repoConnID, publisherConnID string) (recipes.VersionSpec, error) {
	st, err := prompts.StackByID(StackID)
	if err != nil {
		return recipes.VersionSpec{}, err
	}
	raw, err := json.Marshal(st.Files)
	if err != nil {
		return recipes.VersionSpec{}, err
	}
	return recipes.VersionSpec{
		RepoConnectionID: repoConnID, PublisherConnectionID: publisherConnID,
		Stack: StackID, PromptProfile: prompts.DefaultProfile, PromptWorkflow: prompts.DefaultWorkflow,
		InitialFiles: string(raw), ApprovalPolicy: recipes.ApprovalFull,
		StartCommand: st.StartCommand, PreviewPort: st.PreviewPort,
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
