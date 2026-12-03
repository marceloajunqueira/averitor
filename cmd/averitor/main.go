// Comando averitor: servidor da plataforma e utilitários (averitor scan).
package main

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"runtime/debug"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/averitor/averitor/internal/aikeys"
	"github.com/averitor/averitor/internal/alerts"
	"github.com/averitor/averitor/internal/api"
	"github.com/averitor/averitor/internal/appaccess"
	"github.com/averitor/averitor/internal/appenv"
	"github.com/averitor/averitor/internal/apps"
	"github.com/averitor/averitor/internal/areas"
	"github.com/averitor/averitor/internal/audit"
	"github.com/averitor/averitor/internal/auth"
	"github.com/averitor/averitor/internal/backups"
	"github.com/averitor/averitor/internal/branding"
	"github.com/averitor/averitor/internal/config"
	"github.com/averitor/averitor/internal/connections"
	"github.com/averitor/averitor/internal/diag"
	"github.com/averitor/averitor/internal/gateway"
	"github.com/averitor/averitor/internal/gittokens"
	"github.com/averitor/averitor/internal/imageupdate"
	"github.com/averitor/averitor/internal/instancebackup"
	"github.com/averitor/averitor/internal/jobs"
	"github.com/averitor/averitor/internal/logging"
	"github.com/averitor/averitor/internal/metrics"
	"github.com/averitor/averitor/internal/offsite"
	"github.com/averitor/averitor/internal/orgctx"
	"github.com/averitor/averitor/internal/platform"
	"github.com/averitor/averitor/internal/providers"
	"github.com/averitor/averitor/internal/providers/access/cloudflare"
	"github.com/averitor/averitor/internal/providers/publisher/coolify"
	"github.com/averitor/averitor/internal/providers/repo/gitea"
	"github.com/averitor/averitor/internal/providers/repo/github"
	"github.com/averitor/averitor/internal/provisioning"
	"github.com/averitor/averitor/internal/proxy"
	"github.com/averitor/averitor/internal/pubbackup"
	"github.com/averitor/averitor/internal/publications"
	"github.com/averitor/averitor/internal/pushes"
	"github.com/averitor/averitor/internal/recipes"
	defaultrecipe "github.com/averitor/averitor/internal/recipes/default"
	"github.com/averitor/averitor/internal/runtime/docker"
	"github.com/averitor/averitor/internal/scan"
	"github.com/averitor/averitor/internal/scheduler"
	"github.com/averitor/averitor/internal/settings"
	"github.com/averitor/averitor/internal/tenantlife"
	"github.com/averitor/averitor/internal/tenantlimits"
	"github.com/averitor/averitor/internal/users"
	"github.com/averitor/averitor/internal/workspaces"
	"github.com/averitor/averitor/internal/wshosts"
	"github.com/averitor/averitor/web"
)

const sessionTTL = 7 * 24 * time.Hour

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	// o log sai por uma fila: se o Docker parar de ler a saída do contêiner, o Averitor não trava junto
	out := logging.NewAsync(os.Stdout, 4096)
	log := slog.New(slog.NewJSONHandler(out, nil))
	err := run(ctx, os.Args[1:], log)
	if err != nil {
		log.Error("averitor encerrou com erro", "err", err)
	}
	out.Close(3 * time.Second)
	if err != nil {
		os.Exit(1)
	}
}

func run(ctx context.Context, args []string, log *slog.Logger) error {
	if len(args) > 0 {
		switch args[0] {
		case "scan":
			return scan.RunCLI(ctx, args[1:], os.Stdout)
		case "convert-to-multi-tenant":
			return runConvert(ctx, args[1:], os.Stdout, os.Getenv)
		case "tenant":
			return runTenant(ctx, args[1:], os.Stdout, os.Getenv)
		case "restore":
			return runRestore(ctx, args[1:], os.Stdout, os.Getenv)
		case "agent":
			return runAgent(ctx, log, os.Getenv)
		case "gateway":
			gcfg, err := gateway.ConfigFromEnv(os.Getenv)
			if err != nil {
				return err
			}
			return gateway.Run(gcfg, log)
		default:
			return fmt.Errorf("comando desconhecido: %s", args[0])
		}
	}
	return serve(ctx, log)
}

func serve(ctx context.Context, log *slog.Logger) error {
	if os.Getenv("GOMEMLIMIT") == "" {
		debug.SetMemoryLimit(400 << 20) // orçamento total de 512 MB (constituição, princípio I)
	}

	cfg, err := config.Load(os.Getenv)
	if err != nil {
		return err
	}
	// A plataforma abre platform.db, migra a instalação anterior (um averitor.db) para o primeiro tenant, resolve o modo e abre
	// o banco do tenant. No standalone o banco roteado usa o tenant único como padrão e todo o trabalho em segundo plano
	// herda o tenant do contexto, então o restante do arranque funciona como com o banco único.
	rt, err := platform.Boot(ctx, cfg, log)
	if err != nil {
		return err
	}
	defer rt.Close()
	d := rt.DB
	// No multi-tenant não há tenant único: cada requisição acha o seu pelo host, e o trabalho em segundo plano roda por tenant.
	multi := rt.Mode == platform.MultiTenant
	var org orgctx.Resolver = platform.HostResolver{Index: rt.Hosts}
	singleOrg := rt.TenantID
	if !multi {
		org = orgctx.Single{OrgID: singleOrg}
		ctx = orgctx.With(ctx, singleOrg)
	}
	sealer := rt.Sealer
	us := users.New(d)
	if !multi && cfg.BootstrapAdminEmail != "" {
		if _, err := us.EnsureBootstrapAdmin(ctx, singleOrg, cfg.BootstrapAdminEmail); err != nil {
			return err
		}
	}

	sessions := auth.NewSessions(d, cfg.SecretKey, sessionTTL).WithKeyFunc(rt.SessionKey)
	webFS, err := web.Dist()
	if err != nil {
		return err
	}

	auditRec := audit.New(d)
	registry := providers.NewRegistry(nil)
	connSvc := connections.New(d, sealer, registry)
	registry.SetSource(connSvc)
	registry.RegisterRepo("gitea", gitea.New)
	registry.RegisterRepo("github", github.New)
	registry.RegisterPublisher("coolify", coolify.New)
	registry.RegisterAccess("cloudflare", cloudflare.New)
	registry.SetIdentityTester(auth.TestIdentity)
	registry.SetBackupTester(offsite.Test)
	alertSvc := alerts.New(d)
	settingsSvc := settings.New(d)
	aiKeySvc := aikeys.New(d, sealer, nil)
	logins := &auth.ConnLogins{Conns: connSvc, RedirectURL: cfg.PublicURL + "/auth/callback",
		RedirectFor: func(ctx context.Context) string { return rt.PublicURL(ctx) + "/auth/callback" }}
	gitTokens := &gittokens.Store{DB: d, Sealer: sealer, Logins: logins, Conns: connSvc}
	if !multi {
		legacyDomains, err := settingsSvc.LegacyAllowedDomains(ctx, singleOrg)
		if err != nil {
			return err
		}
		if cfg.OIDC.Configured() {
			if err := logins.EnsureDefault(ctx, singleOrg, cfg.OIDC, legacyDomains); err != nil {
				return fmt.Errorf("criar o login padrão: %w", err)
			}
		}
	}
	areaRepo, appRepo, recipeRepo := areas.NewRepo(d), apps.NewRepo(d), recipes.NewRepo(d)
	for _, id := range cfg.EnabledAgents {
		if _, ok := recipes.Agent(id); !ok {
			log.Warn("ENABLE_AGENTS cita um agente desconhecido", "agent", id)
			continue
		}
		recipes.SetAgentReleased(id, true)
	}
	recipeSvc := &recipes.Service{Repo: recipeRepo, Areas: areaRepo, Conns: connSvc, Audit: auditRec}
	seeder := &defaultrecipe.Seeder{Recipes: recipeSvc, Conns: connSvc, Flags: settingsSvc}
	seedDefault := func(ctx context.Context, orgID string) {
		if _, err := seeder.EnsureDefault(ctx, orgID); err != nil {
			log.Error("não foi possível semear a Receita padrão", "err", err)
		}
	}
	if multi {
		for _, id := range rt.TenantIDs(ctx) {
			seedDefault(orgctx.With(ctx, id), id)
		}
	} else {
		seedDefault(ctx, singleOrg)
	}
	dockerClient, err := docker.New(docker.Config{
		Host: cfg.DockerHost, DataDir: cfg.DataDir, HostPath: cfg.DataHostPath, HelperImage: cfg.WorkspaceImage, UID: cfg.WorkspaceUID, AIProxy: cfg.AIProxy,
	})
	if err != nil {
		return fmt.Errorf("configurar cliente Docker: %w", err)
	}
	defer dockerClient.Close()
	// o Docker é requisito: sem ele nenhum ambiente nasce, então é melhor não subir do que subir quebrado
	if err := dockerClient.Ping(ctx); err != nil {
		return fmt.Errorf("o Docker é obrigatório e não responde em %s (ajuste DOCKER_HOST ou inicie o Docker): %w", cfg.DockerHost, err)
	}
	if n, err := dockerClient.MigrateLocalLayout(); err != nil {
		log.Warn("migração do layout local dos backups", "err", err)
	} else if n > 0 {
		log.Info("backups dos ambientes movidos para backups/workspaces", "pastas", n)
	}
	// backup e monitoramento dos apps publicados (spec 007): os adaptadores de publicação enxergam o Docker local por aqui
	registry.SetContainers(dockerClient)
	if err := dockerClient.RemoveOrphanHelpers(ctx); err != nil {
		log.Warn("limpeza de auxiliares de backup de apps publicados", "err", err)
	}
	if err := dockerClient.PurgeStalePublishedTmp(24*time.Hour, time.Now()); err != nil {
		log.Warn("limpeza de pastas temporárias de backup de apps publicados", "err", err)
	}
	if cfg.DataHostPathAuto {
		hostPath, err := dockerClient.DetectHostPath(ctx)
		if err != nil {
			return fmt.Errorf("descobrir onde /data está no host (defina DATA_HOST_PATH): %w", err)
		}
		log.Info("diretório de dados no host", "path", hostPath)
	}

	// hosts de ambientes (spec 005): o servidor local é o host padrão; os remotos entram pela central ou pela operação do admin.
	hosts, err := newHostsWiring(ctx, cfg, log, rt, dockerClient)
	if err != nil {
		return err
	}
	hosts.Placer.PerTenant = multi // no multi-tenant o servidor é do tenant (spec 006)
	brandSvc := &branding.Service{DB: d}
	stepDeps := &provisioning.StepDeps{
		Providers: registry, Conns: connSvc, Runtime: hosts.Router, Keys: &provisioning.Keys{DB: d, Sealer: sealer}, DefaultImage: cfg.WorkspaceImage, ImageFor: cfg.ImageForSuffix,
		Apps: appRepo, Areas: areaRepo, Users: us, PublicURL: cfg.PublicURL, MasterKey: cfg.SecretKey, Brand: brandSvc,
		PublicURLFor: rt.PublicURL, MasterKeyFor: rt.SecretKey,
	}
	queue := &jobs.Queue{
		Limits: map[string]int{
			jobs.ClassProvision: cfg.ProvisionConcurrency, jobs.ClassStart: cfg.StartConcurrency, jobs.ClassStop: cfg.StopConcurrency, jobs.ClassDelete: cfg.DeleteConcurrency,
		},
		Timeouts: map[string]time.Duration{jobs.ClassStart: 20 * time.Minute, jobs.ClassStop: 5 * time.Minute, jobs.ClassDelete: 30 * time.Minute},
	}
	engine := &provisioning.Engine{
		Queue: queue, DB: d, Apps: appRepo, Areas: areaRepo, Recipes: recipeRepo, Settings: settingsSvc, Alerts: alertSvc, Log: log,
		Pipeline: map[string][]provisioning.Step{provisioning.KindCreate: stepDeps.CreatePipeline()},
	}
	if multi {
		engine.Tenants = rt.TenantIDs
	}
	appSvc := &apps.Service{Repo: appRepo, Areas: areaRepo, Recipes: recipeRepo, AIKeys: aiKeySvc, DefaultImage: cfg.WorkspaceImage, ImageFor: cfg.ImageForSuffix, Starter: engine, Audit: auditRec}
	limitsStore := &tenantlimits.Store{DB: rt.Plat}
	if multi { // a cota do tenant vale também ao criar apps (spec 006); o standalone não tem cota
		appSvc.Limits = &tenantlimits.Guard{Store: limitsStore,
			CountApps: func(ctx context.Context, id string) (int, error) {
				list, err := appRepo.List(ctx, id)
				return len(list), err
			},
			Moving: func(ctx context.Context, id string) bool {
				moving, _ := hosts.Store.TenantMoving(ctx, id)
				return moving
			}}
	}
	syncer := &areas.Syncer{Areas: areaRepo, Users: us, Mirrors: appRepo, Repos: registry, Log: log}
	areaSvc := &areas.Service{Repo: areaRepo, Audit: auditRec}
	areasUsersAPI := &api.AreasUsersAPI{Areas: areaSvc, Users: us, Audit: auditRec}
	// sem GATEWAY_TOKEN e GATEWAY_KEY o gateway não é usado e o acesso aos apps é controlado por fora
	// provedor de acesso externo (Cloudflare Zero Trust): a primeira conexão do tipo access que está ligada
	accessConn := func(ctx context.Context, orgID string) *connections.Connection {
		list, err := connSvc.List(ctx, orgID, connections.KindAccess)
		if err != nil {
			return nil
		}
		for i := range list {
			var c struct {
				Enabled *bool `json:"enabled"`
			}
			_ = json.Unmarshal(list[i].Config, &c)
			if c.Enabled == nil || *c.Enabled {
				return &list[i]
			}
		}
		return nil
	}
	// sem gateway e sem provedor de acesso, o acesso aos apps é controlado por fora e o Averitor não mexe nele
	externalAccess := func(ctx context.Context, orgID string) bool {
		return !cfg.GatewayEnabled() && accessConn(ctx, orgID) == nil
	}
	appsAPI := &api.AppsAPI{Svc: appSvc, Areas: areaRepo, Engine: engine, External: externalAccess, KeyAreas: aiKeySvc}
	diskDeps := &scheduler.DiskDeps{DB: d, Apps: appRepo, Recipes: recipeRepo, Alerts: alertSvc, Settings: settingsSvc, Measure: hosts.Router.DiskUsage}

	lock := &workspaces.Lock{DB: d}
	appsAPI.Lock = lock
	windows := &workspaces.Windows{DB: d, Apps: appRepo, Lock: lock, Settings: settingsSvc}
	wsSvc := &workspaces.Service{
		Apps: appRepo, Areas: areaRepo, Recipes: recipeRepo, Settings: settingsSvc, AIKeys: aiKeySvc, DefaultImage: cfg.WorkspaceImage, ImageFor: cfg.ImageForSuffix, Keys: stepDeps.Keys, Lock: lock, Windows: windows,
		Runtime: hosts.Router, Alerts: alertSvc, Disk: diskDeps, Audit: auditRec, DB: d, Queue: queue, Git: gitTokens, Conns: connSvc, Brand: brandSvc,
		Placer: hosts.Service, Transport: hosts.Router.Transport, Probe: hosts.Router.PortOpen,
	}
	wsAPI := &api.WorkspacesAPI{Svc: wsSvc}
	wsSvc.GateReady = true
	wsSvc.HostMemory = metrics.ReadHostMemory
	appsAPI.DisplayState = wsSvc.DisplayState
	backupSvc := &backups.Service{Runtime: hosts.Router, Stopper: wsSvc, Apps: appRepo, Settings: settingsSvc, Alerts: alertSvc, Audit: auditRec, DB: d, Log: log, Ctx: ctx, Remotes: &offsite.Resolver{Conns: connSvc}}
	backupsAPI := &api.BackupsAPI{Svc: backupSvc}
	var publishedBackupsAPI *api.PublishedBackupsAPI // criado depois do serviço dos apps publicados
	instanceAPI, instanceSvc, standardBackup := buildInstanceBackup(ctx, rt, cfg, log, multi, settingsSvc, connSvc, alertSvc, auditRec)
	backupSvc.Default = standardBackup // no multi-tenant, o Averitor Padrão é o destino escolhido na central
	windows.OnLastClosed = wsSvc.OnLastWindowClosed
	mover := &apps.Mover{Apps: appRepo, Areas: areaRepo, Recipes: recipeRepo, Repos: registry, Audit: auditRec,
		OnAreaChanged: func(ctx context.Context, orgID, areaID string) {
			go func() { _ = syncer.SyncArea(context.WithoutCancel(ctx), orgID, areaID) }()
		}}
	deleter := &apps.Deleter{Apps: appRepo, Recipes: recipeRepo, Repos: registry, Publisher: registry, Audit: auditRec, Workspace: workspaceRemover{wsSvc, hosts.Router, backupSvc, hosts.Placer, hosts}, Queue: queue, Alerts: alertSvc}
	organizeAPI := &api.OrganizeAPI{Areas: areaSvc, Mover: mover, Deleter: deleter}
	areaSvc.OnMembersChanged = func(ctx context.Context, orgID, areaID string) {
		go func() {
			if err := syncer.SyncArea(context.WithoutCancel(ctx), orgID, areaID); err != nil {
				log.Warn("sincronização da área com o provedor falhou; o reconciliador tenta de novo", "err", err)
			}
		}()
	}
	areaSvc.OnMemberRemoved = func(ctx context.Context, orgID, areaID, userID string) {
		if err := wsSvc.RevokeUser(ctx, orgID, areaID, userID); err != nil {
			log.Warn("não foi possível encerrar as janelas de quem saiu da área", "err", err)
		}
	}
	editorProxy := &proxy.Proxy{Apps: appRepo, Areas: areaRepo, Lock: lock, Windows: windows, Recipes: recipeRepo, Git: wsSvc, Addr: docker.Addr, Transport: hosts.Router.Transport, Base: cfg.BasePath, Secret: cfg.SecretKey, PreviewPort: wsSvc.PreviewPortFor}
	targets := &publications.Resolver{Apps: appRepo, Recipes: recipeRepo, Providers: registry}
	envRepo := appenv.NewRepo(d, sealer)
	pubSvc := &publications.Service{
		Repo: publications.NewRepo(d), Targets: targets, Apps: appRepo, Audit: auditRec, Alerts: alertSvc, Settings: settingsSvc,
		SecretValues: envRepo.SecretValues, Ctx: ctx, Log: log,
	}
	envSvc := &appenv.Service{Repo: envRepo, Targets: targets, Pubs: pubSvc, Audit: auditRec, Alerts: alertSvc}
	pubSvc.Preflight = envSvc.Preflight
	// backup, restauração, limite de volumes e monitoramento dos apps publicados (spec 007); o limite é o padrão da instalação no
	// standalone e o da central (com exceções por tenant) no multi-tenant
	var volumeLimits pubbackup.LimitSource = pubbackup.StandaloneLimits{Settings: settingsSvc}
	if multi {
		volumeLimits = pubbackup.PlatformLimits{DB: rt.Plat}
	}
	pubRepo := &pubbackup.Repo{DB: d}
	pubBackupSvc := &pubbackup.Service{
		Repo: pubRepo, Apps: appRepo, Targets: targets, Docker: dockerClient, Dest: backupSvc, Settings: settingsSvc,
		Limiter: &pubbackup.Limiter{Repo: pubRepo, Source: volumeLimits}, Alerts: alertSvc, Audit: auditRec,
		Key: rt.Keyring.TenantKey, Log: log, Ctx: ctx, Concurrency: cfg.PublishedBackupConcurrency,
	}
	pubSvc.VolumeGate = pubBackupSvc
	envSvc.Gate = pubBackupSvc
	wsSvc.Publications = pubSvc.Repo
	pubSvc.OnFinished = func(ctx context.Context, p publications.Publication, res publications.Result) {
		wsSvc.SyncPublicationError(ctx, p.AppID, res.State == publications.StateFailed, res.FailedStage, res.LogTail)
	}
	stepDeps.DetectEnv = func(ctx context.Context, orgID, appID string) error {
		_, err := envSvc.Detect(ctx, orgID, appID)
		return err
	}
	pushSvc := &pushes.Service{Repo: pushes.NewRepo(d), Users: us, Locks: lock, Apps: appRepo, Audit: auditRec, Bot: botLogin(registry, recipeRepo, connSvc)}
	terminal := &workspaces.TerminalHandler{Apps: appRepo, Windows: windows,
		Open: func(ctx context.Context, appID string, cols, rows uint) (workspaces.TTYSession, error) {
			return hosts.Router.OpenTTY(ctx, appID, []string{"/bin/bash", "-l"}, cols, rows)
		}}
	auditAPI := &api.AuditAPI{DB: d}
	retention := &scheduler.RetentionJob{DB: d, Settings: settingsSvc,
		PurgePublications: func(ctx context.Context, orgID string, keep int, older time.Time) error {
			_, err := pubSvc.Repo.Purge(ctx, orgID, keep, older)
			return err
		},
		PurgePushes: func(ctx context.Context, orgID, before string) error {
			_, err := pushSvc.Repo.Purge(ctx, orgID, before)
			return err
		}}
	brandingAPI := &api.BrandingAPI{Svc: brandSvc, Audit: auditRec}
	imageSvc := &imageupdate.Service{DB: d, Runtime: hosts.Router, Ctx: ctx, Images: func() []string {
		refs := []string{cfg.WorkspaceImage}
		for _, a := range recipes.Agents() {
			if a.ImageSuffix != "" {
				refs = append(refs, cfg.ImageForSuffix(a.ImageSuffix))
			}
		}
		return refs
	}}
	imageAPI := &api.ImageUpdateAPI{Svc: imageSvc}
	aiUsageAPI := &api.AIUsageAPI{DB: d, Enabled: cfg.AIProxy}
	opsAPI := &api.OperationsAPI{DB: d, Apps: appRepo, Areas: areaRepo, Recipes: recipeRepo, Settings: settingsSvc, Lock: lock, Alerts: alertSvc, Queue: queue, DataDir: cfg.DataDir}
	if multi { // no multi-tenant a Operação do tenant mostra a cota, nunca o servidor (spec 006)
		opsAPI.Quota = func(ctx context.Context, tenantID string) (*tenantlimits.View, bool) {
			v, err := limitsStore.View(ctx, tenantID)
			return v, err == nil
		}
	}
	collector := &metrics.Collector{DB: d, Apps: appRepo, Settings: settingsSvc, Stats: hosts.Router.Stats, Published: pubBackupSvc}
	opsAPI.Published = pubBackupSvc
	aiProbe := &scheduler.AIKeyProbe{Keys: aiKeySvc, Alerts: alertSvc, Validate: aikeys.HTTPValidator{Client: &http.Client{Timeout: 15 * time.Second}}.Validate}
	aiKeysAPI := &api.AIKeysAPI{Svc: aiKeySvc, Audit: auditRec}
	scanSvc := &scan.Service{
		DB: d, Apps: appRepo, Areas: areaRepo, Recipes: recipeRepo, Repos: registry, Alerts: alertSvc,
		TmpDir: filepath.Join(cfg.DataDir, "tmp", "scan"), Runner: scan.SubprocessRunner{}.Run,
	}
	securityAPI := &api.SecurityAPI{Scan: scanSvc}
	hooksAPI := &api.HooksAPI{Apps: appRepo, MasterKey: cfg.SecretKey, MasterKeysFor: rt.HookKeys, Pushes: pushSvc, Pubs: pubSvc, Env: envSvc, Gate: pubBackupSvc, Ctx: ctx, Log: log,
		OnPush: func(_ context.Context, orgID, appID string) { scanSvc.Enqueue(orgID, appID, scan.TriggerPush) }}
	forTenants(ctx, multi, rt, func(tctx context.Context) {
		if err := wsSvc.Reconcile(tctx); err != nil {
			log.Warn("não foi possível reconciliar os ambientes com o Docker", "err", err)
		}
	})

	recipesAPI := &api.RecipesAPI{Svc: recipeSvc, AIKeys: aiKeySvc, Brand: brandSvc, Settings: settingsSvc, Updater: &apps.RecipeUpdater{Apps: appRepo, Recipes: recipeRepo, Audit: auditRec}}
	googleDriveAPI := &api.GoogleDriveAPI{Conns: connSvc, Audit: auditRec, Log: log, PublicURL: cfg.PublicURL, BasePath: cfg.BasePath,
		MasterKey: cfg.SecretKey, PublicURLFor: rt.PublicURL, MasterKeyFor: rt.SecretKey}
	githubAppAPI := &api.GitHubAppAPI{Conns: connSvc, Audit: auditRec, Log: log, PublicURL: cfg.PublicURL, BasePath: cfg.BasePath,
		MasterKey: cfg.SecretKey, PublicURLFor: rt.PublicURL, MasterKeyFor: rt.SecretKey, AfterConnectionCreated: seedDefault}
	connAPI := &api.ConnectionsAPI{Conns: connSvc, Settings: settingsSvc, Audit: auditRec, AfterConnectionCreated: seedDefault}
	publicationAPI := &api.PublicationAPI{Apps: appRepo, Areas: areaRepo, Env: envSvc, Pubs: pubSvc, External: externalAccess,
		PushedBy: func(r *http.Request, pushID string) string {
			return pushSvc.Name(r.Context(), r.PathValue("id"), pushID)
		}}

	// acesso aos apps publicados: login dos apps (instância própria, retorno em /apps-auth/callback), serviço e gateway
	heartbeats := &appaccess.Heartbeats{}
	appLogins := &auth.ConnLogins{Conns: connSvc, RedirectURL: cfg.PublicURL + "/apps-auth/callback", ForApps: true,
		RedirectFor: func(ctx context.Context) string { return rt.PublicURL(ctx) + "/apps-auth/callback" }}
	appLoginConn := func(ctx context.Context, orgID string) *connections.Connection {
		st, err := settingsSvc.Get(ctx, orgID)
		if err != nil || st.AppLoginConnectionID == "" {
			return nil
		}
		c, err := connSvc.Get(ctx, orgID, st.AppLoginConnectionID)
		if err != nil || c.Kind != connections.KindIdentity {
			return nil
		}
		var lc struct {
			Enabled *bool `json:"enabled"`
		}
		_ = json.Unmarshal(c.Config, &lc)
		if lc.Enabled != nil && !*lc.Enabled {
			return nil
		}
		return c
	}
	accessSvc := &appaccess.Service{External: externalAccess, Repo: appaccess.NewRepo(d), DB: d, Apps: appRepo, Areas: areaRepo, Users: us, Settings: settingsSvc, Audit: auditRec,
		Domains:         accessDomains(accessConn, appLoginConn),
		LoginConfigured: func(ctx context.Context, orgID string) bool { return appLoginConn(ctx, orgID) != nil },
		Upstream: func(ctx context.Context, orgID string, app *apps.App) string {
			ver, err := recipeRepo.GetVersion(ctx, app.RecipeVersionID)
			if err != nil {
				return ""
			}
			if !ver.Publishes() {
				return ""
			}
			c, err := connSvc.Get(ctx, orgID, ver.PublisherConnectionID)
			if err != nil {
				return ""
			}
			var pc struct {
				Upstream string `json:"gatewayUpstream"`
			}
			_ = json.Unmarshal(c.Config, &pc)
			return pc.Upstream
		}}
	var gwKeys *gateway.Keys
	if cfg.GatewayEnabled() {
		if gwKeys, err = gateway.NewKeys(cfg.GatewayKey); err != nil {
			return err
		}
	}
	accessSyncer := &appaccess.Syncer{DB: d, Svc: accessSvc, Log: log,
		Provider: func(ctx context.Context, orgID string) (providers.AccessProvider, string, error) {
			c := accessConn(ctx, orgID)
			if c == nil {
				return nil, "", nil
			}
			p, err := registry.Access(ctx, orgID, c.ID)
			return p, c.Provider, err
		}}
	accessSvc.ProviderName = func(ctx context.Context, orgID string) string {
		if c := accessConn(ctx, orgID); c != nil {
			return c.Provider
		}
		if cfg.GatewayEnabled() {
			return "gateway"
		}
		return ""
	}
	accessSvc.OnChange = func(orgID, appID string) {
		go func() {
			tctx := orgctx.With(ctx, orgID)
			if err := accessSyncer.SyncApp(tctx, orgID, appID); err != nil && ctx.Err() == nil {
				log.Warn("não foi possível sincronizar o acesso do app", "app", appID, "err", err)
			}
		}()
	}
	deleter.AccessRemover = accessSyncer.Remove
	accessAPI := &api.AppAccessAPI{Syncer: accessSyncer, Svc: accessSvc, Apps: appRepo, Settings: settingsSvc, Logins: appLogins, Keys: gwKeys, Token: cfg.GatewayToken,
		Heartbeats: heartbeats, PublicURL: cfg.PublicURL, PublicURLFor: rt.PublicURL, Secure: strings.HasPrefix(strings.ToLower(cfg.PublicURL), "https://"), Audit: auditRec, Log: log}
	publicationAPI.Extra = append(publicationAPI.Extra, accessAPI.MountManage)
	publicationAPI.Heartbeats = heartbeats

	sched := scheduler.New(15*time.Second, log)
	// per registra a tarefa de um tenant: uma vez no standalone e uma vez por tenant ativo no multi-tenant, cada uma com o contexto
	// do tenant e com a falha isolada das outras.
	per := func(name string, every, timeout time.Duration, run func(ctx context.Context) error) {
		switch {
		case multi:
			sched.RegisterPerTenant(name, every, timeout, run)
		case timeout > 0:
			sched.RegisterTimeout(name, every, timeout, run)
		default:
			sched.Register(name, every, run)
		}
	}
	if multi {
		sched.SetTenants(rt.TenantIDs)
		sched.SetRecorder(platform.JobRecorder{DB: rt.Plat})
		// um tenant criado por outro processo (a importação pela linha de comando) passa a valer sem reiniciar o servidor
		sched.Register("recarregar-tenants", 30*time.Second, rt.Refresh)
	}
	// hosts de ambientes (spec 005): saúde a cada 30 s (3 falhas seguidas = indisponível), reconciliação a cada 5 min e ao voltar,
	// e as colocações dos ambientes que já existiam, criadas uma vez ao subir
	if err := hosts.backfillPlacements(ctx, multi, rt, appRepo, recipeRepo, settingsSvc); err != nil {
		log.Warn("não foi possível registrar a colocação dos ambientes existentes", "err", err)
	}
	sched.Register("hosts-saude", cfg.Hosts.HealthInterval, hosts.Health.Run)
	sched.Register("hosts-reconciliar", cfg.Hosts.ReconcileInterval, func(ctx context.Context) error {
		return hosts.Health.Reconcile(ctx, false, cfg.Hosts.ReconcileInterval)
	})
	sched.Register("hosts-colocacoes", time.Hour, func(ctx context.Context) error {
		return hosts.backfillPlacements(ctx, multi, rt, appRepo, recipeRepo, settingsSvc)
	})
	per("sincronizar-acesso", time.Minute, 0, func(ctx context.Context) error { return accessSyncer.SyncAll(ctx, tenantOf(ctx)) })
	per("saude-acesso-apps", time.Minute, 0, (&scheduler.GatewayJob{
		DB: d, Alerts: alertSvc, External: externalAccess, GatewayAlive: heartbeats.Alive,
		ProtectedApps: func(ctx context.Context, orgID string) (int, error) {
			var n int
			err := d.Read.QueryRowContext(ctx, `SELECT COUNT(*) FROM apps WHERE org_id = ? AND visibility = 'protected'`, orgID).Scan(&n)
			return n, err
		},
		LoginProblem: func(ctx context.Context, orgID string) string {
			c := appLoginConn(ctx, orgID)
			if c == nil {
				return "login_not_configured"
			}
			if err := auth.TestIdentity(ctx, *c, ""); err != nil {
				return "login_discovery_failed"
			}
			return ""
		}}).Run)
	per("sessoes-expiradas", time.Hour, 0, sessions.PurgeExpired)
	sched.Register("reselar-segredos", time.Hour, rt.ResealLegacy)
	per("imagens-ambiente", 6*time.Hour, 30*time.Minute, func(ctx context.Context) error {
		if err := imageSvc.Check(ctx, tenantOf(ctx)); err != nil && !errors.Is(err, imageupdate.ErrBusy) {
			return err
		}
		return nil
	})
	per("disco", 5*time.Minute, 30*time.Minute, scheduler.DiskJob(diskDeps))
	per("janelas-e-ttl", 15*time.Second, 0, wsSvc.Sweep)
	per("metricas", 30*time.Second, 0, collector.Collect)
	if multi { // consumo agregado por tenant para a central e para a admissão da cota (spec 006)
		usageJob := &tenantlimits.UsageJob{Plat: rt.Plat, TenantOf: tenantOf, Workspaces: appRepo.Workspaces,
			Latest: func(ctx context.Context, id string) (int64, int64, int64, string, error) {
				return metrics.Latest(ctx, d, "workspace", id)
			},
			CountApps: func(ctx context.Context, id string) (int, error) {
				list, err := appRepo.List(ctx, id)
				return len(list), err
			}}
		per("uso-tenants", 30*time.Second, 0, usageJob.Run)
		tenantName := func(ctx context.Context, id string) string {
			var n string
			_ = rt.Plat.Read.QueryRowContext(ctx, `SELECT name FROM tenants WHERE id = ?`, id).Scan(&n)
			return n
		}
		limitsJob := &tenantlimits.AlertsJob{Store: limitsStore, TenantOf: tenantOf,
			TenantAlert: func(ctx context.Context, id, kind, limit string, band int) error {
				sev := alerts.SeverityMedium
				if band >= 100 {
					sev = alerts.SeverityHigh
				}
				return alertSvc.Create(ctx, alerts.Alert{OrgID: id, Kind: kind, Severity: sev, MessageKey: "alert." + kind, Params: map[string]any{"limit": limit}})
			},
			PlatformAlert: func(ctx context.Context, id, limit string, band int) error {
				sev := "medium"
				if band >= 100 {
					sev = "high"
				}
				_, err := hosts.Alerts.Create(ctx, platform.Alert{Kind: "tenant_over_limit", TenantID: id, Severity: sev, MessageKey: "alert.tenant_over_limit",
					Params: map[string]any{"tenant": tenantName(ctx, id), "limit": limit, "band": band}})
				return err
			}}
		per("limites-tenant", time.Minute, 0, limitsJob.Run)
		overcommit := &tenantlimits.OvercommitJob{Store: limitsStore, Alert: func(ctx context.Context, o tenantlimits.Overcommit) error {
			_, err := hosts.Alerts.Create(ctx, platform.Alert{Kind: "limits_overcommit", Severity: "medium", MessageKey: "alert.limits_overcommit", Params: map[string]any{"host": o.HostName}})
			return err
		}}
		sched.Register("limites-sobrealocacao", time.Hour, overcommit.Run)
		sched.Register("hosts-amostras", 24*time.Hour, hosts.Store.PurgeOldSamples)
	}
	per("chave-ia", time.Hour, 0, aiProbe.Run)
	per("varredura-diaria", time.Hour, 0, scanSvc.Daily)
	per("retencao-auditoria", 24*time.Hour, 0, retention.Run)
	per("backup-diario", time.Hour, 6*time.Hour, backupSvc.RunDaily)
	per("backup-apps-publicados", time.Hour, 6*time.Hour, pubBackupSvc.RunDaily)
	sched.RegisterTimeout("backup-averitor", time.Hour, 45*time.Minute, instanceSvc.RunDaily)
	sched.Align("backup-diario", "backup-apps-publicados", "backup-averitor")
	per("sincronizar-areas", 5*time.Minute, 0, func(ctx context.Context) error {
		return syncer.SyncAll(ctx, func(ctx context.Context) ([]string, error) { return []string{tenantOf(ctx)}, nil })
	})

	publishedBackupsAPI = &api.PublishedBackupsAPI{Svc: pubBackupSvc, Settings: settingsSvc, Conns: connSvc, Areas: areaRepo, Audit: auditRec, Multi: multi}
	deps := api.Deps{
		Log: log, PublicURL: cfg.PublicURL, BasePath: cfg.BasePath, BootstrapMail: cfg.BootstrapAdminEmail,
		Org: org, Logins: logins, GitTokens: gitTokens, SetupToken: cfg.BootstrapToken, Sessions: sessions, Users: us, Areas: areaRepo, Apps: appRepo, Settings: settingsSvc, Web: webFS,
		SessionTTL: sessionTTL, Mode: string(rt.Mode),
		Mounts:   []func(*http.ServeMux, api.Guards){recipesAPI.Mount, connAPI.Mount, areasUsersAPI.Mount, appsAPI.Mount, wsAPI.Mount, organizeAPI.Mount, opsAPI.Mount, brandingAPI.Mount, securityAPI.Mount, auditAPI.Mount, aiKeysAPI.Mount, githubAppAPI.Mount, googleDriveAPI.Mount, publicationAPI.Mount, backupsAPI.Mount, publishedBackupsAPI.Mount, imageAPI.Mount, aiUsageAPI.Mount},
		Public:   []func(*http.ServeMux){hooksAPI.MountPublic, accessAPI.MountPublic},
		Proxy:    editorProxy,
		Terminal: terminal,
	}
	moves := &wshosts.MoveService{Store: hosts.Store, Router: hosts.Router, Ctx: ctx, Log: log, Env: hostMoveEnv{apps: appRepo, backups: backupSvc}}
	hosts.CleanupOld = moves.CleanupPending
	if err := moves.Recover(ctx); err != nil {
		log.Warn("não foi possível recuperar os movimentos de ambientes interrompidos", "err", err)
	}
	hostsAPI := &api.HostsAPI{
		PerTenant: multi,
		Svc:       &wshosts.Service{Store: hosts.Store, Router: hosts.Router, Sealer: rt.Keyring.Platform(), AIUpstream: cfg.AIProxyPublicURL},
		Audit:     &platform.Audit{DB: rt.Plat}, Alerts: hosts.Alerts, Moves: moves,
		Names: func(ctx context.Context, tenantID, appID string) (string, string) {
			var tn string
			_ = rt.Plat.Read.QueryRowContext(ctx, `SELECT name FROM tenants WHERE id = ?`, tenantID).Scan(&tn)
			if app, err := appRepo.Get(orgctx.With(ctx, tenantID), tenantID, appID); err == nil {
				return app.Name, tn
			}
			return "", tn
		},
	}
	var handler http.Handler
	if !multi { // no multi-tenant os hosts e o backup do Averitor ficam só na central
		deps.Mounts = append(deps.Mounts, hostsAPI.MountStandalone, instanceAPI.MountTenant)
	}
	if multi {
		// O primeiro acesso do tenant é por convite da central, e o token de instalação só vale na central.
		deps.SetupToken, deps.BootstrapMail = "", ""
		deps.Bootstrap = &platform.Invites{DB: rt.Plat}
		deps.TenantState = func(_ context.Context, id string) string { return rt.Hosts.StateOf(id) }
		support := &platform.Support{DB: rt.Plat}
		deps.Support, deps.Audit = support, auditRec
		accessSvc.Reserved = func(context.Context) map[string]bool { return rt.Hosts.Hosts() }
		accessSvc.OnConflict = func(host, a, b string) {
			log.Warn("rota de app descartada do snapshot do gateway: o host é de um portal ou de outro tenant", "host", host, "tenant", a, "outro", b)
		}
		if accessAPI.Enabled() {
			accessAPI.Fetch = gatewayFetch(rt, accessSvc, cfg.PortalUpstream)
		}
		life := &tenantlife.Env{Queue: queue, Apps: appRepo, Workspaces: wsSvc, Resolver: targets, Gate: pubBackupSvc, DataDir: cfg.DataDir, Remove: workspaceRemover{wsSvc, hosts.Router, backupSvc, hosts.Placer, hosts}.RemoveDataDir,
			Seed: func(ctx context.Context, id string) error { seedDefault(ctx, id); return nil }}
		tenantMoves := &wshosts.TenantMoveService{Store: hosts.Store, Router: hosts.Router, Log: log, Moves: moves, Env: tenantMoveEnv{life: life, apps: appRepo},
			Audit: func(ctx context.Context, action, tenantID string, details map[string]any) {
				_ = (&platform.Audit{DB: rt.Plat}).Record(ctx, platform.AuditEvent{Actor: "sistema", Action: action, TenantID: tenantID, TargetType: "tenant", TargetID: tenantID, Details: details})
			}}
		if err := tenantMoves.Recover(ctx); err != nil {
			log.Warn("não foi possível recuperar as movimentações de tenant interrompidas", "err", err)
		}
		go tenantMoves.Run(ctx)
		hooks := life.Hooks()
		removeData := hooks.RemoveData
		hooks.RemoveData = func(ctx context.Context, tenantID string) error { // a cópia antiga de um tenant movido sai junto com o tenant
			if err := removeData(ctx, tenantID); err != nil {
				return err
			}
			return tenantMoves.CleanupPending(ctx, tenantID)
		}
		opts := centralOptions{Support: support, Hooks: hooks, Moves: tenantMoves, Limits: limitsStore, Alerts: hosts.Alerts, Servers: wshosts.TenantHosts{Store: hosts.Store},
			Guard: func(ctx context.Context, tenantID string) error {
				if moving, err := hosts.Store.TenantMoving(ctx, tenantID); err != nil {
					return err
				} else if moving {
					return platform.ErrTenantMoving
				}
				return nil
			}}
		if accessAPI.Enabled() {
			opts.Gateway = accessAPI
		}
		opts.Hosts = hostsAPI
		opts.InstanceBackup = instanceAPI
		opts.VolumeLimits = &api.CentralVolumeLimits{Limits: pubbackup.PlatformLimits{DB: rt.Plat}, TenantDB: rt.Pool.DBFor}
		if ts, ok := standardBackup.(*instancebackup.TenantStandard); ok {
			opts.AfterRename = ts.Sync
		}
		opts.Ops = &api.PlatformOpsAPI{
			DB: d, Apps: appRepo, Areas: areaRepo, Recipes: recipeRepo, Settings: settingsSvc, Audit: &platform.Audit{DB: rt.Plat},
			ProtectPercent: cfg.ServerProtectPercent, DataDir: cfg.DataDir,
			Tenants:    func(ctx context.Context) ([]api.PlatformTenant, error) { return listTenants(ctx, rt) },
			Placements: func(ctx context.Context) (map[string][2]string, error) { return placementHosts(ctx, rt) },
			Stop: func(ctx context.Context, tenantID, appID, reason string) error {
				return wsSvc.RequestStop(ctx, tenantID, "", appID, reason)
			},
		}
		central, err := buildCentral(ctx, rt, cfg, log, webFS, opts)
		if err != nil {
			return err
		}
		handler = api.HostDispatch{Index: rt.Hosts, Central: central.Handler, Tenant: api.Router(deps), Log: log,
			Scheme: strings.ToLower(strings.SplitN(cfg.PublicURL, ":", 2)[0])}
	} else {
		handler = api.Router(deps)
	}
	inflight := &diag.Inflight{Log: log}
	srv := &http.Server{
		Addr:              cfg.ListenAddr,
		Handler:           inflight.Wrap(handler),
		ReadHeaderTimeout: 10 * time.Second,
		IdleTimeout:       120 * time.Second,
	}

	queue.Start(ctx)
	// o banco roteado do multi-tenant não responde sem tenant no contexto: as sondas usam o platform.db
	probeDB := d
	if multi {
		probeDB = rt.Plat
	}
	go diag.Watch(ctx, log, diag.Options{
		DBs: map[string]interface{ Stats() sql.DBStats }{"banco_leitura": probeDB.Read, "banco_escrita": probeDB.Write},
		Probes: []diag.Probe{
			{Name: "banco-leitura", Run: func(ctx context.Context) error {
				var n int
				return probeDB.Read.QueryRowContext(ctx, `SELECT 1`).Scan(&n)
			}},
			{Name: "banco-escrita", Run: func(ctx context.Context) error {
				var n int
				return probeDB.Write.QueryRowContext(ctx, `SELECT 1`).Scan(&n)
			}},
			{Name: "docker", Run: dockerClient.Ping},
			{Name: "http-local", Run: localProbe(cfg.ListenAddr)},
		},
		Overview: func() map[string]any {
			n, oldest, path := inflight.Snapshot()
			out := map[string]any{"requisicoes_em_andamento": n, "requisicao_mais_antiga_ms": oldest.Milliseconds(), "requisicao_mais_antiga": path}
			for _, s := range queue.Stats() {
				out["fila_"+s.Class+"_rodando"], out["fila_"+s.Class+"_esperando"] = s.Running, s.Queued
			}
			return out
		},
	})
	stopAIProxy, err := startAIProxy(ctx, cfg, log, d, rt, aiKeySvc, lock, wsSvc, sched, per)
	if err != nil {
		return err
	}
	go sched.Run(ctx)
	go engine.Run(ctx)
	go scanSvc.Run(ctx, func(app string, err error) { log.Warn("varredura de segredos falhou", "app", app, "err", err) })

	errCh := make(chan error, 1)
	go func() {
		log.Info("averitor ouvindo", "addr", cfg.ListenAddr)
		errCh <- srv.ListenAndServe()
	}()

	select {
	case err := <-errCh:
		return err
	case <-ctx.Done():
	}
	shutdownCtx, cancelShutdown := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancelShutdown()
	if err := stopAIProxy(shutdownCtx); err != nil {
		log.Warn("o proxy de IA não encerrou limpo", "err", err)
	}
	if err := srv.Shutdown(shutdownCtx); err != nil {
		return err
	}
	log.Info("averitor encerrado")
	return nil
}

// tenantMoveEnv liga a movimentação do tenant ao desligamento ordenado dos ambientes e ao nome dos apps.
type tenantMoveEnv struct {
	life *tenantlife.Env
	apps *apps.Repo
}

func (e tenantMoveEnv) StopTenantEnvs(ctx context.Context, tenantID string) error {
	return e.life.StopTenantEnvs(orgctx.With(ctx, tenantID), tenantID, "tenant_moving")
}

func (e tenantMoveEnv) AppName(ctx context.Context, tenantID, appID string) string {
	if app, err := e.apps.Get(orgctx.With(ctx, tenantID), tenantID, appID); err == nil {
		return app.Name
	}
	return ""
}

// workspaceRemover junta o desligamento (serviço de ambientes) e a remoção do diretório (cliente Docker).
type workspaceRemover struct {
	svc *workspaces.Service
	rt  interface {
		RemoveDataDir(ctx context.Context, appID string) error
	}
	backups *backups.Service
	placer  *wshosts.Placer
	hosts   *hostsWiring
}

func (w workspaceRemover) Stop(ctx context.Context, orgID, actorID, appID, reason string) error {
	return w.svc.Stop(ctx, orgID, actorID, appID, reason)
}

func (w workspaceRemover) RemoveDataDir(ctx context.Context, appID string) error {
	if w.hosts != nil && w.hosts.CleanupOld != nil {
		if err := w.hosts.CleanupOld(ctx, appID); err != nil {
			return err
		}
	}
	if err := w.rt.RemoveDataDir(ctx, appID); err != nil {
		return err
	}
	if err := w.backups.RemoveAll(ctx, appID); err != nil {
		return err
	}
	return w.placer.Forget(ctx, appID) // a colocação some junto com a pasta
}

// localProbe pede /healthz ao próprio servidor pelo endereço local: se falhar enquanto o resto responde, o travamento
// está no servidor HTTP; se passar, o problema está fora do processo (rede, proxy, túnel).
func localProbe(listenAddr string) func(ctx context.Context) error {
	_, port, err := net.SplitHostPort(listenAddr)
	if err != nil || port == "" {
		port = "8080"
	}
	return func(ctx context.Context) error {
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, "http://127.0.0.1:"+port+"/healthz", nil)
		if err != nil {
			return err
		}
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			return err
		}
		_ = resp.Body.Close()
		if resp.StatusCode != http.StatusOK {
			return fmt.Errorf("status %d", resp.StatusCode)
		}
		return nil
	}
}

// botLogin devolve o login da identidade técnica do Averitor no repositório de um app: o que o adaptador informa
// (Identity) ou, na falta dele, o campo botLogin da conexão. O resultado fica em cache por conexão.
func botLogin(repos *providers.Registry, rec *recipes.Repo, conns *connections.Service) func(ctx context.Context, orgID string, app *apps.App) string {
	type entry struct {
		login string
		at    time.Time
	}
	var mu sync.Mutex
	cache := map[string]entry{}
	return func(ctx context.Context, orgID string, app *apps.App) string {
		ver, err := rec.GetVersion(ctx, app.RecipeVersionID)
		if err != nil {
			return ""
		}
		mu.Lock()
		hit, ok := cache[ver.RepoConnectionID]
		mu.Unlock()
		if ok && time.Since(hit.at) < 10*time.Minute {
			return hit.login
		}
		login := ""
		if p, err := repos.Repo(ctx, orgID, ver.RepoConnectionID); err == nil {
			if r, ok := p.(providers.IdentityReporter); ok {
				login, _ = r.Identity(ctx)
			}
		}
		if login == "" {
			if c, err := conns.Get(ctx, orgID, ver.RepoConnectionID); err == nil {
				var cfg struct {
					BotLogin string `json:"botLogin"`
				}
				_ = json.Unmarshal(c.Config, &cfg)
				login = cfg.BotLogin
			}
		}
		mu.Lock()
		cache[ver.RepoConnectionID] = entry{login, time.Now()}
		mu.Unlock()
		return login
	}
}

// tenantOf devolve o tenant do contexto (o tarefa por tenant do agendador e as requisições já o carregam).
func tenantOf(ctx context.Context) string {
	id, _ := orgctx.ID(ctx)
	return id
}

// forTenants roda fn uma vez com o contexto atual no standalone (que já carrega o tenant único) ou uma vez por tenant ativo no
// multi-tenant, cada vez com o contexto do tenant.
func forTenants(ctx context.Context, multi bool, rt *platform.Runtime, fn func(ctx context.Context)) {
	if !multi {
		fn(ctx)
		return
	}
	for _, id := range rt.TenantIDs(ctx) {
		fn(orgctx.With(ctx, id))
	}
}

// listTenants lista os tenants vivos para a operação global.
func listTenants(ctx context.Context, rt *platform.Runtime) ([]api.PlatformTenant, error) {
	rows, err := rt.Plat.Read.QueryContext(ctx, `SELECT id, slug, name, state FROM tenants WHERE state IN ('active', 'suspended') ORDER BY slug`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []api.PlatformTenant
	for rows.Next() {
		var t api.PlatformTenant
		if err := rows.Scan(&t.ID, &t.Slug, &t.Name, &t.State); err != nil {
			return nil, err
		}
		out = append(out, t)
	}
	return out, rows.Err()
}

// placementHosts devolve, por ambiente, o servidor onde ele vive (id e nome), para a operação da central.
func placementHosts(ctx context.Context, rt *platform.Runtime) (map[string][2]string, error) {
	rows, err := rt.Plat.Read.QueryContext(ctx, `SELECT p.app_id, p.host_id, h.name FROM host_placements p JOIN workspace_hosts h ON h.id = p.host_id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string][2]string{}
	for rows.Next() {
		var app, id, name string
		if err := rows.Scan(&app, &id, &name); err != nil {
			return nil, err
		}
		out[app] = [2]string{id, name}
	}
	return out, rows.Err()
}

// hostMoveEnv responde ao movimento de ambientes o que depende do ambiente em si: se está desligado e se há backup em andamento.
type hostMoveEnv struct {
	apps    *apps.Repo
	backups *backups.Service
}

func (h hostMoveEnv) Stopped(ctx context.Context, tenantID, appID string) (bool, error) {
	ws, err := h.apps.WorkspaceByApp(orgctx.With(ctx, tenantID), appID)
	if err != nil {
		return false, err
	}
	return ws.State == apps.StateStopped, nil
}

func (h hostMoveEnv) BackupBusy(appID string) bool { return h.backups.Busy(appID) }
