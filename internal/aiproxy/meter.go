// Package aiproxy é o proxy de IA dos ambientes de edição (spec 004, US7): o ambiente recebe uma credencial do proxy no lugar da
// chave real, e toda chamada ao modelo passa por aqui, onde é medida e atribuída a um app e a uma pessoa.
package aiproxy

import (
	"bytes"
	"encoding/json"
	"math"
	"strings"

	"github.com/averitor/averitor/internal/aikeys"
)

// Usage é o consumo de uma chamada. Estimated diz que o provedor não informou o uso e os números saíram de caracteres ÷ 4.
type Usage struct {
	In, Out, Cached int64
	Estimated       bool
}

// maxJSONBody limita quanto de uma resposta JSON (sem streaming) o medidor guarda para ler o uso.
const maxJSONBody = 8 << 20

type usageJSON struct {
	PromptTokens     int64 `json:"prompt_tokens"`
	CompletionTokens int64 `json:"completion_tokens"`
	InputTokens      int64 `json:"input_tokens"`
	OutputTokens     int64 `json:"output_tokens"`
	PromptDetails    struct {
		Cached int64 `json:"cached_tokens"`
	} `json:"prompt_tokens_details"`
	InputDetails struct {
		Cached int64 `json:"cached_tokens"`
	} `json:"input_tokens_details"`
	DeepSeekHit int64 `json:"prompt_cache_hit_tokens"` // API própria do DeepSeek: o cache é automático e vem neste campo
}

func (u *usageJSON) usage() (Usage, bool) {
	if u == nil {
		return Usage{}, false
	}
	in, out := u.PromptTokens, u.CompletionTokens
	if in == 0 && out == 0 {
		in, out = u.InputTokens, u.OutputTokens
	}
	cached := u.PromptDetails.Cached
	if cached == 0 {
		cached = u.InputDetails.Cached
	}
	if cached == 0 {
		cached = u.DeepSeekHit
	}
	if in == 0 && out == 0 {
		return Usage{}, false
	}
	return Usage{In: in, Out: out, Cached: min(cached, in)}, true
}

// envelope cobre as formas de resposta que carregam uso ou texto: chat/completions (JSON e SSE) e Responses.
type envelope struct {
	Usage    *usageJSON `json:"usage"`
	Response *struct {
		Usage *usageJSON `json:"usage"`
	} `json:"response"`
	Delta   json.RawMessage `json:"delta"` // texto, na Responses
	Choices []struct {
		Delta struct {
			Content          string `json:"content"`
			ReasoningContent string `json:"reasoning_content"`
		} `json:"delta"`
		Message struct {
			Content          string `json:"content"`
			ReasoningContent string `json:"reasoning_content"`
		} `json:"message"`
	} `json:"choices"`
	Output []struct {
		Content []struct {
			Text string `json:"text"`
		} `json:"content"`
	} `json:"output"`
}

func (e *envelope) chars() int64 {
	var n int64
	for _, c := range e.Choices {
		n += int64(len(c.Delta.Content) + len(c.Delta.ReasoningContent) + len(c.Message.Content) + len(c.Message.ReasoningContent))
	}
	for _, o := range e.Output {
		for _, c := range o.Content {
			n += int64(len(c.Text))
		}
	}
	var s string
	if len(e.Delta) > 0 && json.Unmarshal(e.Delta, &s) == nil {
		n += int64(len(s))
	}
	return n
}

// Meter lê o que o provedor devolve (JSON ou SSE) sem alterar nada e extrai o uso. É um io.Writer: o proxy copia a resposta
// para ele enquanto a repassa ao ambiente.
type Meter struct {
	sse      bool
	body     []byte // resposta JSON, até maxJSONBody
	overflow bool
	line     []byte // linha SSE ainda incompleta
	usage    Usage
	found    bool
	outChars int64
	size     int64
}

// NewMeter cria o medidor; sse diz que a resposta é text/event-stream.
func NewMeter(sse bool) *Meter { return &Meter{sse: sse} }

// Write recebe um pedaço da resposta.
func (m *Meter) Write(p []byte) (int, error) {
	m.size += int64(len(p))
	if !m.sse {
		if !m.overflow {
			if len(m.body)+len(p) > maxJSONBody {
				m.overflow, m.body = true, nil
			} else {
				m.body = append(m.body, p...)
			}
		}
		return len(p), nil
	}
	m.line = append(m.line, p...)
	for {
		i := bytes.IndexByte(m.line, '\n')
		if i < 0 {
			break
		}
		m.sseLine(m.line[:i])
		m.line = m.line[i+1:]
	}
	if len(m.line) > 1<<20 { // linha absurda: descarta para não crescer sem limite
		m.line = nil
	}
	return len(p), nil
}

func (m *Meter) sseLine(line []byte) {
	line = bytes.TrimSpace(line)
	if !bytes.HasPrefix(line, []byte("data:")) {
		return
	}
	data := bytes.TrimSpace(line[len("data:"):])
	if len(data) == 0 || bytes.Equal(data, []byte("[DONE]")) {
		return
	}
	var e envelope
	if json.Unmarshal(data, &e) != nil {
		return
	}
	m.outChars += e.chars()
	if u, ok := e.Usage.usage(); ok {
		m.usage, m.found = u, true
	}
	if e.Response != nil {
		if u, ok := e.Response.Usage.usage(); ok {
			m.usage, m.found = u, true
		}
	}
}

// Result fecha a leitura. reqChars é o tamanho do pedido em caracteres, usado na estimativa quando o provedor não informou o uso.
func (m *Meter) Result(reqChars int64) Usage {
	if m.sse && len(bytes.TrimSpace(m.line)) > 0 {
		m.sseLine(m.line)
		m.line = nil
	}
	if !m.sse && !m.overflow && len(m.body) > 0 {
		var e envelope
		if json.Unmarshal(m.body, &e) == nil {
			m.outChars += e.chars()
			if u, ok := e.Usage.usage(); ok {
				m.usage, m.found = u, true
			}
		}
	}
	if m.found {
		return m.usage
	}
	out := m.outChars
	if out == 0 {
		out = m.size // sem texto reconhecível: o tamanho da resposta é o melhor que há
	}
	return Usage{In: reqChars / 4, Out: out / 4, Estimated: true}
}

// CostMicros calcula o custo em micro-unidades da moeda dos preços da chave (dólares por milhão de tokens: tokens × preço já
// dá micro-dólares). O que veio do cache usa o preço de leitura de cache sempre que a chave o informa: SupportsPromptCache só diz
// se o editor deve marcar o cache no pedido (o DeepSeek faz cache sozinho, e o Foundry recusa a marcação).
func CostMicros(ai aikeys.AI, u Usage) int64 {
	cacheRead := ai.InputPrice
	if ai.CacheReadsPrice > 0 {
		cacheRead = ai.CacheReadsPrice
	}
	fresh := max(u.In-u.Cached, 0)
	v := float64(fresh)*ai.InputPrice + float64(u.Cached)*cacheRead + float64(u.Out)*ai.OutputPrice
	return int64(math.Round(v))
}

// requestMeta é o que o pedido diz sobre si, sem o conteúdo das mensagens.
type requestMeta struct {
	Model     string
	Stream    bool
	MaxTokens int64
	Messages  int
	Tools     int
}

// readRequest lê do corpo do pedido o modelo, o streaming, o teto de tokens de saída e quantas mensagens e ferramentas ele traz.
func readRequest(body []byte) requestMeta {
	var r struct {
		Model               string            `json:"model"`
		Stream              bool              `json:"stream"`
		MaxTokens           int64             `json:"max_tokens"`
		MaxCompletionTokens int64             `json:"max_completion_tokens"`
		MaxOutputTokens     int64             `json:"max_output_tokens"`
		Messages            []json.RawMessage `json:"messages"`
		Input               json.RawMessage   `json:"input"`
		Tools               []json.RawMessage `json:"tools"`
	}
	_ = json.Unmarshal(body, &r)
	m := requestMeta{Model: strings.TrimSpace(r.Model), Stream: r.Stream, Messages: len(r.Messages), Tools: len(r.Tools)}
	for _, v := range []int64{r.MaxTokens, r.MaxCompletionTokens, r.MaxOutputTokens} {
		if v > 0 {
			m.MaxTokens = v
			break
		}
	}
	if m.Messages == 0 && len(r.Input) > 0 { // Responses API: input é uma lista (ou um texto)
		var items []json.RawMessage
		if json.Unmarshal(r.Input, &items) == nil {
			m.Messages = len(items)
		} else {
			m.Messages = 1
		}
	}
	return m
}

// withIncludeUsage acrescenta stream_options.include_usage ao pedido, para o provedor mandar o uso no fim do streaming. Devolve
// o corpo original quando o pedido não é JSON de objeto ou já pede o uso.
func withIncludeUsage(body []byte) ([]byte, bool) {
	var obj map[string]json.RawMessage
	if json.Unmarshal(body, &obj) != nil {
		return body, false
	}
	opts := map[string]json.RawMessage{}
	if raw, ok := obj["stream_options"]; ok {
		_ = json.Unmarshal(raw, &opts)
		if string(opts["include_usage"]) == "true" {
			return body, false
		}
	}
	opts["include_usage"] = json.RawMessage("true")
	raw, err := json.Marshal(opts)
	if err != nil {
		return body, false
	}
	obj["stream_options"] = raw
	out, err := json.Marshal(obj)
	if err != nil {
		return body, false
	}
	return out, true
}

// withoutStreamOptions tira stream_options do pedido (provedor que a recusa).
func withoutStreamOptions(body []byte) []byte {
	var obj map[string]json.RawMessage
	if json.Unmarshal(body, &obj) != nil {
		return body
	}
	delete(obj, "stream_options")
	out, err := json.Marshal(obj)
	if err != nil {
		return body
	}
	return out
}
