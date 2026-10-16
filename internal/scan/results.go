package scan

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"sync"
	"time"

	"github.com/averitor/averitor/internal/alerts"
	"github.com/averitor/averitor/internal/apps"
	"github.com/averitor/averitor/internal/areas"
	"github.com/averitor/averitor/internal/db"
	"github.com/averitor/averitor/internal/providers"
	"github.com/averitor/averitor/internal/recipes"
)

// Gatilhos da varredura.
const (
	TriggerPush  = "push"
	TriggerDaily = "daily"

	StatusClean    = "clean"
	StatusFindings = "findings"
	StatusNever    = "never"
)

// Runner analisa um diretório e devolve os achados (ScanDir em processo, ou o subprocesso `averitor scan`).
type Runner func(ctx context.Context, dir string) ([]Finding, error)

// Service guarda os resultados e cuida da fila de varreduras: um repositório por vez.
type Service struct {
	DB      *db.DB
	Apps    *apps.Repo
	Areas   *areas.Repo
	Recipes *recipes.Repo
	Repos   apps.RepoResolver
	Alerts  *alerts.Service
	Runner  Runner
	// TmpDir é onde os repositórios são baixados durante a análise (por exemplo, /data/tmp/scan); apagado ao fim.
	TmpDir string
	Now    func() time.Time

	queue   chan job
	pending map[string]bool
	mu      sync.Mutex
}

type job struct{ orgID, appID, trigger string }

func (s *Service) now() time.Time {
	if s.Now != nil {
		return s.Now()
	}
	return time.Now()
}

func (s *Service) init() {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.queue == nil {
		s.queue = make(chan job, 1024)
		s.pending = map[string]bool{}
	}
}

// Scan baixa o repositório do app, analisa e grava o resultado; achados geram o alerta secret_exposed.
func (s *Service) Scan(ctx context.Context, orgID, appID, trigger string) error {
	app, err := s.Apps.Get(ctx, orgID, appID)
	if err != nil {
		return err
	}
	ver, err := s.Recipes.GetVersion(ctx, app.RecipeVersionID)
	if err != nil {
		return err
	}
	var ref struct {
		Owner  string `json:"owner"`
		Repo   string `json:"repo"`
		Branch string `json:"branch"`
	}
	if err := json.Unmarshal([]byte(app.RepoRef), &ref); err != nil || ref.Repo == "" {
		return errors.New("o app ainda não tem repositório")
	}
	repo, err := s.Repos.Repo(ctx, orgID, ver.RepoConnectionID)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(s.TmpDir, 0o700); err != nil {
		return err
	}
	dir, err := os.MkdirTemp(s.TmpDir, "snap-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(dir) // o conteúdo do repositório não fica no disco depois da análise
	if err := repo.FetchSnapshot(ctx, providers.RemoteRepo{Owner: ref.Owner, Name: ref.Repo, DefaultBranch: ref.Branch}, ref.Branch, filepath.Join(dir, "src")); err != nil {
		return fmt.Errorf("baixar o repositório: %w", err)
	}
	findings, err := s.Runner(ctx, filepath.Join(dir, "src"))
	if err != nil {
		return fmt.Errorf("analisar o repositório: %w", err)
	}
	return s.record(ctx, app, trigger, findings)
}

func (s *Service) record(ctx context.Context, app *apps.App, trigger string, findings []Finding) error {
	status := StatusClean
	if len(findings) > 0 {
		status = StatusFindings
	}
	id := db.NewID()
	tx, err := s.DB.Write.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if _, err := tx.ExecContext(ctx, `INSERT INTO scan_results (id, app_id, scanned_at, status, trigger, finding_count) VALUES (?,?,?,?,?,?)`,
		id, app.ID, s.now().UTC().Format(time.RFC3339Nano), status, trigger, len(findings)); err != nil {
		return err
	}
	for _, f := range findings {
		if _, err := tx.ExecContext(ctx, `INSERT INTO scan_findings (id, scan_id, rule_id, file, line) VALUES (?,?,?,?,?)`, db.NewID(), id, f.RuleID, f.File, f.Line); err != nil {
			return err
		}
	}
	if err := tx.Commit(); err != nil {
		return err
	}
	if len(findings) == 0 || s.Alerts == nil {
		return nil
	}
	rules := map[string]bool{}
	for _, f := range findings {
		rules[f.RuleID] = true
	}
	names := make([]string, 0, len(rules))
	for r := range rules {
		names = append(names, r)
	}
	sort.Strings(names)
	return s.Alerts.Create(ctx, alerts.Alert{
		OrgID: app.OrgID, Kind: alerts.KindSecretExposed, AppID: app.ID, Severity: alerts.SeverityHigh,
		MessageKey: "alert.secret_exposed", Params: map[string]any{"app": app.Name, "count": len(findings), "rules": names}, // sem o valor do segredo
	})
}

// Summary é a linha da página de segurança.
type Summary struct {
	AppID     string    `json:"appId"`
	AppName   string    `json:"appName"`
	AreaName  string    `json:"areaName"`
	Status    string    `json:"status"`
	ScannedAt string    `json:"scannedAt,omitempty"`
	Count     int       `json:"count"`
	Findings  []Finding `json:"findings"`
	// Scanning diz que o app está na fila ou sendo analisado agora.
	Scanning bool `json:"scanning"`
}

// OpenCount soma os achados da última análise de cada app da organização (só apps com achados) e diz em quantos apps estão.
func (s *Service) OpenCount(ctx context.Context, orgID string) (findings, apps int, err error) {
	err = s.DB.Read.QueryRowContext(ctx, `SELECT COALESCE(SUM(r.finding_count), 0), COUNT(*) FROM scan_results r
		JOIN apps a ON a.id = r.app_id
		WHERE a.org_id = ? AND r.status = ? AND r.finding_count > 0
		  AND r.rowid = (SELECT r2.rowid FROM scan_results r2 WHERE r2.app_id = r.app_id ORDER BY r2.scanned_at DESC, r2.rowid DESC LIMIT 1)`,
		orgID, StatusFindings).Scan(&findings, &apps)
	return findings, apps, err
}

// Summaries devolve, por app, o resultado da última análise: "Sem alertas" (clean) ou os achados, com a data.
func (s *Service) Summaries(ctx context.Context, orgID string) ([]Summary, error) {
	list, err := s.Apps.List(ctx, orgID)
	if err != nil {
		return nil, err
	}
	names := map[string]string{}
	if all, err := s.Areas.List(ctx, orgID); err == nil {
		for _, a := range all {
			names[a.ID] = a.Name
		}
	}
	s.mu.Lock()
	pending := map[string]bool{}
	for id := range s.pending {
		pending[id] = true
	}
	s.mu.Unlock()
	out := make([]Summary, 0, len(list))
	for _, a := range list {
		row := Summary{AppID: a.ID, AppName: a.Name, AreaName: names[a.AreaID], Status: StatusNever, Findings: []Finding{}, Scanning: pending[a.ID]}
		var scanID string
		err := s.DB.Read.QueryRowContext(ctx, `SELECT id, scanned_at, status, finding_count FROM scan_results WHERE app_id=? ORDER BY scanned_at DESC, rowid DESC LIMIT 1`, a.ID).
			Scan(&scanID, &row.ScannedAt, &row.Status, &row.Count)
		if err != nil && !errors.Is(err, sql.ErrNoRows) {
			return nil, err
		}
		if scanID != "" && row.Count > 0 {
			rows, err := s.DB.Read.QueryContext(ctx, `SELECT rule_id, file, line FROM scan_findings WHERE scan_id=? ORDER BY file, line`, scanID)
			if err != nil {
				return nil, err
			}
			for rows.Next() {
				var f Finding
				if err := rows.Scan(&f.RuleID, &f.File, &f.Line); err != nil {
					rows.Close()
					return nil, err
				}
				row.Findings = append(row.Findings, f)
			}
			rows.Close()
		}
		out = append(out, row)
	}
	return out, nil
}
