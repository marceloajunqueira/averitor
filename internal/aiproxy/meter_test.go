package aiproxy

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/averitor/averitor/internal/aikeys"
)

func feed(m *Meter, chunks ...string) {
	for _, c := range chunks {
		_, _ = m.Write([]byte(c))
	}
}

func TestMeterReadsUsageFromAJSONResponse(t *testing.T) {
	m := NewMeter(false)
	feed(m, `{"id":"x","choices":[{"message":{"content":"olá"}}],`, `"usage":{"prompt_tokens":120,"completion_tokens":30,"total_tokens":150,"prompt_tokens_details":{"cached_tokens":100}}}`)
	if u := m.Result(400); u != (Usage{In: 120, Out: 30, Cached: 100}) {
		t.Fatalf("uso = %+v", u)
	}
}

func TestMeterReadsDeepSeekNativeCacheFields(t *testing.T) {
	m := NewMeter(false)
	feed(m, `{"choices":[{"message":{"content":"ok"}}],"usage":{"prompt_tokens":80,"completion_tokens":5,"prompt_cache_hit_tokens":60,"prompt_cache_miss_tokens":20}}`)
	if u := m.Result(0); u != (Usage{In: 80, Out: 5, Cached: 60}) {
		t.Fatalf("uso DeepSeek = %+v", u)
	}
}

func TestMeterReadsTheResponsesAPIShapes(t *testing.T) {
	m := NewMeter(false)
	feed(m, `{"usage":{"input_tokens":50,"output_tokens":20,"input_tokens_details":{"cached_tokens":10}}}`)
	if u := m.Result(0); u != (Usage{In: 50, Out: 20, Cached: 10}) {
		t.Fatalf("Responses JSON = %+v", u)
	}
	s := NewMeter(true)
	feed(s, "event: response.output_text.delta\ndata: {\"type\":\"response.output_text.delta\",\"delta\":\"ol\"}\n\n",
		"event: response.completed\ndata: {\"type\":\"response.completed\",\"response\":{\"usage\":{\"input_tokens\":7,\"output_tokens\":3}}}\n\n")
	if u := s.Result(0); u != (Usage{In: 7, Out: 3}) {
		t.Fatalf("Responses SSE = %+v", u)
	}
}

func TestMeterReadsTheLastChunkOfAChatStreamEvenSplitAcrossWrites(t *testing.T) {
	stream := "data: {\"choices\":[{\"delta\":{\"content\":\"Olá\"}}],\"usage\":null}\n\n" +
		"data: {\"choices\":[{\"delta\":{\"content\":\" mundo\"}}],\"usage\":null}\n\n" +
		"data: {\"choices\":[],\"usage\":{\"prompt_tokens\":11,\"completion_tokens\":4}}\n\n" +
		"data: [DONE]\n\n"
	for _, size := range []int{1, 3, 7, 1000} { // chegar em pedaços de qualquer tamanho dá o mesmo resultado
		m := NewMeter(true)
		for i := 0; i < len(stream); i += size {
			feed(m, stream[i:min(i+size, len(stream))])
		}
		if u := m.Result(100); u != (Usage{In: 11, Out: 4}) {
			t.Errorf("pedaços de %d: %+v", size, u)
		}
	}
}

func TestMeterEstimatesWhenTheProviderDoesNotReportUsage(t *testing.T) {
	m := NewMeter(true)
	feed(m, "data: {\"choices\":[{\"delta\":{\"content\":\"abcdefgh\"}}]}\n\n", "data: {\"choices\":[{\"delta\":{\"reasoning_content\":\"ijklmnop\"}}]}\n\ndata: [DONE]\n\n")
	u := m.Result(400)
	if !u.Estimated || u.In != 100 || u.Out != 4 {
		t.Fatalf("estimativa do streaming = %+v", u)
	}
	j := NewMeter(false)
	feed(j, `{"choices":[{"message":{"content":"0123456789ab"}}]}`)
	if u := j.Result(40); !u.Estimated || u.In != 10 || u.Out != 3 {
		t.Fatalf("estimativa do JSON = %+v", u)
	}
	// resposta que não é nenhuma das formas conhecidas: cai no tamanho
	o := NewMeter(false)
	feed(o, strings.Repeat("x", 400))
	if u := o.Result(0); !u.Estimated || u.Out != 100 {
		t.Fatalf("estimativa pelo tamanho = %+v", u)
	}
}

func TestMeterDoesNotGrowWithoutLimit(t *testing.T) {
	m := NewMeter(false)
	chunk := strings.Repeat("x", 1<<20)
	for i := 0; i < 12; i++ {
		feed(m, chunk)
	}
	if !m.overflow || m.body != nil {
		t.Error("resposta JSON enorme não deve ficar na memória")
	}
	if u := m.Result(0); !u.Estimated {
		t.Errorf("sem leitura possível, é estimativa: %+v", u)
	}
	s := NewMeter(true)
	feed(s, strings.Repeat("x", 3<<20)) // uma "linha" de 3 MB
	if len(s.line) > 1<<20 {
		t.Error("linha SSE sem fim não pode crescer sem limite")
	}
}

func TestCostMicros(t *testing.T) {
	ai := aikeys.AI{InputPrice: 3, OutputPrice: 15, CacheReadsPrice: 0.3, SupportsPromptCache: true}
	// 1000 entrada (200 em cache) + 500 saída: 800×3 + 200×0,3 + 500×15 = 2400 + 60 + 7500
	if got := CostMicros(ai, Usage{In: 1000, Out: 500, Cached: 200}); got != 9960 {
		t.Errorf("custo = %d", got)
	}
	// o preço de leitura vale mesmo com a marcação de cache desligada (cache automático do provedor)
	ai.SupportsPromptCache = false
	if got := CostMicros(ai, Usage{In: 1000, Out: 500, Cached: 200}); got != 9960 {
		t.Errorf("custo com cache automático = %d", got)
	}
	// sem preço de leitura, o que veio do cache custa como entrada normal
	ai.CacheReadsPrice = 0
	if got := CostMicros(ai, Usage{In: 1000, Out: 500, Cached: 200}); got != 10500 {
		t.Errorf("custo sem preço de cache = %d", got)
	}
	if got := CostMicros(aikeys.AI{}, Usage{In: 5, Out: 5}); got != 0 {
		t.Errorf("sem preços = %d", got)
	}
	if got := CostMicros(ai, Usage{In: 10, Cached: 50}); got < 0 {
		t.Errorf("cache maior que a entrada não pode dar custo negativo: %d", got)
	}
}

func TestRequestRewrites(t *testing.T) {
	m := readRequest([]byte(`{"model":" gpt-x ","stream":true,"max_completion_tokens":4096,"messages":[{"role":"user"},{"role":"assistant"}],"tools":[{},{},{}]}`))
	if m != (requestMeta{Model: "gpt-x", Stream: true, MaxTokens: 4096, Messages: 2, Tools: 3}) {
		t.Errorf("readRequest = %+v", m)
	}
	if m := readRequest([]byte(`{"model":"m","max_tokens":10,"max_output_tokens":99,"input":[{},{},{}]}`)); m.MaxTokens != 10 || m.Messages != 3 {
		t.Errorf("Responses API = %+v", m)
	}
	if m := readRequest([]byte(`{"input":"olá"}`)); m.Messages != 1 {
		t.Errorf("input em texto = %+v", m)
	}
	if m := readRequest([]byte(`não é json`)); m != (requestMeta{}) {
		t.Errorf("corpo inválido = %+v", m)
	}
	body := []byte(`{"model":"m","stream":true,"temperature":0.2,"messages":[{"role":"user","content":"oi"}]}`)
	out, changed := withIncludeUsage(body)
	var got map[string]any
	if err := json.Unmarshal(out, &got); err != nil || !changed {
		t.Fatalf("injeção: %v %v", changed, err)
	}
	if opts := got["stream_options"].(map[string]any); opts["include_usage"] != true || got["temperature"] != 0.2 || got["model"] != "m" {
		t.Errorf("corpo = %s", out)
	}
	// já pede o uso: não mexe
	if same, changed := withIncludeUsage(out); changed || string(same) != string(out) {
		t.Error("não deveria reescrever um pedido que já pede o uso")
	}
	// preserva outras opções do cliente
	custom, _ := withIncludeUsage([]byte(`{"stream_options":{"foo":1}}`))
	if !strings.Contains(string(custom), `"foo":1`) || !strings.Contains(string(custom), `"include_usage":true`) {
		t.Errorf("opções do cliente = %s", custom)
	}
	// corpo que não é objeto JSON fica como está
	if same, changed := withIncludeUsage([]byte(`não é json`)); changed || string(same) != "não é json" {
		t.Error("corpo inválido deve passar intacto")
	}
	if strings.Contains(string(withoutStreamOptions(out)), "stream_options") {
		t.Error("withoutStreamOptions deveria remover o campo")
	}
	// números grandes não são arredondados pela reescrita
	big, _ := withIncludeUsage([]byte(`{"seed":12345678901234567890}`))
	if !strings.Contains(string(big), "12345678901234567890") {
		t.Errorf("número alterado: %s", big)
	}
}
