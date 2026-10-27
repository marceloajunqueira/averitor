package agent

import (
	"fmt"
	"net/http"
	"net/http/httputil"
	"net/url"
	"strings"
	"time"
)

// AIForwarder devolve o encaminhador de IA do agente: dentro da rede de cada ambiente o agente responde como "averitor-ai"
// (docker.AIProxyAlias) e leva a requisição ao proxy de IA da central, pelo endereço HTTPS dele (upstream). Só o cabeçalho
// Authorization (a credencial do ambiente) e o corpo seguem; a chave real da IA nunca passa por aqui nem existe no host.
func AIForwarder(upstream string, rt ...http.RoundTripper) (http.Handler, error) {
	u, err := url.Parse(strings.TrimRight(upstream, "/"))
	if err != nil || u.Scheme != "https" || u.Host == "" {
		return nil, fmt.Errorf("AI_UPSTREAM deve ser um endereço https://")
	}
	var transport http.RoundTripper = &http.Transport{
		Proxy: http.ProxyFromEnvironment, MaxIdleConnsPerHost: 4, IdleConnTimeout: 60 * time.Second,
		TLSHandshakeTimeout: 15 * time.Second, ResponseHeaderTimeout: 15 * time.Minute,
	}
	if len(rt) > 0 && rt[0] != nil { // testes
		transport = rt[0]
	}
	rp := &httputil.ReverseProxy{
		Rewrite: func(pr *httputil.ProxyRequest) {
			pr.SetURL(u)
			pr.Out.Host = u.Host
			for _, h := range []string{"Cookie", "X-Forwarded-For", "X-Forwarded-Host", "X-Forwarded-Proto", "Forwarded"} {
				pr.Out.Header.Del(h)
			}
		},
		FlushInterval: -1,
		Transport:     transport,
		ErrorHandler: func(w http.ResponseWriter, _ *http.Request, _ error) {
			http.Error(w, `{"error":{"code":"ai.unavailable","message":"A IA está indisponível agora."}}`, http.StatusBadGateway)
		},
	}
	return rp, nil
}
