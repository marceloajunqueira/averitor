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
	"log/slog"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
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
	propScope      = "averitorScope"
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
	folders map[string]string // appID -> pasta do app

	// base e scope fazem deste Drive uma subpasta do base (Scope): usa o token do base e guarda tudo na pasta do escopo.
	base       *Drive
	scope      string
	scopeLabel string

	// trashOnly: a conta não pode apagar em definitivo (num Drive compartilhado isso é do Gerenciador); as remoções vão direto à lixeira.
	trashOnly atomic.Bool
}

// NewDrive lê as credenciais (JSON) e devolve o destino; folderID é opcional.
func NewDrive(credentials, folderID string) (*Drive, error) {
	var c driveCreds
	if err := json.Unmarshal([]byte(credentials), &c); err != nil {
		return nil, fmt.Errorf("%w: falta entrar com o Google (ou colar o JSON de uma chave de conta de serviço)", ErrCredentials)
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
		return nil, fmt.Errorf("%w: falta entrar com o Google (ou usar a chave JSON de uma conta de serviço)", ErrCredentials)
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
	if d.base != nil {
		return d.base.accessToken(ctx)
	}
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
	Reason  string
}

func (e *apiError) Error() string {
	return fmt.Sprintf("Google Drive: %s (HTTP %d)", e.Message, e.Status)
}

func driveErr(resp *http.Response) error {
	raw, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	var body struct {
		Error struct {
			Message string `json:"message"`
			Errors  []struct {
				Reason string `json:"reason"`
			} `json:"errors"`
		} `json:"error"`
	}
	_ = json.Unmarshal(raw, &body)
	msg := body.Error.Message
	if msg == "" {
		msg = http.StatusText(resp.StatusCode)
	}
	ae := &apiError{Status: resp.StatusCode, Message: msg}
	if len(body.Error.Errors) > 0 {
		ae.Reason = body.Error.Errors[0].Reason
	}
	// conta de serviço não tem espaço próprio: o Google recusa arquivos num Meu Drive mesmo com a pasta compartilhada
	if resp.StatusCode == http.StatusForbidden && strings.Contains(strings.ToLower(msg), "service accounts do not have storage quota") {
		return fmt.Errorf("%w (%s)", ErrServiceAccountQuota, msg)
	}
	return ae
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
	Parents       []string          `json:"parents"`
	AppProperties map[string]string `json:"appProperties"`
}

func (d *Drive) search(ctx context.Context, query string) ([]driveFile, error) {
	var all []driveFile
	page := ""
	for {
		q := url.Values{
			"q": {query}, "pageSize": {"1000"}, "supportsAllDrives": {"true"}, "includeItemsFromAllDrives": {"true"},
			"fields": {"nextPageToken,files(id,name,size,mimeType,parents,appProperties)"},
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

type labelKey struct{}

// WithLabel informa o nome legível do app, usado ao criar a pasta dele no destino (a pasta é achada pelo id do app, então renomear o app não duplica).
func WithLabel(ctx context.Context, name string) context.Context {
	return context.WithValue(ctx, labelKey{}, strings.TrimSpace(name))
}

func labelOf(ctx context.Context, fallback string) string {
	if n, _ := ctx.Value(labelKey{}).(string); n != "" {
		return n
	}
	return fallback
}

// root devolve a pasta onde ficam as pastas dos apps: a indicada na conexão, usada como está, ou, sem ela, "Averitor backups" na raiz do Drive.
func (d *Drive) root(ctx context.Context) (string, error) {
	d.mu.Lock()
	cached := d.rootID
	d.mu.Unlock()
	if cached != "" {
		return cached, nil
	}
	if d.base != nil {
		id, err := d.scopeRoot(ctx)
		if err != nil {
			return "", err
		}
		d.mu.Lock()
		d.rootID = id
		d.mu.Unlock()
		return id, nil
	}
	id := d.FolderID
	if id != "" {
		var f driveFile
		if err := d.getJSON(ctx, "/files/"+url.PathEscape(id), url.Values{"fields": {"id,mimeType"}, "supportsAllDrives": {"true"}}, &f); err != nil {
			var ae *apiError
			if errors.As(err, &ae) && ae.Status == http.StatusNotFound {
				return "", fmt.Errorf("%w: não existe ou não está compartilhada com as credenciais", ErrFolder)
			}
			return "", err
		}
		if f.MimeType != folderMIME {
			return "", fmt.Errorf("%w: o identificador não é de uma pasta", ErrFolder)
		}
	} else {
		found, err := d.search(ctx, fmt.Sprintf("name='%s' and mimeType='%s' and 'root' in parents and trashed=false", RootFolderName, folderMIME))
		if err != nil {
			return "", err
		}
		if len(found) > 0 {
			id = found[0].ID
		} else if id, err = d.createFolder(ctx, RootFolderName, "root", nil); err != nil {
			return "", err
		}
	}
	d.mu.Lock()
	d.rootID = id
	d.mu.Unlock()
	return id, nil
}

// scopeRoot acha (ou cria) a pasta do escopo dentro da raiz do Drive base; achada pela chave, então renomear o rótulo não duplica.
func (d *Drive) scopeRoot(ctx context.Context) (string, error) {
	parent, err := d.base.root(ctx)
	if err != nil {
		return "", err
	}
	found, err := d.search(ctx, fmt.Sprintf("'%s' in parents and mimeType='%s' and trashed=false and appProperties has { key='%s' and value='%s' }", esc(parent), folderMIME, propScope, esc(d.scope)))
	if err != nil {
		return "", err
	}
	if len(found) > 0 {
		return found[0].ID, nil
	}
	return d.createFolder(ctx, firstNonEmpty(d.scopeLabel, d.scope), parent, map[string]string{propScope: d.scope})
}

// Scope devolve um destino que guarda tudo numa subpasta própria (um tenant, por exemplo), com o mesmo acesso.
func (d *Drive) Scope(key, label string) Store {
	return &Drive{
		creds: d.creds, FolderID: d.FolderID, HC: d.HC, TokenURL: d.TokenURL, APIBase: d.APIBase, UploadBase: d.UploadBase, Now: d.Now,
		base: d, scope: key, scopeLabel: label,
	}
}

func (d *Drive) createFolder(ctx context.Context, name, parent string, props map[string]string) (string, error) {
	m := map[string]any{"name": name, "mimeType": folderMIME, "parents": []string{parent}}
	if props != nil {
		m["appProperties"] = props
	}
	meta, _ := json.Marshal(m)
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
	return created.ID, nil
}

// appFolder devolve a pasta do app dentro da raiz; sem create, devolve "" se ela ainda não existe.
func (d *Drive) appFolder(ctx context.Context, appID string, create bool) (string, error) {
	d.mu.Lock()
	cached := d.folders[appID]
	d.mu.Unlock()
	if cached != "" {
		return cached, nil
	}
	root, err := d.root(ctx)
	if err != nil {
		return "", err
	}
	found, err := d.search(ctx, fmt.Sprintf("'%s' in parents and mimeType='%s' and trashed=false and appProperties has { key='%s' and value='%s' }", esc(root), folderMIME, propApp, esc(appID)))
	if err != nil {
		return "", err
	}
	id := ""
	switch {
	case len(found) > 0:
		id = found[0].ID
	case create:
		if id, err = d.createFolder(ctx, labelOf(ctx, appID), root, map[string]string{propApp: appID}); err != nil {
			return "", err
		}
	default:
		return "", nil
	}
	d.mu.Lock()
	if d.folders == nil {
		d.folders = map[string]string{}
	}
	d.folders[appID] = id
	d.mu.Unlock()
	return id, nil
}

// Test confere o acesso e a permissão de gravar: envia um arquivo minúsculo à pasta e o apaga. Só criar pasta não basta, porque uma
// conta de serviço cria pastas num Meu Drive mas não consegue guardar arquivos nele.
func (d *Drive) Test(ctx context.Context) error {
	root, err := d.root(ctx)
	if err != nil {
		return err
	}
	id, err := d.upload(ctx, root, ".averitor-teste", nil, 2, strings.NewReader("ok"))
	if err != nil {
		return err
	}
	return d.deleteFile(ctx, id)
}

func (d *Drive) find(ctx context.Context, folder, name string) ([]driveFile, error) {
	return d.search(ctx, fmt.Sprintf("'%s' in parents and trashed=false and appProperties has { key='%s' and value='%s' }", esc(folder), propName, esc(name)))
}

// upload envia o arquivo à pasta pelo envio retomável do Drive (uma só requisição em fluxo) e devolve o id criado.
func (d *Drive) upload(ctx context.Context, parent, name string, props map[string]string, size int64, r io.Reader) (string, error) {
	m := map[string]any{"name": name, "parents": []string{parent}}
	if props != nil {
		m["appProperties"] = props
	}
	meta, _ := json.Marshal(m)
	resp, err := d.call(ctx, http.MethodPost, d.UploadBase+"/files?uploadType=resumable&supportsAllDrives=true&fields=id", strings.NewReader(string(meta)), int64(len(meta)), map[string]string{
		"Content-Type": "application/json; charset=UTF-8", "X-Upload-Content-Type": "application/gzip", "X-Upload-Content-Length": strconv.FormatInt(size, 10),
	})
	if err != nil {
		return "", err
	}
	loc := resp.Header.Get("Location")
	if resp.StatusCode != http.StatusOK {
		err := driveErr(resp)
		resp.Body.Close()
		return "", err
	}
	resp.Body.Close()
	if loc == "" {
		return "", errors.New("o Google Drive não devolveu o endereço de envio")
	}
	up, err := d.call(ctx, http.MethodPut, loc, io.NopCloser(r), size, map[string]string{"Content-Type": "application/gzip"})
	if err != nil {
		return "", err
	}
	defer up.Body.Close()
	if up.StatusCode != http.StatusOK && up.StatusCode != http.StatusCreated {
		return "", driveErr(up)
	}
	var created driveFile
	_ = json.NewDecoder(io.LimitReader(up.Body, 1<<20)).Decode(&created)
	return created.ID, nil
}

// Put grava o backup na pasta do app (criada na primeira vez) e apaga cópias anteriores com o mesmo nome.
func (d *Drive) Put(ctx context.Context, appID, name string, size int64, r io.Reader) error {
	folder, err := d.appFolder(ctx, appID, true)
	if err != nil {
		return err
	}
	if err := d.deleteNamed(ctx, folder, name); err != nil {
		return err
	}
	_, err = d.upload(ctx, folder, name, map[string]string{propApp: appID, propName: name}, size, r)
	return err
}

func sizeOf(f driveFile) int64 {
	n, _ := strconv.ParseInt(f.Size, 10, 64)
	return n
}

func legacyParts(fileName string) (appID, name string, ok bool) {
	left, right, found := strings.Cut(fileName, nameSep)
	if !found || left == "" || right == "" {
		return "", "", false
	}
	return left, right, true
}

func fileParts(f driveFile) (appID, name string, ok bool) {
	appID = f.AppProperties[propApp]
	name = f.AppProperties[propName]
	if appID != "" && name != "" {
		return appID, name, true
	}
	return legacyParts(f.Name)
}

const folderBatch = 20

// List devolve as cópias do app (ou de todos, com appID vazio), só as que o Averitor criou.
func (d *Drive) List(ctx context.Context, appID string) ([]Object, error) {
	owner := map[string]string{} // pasta -> app
	root, err := d.root(ctx)
	if err != nil {
		return nil, err
	}
	if appID != "" {
		f, err := d.appFolder(ctx, appID, false)
		if err != nil {
			return nil, err
		}
		if f != "" {
			owner[f] = appID
		}
	} else {
		dirs, err := d.search(ctx, fmt.Sprintf("'%s' in parents and mimeType='%s' and trashed=false", esc(root), folderMIME))
		if err != nil {
			return nil, err
		}
		for _, f := range dirs {
			if app := f.AppProperties[propApp]; app != "" {
				owner[f.ID] = app
			}
		}
	}
	ids := make([]string, 0, len(owner))
	for id := range owner {
		ids = append(ids, id)
	}
	out := []Object{}
	seen := map[string]bool{}
	appendObj := func(app, name string, size int64) {
		if app == "" || name == "" || (appID != "" && app != appID) {
			return
		}
		k := app + "\x00" + name
		if seen[k] {
			return
		}
		seen[k] = true
		out = append(out, Object{AppID: app, Name: name, Size: size})
	}
	for i := 0; i < len(ids); i += folderBatch {
		end := min(i+folderBatch, len(ids))
		parents := make([]string, 0, end-i)
		for _, id := range ids[i:end] {
			parents = append(parents, fmt.Sprintf("'%s' in parents", esc(id)))
		}
		files, err := d.search(ctx, fmt.Sprintf("(%s) and trashed=false and mimeType!='%s'", strings.Join(parents, " or "), folderMIME))
		if err != nil {
			return nil, err
		}
		for _, f := range files {
			app, name, ok := fileParts(f)
			if !ok {
				parent := ""
				if len(f.Parents) > 0 {
					parent = f.Parents[0]
				}
				if own := owner[parent]; own != "" {
					appendObj(own, f.Name, sizeOf(f))
				}
				continue
			}
			appendObj(app, name, sizeOf(f))
		}
	}
	legacy, err := d.search(ctx, fmt.Sprintf("'%s' in parents and trashed=false and mimeType!='%s'", esc(root), folderMIME))
	if err != nil {
		return nil, err
	}
	for _, f := range legacy {
		app, name, ok := fileParts(f)
		if !ok {
			continue
		}
		appendObj(app, name, sizeOf(f))
	}
	return out, nil
}

// Open abre o conteúdo da cópia.
func (d *Drive) Open(ctx context.Context, appID, name string) (io.ReadCloser, error) {
	folder, err := d.appFolder(ctx, appID, false)
	if err != nil {
		return nil, err
	}
	if folder != "" {
		files, err := d.find(ctx, folder, name)
		if err != nil {
			return nil, err
		}
		if len(files) > 0 {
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
	}
	root, err := d.root(ctx)
	if err != nil {
		return nil, err
	}
	files, err := d.search(ctx, fmt.Sprintf("'%s' in parents and trashed=false and name='%s'", esc(root), esc(appID+nameSep+name)))
	if err != nil {
		return nil, err
	}
	if len(files) == 0 {
		files, err = d.search(ctx, fmt.Sprintf("'%s' in parents and trashed=false and appProperties has { key='%s' and value='%s' } and appProperties has { key='%s' and value='%s' }", esc(root), propApp, esc(appID), propName, esc(name)))
		if err != nil {
			return nil, err
		}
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
	// a listagem enxerga todas as pastas do app (pode haver mais de uma) e arquivos sem appProperties: a remoção tem que olhar o mesmo
	root, err := d.root(ctx)
	if err != nil {
		return err
	}
	folders, err := d.search(ctx, fmt.Sprintf("'%s' in parents and mimeType='%s' and trashed=false and appProperties has { key='%s' and value='%s' }", esc(root), folderMIME, propApp, esc(appID)))
	if err != nil {
		return err
	}
	found := false
	deleted := 0
	log := slog.Default().With("app", appID, "arquivo", name)
	for _, fo := range folders {
		files, err := d.find(ctx, fo.ID, name)
		if err != nil {
			return err
		}
		if len(files) == 0 { // cópia sem appProperties: só o nome identifica
			if files, err = d.search(ctx, fmt.Sprintf("'%s' in parents and trashed=false and name='%s'", esc(fo.ID), esc(name))); err != nil {
				return err
			}
		}
		log.Info("Drive: remoção em pasta do app", "pasta", fo.ID, "pastas_do_app", len(folders), "arquivos", len(files))
		for _, f := range files {
			if err := d.deleteFile(ctx, f.ID); err != nil {
				log.Error("Drive: remoção falhou", "id", f.ID, "err", err)
				return err
			}
			found = true
			deleted++
		}
	}
	if found {
		log.Info("Drive: removido no layout atual", "removidos", deleted)
		return nil // achou no layout atual: a busca pelo formato legado (na raiz) só custa chamadas à API
	}
	legacy, err := d.search(ctx, fmt.Sprintf("'%s' in parents and trashed=false and name='%s'", esc(root), esc(appID+nameSep+name)))
	if err != nil {
		return err
	}
	for _, f := range legacy {
		if err := d.deleteFile(ctx, f.ID); err != nil {
			log.Error("Drive: remoção do legado falhou", "id", f.ID, "err", err)
			return err
		}
		deleted++
	}
	props, err := d.search(ctx, fmt.Sprintf("'%s' in parents and trashed=false and appProperties has { key='%s' and value='%s' } and appProperties has { key='%s' and value='%s' }", esc(root), propApp, esc(appID), propName, esc(name)))
	if err != nil {
		return err
	}
	for _, f := range props {
		if err := d.deleteFile(ctx, f.ID); err != nil {
			log.Error("Drive: remoção por propriedades falhou", "id", f.ID, "err", err)
			return err
		}
		deleted++
	}
	if deleted == 0 {
		log.Warn("Drive: nenhuma cópia encontrada para remover", "pastas_do_app", len(folders), "legado_na_raiz", len(legacy), "por_propriedades", len(props))
	}
	return nil
}

func (d *Drive) deleteNamed(ctx context.Context, folder, name string) error {
	files, err := d.find(ctx, folder, name)
	if err != nil {
		return err
	}
	for _, f := range files {
		if err := d.deleteFile(ctx, f.ID); err != nil {
			return err
		}
	}
	return nil
}

// top devolve o Drive de nível mais alto (o dono das credenciais) de uma cadeia de escopos.
func (d *Drive) top() *Drive {
	for d.base != nil {
		d = d.base
	}
	return d
}

// patch atualiza metadados de um arquivo ou pasta (nome e pais).
func (d *Drive) patch(ctx context.Context, id string, q url.Values, body map[string]any) error {
	q.Set("supportsAllDrives", "true")
	q.Set("fields", "id")
	meta, _ := json.Marshal(body)
	resp, err := d.call(ctx, http.MethodPatch, d.APIBase+"/files/"+url.PathEscape(id)+"?"+q.Encode(), strings.NewReader(string(meta)), int64(len(meta)),
		map[string]string{"Content-Type": "application/json"})
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return driveErr(resp)
	}
	return nil
}

// MoveApp move a pasta do app da raiz deste destino para a raiz de dst (outro destino do mesmo Drive e das mesmas credenciais), sem copiar
// dados: só troca o pai da pasta. Devolve false, sem alterar nada, quando não há pasta do app aqui, quando dst não é do mesmo Drive ou quando
// dst já tem uma pasta do app (quem chama junta os arquivos pelo fluxo, para não deixar duas pastas do mesmo app).
func (d *Drive) MoveApp(ctx context.Context, dst Store, appID string) (bool, error) {
	to, ok := dst.(*Drive)
	if !ok || to.top() != d.top() {
		return false, nil
	}
	src, err := d.appFolder(ctx, appID, false)
	if err != nil || src == "" {
		return false, err
	}
	if existing, err := to.appFolder(ctx, appID, false); err != nil || existing != "" {
		return false, err
	}
	from, err := d.root(ctx)
	if err != nil {
		return false, err
	}
	target, err := to.root(ctx)
	if err != nil {
		return false, err
	}
	if from == target {
		return false, nil
	}
	if err := d.patch(ctx, src, url.Values{"addParents": {target}, "removeParents": {from}}, map[string]any{}); err != nil {
		return false, err
	}
	d.mu.Lock()
	delete(d.folders, appID)
	d.mu.Unlock()
	return true, nil
}

// RenameScope troca o nome da pasta deste escopo (a do tenant, por exemplo), achada pela chave estável. Sem pasta ainda, não faz nada.
func (d *Drive) RenameScope(ctx context.Context, label string) error {
	if d.base == nil || strings.TrimSpace(label) == "" {
		return nil
	}
	parent, err := d.base.root(ctx)
	if err != nil {
		return err
	}
	found, err := d.search(ctx, fmt.Sprintf("'%s' in parents and mimeType='%s' and trashed=false and appProperties has { key='%s' and value='%s' }", esc(parent), folderMIME, propScope, esc(d.scope)))
	if err != nil || len(found) == 0 {
		return err
	}
	if found[0].Name == label {
		return nil
	}
	d.scopeLabel = label
	return d.patch(ctx, found[0].ID, url.Values{}, map[string]any{"name": label})
}

func (d *Drive) deleteFile(ctx context.Context, id string) error {
	top := d.top()
	if top.trashOnly.Load() {
		if err := d.patch(ctx, id, url.Values{}, map[string]any{"trashed": true}); err != nil {
			var ae *apiError
			if errors.As(err, &ae) && ae.Status == http.StatusNotFound {
				return nil // já não existe
			}
			return fmt.Errorf("mandar o arquivo %s para a lixeira: %w", id, err)
		}
		return nil
	}
	resp, err := d.call(ctx, http.MethodDelete, d.APIBase+"/files/"+url.PathEscape(id)+"?supportsAllDrives=true", nil, 0, nil)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode == http.StatusNoContent {
		return nil
	}
	denied := driveErr(resp)
	if resp.StatusCode != http.StatusNotFound && resp.StatusCode != http.StatusForbidden {
		return denied
	}
	// o Drive responde 404 também quando a conta não pode apagar um arquivo que ela enxerga: confere se ele existe de fato
	var meta struct {
		Name         string `json:"name"`
		Trashed      bool   `json:"trashed"`
		OwnedByMe    bool   `json:"ownedByMe"`
		DriveID      string `json:"driveId"`
		Capabilities struct {
			CanDelete bool `json:"canDelete"`
			CanTrash  bool `json:"canTrash"`
		} `json:"capabilities"`
	}
	q := url.Values{"supportsAllDrives": {"true"}, "fields": {"name,trashed,ownedByMe,driveId,capabilities(canDelete,canTrash)"}}
	if gerr := d.getJSON(ctx, "/files/"+url.PathEscape(id), q, &meta); gerr != nil {
		var ae *apiError
		if errors.As(gerr, &ae) && ae.Status == http.StatusNotFound {
			return nil // o arquivo não existe mais
		}
		return fmt.Errorf("%w; conferir o arquivo: %v", denied, gerr)
	}
	slog.Default().Warn("Drive: a conta não conseguiu apagar o arquivo", "id", id, "resposta", denied.Error(), "dono_é_o_averitor", meta.OwnedByMe,
		"drive_compartilhado", meta.DriveID != "", "pode_apagar", meta.Capabilities.CanDelete, "pode_lixeira", meta.Capabilities.CanTrash, "na_lixeira", meta.Trashed)
	if meta.Trashed {
		return nil
	}
	if !meta.Capabilities.CanDelete && meta.Capabilities.CanTrash {
		top.trashOnly.Store(true)
		slog.Default().Warn("Drive: a conta não pode apagar em definitivo; as próximas remoções vão para a lixeira (o espaço só volta quando ela for esvaziada por um Gerenciador do Drive compartilhado)")
	}
	if terr := d.patch(ctx, id, url.Values{}, map[string]any{"trashed": true}); terr != nil {
		return fmt.Errorf("sem permissão para apagar ou mandar para a lixeira o arquivo %s (a conta do Drive precisa ser dona do arquivo ou ter acesso de gerenciador de conteúdo): %w", id, denied)
	}
	return nil
}
