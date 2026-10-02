package contract

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
)

// fakeGitHub simula a API REST do GitHub para uma organização, com contadores e injeção de falhas.
type fakeGitHub struct {
	mu       sync.Mutex
	token    string
	repos    map[string]bool
	commits  map[string]int
	files    map[string][]string
	keys     map[string][]map[string]any
	hooks    map[string][]map[string]any
	creates  map[string]int
	failOnce map[string]bool
	nextID   int
}

func newFakeGitHub(token string) (*fakeGitHub, *httptest.Server) {
	f := &fakeGitHub{token: token, repos: map[string]bool{}, commits: map[string]int{}, files: map[string][]string{},
		keys: map[string][]map[string]any{}, hooks: map[string][]map[string]any{}, creates: map[string]int{}, failOnce: map[string]bool{}, nextID: 500}
	return f, httptest.NewServer(f)
}

func (f *fakeGitHub) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if strings.HasPrefix(r.URL.Path, "/codeload/") { // endereço assinado: não pede Authorization
		var buf bytes.Buffer
		gz := gzip.NewWriter(&buf)
		tw := tar.NewWriter(gz)
		_ = tw.WriteHeader(&tar.Header{Name: "acme-app-abc123/app.py", Mode: 0o644, Size: 6, Typeflag: tar.TypeReg})
		_, _ = tw.Write([]byte("x = 1\n"))
		_ = tw.Close()
		_ = gz.Close()
		_, _ = w.Write(buf.Bytes())
		return
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	if r.Header.Get("Authorization") != "Bearer "+f.token {
		writeJSON(w, 401, map[string]string{"message": "Bad credentials"})
		return
	}
	for k := range f.failOnce {
		if strings.HasPrefix(r.Method+" "+r.URL.Path, k) {
			delete(f.failOnce, k)
			writeJSON(w, 502, map[string]string{})
			return
		}
	}
	var body map[string]any
	_ = json.NewDecoder(r.Body).Decode(&body)
	seg := strings.Split(strings.Trim(r.URL.Path, "/"), "/")
	switch {
	case r.URL.Path == "/user":
		writeJSON(w, 200, map[string]string{"login": "craftero-bot"})
	case len(seg) == 3 && seg[0] == "orgs" && seg[2] == "repos" && r.Method == "POST":
		f.creates["repo"]++
		name := body["name"].(string)
		f.repos["acme/"+name] = true
		writeJSON(w, 201, f.repoJSON("acme", name))
	case len(seg) == 3 && seg[0] == "repos" && r.Method == "GET":
		if f.repos[seg[1]+"/"+seg[2]] {
			writeJSON(w, 200, f.repoJSON(seg[1], seg[2]))
		} else {
			writeJSON(w, 404, map[string]string{})
		}
	case len(seg) >= 3 && seg[0] == "repos":
		f.repoRoutes(w, r, seg, body)
	default:
		writeJSON(w, 404, map[string]string{"message": "rota não simulada: " + r.Method + " " + r.URL.Path})
	}
}

func (f *fakeGitHub) repoJSON(owner, name string) map[string]any {
	return map[string]any{"name": name, "owner": map[string]string{"login": owner}, "default_branch": "main",
		"ssh_url": fmt.Sprintf("git@github.com:%s/%s.git", owner, name), "html_url": fmt.Sprintf("https://github.com/%s/%s", owner, name)}
}

func (f *fakeGitHub) repoRoutes(w http.ResponseWriter, r *http.Request, seg []string, body map[string]any) {
	key := seg[1] + "/" + seg[2]
	if !f.repos[key] {
		writeJSON(w, 404, map[string]string{})
		return
	}
	rest := strings.Join(seg[3:], "/")
	switch {
	case rest == "commits":
		if f.commits[key] == 0 {
			writeJSON(w, 409, map[string]string{"message": "Git Repository is empty."})
		} else {
			writeJSON(w, 200, []map[string]string{{"sha": "abc"}})
		}
	case strings.HasPrefix(rest, "contents/") && r.Method == "PUT":
		f.creates["seed"]++
		f.commits[key]++
		f.files[key] = append(f.files[key], strings.TrimPrefix(rest, "contents/"))
		writeJSON(w, 201, map[string]any{})
	case rest == "keys" && r.Method == "GET":
		writeJSON(w, 200, f.keys[key])
	case rest == "keys" && r.Method == "POST":
		f.creates["key"]++
		f.nextID++
		k := map[string]any{"id": f.nextID, "title": body["title"], "key": body["key"], "read_only": body["read_only"]}
		f.keys[key] = append(f.keys[key], k)
		writeJSON(w, 201, k)
	case strings.HasPrefix(rest, "keys/") && r.Method == "DELETE":
		var kept []map[string]any
		for _, k := range f.keys[key] {
			if fmt.Sprint(k["id"]) != seg[4] {
				kept = append(kept, k)
			}
		}
		f.keys[key] = kept
		w.WriteHeader(204)
	case rest == "hooks" && r.Method == "GET":
		writeJSON(w, 200, f.hooks[key])
	case rest == "hooks" && r.Method == "POST":
		f.creates["hook"]++
		f.nextID++
		h := map[string]any{"id": f.nextID, "config": body["config"], "events": body["events"]}
		f.hooks[key] = append(f.hooks[key], h)
		writeJSON(w, 201, h)
	case strings.HasPrefix(rest, "hooks/") && r.Method == "PATCH":
		for _, h := range f.hooks[key] {
			if fmt.Sprint(h["id"]) == seg[4] {
				h["config"] = body["config"]
			}
		}
		writeJSON(w, 200, map[string]any{})
	case strings.HasPrefix(rest, "tarball/"):
		http.Redirect(w, r, "/codeload/"+seg[2]+".tar.gz", http.StatusFound) // o GitHub redireciona para um endereço assinado
	case rest == "" && r.Method == "DELETE":
		delete(f.repos, key)
		w.WriteHeader(204)
	default:
		writeJSON(w, 404, map[string]string{})
	}
}
