package aiproxy

import (
	"context"
	"encoding/csv"
	"fmt"
	"io"
	"strconv"
	"strings"
	"time"

	"github.com/averitor/averitor/internal/db"
)

// Agrupamentos aceitos pelo relatório.
const (
	GroupApp   = "app"
	GroupUser  = "user"
	GroupKey   = "key"
	GroupModel = "model"
	GroupDay   = "day" // dia em UTC
	// GroupMinute lista os 100 minutos (UTC) com mais tokens: mostra o pico por minuto, que é o que os limites do provedor medem.
	GroupMinute = "minute"
	// GroupKeyMinute é o mesmo por chave: os 100 pares (chave, minuto) mais pesados, para comparar o pico de cada chave com o limite
	// de tokens por minuto que ela recebeu do provedor.
	GroupKeyMinute = "keyminute"
)

// ReportQuery filtra o relatório. From e To vazios valem os últimos 30 dias.
type ReportQuery struct {
	From, To time.Time
	GroupBy  string
	AppID    string // opcional: só este app
}

// ReportRow é uma linha agrupada.
type ReportRow struct {
	Key          string `json:"key"`
	Label        string `json:"label"`
	Calls        int64  `json:"calls"`
	Errors       int64  `json:"errors"`
	TokensIn     int64  `json:"tokensIn"`
	TokensOut    int64  `json:"tokensOut"`
	TokensCached int64  `json:"tokensCached"`
	CostMicros   int64  `json:"costMicros"`
	Estimated    int64  `json:"estimatedCalls"` // chamadas em que o provedor não informou o uso
	AvgLatencyMs int64  `json:"avgLatencyMs"`
	// PeakConcurrent é o maior número de chamadas ao mesmo tempo num mesmo ambiente.
	PeakConcurrent int64 `json:"peakConcurrent"`
}

// Failure é uma chamada que falhou: o que o admin precisa para entender por que a IA não respondeu num ambiente.
type Failure struct {
	At        string `json:"at"`
	AppID     string `json:"appId"`
	App       string `json:"app"`
	User      string `json:"user,omitempty"`
	Model     string `json:"model"`
	Path      string `json:"path"`
	Status    int    `json:"status"`
	LatencyMs int64  `json:"latencyMs"`
	Error     string `json:"error"`
	// O que o pedido pedia e o que o provedor respondeu sobre limites: o necessário para entender um 429.
	RequestBytes int64  `json:"requestBytes"`
	MaxTokens    int64  `json:"maxTokens"`
	Messages     int64  `json:"messages"`
	Tools        int64  `json:"tools"`
	Concurrent   int64  `json:"concurrent"`
	Limits       string `json:"limits,omitempty"`
}

// Report é o resultado: as linhas, o total e as últimas falhas do mesmo período e filtro.
type Report struct {
	From     string      `json:"from"`
	To       string      `json:"to"`
	GroupBy  string      `json:"groupBy"`
	Rows     []ReportRow `json:"rows"`
	Total    ReportRow   `json:"total"`
	Failures []Failure   `json:"failures"`
}

const eventCols = `COUNT(1), COALESCE(SUM(CASE WHEN e.status >= 400 OR e.status = 0 THEN 1 ELSE 0 END), 0), COALESCE(SUM(e.tokens_in), 0), COALESCE(SUM(e.tokens_out), 0),
	COALESCE(SUM(e.tokens_cached), 0), COALESCE(SUM(e.cost_micros), 0), COALESCE(SUM(e.estimated), 0), COALESCE(CAST(AVG(e.latency_ms) AS INTEGER), 0), COALESCE(MAX(e.concurrent), 0)`

func scanRow(sc interface{ Scan(...any) error }, r *ReportRow, extra ...any) error {
	dest := append(extra, &r.Calls, &r.Errors, &r.TokensIn, &r.TokensOut, &r.TokensCached, &r.CostMicros, &r.Estimated, &r.AvgLatencyMs, &r.PeakConcurrent)
	return sc.Scan(dest...)
}

// BuildReport lê os eventos do tenant do contexto.
func BuildReport(ctx context.Context, d *db.DB, q ReportQuery, now time.Time) (*Report, error) {
	to := q.To
	if to.IsZero() {
		to = now
	}
	from := q.From
	if from.IsZero() {
		from = to.Add(-30 * 24 * time.Hour)
	}
	group := q.GroupBy
	var keyExpr, labelExpr, join string
	switch group {
	case GroupUser:
		keyExpr, labelExpr = `COALESCE(e.user_id, '')`, `COALESCE(NULLIF(u.name, ''), u.email, '')`
		join = `LEFT JOIN users u ON u.id = e.user_id`
	case GroupKey:
		keyExpr, labelExpr = `e.ai_key_id`, `COALESCE(k.name, '')`
		join = `LEFT JOIN ai_keys k ON k.id = e.ai_key_id`
	case GroupModel:
		keyExpr, labelExpr = `e.model`, `e.model`
	case GroupDay:
		keyExpr, labelExpr = `substr(e.at, 1, 10)`, `substr(e.at, 1, 10)`
	case GroupMinute:
		keyExpr, labelExpr = `substr(e.at, 1, 16)`, `substr(e.at, 1, 16)`
	case GroupKeyMinute:
		keyExpr, labelExpr = `e.ai_key_id || '|' || substr(e.at, 1, 16)`, `COALESCE(k.name, '(chave removida)') || ' · ' || substr(e.at, 1, 16)`
		join = `LEFT JOIN ai_keys k ON k.id = e.ai_key_id`
	default:
		group = GroupApp
		keyExpr, labelExpr = `e.app_id`, `COALESCE(a.name, '')`
		join = `LEFT JOIN apps a ON a.id = e.app_id`
	}
	where := `e.at >= ? AND e.at < ?`
	args := []any{from.UTC().Format(time.RFC3339Nano), to.UTC().Format(time.RFC3339Nano)}
	if q.AppID != "" {
		where += ` AND e.app_id = ?`
		args = append(args, q.AppID)
	}
	order := `ORDER BY SUM(e.cost_micros) DESC, COUNT(1) DESC`
	limit := ""
	switch group {
	case GroupDay:
		order = `ORDER BY 1 DESC`
	case GroupMinute, GroupKeyMinute:
		order, limit = `ORDER BY SUM(e.tokens_in + e.tokens_out) DESC, 1 DESC`, ` LIMIT 100`
	}
	rep := &Report{From: from.UTC().Format(time.RFC3339), To: to.UTC().Format(time.RFC3339), GroupBy: group, Rows: []ReportRow{}, Failures: []Failure{}}

	rows, err := d.Read.QueryContext(ctx, fmt.Sprintf(`SELECT %s, %s, %s FROM ai_usage_events e %s WHERE %s GROUP BY %s %s%s`, keyExpr, labelExpr, eventCols, join, where, keyExpr, order, limit), args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var r ReportRow
		if err := scanRow(rows, &r, &r.Key, &r.Label); err != nil {
			return nil, err
		}
		if r.Label == "" {
			r.Label = missingLabel(group, r.Key)
		}
		rep.Rows = append(rep.Rows, r)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	if err := scanRow(d.Read.QueryRowContext(ctx, fmt.Sprintf(`SELECT %s FROM ai_usage_events e WHERE %s`, eventCols, where), args...), &rep.Total); err != nil {
		return nil, err
	}
	rep.Total.Key, rep.Total.Label = "", "total"

	fr, err := d.Read.QueryContext(ctx, fmt.Sprintf(`SELECT e.at, e.app_id, COALESCE(a.name, ''), COALESCE(NULLIF(u.name, ''), u.email, ''), e.model, e.path, e.status, e.latency_ms, e.error,
		e.request_bytes, e.max_tokens, e.messages, e.tools, e.concurrent, e.limits
		FROM ai_usage_events e LEFT JOIN apps a ON a.id = e.app_id LEFT JOIN users u ON u.id = e.user_id
		WHERE %s AND (e.status >= 400 OR e.status = 0) ORDER BY e.at DESC LIMIT 20`, where), args...)
	if err != nil {
		return nil, err
	}
	defer fr.Close()
	for fr.Next() {
		var f Failure
		if err := fr.Scan(&f.At, &f.AppID, &f.App, &f.User, &f.Model, &f.Path, &f.Status, &f.LatencyMs, &f.Error,
			&f.RequestBytes, &f.MaxTokens, &f.Messages, &f.Tools, &f.Concurrent, &f.Limits); err != nil {
			return nil, err
		}
		if f.App == "" {
			f.App = missingLabel(GroupApp, f.AppID)
		}
		rep.Failures = append(rep.Failures, f)
	}
	return rep, fr.Err()
}

// missingLabel é o rótulo de algo que não existe mais (ou nunca existiu, como a pessoa de um ambiente sem ninguém no editor).
func missingLabel(group, key string) string {
	switch group {
	case GroupUser:
		if key == "" {
			return "(sem pessoa no editor)"
		}
		return "(pessoa removida)"
	case GroupKey:
		return "(chave removida)"
	case GroupModel:
		return "(modelo não informado)"
	}
	return "(app removido)"
}

// WriteCSV grava o relatório em CSV (UTF-8 com BOM, que o Excel reconhece). Textos que começariam uma fórmula ganham um apóstrofo.
func (r *Report) WriteCSV(w io.Writer) error {
	if _, err := io.WriteString(w, "\ufeff"); err != nil {
		return err
	}
	cw := csv.NewWriter(w)
	_ = cw.Write([]string{r.GroupBy, "chamadas", "erros", "tokens_entrada", "tokens_saida", "tokens_cache", "custo", "chamadas_estimadas", "latencia_media_ms", "pico_simultaneas"})
	for _, row := range append(append([]ReportRow{}, r.Rows...), r.Total) {
		_ = cw.Write([]string{safeCell(row.Label), i(row.Calls), i(row.Errors), i(row.TokensIn), i(row.TokensOut), i(row.TokensCached),
			strconv.FormatFloat(float64(row.CostMicros)/1e6, 'f', 6, 64), i(row.Estimated), i(row.AvgLatencyMs), i(row.PeakConcurrent)})
	}
	cw.Flush()
	return cw.Error()
}

func i(n int64) string { return strconv.FormatInt(n, 10) }

func safeCell(s string) string {
	if s != "" && strings.ContainsRune("=+-@\t\r", rune(s[0])) {
		return "'" + s
	}
	return s
}
