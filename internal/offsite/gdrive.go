package offsite

import (
	"context"
	"crypto"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"crypto/x509"
	"encoding/base64"
	"encoding/json"
	"encoding/pem"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"
)

const (
	driveScope     = "https://www.googleapis.com/auth/drive"
	driveTokenURL  = "https://oauth2.googleapis.com/token"
	driveAPIBase   = "https://www.googleapis.com/drive/v3"
	driveUploadURL = "https://www.googleapis.com/upload/drive/v3"
	// RootFolderName é a pasta que o Averitor cria dentro da pasta configurada (ou da raiz do Drive).
	RootFolderName = "Averitor backups"
	folderMIME     = "application/vnd.google-apps.folder"
	propApp        = "averitorApp"
	propName       = "averitorName"
	nameSep        = "--"
)

// driveCreds é a credencial guardada na conexão: a chave JSON de uma conta de serviço ou um cliente OAuth com refresh token.
type driveCreds struct {
	Type         string `json:"type"`
	ClientEmail  string `json:"client_email"`
	PrivateKey   string `json:"private_key"`
	ClientID     string `json:"client_id"`
	ClientSecret string `json:"client_secret"`
	RefreshToken string `json:"refresh_token"`
}

// Drive é o destino Google Drive. Os arquivos ficam todos numa pasta "Averitor backups" (dentro de FolderID, se houver), com o nome
// "{appId}--{arquivo}" e as propriedades averitorApp e averitorName, o que permite listar tudo (ou um app) numa só consulta.
type Drive struct {
	creds    driveCreds
	FolderID string
	HC       *http.Client

	// Endereços (trocados nos testes).
	TokenURL, APIBase, UploadBase string
	Now                           func() time.Time

	mu      sync.Mutex
	token   string
	expires time.Time
	rootID  string
}

// NewDrive lê as credenciais (JSON) e devolve o destino; folderID é opcional.
func NewDrive(credentials, folderID string) (*Drive, error) {
	var c driveCreds
	if err := json.Unmarshal([]byte(credentials), &c); err != nil {
		return nil, fmt.Errorf("%w: precisam ser um JSON (chave de conta de serviço ou cliente OAuth com refresh token)", ErrCredentials)
	}
	switch {
	case c.Type == "service_account":
		if c.ClientEmail == "" || c.PrivateKey == "" {
			return nil, fmt.Errorf("%w: a chave da conta de serviço está incompleta", ErrCredentials)
		}
		if _, err := parseKey(c.PrivateKey); err != nil {
			return nil, err
		}
	case c.ClientID != "" && c.ClientSecret != "" && c.RefreshToken != "":
	default:
		return nil, fmt.Errorf("%w: use a chave JSON de uma conta de serviço ou client_id, client_secret e refresh_token", ErrCredentials)
	}
	tr := http.DefaultTransport.(*http.Transport).Clone()
	tr.ResponseHeaderTimeout = 10 * time.Minute // vale depois de o corpo ser enviado: o Drive confirma arquivos grandes devagar
	return &Drive{
		creds: c, FolderID: folderID, HC: &http.Client{Transport: tr},
		TokenURL: driveTokenURL, APIBase: driveAPIBase, UploadBase: driveUploadURL, Now: time.Now,
	}, nil
}

func parseKey(pemText string) (*rsa.PrivateKey, error) {
	block, _ := pem.Decode([]byte(pemText))
	if block == nil {
		return nil, fmt.Errorf("%w: private_key inválida", ErrCredentials)
	}
	if k, err := x509.ParsePKCS8PrivateKey(block.Bytes); err == nil {
		if rk, ok := k.(*rsa.PrivateKey); ok {
			return rk, nil
		}
		return nil, fmt.Errorf("%w: private_key não é RSA", ErrCredentials)
	}
	k, err := x509.ParsePKCS1PrivateKey(block.Bytes)
	if err != nil {
		return nil, fmt.Errorf("%w: private_key inválida", ErrCredentials)
	}
	return k, nil
}

func b64(b []byte) string { return base64.RawURLEncoding.EncodeToString(b) }

// assertion monta o JWT (RS256) que a conta de serviço troca por um token de acesso.
func (d *Drive) assertion(now time.Time) (string, error) {
	key, err := parseKey(d.creds.PrivateKey)
	if err != nil {
		return "", err
	}
	head, _ := json.Marshal(map[string]string{"alg": "RS256", "typ": "JWT"})
	claims, _ := json.Marshal(map[string]any{
		"iss": d.creds.ClientEmail, "scope": driveScope, "aud": d.TokenURL, "iat": now.Unix(), "exp": now.Add(time.Hour).Unix(),
	})
	signing := b64(head) + "." + b64(claims)
	sum := sha256.Sum256([]byte(signing))
	sig, err := rsa.SignPKCS1v15(rand.Reader, key, crypto.SHA256, sum[:])
	if err != nil {
		return "", err
	}
	return signing + "." + b64(sig), nil
}

// accessToken devolve um token válido, renovando-o perto do vencimento.
func (d *Drive) accessToken(ctx context.Context) (string, error) {
	d.mu.Lock()
	defer d.mu.Unlock()
	now := d.Now()
	if d.token != "" && now.Add(time.Minute).Before(d.expires) {
		return d.token, nil
	}
	form := url.Values{}
	if d.creds.Type == "service_account" {
		a, err := d.assertion(now)
		if err != nil {
			return "", err
		}
		form.Set("grant_type", "urn:ietf:params:oauth:grant-type:jwt-bearer")
		form.Set("assertion", a)
	} else {
		form.Set("grant_type", "refresh_token")
		form.Set("client_id", d.creds.ClientID)
		form.Set("client_secret", d.creds.ClientSecret)
		form.Set("refresh_token", d.creds.RefreshToken)
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, d.TokenURL, strings.NewReader(form.Encode()))
	if err != nil {
		return "", err
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	resp, err := d.HC.Do(req)
	if err != nil {
		return "", fmt.Errorf("o Google não respondeu: %w", scrubNet(err))
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	var out struct {
		AccessToken string `json:"access_token"`
		ExpiresIn   int    `json:"expires_in"`
		Error       string `json:"error"`
		Description string `json:"error_description"`
	}
	_ = json.Unmarshal(raw, &out)
	if resp.StatusCode != http.StatusOK || out.AccessToken == "" {
		return "", fmt.Errorf("%w: %s", ErrCredentials, firstNonEmpty(out.Description, out.Error, "HTTP "+strconv.Itoa(resp.StatusCode)))
	}
	d.token = out.AccessToken
	d.expires = now.Add(time.Duration(out.ExpiresIn) * time.Second)
	return d.token, nil
}

func firstNonEmpty(v ...string) string {
	for _, s := range v {
		if s != "" {
			return s
		}
	}
	return ""
}

// scrubNet troca o erro de rede por uma causa curta: a URL do pedido não vai para a mensagem.
func scrubNet(err error) error {
	var ue *url.Error
	if errors.As(err, &ue) {
		return ue.Err
	}
	return err
}

type apiError struct {
	Status  int
	Message string
}

func (e *apiError) Error() string {
	return fmt.Sprintf("Google Drive: %s (HTTP %d)", e.Message, e.Status)
}

func driveErr(resp *http.Response) error {
	raw, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	var body struct {
		Error struct {
			Message string `json:"message"`
		} `json:"error"`
	}
	_ = json.Unmarshal(raw, &body)
	msg := body.Error.Message
	if msg == "" {
		msg = http.StatusText(resp.StatusCode)
	}
	return &apiError{Status: resp.StatusCode, Message: msg}
}

// call faz um pedido autenticado; o chamador fecha o corpo da resposta (nunca nil quando err é nil).
func (d *Drive) call(ctx context.Context, method, rawURL string, body io.Reader, size int64, hdr map[string]string) (*http.Response, error) {
	tok, err := d.accessToken(ctx)
	if err != nil {
		return nil, err
	}
	req, err := http.NewRequestWithContext(ctx, method, rawURL, body)
	if err != nil {
		return nil, err
	}
	if body != nil {
		req.ContentLength = size
	}
	req.Header.Set("Authorization", "Bearer "+tok)
	for k, v := range hdr {
		req.Header.Set(k, v)
	}
	resp, err := d.HC.Do(req)
	if err != nil {
		return nil, fmt.Errorf("o Google Drive não respondeu: %w", scrubNet(err))
	}
	return resp, nil
}

func (d *Drive) getJSON(ctx context.Context, path string, q url.Values, out any) error {
	resp, err := d.call(ctx, http.MethodGet, d.APIBase+path+"?"+q.Encode(), nil, 0, nil)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return driveErr(resp)
	}
	return json.NewDecoder(io.LimitReader(resp.Body, 32<<20)).Decode(out)
}

// esc escapa um valor para dentro de aspas simples na consulta do Drive.
func esc(s string) string {
	return strings.NewReplacer(`\`, `\\`, `'`, `\'`).Replace(s)
}

type driveFile struct {
	ID            string            `json:"id"`
	Name          string            `json:"name"`
	Size          string            `json:"size"`
	MimeType      string            `json:"mimeType"`
	AppProperties map[string]string `json:"appProperties"`
}

func (d *Drive) search(ctx context.Context, query string) ([]driveFile, error) {
	var all []driveFile
	page := ""
	for {
		q := url.Values{
			"q": {query}, "pageSize": {"1000"}, "supportsAllDrives": {"true"}, "includeItemsFromAllDrives": {"true"},
			"fields": {"nextPageToken,files(id,name,size,mimeType,appProperties)"},
		}
		if page != "" {
			q.Set("pageToken", page)
		}
		var out struct {
			NextPageToken string      `json:"nextPageToken"`
			Files         []driveFile `json:"files"`
		}
		if err := d.getJSON(ctx, "/files", q, &out); err != nil {
			return nil, err
		}
		all = append(all, out.Files...)
		if out.NextPageToken == "" {
			return all, nil
		}
		page = out.NextPageToken
	}
}

// root devolve o id da pasta "Averitor backups", criando-a se não existe.
func (d *Drive) root(ctx context.Context) (string, error) {
	d.mu.Lock()
	cached := d.rootID
	d.mu.Unlock()
	if cached != "" {
		return cached, nil
	}
	parent := d.FolderID
	if parent == "" {
		parent = "root"
	} else {
		var f driveFile
		if err := d.getJSON(ctx, "/files/"+url.PathEscape(parent), url.Values{"fields": {"id,mimeType"}, "supportsAllDrives": {"true"}}, &f); err != nil {
			var ae *apiError
			if errors.As(err, &ae) && ae.Status == http.StatusNotFound {
				return "", fmt.Errorf("%w: não existe ou não está compartilhada com as credenciais", ErrFolder)
			}
			return "", err
		}
		if f.MimeType != folderMIME {
			return "", fmt.Errorf("%w: o identificador não é de uma pasta", ErrFolder)
		}
	}
	found, err := d.search(ctx, fmt.Sprintf("name='%s' and mimeType='%s' and '%s' in parents and trashed=false", RootFolderName, folderMIME, esc(parent)))
	if err != nil {
		return "", err
	}
	id := ""
	if len(found) > 0 {
		id = found[0].ID
	} else {
		meta, _ := json.Marshal(map[string]any{"name": RootFolderName, "mimeType": folderMIME, "parents": []string{parent}})
		resp, err := d.call(ctx, http.MethodPost, d.APIBase+"/files?supportsAllDrives=true&fields=id", strings.NewReader(string(meta)), int64(len(meta)), map[string]string{"Content-Type": "application/json"})
		if err != nil {
			return "", err
		}
		defer resp.Body.Close()
		if resp.StatusCode != http.StatusOK {
			return "", driveErr(resp)
		}
		var created driveFile
		if err := json.NewDecoder(io.LimitReader(resp.Body, 1<<20)).Decode(&created); err != nil || created.ID == "" {
			return "", errors.New("resposta inválida do Google Drive")
		}
		id = created.ID
	}
	d.mu.Lock()
	d.rootID = id
	d.mu.Unlock()
	return id, nil
}

// Test confere o acesso e a permissão de criar a pasta dos backups.
func (d *Drive) Test(ctx context.Context) error {
	_, err := d.root(ctx)
	return err
}

func (d *Drive) find(ctx context.Context, root, appID, name string) ([]driveFile, error) {
	return d.search(ctx, fmt.Sprintf("'%s' in parents and trashed=false and appProperties has { key='%s' and value='%s' } and appProperties has { key='%s' and value='%s' }",
		esc(root), propApp, esc(appID), propName, esc(name)))
}

// Put envia o arquivo pelo envio retomável do Drive (uma só requisição em fluxo) e apaga cópias anteriores com o mesmo nome.
func (d *Drive) Put(ctx context.Context, appID, name string, size int64, r io.Reader) error {
	root, err := d.root(ctx)
	if err != nil {
		return err
	}
	if err := d.Delete(ctx, appID, name); err != nil {
		return err
	}
	meta, _ := json.Marshal(map[string]any{
		"name": appID + nameSep + name, "parents": []string{root},
		"appProperties": map[string]string{propApp: appID, propName: name},
	})
	resp, err := d.call(ctx, http.MethodPost, d.UploadBase+"/files?uploadType=resumable&supportsAllDrives=true&fields=id", strings.NewReader(string(meta)), int64(len(meta)), map[string]string{
		"Content-Type": "application/json; charset=UTF-8", "X-Upload-Content-Type": "application/gzip", "X-Upload-Content-Length": strconv.FormatInt(size, 10),
	})
	if err != nil {
		return err
	}
	loc := resp.Header.Get("Location")
	status := resp.StatusCode
	if status != http.StatusOK {
		err := driveErr(resp)
		resp.Body.Close()
		return err
	}
	resp.Body.Close()
	if loc == "" {
		return errors.New("o Google Drive não devolveu o endereço de envio")
	}
	up, err := d.call(ctx, http.MethodPut, loc, io.NopCloser(r), size, map[string]string{"Content-Type": "application/gzip"})
	if err != nil {
		return err
	}
	defer up.Body.Close()
	if up.StatusCode != http.StatusOK && up.StatusCode != http.StatusCreated {
		return driveErr(up)
	}
	return nil
}

func sizeOf(f driveFile) int64 {
	n, _ := strconv.ParseInt(f.Size, 10, 64)
	return n
}

// List devolve as cópias do app (ou de todos, com appID vazio), só as que o Averitor criou.
func (d *Drive) List(ctx context.Context, appID string) ([]Object, error) {
	root, err := d.root(ctx)
	if err != nil {
		return nil, err
	}
	q := fmt.Sprintf("'%s' in parents and trashed=false and mimeType!='%s'", esc(root), folderMIME)
	if appID != "" {
		q += fmt.Sprintf(" and appProperties has { key='%s' and value='%s' }", propApp, esc(appID))
	}
	files, err := d.search(ctx, q)
	if err != nil {
		return nil, err
	}
	out := make([]Object, 0, len(files))
	for _, f := range files {
		app, name := f.AppProperties[propApp], f.AppProperties[propName]
		if app == "" || name == "" {
			continue
		}
		out = append(out, Object{AppID: app, Name: name, Size: sizeOf(f)})
	}
	return out, nil
}

// Open abre o conteúdo da cópia.
func (d *Drive) Open(ctx context.Context, appID, name string) (io.ReadCloser, error) {
	root, err := d.root(ctx)
	if err != nil {
		return nil, err
	}
	files, err := d.find(ctx, root, appID, name)
	if err != nil {
		return nil, err
	}
	if len(files) == 0 {
		return nil, ErrNotFound
	}
	resp, err := d.call(ctx, http.MethodGet, d.APIBase+"/files/"+url.PathEscape(files[0].ID)+"?alt=media&supportsAllDrives=true", nil, 0, nil)
	if err != nil {
		return nil, err
	}
	if resp.StatusCode != http.StatusOK {
		defer resp.Body.Close()
		if resp.StatusCode == http.StatusNotFound {
			return nil, ErrNotFound
		}
		return nil, driveErr(resp)
	}
	return resp.Body, nil
}

// Delete apaga as cópias com esse nome.
func (d *Drive) Delete(ctx context.Context, appID, name string) error {
	root, err := d.root(ctx)
	if err != nil {
		return err
	}
	files, err := d.find(ctx, root, appID, name)
	if err != nil {
		return err
	}
	for _, f := range files {
		resp, err := d.call(ctx, http.MethodDelete, d.APIBase+"/files/"+url.PathEscape(f.ID)+"?supportsAllDrives=true", nil, 0, nil)
		if err != nil {
			return err
		}
		status := resp.StatusCode
		var derr error
		if status != http.StatusNoContent && status != http.StatusNotFound {
			derr = driveErr(resp)
		}
		resp.Body.Close()
		if derr != nil {
			return derr
		}
	}
	return nil
}
