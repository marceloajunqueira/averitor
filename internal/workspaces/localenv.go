package workspaces

import (
	"context"
	"net/http"
	"regexp"
	"strings"

	"github.com/averitor/averitor/internal/appenv"
	"github.com/averitor/averitor/internal/apps"
	"github.com/averitor/averitor/internal/audit"
	"github.com/averitor/averitor/internal/users"
)

// As variáveis do ambiente local ficam em texto claro no .env da pasta do app (fora do git); a prévia as carrega ao iniciar.
const (
	maxLocalVars       = 200
	maxLocalValueBytes = 8 << 10
	composeMarker      = "---averitor-compose---"
)

var (
	localVarName = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]{0,127}$`)

	ErrLocalEnvName   = &codedError{http.StatusBadRequest, "env.invalid_name", "nome de variável inválido"}
	ErrLocalEnvValue  = &codedError{http.StatusBadRequest, "env.invalid_value", "valor inválido (sem quebra de linha, até 8 KB)"}
	ErrLocalEnvDup    = &codedError{http.StatusConflict, "env.exists", "variável repetida"}
	ErrLocalEnvTooBig = &codedError{http.StatusBadRequest, "env.too_many", "variáveis demais"}
)

// LocalVar é uma variável do ambiente local.
type LocalVar struct {
	Name  string `json:"name"`
	Value string `json:"value"`
}

// LocalDeclared é uma variável que o compose.yaml do app usa (inclusive as que ainda não têm valor no .env).
type LocalDeclared struct {
	Name     string `json:"name"`
	Required bool   `json:"required"`
}

// LocalEnv é a lista de variáveis do ambiente local: as do .env e as que o compose.yaml usa.
type LocalEnv struct {
	Vars     []LocalVar      `json:"vars"`
	Declared []LocalDeclared `json:"declared"`
	// Restarted diz que o app da prévia estava rodando e foi reiniciado para ler os valores novos.
	Restarted bool `json:"restarted,omitempty"`
}

func unquoteLocalValue(v string) string {
	if len(v) >= 2 {
		switch {
		case v[0] == '\'' && v[len(v)-1] == '\'':
			return v[1 : len(v)-1]
		case v[0] == '"' && v[len(v)-1] == '"':
			return strings.NewReplacer(`\\`, `\`, `\"`, `"`, `\$`, `$`, "\\`", "`").Replace(v[1 : len(v)-1])
		}
	}
	if i := strings.Index(v, " #"); i >= 0 {
		v = strings.TrimSpace(v[:i])
	}
	return v
}

// quoteLocalValue protege o valor para o shell (a prévia carrega o .env com ".") e para as bibliotecas de dotenv.
func quoteLocalValue(v string) string {
	if !strings.Contains(v, "'") {
		return "'" + v + "'"
	}
	return `"` + strings.NewReplacer(`\`, `\\`, `"`, `\"`, "$", `\$`, "`", "\\`").Replace(v) + `"`
}

// parseLocalEnv lê um .env (NOME=valor, com aspas simples ou duplas, "export" e comentários); a última repetição vale.
func parseLocalEnv(raw string) []LocalVar {
	out := []LocalVar{}
	at := map[string]int{}
	for _, line := range strings.Split(raw, "\n") {
		line = strings.TrimSpace(line)
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		line = strings.TrimSpace(strings.TrimPrefix(line, "export "))
		name, val, ok := strings.Cut(line, "=")
		name = strings.TrimSpace(name)
		if !ok || !localVarName.MatchString(name) {
			continue
		}
		v := LocalVar{Name: name, Value: unquoteLocalValue(strings.TrimSpace(val))}
		if i, dup := at[name]; dup {
			out[i] = v
			continue
		}
		at[name] = len(out)
		out = append(out, v)
	}
	return out
}

func validateLocalEnv(vars []LocalVar) error {
	if len(vars) > maxLocalVars {
		return ErrLocalEnvTooBig
	}
	seen := map[string]bool{}
	for _, v := range vars {
		if !localVarName.MatchString(v.Name) {
			return ErrLocalEnvName
		}
		if len(v.Value) > maxLocalValueBytes || strings.ContainsAny(v.Value, "\r\n\x00") {
			return ErrLocalEnvValue
		}
		if seen[v.Name] {
			return ErrLocalEnvDup
		}
		seen[v.Name] = true
	}
	return nil
}

// readLocalEnv lê o .env da pasta do app e as variáveis do primeiro compose que existir nela.
func (s *Service) readLocalEnv(ctx context.Context, app *apps.App) (*LocalEnv, error) {
	const script = `cat "$1/.env" 2>/dev/null; echo; echo "` + composeMarker + `"; ` +
		`for f in compose.yaml compose.yml docker-compose.yaml docker-compose.yml; do ` +
		`if [ -f "$1/$f" ]; then cat "$1/$f"; break; fi; done; true`
	out, err := s.Runtime.ExecOutput(ctx, app.ID, "", []string{"sh", "-c", script, "sh", craftHome + "/" + app.Name}, nil)
	if err != nil {
		return nil, err
	}
	env, compose, _ := strings.Cut(out, composeMarker)
	res := &LocalEnv{Vars: parseLocalEnv(env), Declared: []LocalDeclared{}}
	if strings.TrimSpace(compose) != "" {
		if list, err := appenv.ParseCompose([]byte(compose)); err == nil { // compose inválido: só o .env aparece
			for _, d := range list {
				res.Declared = append(res.Declared, LocalDeclared{Name: d.Name, Required: d.Required})
			}
		}
	}
	return res, nil
}

// LocalEnv lê as variáveis do .env da pasta do app, em texto claro, e as que o compose.yaml usa.
func (s *Service) LocalEnv(ctx context.Context, u *users.User, appID string) (*LocalEnv, error) {
	app, _, err := s.editing(ctx, u, appID)
	if err != nil {
		return nil, err
	}
	return s.readLocalEnv(ctx, app)
}

// SaveLocalEnv grava a lista inteira no .env (só o usuário do ambiente lê) e garante que ele fica fora do git.
func (s *Service) SaveLocalEnv(ctx context.Context, u *users.User, appID string, vars []LocalVar) (*LocalEnv, error) {
	app, _, err := s.editing(ctx, u, appID)
	if err != nil {
		return nil, err
	}
	for i := range vars {
		vars[i].Name = strings.TrimSpace(vars[i].Name)
	}
	if err := validateLocalEnv(vars); err != nil {
		return nil, err
	}
	if vars == nil {
		vars = []LocalVar{}
	}
	var body strings.Builder
	names := make([]string, 0, len(vars))
	for _, v := range vars {
		body.WriteString(v.Name + "=" + quoteLocalValue(v.Value) + "\n")
		names = append(names, v.Name)
	}
	const script = `cd "$1" || exit 1; cat > .env && chmod 600 .env; ` +
		`grep -qxE '/?\.env' .gitignore 2>/dev/null || printf '\n.env\n' >> .gitignore`
	if _, err := s.Runtime.ExecOutput(ctx, app.ID, "", []string{"sh", "-c", script, "sh", craftHome + "/" + app.Name}, []byte(body.String())); err != nil {
		return nil, err
	}
	s.record(ctx, u.OrgID, u.ID, audit.ActionWorkspaceEnv, app.ID, map[string]any{"names": names})
	restarted := s.restartRunningPreview(ctx, u, appID)
	res, err := s.readLocalEnv(ctx, app)
	if err != nil { // o .env já foi gravado: a leitura de volta não pode virar erro
		return &LocalEnv{Vars: vars, Declared: []LocalDeclared{}, Restarted: restarted}, nil
	}
	res.Restarted = restarted
	return res, nil
}

// restartRunningPreview reinicia o app da prévia se ele está rodando, para que releia o .env (o app só lê as variáveis ao
// iniciar). Falha em silêncio: os valores já estão gravados e a pessoa ainda pode reiniciar pelo botão.
func (s *Service) restartRunningPreview(ctx context.Context, u *users.User, appID string) bool {
	cur, err := s.preview(ctx, u, appID, false, false)
	if err != nil || cur.State != PreviewRunning {
		return false
	}
	res, err := s.RestartPreview(ctx, u, appID)
	return err == nil && res.State == PreviewStarting
}
