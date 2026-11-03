package connections

import (
	"encoding/json"
	"fmt"
	"net/url"
	"regexp"
	"strconv"
	"strings"
)

var (
	labelRe = regexp.MustCompile(`^[a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?$`)
	// identificador de conta do Cloudflare: 32 caracteres hexadecimais
	accountIDRe = regexp.MustCompile(`^[0-9a-f]{32}$`)
	// duração de sessão do Cloudflare Access, como 30m, 24h ou 168h
	durationRe = regexp.MustCompile(`^[1-9][0-9]{0,3}(m|h)$`)
	// bucket do S3, região, prefixo de chaves e ID da chave de acesso
	bucketRe    = regexp.MustCompile(`^[a-z0-9][a-z0-9.-]{1,61}[a-z0-9]$`)
	regionRe    = regexp.MustCompile(`^[a-z0-9][a-z0-9-]{1,30}$`)
	prefixRe    = regexp.MustCompile(`^[A-Za-z0-9._/-]{1,100}$`)
	accessKeyRe = regexp.MustCompile(`^[A-Za-z0-9_+=/.-]{4,128}$`)
	// identificador de pasta do Google Drive
	driveIDRe = regexp.MustCompile(`^[A-Za-z0-9_-]{10,100}$`)
	emailRe   = regexp.MustCompile(`^[a-z0-9]([a-z0-9-]*[a-z0-9])?(\.[a-z0-9]([a-z0-9-]*[a-z0-9])?)+$`)
)

// FieldError diz qual campo da configuração da conexão está inválido; a API devolve o campo para a tela apontar.
type FieldError struct{ Field string }

func (e *FieldError) Error() string { return fmt.Sprintf("%v: campo %s", ErrInvalid, e.Field) }
func (e *FieldError) Unwrap() error { return ErrInvalid }

// validDomain confere um nome de domínio: rótulos de letras minúsculas, números e hífen, até 253 caracteres.
func validDomain(d string) bool {
	if d == "" || len(d) > 253 {
		return false
	}
	for _, p := range strings.Split(d, ".") {
		if !labelRe.MatchString(p) {
			return false
		}
	}
	return true
}

func httpURL(s string) bool {
	u, err := url.Parse(s)
	return err == nil && (u.Scheme == "http" || u.Scheme == "https") && u.Host != ""
}

// normalizeConfig confere e padroniza os campos da configuração que o Averitor entende, conforme o tipo e o provedor:
// sufixo de domínio (publicação), domínios de e-mail e emissor (login) e dados do GitHub App (origem).
func normalizeConfig(kind, provider string, raw json.RawMessage) (json.RawMessage, error) {
	if len(raw) == 0 {
		return raw, nil
	}
	var cfg map[string]any
	if err := json.Unmarshal(raw, &cfg); err != nil || cfg == nil {
		return nil, fmt.Errorf("%w: configuração não é um objeto", ErrInvalid)
	}
	str := func(k string) string {
		s, _ := cfg[k].(string)
		return strings.TrimSpace(s)
	}
	switch {
	case kind == KindPublisher:
		suffix := strings.ToLower(strings.Trim(str("domainSuffix"), "."))
		// um hífen no começo ("-instancia.exemplo.com") junta o nome do app ao sufixo sem ponto
		if suffix != "" && !validDomain(strings.TrimPrefix(suffix, "-")) {
			return nil, &FieldError{Field: "domainSuffix"}
		}
		cfg["domainSuffix"] = suffix
		// prefixo do endereço no destino (http, https...): "https://" e "HTTP:" viram "https" e "http"; vazio = padrão do destino
		scheme := strings.ToLower(strings.TrimRight(strings.TrimSpace(str("domainScheme")), ":/ "))
		if scheme != "" && !validScheme(scheme) {
			return nil, &FieldError{Field: "domainScheme"}
		}
		cfg["domainScheme"] = scheme
		// endereço (alcançável pelo gateway) por onde o destino recebe o tráfego dos apps; vazio = o gateway não encaminha
		up := strings.TrimRight(str("gatewayUpstream"), "/")
		if up != "" && !httpURL(up) {
			return nil, &FieldError{Field: "gatewayUpstream"}
		}
		cfg["gatewayUpstream"] = up
	case kind == KindAccess:
		// Cloudflare Zero Trust: o token (credencial) precisa de Access: Apps and Policies, edição
		acc := strings.ToLower(str("accountId"))
		if !accountIDRe.MatchString(acc) {
			return nil, &FieldError{Field: "accountId"}
		}
		cfg["accountId"] = acc
		dur := strings.ToLower(strings.ReplaceAll(str("sessionDuration"), " ", ""))
		if dur == "" {
			dur = "24h"
		}
		if !durationRe.MatchString(dur) {
			return nil, &FieldError{Field: "sessionDuration"}
		}
		cfg["sessionDuration"] = dur
		// domínios de e-mail liberados pela opção "Aberto para o domínio" dos apps (a regra email_domain do Cloudflare Access)
		domains, err := emailDomains(cfg)
		if err != nil {
			return nil, err
		}
		cfg["allowedEmailDomains"] = domains
		if _, set := cfg["enabled"].(bool); !set {
			cfg["enabled"] = true
		}
	case kind == KindBackup && provider == "s3":
		bucket := strings.ToLower(str("bucket"))
		if !bucketRe.MatchString(bucket) {
			return nil, &FieldError{Field: "bucket"}
		}
		cfg["bucket"] = bucket
		if ep := strings.TrimRight(str("endpoint"), "/"); ep != "" && !httpURL(ep) {
			return nil, &FieldError{Field: "endpoint"}
		} else {
			cfg["endpoint"] = ep
		}
		if r := str("region"); r != "" && !regionRe.MatchString(r) {
			return nil, &FieldError{Field: "region"}
		}
		if cfg["endpoint"] == "" && str("region") == "" {
			return nil, &FieldError{Field: "region"} // na AWS a região faz parte do endereço
		}
		prefix := strings.Trim(str("prefix"), "/")
		if prefix != "" && !prefixRe.MatchString(prefix) {
			return nil, &FieldError{Field: "prefix"}
		}
		cfg["prefix"] = prefix
		if !accessKeyRe.MatchString(str("accessKeyId")) {
			return nil, &FieldError{Field: "accessKeyId"}
		}
	case kind == KindBackup:
		// pasta do Drive (ou do Drive compartilhado) onde o Averitor cria a pasta dos backups; vazio = a raiz da conta
		folder := str("folderId")
		if folder != "" && !driveIDRe.MatchString(folder) {
			return nil, &FieldError{Field: "folderId"}
		}
		cfg["folderId"] = folder
	case kind == KindIdentity:
		if provider == "github" {
			if b := str("baseUrl"); b != "" && !httpURL(b) {
				return nil, &FieldError{Field: "baseUrl"}
			}
		} else if iss := strings.TrimRight(str("issuer"), "/"); !httpURL(iss) {
			return nil, &FieldError{Field: "issuer"}
		}
		if str("clientId") == "" {
			return nil, &FieldError{Field: "clientId"}
		}
		domains, err := emailDomains(cfg)
		if err != nil {
			return nil, err
		}
		cfg["allowedEmailDomains"] = domains
		if _, set := cfg["enabled"].(bool); !set {
			cfg["enabled"] = true
		}
	case kind == KindRepo && provider == "github" && str("authMode") == "app":
		if n, err := strconv.ParseInt(str("appId"), 10, 64); err != nil || n <= 0 {
			return nil, &FieldError{Field: "appId"}
		}
		if id := str("installationId"); id != "" {
			if n, err := strconv.ParseInt(id, 10, 64); err != nil || n <= 0 {
				return nil, &FieldError{Field: "installationId"}
			}
		}
		if str("ownerType") == "user" && str("org") != "" {
			return nil, &FieldError{Field: "ownerType"}
		}
	}
	return json.Marshal(cfg)
}

// validScheme aceita o formato de esquema de URL: letra seguida de letras, números, "+", "-" ou ".".
func validScheme(s string) bool {
	for i, r := range s {
		switch {
		case r >= 'a' && r <= 'z':
		case i > 0 && (r >= '0' && r <= '9' || r == '+' || r == '-' || r == '.'):
		default:
			return false
		}
	}
	return s != ""
}

// emailDomains lê allowedEmailDomains da configuração: minúsculas, sem "@" e sem vazios; um item que não é domínio recusa tudo.
func emailDomains(cfg map[string]any) ([]string, error) {
	domains := []string{}
	list, _ := cfg["allowedEmailDomains"].([]any)
	for _, v := range list {
		s, _ := v.(string)
		d := strings.ToLower(strings.TrimPrefix(strings.TrimSpace(s), "@"))
		if d == "" {
			continue
		}
		if len(d) > 253 || !emailRe.MatchString(d) {
			return nil, &FieldError{Field: "allowedEmailDomains"}
		}
		domains = append(domains, d)
	}
	return domains, nil
}
