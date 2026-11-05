package offsite

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"
)

const (
	s3Algorithm    = "AWS4-HMAC-SHA256"
	s3Unsigned     = "UNSIGNED-PAYLOAD"
	s3EmptyHash    = "e3b0c44298fc1c149afbf4c8996fb92427ae41e4649b934ca495991b7852b855"
	s3ProbeName    = ".averitor-teste"
	s3DefaultRegio = "us-east-1"
	s3MaxParts     = 10000
)

// Acima de s3MultipartAbove o envio é em partes (multipart): o PUT simples dos provedores vai de 5 GiB (AWS, R2) a 5 GB decimais (B2),
// e o backup de um app com 5 GB de dados passa disso. Cada parte é enviada em fluxo, sem carregar nada na memória. São variáveis só para
// o teste conseguir exercitar o envio em partes sem gerar gigabytes.
var (
	s3MultipartAbove int64 = 2 << 30
	s3PartSize       int64 = 128 << 20
)

// S3 é o destino de qualquer serviço compatível com a API do S3 (AWS S3, Backblaze B2, Cloudflare R2, Wasabi, MinIO...), com chaves fixas.
// Os backups ficam em {prefixo}/{idDoApp}/{arquivo}. As requisições são assinadas com SigV4 sem biblioteca externa; o corpo do envio vai
// em fluxo, com o hash "UNSIGNED-PAYLOAD".
type S3 struct {
	// Endpoint vazio = AWS (endereço virtual-hosted do bucket); com valor, o bucket vai no caminho (path-style).
	Endpoint  *url.URL
	Region    string
	Bucket    string
	Prefix    string // sem barra no começo, com barra no fim quando não vazio
	AccessKey string
	Secret    string
	HC        *http.Client
	Now       func() time.Time
}

// NewS3 monta o destino; secret é a chave secreta de acesso.
func NewS3(endpoint, region, bucket, prefix, accessKey, secret string) (*S3, error) {
	if accessKey == "" || strings.TrimSpace(secret) == "" || bucket == "" {
		return nil, fmt.Errorf("%w: faltam o ID da chave, a chave secreta ou o bucket", ErrCredentials)
	}
	s := &S3{Region: region, Bucket: bucket, AccessKey: accessKey, Secret: strings.TrimSpace(secret), Now: time.Now}
	if endpoint != "" {
		u, err := url.Parse(strings.TrimRight(endpoint, "/"))
		if err != nil || (u.Scheme != "https" && u.Scheme != "http") || u.Host == "" {
			return nil, errors.New("endereço do S3 inválido")
		}
		s.Endpoint = u
	}
	if s.Region == "" {
		s.Region = regionFrom(s.Endpoint)
	}
	if p := strings.Trim(prefix, "/"); p != "" {
		s.Prefix = p + "/"
	}
	tr := http.DefaultTransport.(*http.Transport).Clone()
	tr.ResponseHeaderTimeout = 10 * time.Minute // vale depois de o corpo ser enviado
	s.HC = &http.Client{Transport: tr}
	return s, nil
}

// regionFrom tira a região de endereços como s3.us-west-004.backblazeb2.com ou s3.eu-central-1.wasabisys.com.
func regionFrom(u *url.URL) string {
	if u != nil {
		parts := strings.Split(u.Hostname(), ".")
		if len(parts) > 2 && (parts[0] == "s3" || strings.HasPrefix(parts[0], "s3-")) {
			return strings.TrimPrefix(parts[1], "s3-")
		}
	}
	return s3DefaultRegio
}

func hmacSHA256(key []byte, data string) []byte {
	m := hmac.New(sha256.New, key)
	m.Write([]byte(data))
	return m.Sum(nil)
}

// uriEncode codifica como a AWS pede (só A-Z a-z 0-9 - _ . ~ ficam); keepSlash mantém a barra dos caminhos.
func uriEncode(s string, keepSlash bool) string {
	var b strings.Builder
	for i := 0; i < len(s); i++ {
		c := s[i]
		switch {
		case c >= 'A' && c <= 'Z', c >= 'a' && c <= 'z', c >= '0' && c <= '9', c == '-', c == '_', c == '.', c == '~':
			b.WriteByte(c)
		case c == '/' && keepSlash:
			b.WriteByte(c)
		default:
			fmt.Fprintf(&b, "%%%02X", c)
		}
	}
	return b.String()
}

func canonicalQuery(q url.Values) string {
	keys := make([]string, 0, len(q))
	for k := range q {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	var parts []string
	for _, k := range keys {
		for _, v := range q[k] {
			parts = append(parts, uriEncode(k, false)+"="+uriEncode(v, false))
		}
	}
	return strings.Join(parts, "&")
}

// signV4 devolve o valor do cabeçalho Authorization. headers traz os cabeçalhos assinados em minúsculas (inclui host).
func signV4(method, encodedPath, query string, headers map[string]string, payloadHash, amzDate, region, accessKey, secret string) string {
	names := make([]string, 0, len(headers))
	for k := range headers {
		names = append(names, k)
	}
	sort.Strings(names)
	var canon strings.Builder
	for _, k := range names {
		canon.WriteString(k + ":" + strings.TrimSpace(headers[k]) + "\n")
	}
	signed := strings.Join(names, ";")
	creq := strings.Join([]string{method, encodedPath, query, canon.String(), signed, payloadHash}, "\n")
	date := amzDate[:8]
	scope := date + "/" + region + "/s3/aws4_request"
	sum := sha256.Sum256([]byte(creq))
	sts := strings.Join([]string{s3Algorithm, amzDate, scope, hex.EncodeToString(sum[:])}, "\n")
	key := hmacSHA256([]byte("AWS4"+secret), date)
	key = hmacSHA256(key, region)
	key = hmacSHA256(key, "s3")
	key = hmacSHA256(key, "aws4_request")
	sig := hex.EncodeToString(hmacSHA256(key, sts))
	return fmt.Sprintf("%s Credential=%s/%s, SignedHeaders=%s, Signature=%s", s3Algorithm, accessKey, scope, signed, sig)
}

type s3Error struct {
	Status  int
	Code    string
	Message string
}

func (e *s3Error) Error() string {
	return fmt.Sprintf("S3: %s: %s (HTTP %d)", e.Code, e.Message, e.Status)
}

func s3Err(resp *http.Response) error {
	raw, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	var x struct {
		Code    string `xml:"Code"`
		Message string `xml:"Message"`
	}
	_ = xml.Unmarshal(raw, &x)
	if x.Code == "" {
		x.Code = http.StatusText(resp.StatusCode)
	}
	e := &s3Error{Status: resp.StatusCode, Code: x.Code, Message: x.Message}
	switch x.Code {
	case "InvalidAccessKeyId", "SignatureDoesNotMatch", "InvalidToken", "ExpiredToken", "InvalidSecurity":
		return fmt.Errorf("%w: %s", ErrCredentials, e.Error())
	case "NoSuchBucket":
		return fmt.Errorf("%w: %s", ErrBucket, e.Error())
	}
	return e
}

// do assina e envia; o chamador fecha o corpo (nunca nil quando err é nil). key vazio endereça o próprio bucket.
func (s *S3) do(ctx context.Context, method, key string, q url.Values, body io.Reader, size int64) (*http.Response, error) {
	return s.doWith(ctx, method, key, q, body, size, nil)
}

// doWith é o do com cabeçalhos extras (x-amz-*), que entram na assinatura.
func (s *S3) doWith(ctx context.Context, method, key string, q url.Values, body io.Reader, size int64, extra map[string]string) (*http.Response, error) {
	var host, path string
	scheme := "https"
	if s.Endpoint == nil {
		host = s.Bucket + ".s3." + s.Region + ".amazonaws.com"
		path = "/" + key
	} else {
		scheme, host = s.Endpoint.Scheme, s.Endpoint.Host
		path = strings.TrimRight(s.Endpoint.Path, "/") + "/" + s.Bucket + "/" + key
		if key == "" {
			path = strings.TrimRight(s.Endpoint.Path, "/") + "/" + s.Bucket
		}
	}
	encoded := uriEncode(path, true)
	query := canonicalQuery(q)
	now := s.Now().UTC()
	amz := now.Format("20060102T150405Z")
	hash := s3EmptyHash
	if body != nil {
		hash = s3Unsigned
	}
	headers := map[string]string{"host": host, "x-amz-content-sha256": hash, "x-amz-date": amz}
	for k, v := range extra {
		headers[k] = v
	}
	u := &url.URL{Scheme: scheme, Host: host, Path: path, RawPath: encoded, RawQuery: query}
	req, err := http.NewRequestWithContext(ctx, method, u.String(), body)
	if err != nil {
		return nil, err
	}
	if body != nil {
		req.ContentLength = size
	}
	req.Header.Set("x-amz-content-sha256", hash)
	req.Header.Set("x-amz-date", amz)
	for k, v := range extra {
		req.Header.Set(k, v)
	}
	req.Header.Set("Authorization", signV4(method, encoded, query, headers, hash, amz, s.Region, s.AccessKey, s.Secret))
	resp, err := s.HC.Do(req)
	if err != nil {
		return nil, fmt.Errorf("o servidor S3 não respondeu: %w", scrubNet(err))
	}
	return resp, nil
}

func (s *S3) key(appID, name string) (string, error) {
	if appID == "" || name == "" || strings.ContainsAny(appID+name, "/\\") || name == "." || name == ".." {
		return "", errors.New("nome de backup inválido")
	}
	return s.Prefix + appID + "/" + name, nil
}

// Scope devolve um destino que guarda tudo sob {prefixo}/{chave}/ (um tenant ou uma seção, por exemplo), com o mesmo acesso.
func (s *S3) Scope(key, _ string) Store {
	c := *s
	c.Prefix = s.Prefix + key + "/"
	return &c
}

var segmentRe = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]*$`)

// ScopeFolder é o Scope com o nome da pasta escolhido por quem chama (a pasta do tenant, que não muda quando o slug muda); um nome que
// não serve de pasta (vazio, com barra ou "..") cai na chave.
func (s *S3) ScopeFolder(key, _, folder string) Store {
	if folder == "" || folder == "." || folder == ".." || !segmentRe.MatchString(folder) {
		folder = key
	}
	return s.Scope(folder, "")
}

// CopyTo copia a cópia (appID, name) deste destino para dst dentro do próprio serviço (CopyObject), sem baixar nem enviar o arquivo. Devolve
// false quando dst não é do mesmo serviço, bucket e conta (quem chama copia pelo fluxo) ou quando o S3 recusa a cópia (acima de 5 GB, por exemplo).
func (s *S3) CopyTo(ctx context.Context, dst Store, appID, name string) (bool, error) {
	to, ok := dst.(*S3)
	if !ok || to.Bucket != s.Bucket || to.AccessKey != s.AccessKey || to.Region != s.Region ||
		(s.Endpoint == nil) != (to.Endpoint == nil) || (s.Endpoint != nil && s.Endpoint.Host != to.Endpoint.Host) {
		return false, nil
	}
	from, err := s.key(appID, name)
	if err != nil {
		return false, err
	}
	target, err := to.key(appID, name)
	if err != nil {
		return false, err
	}
	resp, err := to.doWith(ctx, http.MethodPut, target, nil, nil, 0, map[string]string{"x-amz-copy-source": uriEncode("/"+s.Bucket+"/"+from, true)})
	if err != nil {
		return false, err
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(io.LimitReader(resp.Body, 64<<10))
	if resp.StatusCode/100 != 2 {
		return false, nil // o S3 recusou a cópia no servidor: o chamador copia pelo fluxo
	}
	if bytes.Contains(body, []byte("<Error>")) { // o S3 pode responder 200 com o erro no corpo
		return false, nil
	}
	return true, nil
}

// Test envia e apaga um arquivo minúsculo: confere endereço, bucket, chaves e permissão de gravar.
func (s *S3) Test(ctx context.Context) error {
	probe := s.Prefix + s3ProbeName
	resp, err := s.do(ctx, http.MethodPut, probe, nil, strings.NewReader("ok"), 2)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode/100 != 2 {
		return s3Err(resp)
	}
	return s.remove(ctx, probe)
}

// Put grava o backup: um PUT simples até 2 GiB e, acima disso, o envio em partes (multipart).
func (s *S3) Put(ctx context.Context, appID, name string, size int64, r io.Reader) error {
	key, err := s.key(appID, name)
	if err != nil {
		return err
	}
	if size > s3MultipartAbove {
		return s.putMultipart(ctx, key, size, r)
	}
	resp, err := s.do(ctx, http.MethodPut, key, nil, io.NopCloser(r), size)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode/100 != 2 {
		return s3Err(resp)
	}
	return nil
}

type s3Initiated struct {
	UploadID string `xml:"UploadId"`
}

type s3CompletePart struct {
	PartNumber int    `xml:"PartNumber"`
	ETag       string `xml:"ETag"`
}

type s3Complete struct {
	XMLName xml.Name         `xml:"CompleteMultipartUpload"`
	Parts   []s3CompletePart `xml:"Part"`
}

// putMultipart envia o arquivo em partes de s3PartSize lidas direto do fluxo (o tamanho de cada parte é conhecido de antemão). Se qualquer
// parte falhar, o envio é cancelado no S3 para não deixar partes ocupando espaço; o backup do servidor permanece e o próximo ciclo tenta de novo.
func (s *S3) putMultipart(ctx context.Context, key string, size int64, r io.Reader) (err error) {
	if (size+s3PartSize-1)/s3PartSize > s3MaxParts {
		return fmt.Errorf("o backup tem %d bytes, mais do que o envio em partes do S3 aceita", size)
	}
	resp, err := s.do(ctx, http.MethodPost, key, url.Values{"uploads": {""}}, nil, 0)
	if err != nil {
		return err
	}
	if resp.StatusCode/100 != 2 {
		err = s3Err(resp)
		resp.Body.Close()
		return err
	}
	var init s3Initiated
	derr := xml.NewDecoder(resp.Body).Decode(&init)
	resp.Body.Close()
	if derr != nil || init.UploadID == "" {
		return errors.New("o servidor S3 não devolveu o identificador do envio em partes")
	}
	defer func() {
		if err == nil {
			return
		}
		abort, cancel := context.WithTimeout(context.WithoutCancel(ctx), 30*time.Second)
		defer cancel()
		if ar, aerr := s.do(abort, http.MethodDelete, key, url.Values{"uploadId": {init.UploadID}}, nil, 0); aerr == nil {
			ar.Body.Close()
		}
	}()

	var parts s3Complete
	for n, left := 1, size; left > 0; n++ {
		length := min(left, s3PartSize)
		q := url.Values{"partNumber": {strconv.Itoa(n)}, "uploadId": {init.UploadID}}
		pr, perr := s.do(ctx, http.MethodPut, key, q, io.NopCloser(io.LimitReader(r, length)), length)
		if perr != nil {
			return perr
		}
		if pr.StatusCode/100 != 2 {
			err = s3Err(pr)
			pr.Body.Close()
			return err
		}
		etag := pr.Header.Get("ETag")
		pr.Body.Close()
		if etag == "" {
			return errors.New("o servidor S3 não devolveu o ETag de uma parte")
		}
		parts.Parts = append(parts.Parts, s3CompletePart{PartNumber: n, ETag: etag})
		left -= length
	}
	body, err := xml.Marshal(parts)
	if err != nil {
		return err
	}
	cr, err := s.do(ctx, http.MethodPost, key, url.Values{"uploadId": {init.UploadID}}, io.NopCloser(bytes.NewReader(body)), int64(len(body)))
	if err != nil {
		return err
	}
	defer cr.Body.Close()
	if cr.StatusCode/100 != 2 {
		return s3Err(cr)
	}
	// o S3 pode responder 200 com um erro no corpo quando a montagem das partes falha
	raw, _ := io.ReadAll(io.LimitReader(cr.Body, 1<<20))
	if bytes.Contains(raw, []byte("<Error>")) {
		return errors.New("o servidor S3 recusou a montagem das partes do backup")
	}
	return nil
}

type s3List struct {
	Truncated bool   `xml:"IsTruncated"`
	Next      string `xml:"NextContinuationToken"`
	Contents  []struct {
		Key  string `xml:"Key"`
		Size int64  `xml:"Size"`
	} `xml:"Contents"`
}

// List devolve as cópias do app (ou de todos, com appID vazio).
func (s *S3) List(ctx context.Context, appID string) ([]Object, error) {
	prefix := s.Prefix
	if appID != "" {
		prefix += appID + "/"
	}
	out := []Object{}
	token := ""
	for {
		q := url.Values{"list-type": {"2"}, "prefix": {prefix}}
		if token != "" {
			q.Set("continuation-token", token)
		}
		resp, err := s.do(ctx, http.MethodGet, "", q, nil, 0)
		if err != nil {
			return nil, err
		}
		var page s3List
		if resp.StatusCode/100 != 2 {
			err := s3Err(resp)
			resp.Body.Close()
			return nil, err
		}
		err = xml.NewDecoder(io.LimitReader(resp.Body, 64<<20)).Decode(&page)
		resp.Body.Close()
		if err != nil {
			return nil, errors.New("resposta inválida do S3")
		}
		for _, c := range page.Contents {
			app, name, ok := strings.Cut(strings.TrimPrefix(c.Key, s.Prefix), "/")
			if !ok || app == "" || name == "" || strings.Contains(name, "/") {
				continue
			}
			out = append(out, Object{AppID: app, Name: name, Size: c.Size})
		}
		if !page.Truncated || page.Next == "" {
			return out, nil
		}
		token = page.Next
	}
}

// Open abre o conteúdo da cópia.
func (s *S3) Open(ctx context.Context, appID, name string) (io.ReadCloser, error) {
	key, err := s.key(appID, name)
	if err != nil {
		return nil, err
	}
	resp, err := s.do(ctx, http.MethodGet, key, nil, nil, 0)
	if err != nil {
		return nil, err
	}
	if resp.StatusCode == http.StatusNotFound {
		defer resp.Body.Close()
		if e := s3Err(resp); errors.Is(e, ErrBucket) {
			return nil, e
		}
		return nil, ErrNotFound
	}
	if resp.StatusCode/100 != 2 {
		defer resp.Body.Close()
		return nil, s3Err(resp)
	}
	return resp.Body, nil
}

// Delete apaga a cópia (apagar o que não existe não é erro).
func (s *S3) Delete(ctx context.Context, appID, name string) error {
	key, err := s.key(appID, name)
	if err != nil {
		return err
	}
	return s.remove(ctx, key)
}

func (s *S3) remove(ctx context.Context, key string) error {
	resp, err := s.do(ctx, http.MethodDelete, key, nil, nil, 0)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode/100 != 2 && resp.StatusCode != http.StatusNotFound {
		return s3Err(resp)
	}
	return nil
}
