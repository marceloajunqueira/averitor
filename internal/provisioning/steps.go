package provisioning

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"strings"
	"time"

	"github.com/averitor/averitor/internal/apps"
	"github.com/averitor/averitor/internal/areas"
	"github.com/averitor/averitor/internal/connections"
	"github.com/averitor/averitor/internal/prompts"
	"github.com/averitor/averitor/internal/providers"
	"github.com/averitor/averitor/internal/recipes"
	"github.com/averitor/averitor/internal/users"
)

// Providers cria os adaptadores a partir das conexões (implementado por providers.Registry).
type Providers interface {
	Repo(ctx context.Context, orgID, connID string) (providers.RepoProvider, error)
	Publisher(ctx context.Context, orgID, connID string) (providers.Publisher, error)
}

// ConnectionGetter lê as conexões (implementado por connections.Service); o sufixo de domínio dos apps vem da
// conexão de publicação da Receita.
type ConnectionGetter interface {
	Get(ctx context.Context, orgID, id string) (*connections.Connection, error)
}

// Runtime é a parte do cliente Docker que o provisionamento usa.
type Runtime interface {
	EnsureDataDir(ctx context.Context, appID string) error
	CheckImage(ctx context.Context, ref string) error
}

// StepDeps reúne tudo de que as etapas precisam.
type StepDeps struct {
	Providers Providers
	Conns     ConnectionGetter
	Runtime   Runtime
	Keys      *Keys
	Apps      *apps.Repo
	Areas     *areas.Repo
	Users     *users.Store
	PublicURL string // endereço do Averitor, usado no webhook de varredura
	MasterKey []byte
	// PublicURLFor e MasterKeyFor valem no lugar dos dois campos acima quando o tenant do contexto tem endereço e chave
	// próprios (multi-tenant).
	PublicURLFor func(ctx context.Context) string
	MasterKeyFor func(ctx context.Context) []byte
	// DefaultImage é a imagem do ambiente das Receitas que não definem a própria; ImageFor (opcional) escolhe a do agente.
	DefaultImage string
	ImageFor     func(suffix string) string
	// Poll e DeployTimeout controlam o acompanhamento da primeira publicação.
	Poll          time.Duration
	DeployTimeout time.Duration
	// DetectEnv lê as variáveis declaradas no compose.yaml do repositório (appenv.Service.Detect); opcional e sem efeito na falha.
	DetectEnv func(ctx context.Context, orgID, appID string) error
	// Brand (opcional) entrega a marca da empresa para o modelo inicial dos apps das Receitas com identidade visual.
	Brand BrandReader
}

// BrandReader entrega a identidade visual da empresa (implementado por branding.Service).
type BrandReader interface {
	PromptBrand(ctx context.Context, orgID string) (*prompts.Brand, error)
}

// Nomes das etapas (contracts/provider-adapters.md).
const (
	StepValidate = "validar"
	StepRepo     = "repositorio"
	StepAccess   = "acesso"
	StepKeys     = "chave_implantacao"
	StepEnv      = "ambiente"
	StepPublish  = "publicacao"
	StepWebhooks = "webhooks"
	StepFirst    = "primeira_publicacao"
)

// CreatePipeline devolve as etapas da criação de um app, em ordem.
func (d *StepDeps) CreatePipeline() []Step {
	return []Step{
		{StepValidate, d.validate}, {StepRepo, d.repository}, {StepAccess, d.access}, {StepKeys, d.deployKeys},
		{StepEnv, d.environment}, {StepPublish, d.publication}, {StepWebhooks, d.webhooks}, {StepFirst, d.firstPublication},
	}
}

func (d *StepDeps) repoProvider(ctx context.Context, env *Env) (providers.RepoProvider, error) {
	return d.Providers.Repo(ctx, env.OrgID, env.Version.RepoConnectionID)
}

func (d *StepDeps) publisher(ctx context.Context, env *Env) (providers.Publisher, error) {
	return d.Providers.Publisher(ctx, env.OrgID, env.Version.PublisherConnectionID)
}

// domainSuffix devolve o sufixo de domínio da conexão de publicação da Receita.
func (d *StepDeps) domainSuffix(ctx context.Context, env *Env) (string, error) {
	c, err := d.Conns.Get(ctx, env.OrgID, env.Version.PublisherConnectionID)
	if err != nil {
		return "", err
	}
	var cfg struct {
		DomainSuffix string `json:"domainSuffix"`
	}
	_ = json.Unmarshal(c.Config, &cfg)
	suffix := strings.Trim(strings.ToLower(strings.TrimSpace(cfg.DomainSuffix)), ".")
	if suffix == "" {
		return "", Fail("domain_suffix_missing", fmt.Errorf("a conexão de publicação %q não tem sufixo de domínio", c.Name))
	}
	return suffix, nil
}

func (d *StepDeps) validate(ctx context.Context, env *Env) (map[string]any, error) {
	if err := apps.ValidateName(env.App.Name); err != nil {
		return nil, Fail("name_invalid", err)
	}
	if env.Version.Publishes() {
		suffix, err := d.domainSuffix(ctx, env)
		if err != nil {
			return nil, err
		}
		if first, _, _ := strings.Cut(apps.PublicHost(env.App.Name, suffix), "."); len(first) > 63 {
			return nil, Fail("name_invalid", fmt.Errorf("o primeiro trecho do endereço (%q) passa de 63 caracteres", first))
		}
	}
	if _, err := recipes.ParseResources(env.Version.Resources); err != nil {
		return nil, Fail("recipe_resources", err)
	}
	repo, err := d.repoProvider(ctx, env)
	if err != nil {
		return nil, err
	}
	if err := repo.Test(ctx); err != nil {
		return nil, err
	}
	if !env.Version.Publishes() {
		return map[string]any{"publishes": false}, nil
	}
	pub, err := d.publisher(ctx, env)
	if err != nil {
		return nil, err
	}
	if err := pub.Test(ctx); err != nil {
		return nil, err
	}
	return map[string]any{}, nil
}

type initialFile struct {
	Path    string `json:"path"`
	Content string `json:"content"`
}

// seedFiles lê os arquivos iniciais da versão; AGENTS.md nunca entra (vem só da Receita).
func seedFiles(v *recipes.Version) ([]providers.File, error) {
	var in []initialFile
	if strings.TrimSpace(v.InitialFiles) != "" {
		if err := json.Unmarshal([]byte(v.InitialFiles), &in); err != nil {
			return nil, Fail("recipe_initial_files", err)
		}
	}
	out := make([]providers.File, 0, len(in))
	for _, f := range in {
		p := strings.TrimPrefix(f.Path, "/")
		if p == "" || strings.EqualFold(p, "AGENTS.md") || strings.Contains(p, "..") {
			continue
		}
		out = append(out, providers.File{Path: p, Content: f.Content})
	}
	return out, nil
}

// withBrand aplica a identidade visual da empresa ao modelo inicial quando a versão da Receita pede: o logotipo e os
// arquivos da stack que usam a cor e o nome da marca. Sem marca disponível, o modelo segue o padrão da stack.
func (d *StepDeps) withBrand(ctx context.Context, env *Env, files []providers.File) []providers.File {
	if d.Brand == nil || !env.Version.VisualIdentity || env.Version.Stack == "" {
		return files
	}
	st, err := prompts.StackByID(env.Version.Stack)
	if err != nil {
		return files
	}
	brand, err := d.Brand.PromptBrand(ctx, env.OrgID)
	if err != nil || brand == nil {
		return files
	}
	base := make([]prompts.File, 0, len(files))
	for _, f := range files {
		base = append(base, prompts.File{Path: f.Path, Content: f.Content})
	}
	merged := prompts.MergeFiles(base, st.BrandFiles(*brand))
	out := make([]providers.File, 0, len(merged))
	for _, f := range merged {
		out = append(out, providers.File{Path: f.Path, Content: f.Content})
	}
	return out
}

func (d *StepDeps) repository(ctx context.Context, env *Env) (map[string]any, error) {
	repo, err := d.repoProvider(ctx, env)
	if err != nil {
		return nil, err
	}
	var remote providers.RemoteArea
	if repo.Capabilities().MirrorsAreas {
		remote, err = repo.EnsureArea(ctx, providers.AreaRef{ID: env.Area.ID, Name: env.Area.Name, Slug: env.Area.Slug})
		if err != nil {
			return nil, err
		}
	}
	rr, err := repo.EnsureRepo(ctx, providers.RepoSpec{Area: remote, Name: env.App.Name, Description: "App " + env.App.Name + " (Averitor)"})
	if err != nil {
		return nil, err
	}
	files, err := seedFiles(env.Version)
	if err != nil {
		return nil, err
	}
	files = d.withBrand(ctx, env, files)
	if err := repo.SeedFiles(ctx, rr, files); err != nil {
		return nil, err
	}
	out := map[string]any{"org": remote.Org, "teamId": remote.TeamID, "owner": rr.Owner, "repo": rr.Name, "sshUrl": rr.SSHURL, "webUrl": rr.WebURL, "branch": rr.DefaultBranch}
	ref, _ := json.Marshal(out)
	if err := d.Apps.SetRefs(ctx, env.App.ID, string(ref), env.App.PublisherRef, env.App.PublicURL); err != nil {
		return nil, err
	}
	env.App.RepoRef = string(ref)
	return out, nil
}

func remoteRepo(env *Env) providers.RemoteRepo {
	o := env.Outputs[StepRepo]
	s := func(k string) string { v, _ := o[k].(string); return v }
	return providers.RemoteRepo{Owner: s("owner"), Name: s("repo"), SSHURL: s("sshUrl"), WebURL: s("webUrl"), DefaultBranch: s("branch")}
}

func (d *StepDeps) access(ctx context.Context, env *Env) (map[string]any, error) {
	repo, err := d.repoProvider(ctx, env)
	if err != nil {
		return nil, err
	}
	if !repo.Capabilities().MirrorsAreas {
		return map[string]any{"members": 0, "skipped": true}, nil
	}
	ids, err := d.Areas.Members(ctx, env.Area.ID)
	if err != nil {
		return nil, err
	}
	members := make([]providers.Member, 0, len(ids))
	for _, id := range ids {
		u, err := d.Users.GetByID(ctx, env.OrgID, id)
		if err != nil {
			continue
		}
		members = append(members, providers.Member{Email: u.Email})
	}
	o := env.Outputs[StepRepo]
	team, _ := o["teamId"].(string)
	org, _ := o["org"].(string)
	if err := repo.SyncMembers(ctx, providers.RemoteArea{Org: org, TeamID: team}, members); err != nil {
		return nil, err
	}
	return map[string]any{"members": len(members)}, nil
}

func (d *StepDeps) deployKeys(ctx context.Context, env *Env) (map[string]any, error) {
	repo, err := d.repoProvider(ctx, env)
	if err != nil {
		return nil, err
	}
	rr := remoteRepo(env)
	for _, k := range []struct {
		kind, title string
		readOnly    bool
	}{{KeyRead, "averitor-publicacao", true}, {KeyWrite, "averitor-ambiente", false}} {
		pair, err := d.Keys.Ensure(ctx, env.App.ID, k.kind, "averitor-"+env.App.Name+"-"+k.kind)
		if err != nil {
			return nil, err
		}
		if err := repo.EnsureDeployKey(ctx, rr, providers.DeployKey{Title: k.title, Key: pair.Public, ReadOnly: k.readOnly}); err != nil {
			return nil, err
		}
	}
	return map[string]any{"read": true, "write": true}, nil
}

// runtimeReason separa "o Docker está fora do ar" (configuração do servidor) de falhas específicas da etapa.
func runtimeReason(err error, otherwise string) string {
	var u interface{ DockerUnavailable() bool }
	if errors.As(err, &u) && u.DockerUnavailable() {
		return "docker_unavailable"
	}
	return otherwise
}

func (d *StepDeps) environment(ctx context.Context, env *Env) (map[string]any, error) {
	def := recipes.DefaultResources
	if env.Settings != nil {
		def = recipes.Resources{MemoryMB: env.Settings.DefaultMemoryMB, CPUs: env.Settings.DefaultCPUs, DiskMB: env.Settings.DefaultDiskMB}
	}
	res, err := recipes.ParseResourcesWith(env.Version.Resources, def)
	if err != nil {
		return nil, Fail("recipe_resources", err)
	}
	image := env.Version.ImageFor(d.DefaultImage, d.ImageFor)
	providers.Tracef(ctx, providers.TraceInfo, "conferindo a imagem do ambiente %s (baixa se não existir no servidor)", image)
	if err := d.Runtime.CheckImage(ctx, image); err != nil {
		return nil, Fail(runtimeReason(err, "image_unavailable"), err)
	}
	providers.Tracef(ctx, providers.TraceInfo, "criando a pasta de dados do app")
	if err := d.Runtime.EnsureDataDir(ctx, env.App.ID); err != nil {
		return nil, Fail(runtimeReason(err, "data_dir"), err)
	}
	ws, err := d.Apps.WorkspaceByApp(ctx, env.App.ID)
	if err != nil {
		return nil, err
	}
	if err := d.Apps.SetWorkspaceRuntime(ctx, ws.ID, apps.StateStopped, "", ""); err != nil {
		return nil, err
	}
	return map[string]any{"image": image, "memoryMB": res.MemoryMB, "cpus": res.CPUs, "diskMB": res.DiskMB}, nil
}

func (d *StepDeps) publication(ctx context.Context, env *Env) (map[string]any, error) {
	if !env.Version.Publishes() {
		return map[string]any{"skipped": true}, nil
	}
	pub, err := d.publisher(ctx, env)
	if err != nil {
		return nil, err
	}
	key, err := d.Keys.Get(ctx, env.App.ID, KeyRead)
	if err != nil {
		return nil, Fail("missing_read_key", err)
	}
	area := providers.AreaRef{ID: env.Area.ID, Name: env.Area.Name, Slug: env.Area.Slug}
	proj, err := pub.EnsureProject(ctx, area)
	if err != nil {
		return nil, err
	}
	rr := remoteRepo(env)
	app, err := pub.EnsureApp(ctx, providers.PublishSpec{
		Project: proj, Name: env.Area.Slug + "-" + env.App.Name, Repo: rr, Branch: rr.DefaultBranch,
		ReadKeyPEM: key.PrivatePEM, ReadKeyTitle: "averitor-" + env.App.Name + "-" + shortID(env.App.ID), InstantDeploy: true,
		AppID: env.App.ID,
	})
	if err != nil {
		return nil, err
	}
	// guardado já: se as etapas seguintes falharem, excluir o app do Averitor também remove este do destino
	early, _ := json.Marshal(map[string]any{"project": proj.UUID, "appUuid": app.UUID, "appName": app.Name})
	if err := d.Apps.SetRefs(ctx, env.App.ID, env.App.RepoRef, string(early), env.App.PublicURL); err != nil {
		return nil, err
	}
	suffix, err := d.domainSuffix(ctx, env)
	if err != nil {
		return nil, err
	}
	host := apps.PublicHost(env.App.Name, suffix)
	if err := pub.SetDomain(ctx, app, host); err != nil {
		return nil, err
	}
	out := map[string]any{"project": proj.UUID, "appUuid": app.UUID, "appName": app.Name, "host": host}
	ref, _ := json.Marshal(out)
	if err := d.Apps.SetRefs(ctx, env.App.ID, env.App.RepoRef, string(ref), "https://"+host); err != nil {
		return nil, err
	}
	return out, nil
}

// shortID abrevia o id do app para nomes de chave: o nome do app pode voltar a ser usado depois de uma exclusão, e a chave
// antiga (que o repositório novo não conhece) não pode ser reaproveitada.
func shortID(id string) string {
	if len(id) > 8 {
		return id[:8]
	}
	return id
}

func (d *StepDeps) remoteApp(env *Env) providers.RemoteApp {
	o := env.Outputs[StepPublish]
	u, _ := o["appUuid"].(string)
	n, _ := o["appName"].(string)
	return providers.RemoteApp{UUID: u, Name: n}
}

func (d *StepDeps) webhooks(ctx context.Context, env *Env) (map[string]any, error) {
	repo, err := d.repoProvider(ctx, env)
	if err != nil {
		return nil, err
	}
	rr := remoteRepo(env)
	// o gatilho de deploy do destino exige um cabeçalho de autorização; provedores cujo webhook não o aceita
	// (GitHub) não recebem esse gancho e dependem do gatilho próprio do destino; sem destino não há o que acionar
	deploy := env.Version.Publishes() && repo.Capabilities().WebhookAuthHeader
	if deploy {
		pub, err := d.publisher(ctx, env)
		if err != nil {
			return nil, err
		}
		hookURL, auth, err := pub.DeployHookURL(ctx, d.remoteApp(env))
		if err != nil {
			return nil, err
		}
		if err := repo.EnsureWebhook(ctx, rr, providers.Webhook{URL: hookURL, AuthHeader: auth.Value, Events: []string{"push"}}); err != nil {
			return nil, err
		}
	}
	conn := repo.Name()
	publicURL, masterKey := d.PublicURL, d.MasterKey
	if d.PublicURLFor != nil {
		publicURL = d.PublicURLFor(ctx)
	}
	if d.MasterKeyFor != nil {
		masterKey = d.MasterKeyFor(ctx)
	}
	if publicURL != "" {
		scan := strings.TrimRight(publicURL, "/") + "/hooks/repo/" + url.PathEscape(conn) + "/" + url.PathEscape(env.App.ID)
		if err := repo.EnsureWebhook(ctx, rr, providers.Webhook{URL: scan, Secret: HookSecret(masterKey, env.App.ID), Events: []string{"push"}}); err != nil {
			return nil, err
		}
	}
	return map[string]any{"deploy": deploy, "scan": publicURL != ""}, nil
}

func (d *StepDeps) firstPublication(ctx context.Context, env *Env) (map[string]any, error) {
	if !env.Version.Publishes() {
		return map[string]any{"skipped": true}, nil
	}
	if d.DetectEnv != nil {
		_ = d.DetectEnv(ctx, env.App.OrgID, env.App.ID) // melhor esforço: o admin pode reler as variáveis depois
	}
	pub, err := d.publisher(ctx, env)
	if err != nil {
		return nil, err
	}
	app := d.remoteApp(env)
	poll, timeout := d.Poll, d.DeployTimeout
	if poll <= 0 {
		poll = 5 * time.Second
	}
	if timeout <= 0 {
		timeout = 5 * time.Minute
	}
	deadline := time.Now().Add(timeout)
	for {
		st, err := pub.LatestDeployment(ctx, app)
		if err != nil {
			return nil, err
		}
		if st.Final() {
			if err := d.Apps.SetPublication(ctx, env.App.ID, st.State); err != nil {
				return nil, err
			}
			if st.State == "failed" {
				return nil, Fail("publication_failed", fmt.Errorf("a primeira publicação falhou: %s", st.Message))
			}
			return map[string]any{"status": st.State}, nil
		}
		if time.Now().After(deadline) {
			return nil, Fail("publication_timeout", fmt.Errorf("a primeira publicação não terminou em %s", timeout))
		}
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-time.After(poll):
		}
	}
}
