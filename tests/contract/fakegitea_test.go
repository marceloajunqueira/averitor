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

// fakeGitea é um Gitea mínimo em memória, com contadores de criação e injeção de falhas.
type fakeGitea struct {
	mu       sync.Mutex
	token    string
	orgs     map[string]bool
	teams    map[string][]map[string]any // org -> equipes
	members  map[string]map[string]bool  // teamID -> logins
	users    []map[string]string
	repos    map[string]map[string]any // "org/name"
	files    map[string][]string       // "org/name" -> caminhos
	keys     map[string][]map[string]any
	hooks    map[string][]map[string]any
	creates  map[string]int
	failOnce map[string]bool // "METHOD /caminho-prefixo" -> responde 500 uma vez
	nextID   int
	evil     bool // o arquivo do snapshot traz um caminho fora do destino
}

func newFakeGitea(token string) (*fakeGitea, *httptest.Server) {
	f := &fakeGitea{
		token: token, orgs: map[string]bool{}, teams: map[string][]map[string]any{}, members: map[string]map[string]bool{},
		repos: map[string]map[string]any{}, files: map[string][]string{}, keys: map[string][]map[string]any{},
		hooks: map[string][]map[string]any{}, creates: map[string]int{}, failOnce: map[string]bool{}, nextID: 100,
	}
	srv := httptest.NewServer(f)
	return f, srv
}

func (f *fakeGitea) id() int { f.nextID++; return f.nextID }

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

func (f *fakeGitea) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if r.Header.Get("Authorization") != "token "+f.token {
		writeJSON(w, 401, map[string]string{"message": "bad token"})
		return
	}
	for k := range f.failOnce {
		if strings.HasPrefix(r.Method+" "+r.URL.Path, k) {
			delete(f.failOnce, k)
			writeJSON(w, 500, map[string]string{"message": "boom"})
			return
		}
	}
	var body map[string]any
	if r.Body != nil {
		_ = json.NewDecoder(r.Body).Decode(&body)
	}
	p := strings.TrimPrefix(r.URL.Path, "/api/v1")
	seg := strings.Split(strings.Trim(p, "/"), "/")
	switch {
	case p == "/user" || p == "/projects-nope":
		writeJSON(w, 200, map[string]string{"login": "averitor"})
	case r.Method == "POST" && p == "/orgs":
		f.creates["org"]++
		f.orgs[body["username"].(string)] = true
		writeJSON(w, 201, body)
	case len(seg) == 2 && seg[0] == "orgs" && r.Method == "GET":
		if f.orgs[seg[1]] {
			writeJSON(w, 200, map[string]string{"username": seg[1]})
		} else {
			writeJSON(w, 404, map[string]string{})
		}
	case len(seg) == 4 && seg[0] == "orgs" && seg[2] == "teams" && seg[3] == "search":
		writeJSON(w, 200, map[string]any{"data": f.teams[seg[1]]})
	case len(seg) == 3 && seg[0] == "orgs" && seg[2] == "teams" && r.Method == "POST":
		f.creates["team"]++
		t := map[string]any{"id": f.id(), "name": body["name"]}
		f.teams[seg[1]] = append(f.teams[seg[1]], t)
		writeJSON(w, 201, t)
	case len(seg) == 3 && seg[0] == "orgs" && seg[2] == "repos" && r.Method == "POST":
		f.creates["repo"]++
		name := body["name"].(string)
		f.repos[seg[1]+"/"+name] = map[string]any{
			"name": name, "owner": map[string]string{"login": seg[1]}, "empty": true, "default_branch": "main", "private": body["private"],
			"ssh_url": fmt.Sprintf("ssh://git@gitea.test/%s/%s.git", seg[1], name), "html_url": fmt.Sprintf("https://gitea.test/%s/%s", seg[1], name),
		}
		writeJSON(w, 201, f.repos[seg[1]+"/"+name])
	case len(seg) >= 3 && seg[0] == "repos":
		f.repoRoutes(w, r, seg, body)
	case len(seg) >= 2 && seg[0] == "teams":
		f.teamRoutes(w, r, seg)
	case p == "/users/search":
		q := strings.ToLower(r.URL.Query().Get("q"))
		var out []map[string]string
		for _, u := range f.users {
			if strings.Contains(strings.ToLower(u["email"]), q) {
				out = append(out, u)
			}
		}
		writeJSON(w, 200, map[string]any{"data": out})
	default:
		writeJSON(w, 404, map[string]string{"message": "rota não simulada: " + r.Method + " " + p})
	}
}

func (f *fakeGitea) teamRoutes(w http.ResponseWriter, r *http.Request, seg []string) {
	id := seg[1]
	if f.members[id] == nil {
		f.members[id] = map[string]bool{}
	}
	switch {
	case len(seg) == 3 && seg[2] == "members":
		var out []map[string]string
		for l := range f.members[id] {
			out = append(out, map[string]string{"login": l})
		}
		writeJSON(w, 200, out)
	case len(seg) == 4 && seg[2] == "members" && r.Method == "PUT":
		f.members[id][seg[3]] = true
		w.WriteHeader(204)
	case len(seg) == 4 && seg[2] == "members" && r.Method == "DELETE":
		delete(f.members[id], seg[3])
		w.WriteHeader(204)
	default:
		writeJSON(w, 404, map[string]string{})
	}
}

func (f *fakeGitea) repoRoutes(w http.ResponseWriter, r *http.Request, seg []string, body map[string]any) {
	key := seg[1] + "/" + seg[2]
	repo, ok := f.repos[key]
	if !ok {
		writeJSON(w, 404, map[string]string{})
		return
	}
	rest := strings.Join(seg[3:], "/")
	switch {
	case rest == "" && r.Method == "GET":
		writeJSON(w, 200, repo)
	case rest == "transfer" && r.Method == "POST":
		f.creates["transfer"]++
		newOwner := body["new_owner"].(string)
		repo["owner"] = map[string]string{"login": newOwner}
		repo["ssh_url"] = fmt.Sprintf("ssh://git@gitea.test/%s/%s.git", newOwner, seg[2])
		delete(f.repos, key)
		f.repos[newOwner+"/"+seg[2]] = repo
		writeJSON(w, 202, map[string]any{})
	case rest == "" && r.Method == "DELETE":
		delete(f.repos, key)
		w.WriteHeader(204)
	case rest == "contents" && r.Method == "POST":
		f.creates["seed"]++
		for _, fl := range body["files"].([]any) {
			f.files[key] = append(f.files[key], fl.(map[string]any)["path"].(string))
		}
		repo["empty"] = false
		writeJSON(w, 201, map[string]any{})
	case rest == "keys" && r.Method == "GET":
		writeJSON(w, 200, f.keys[key])
	case rest == "keys" && r.Method == "POST":
		f.creates["key"]++
		k := map[string]any{"id": f.id(), "title": body["title"], "key": body["key"], "read_only": body["read_only"]}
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
		h := map[string]any{"id": f.id(), "config": body["config"], "events": body["events"], "authorization_header": body["authorization_header"]}
		f.hooks[key] = append(f.hooks[key], h)
		writeJSON(w, 201, h)
	case strings.HasPrefix(rest, "hooks/") && r.Method == "PATCH":
		for _, h := range f.hooks[key] {
			if fmt.Sprint(h["id"]) == seg[4] {
				h["config"], h["authorization_header"] = body["config"], body["authorization_header"]
			}
		}
		writeJSON(w, 200, map[string]any{})
	case strings.HasPrefix(rest, "archive/"):
		var buf bytes.Buffer
		gz := gzip.NewWriter(&buf)
		tw := tar.NewWriter(gz)
		entries := [][2]string{{seg[2] + "/app.py", "print('oi')\n"}, {seg[2] + "/sub/.env", "TOKEN=abc\n"}}
		if f.evil {
			entries = append(entries, [2]string{seg[2] + "/../../fora2", "nao deve sair"})
		}
		for _, e := range entries {
			_ = tw.WriteHeader(&tar.Header{Name: e[0], Mode: 0o644, Size: int64(len(e[1])), Typeflag: tar.TypeReg})
			_, _ = tw.Write([]byte(e[1]))
		}
		_ = tw.Close()
		_ = gz.Close()
		w.Header().Set("Content-Type", "application/gzip")
		_, _ = w.Write(buf.Bytes())
	default:
		writeJSON(w, 404, map[string]string{})
	}
}
