// Package pushes registra cada push ao repositório de um app (quem enviou, ramo, commit) e liga o envio à publicação
// que ele disparou (spec 002).
package pushes

import (
	"encoding/json"
	"fmt"
	"strings"
)

// Push é o que interessa de um aviso de push do GitHub ou do Gitea.
type Push struct {
	Ref         string
	Branch      string // vazio para tags
	Pusher      string // login da conta que fez o envio, conforme o provedor
	PusherEmail string
	Commits     int
	HeadSHA     string
	HeadMessage string // só a primeira linha
	AuthorName  string // do último commit (informativo: quem envia pode alterá-lo)
	AuthorEmail string
	Forced      bool
	Deleted     bool
}

type commit struct {
	ID      string `json:"id"`
	Message string `json:"message"`
	Author  struct {
		Name     string `json:"name"`
		Email    string `json:"email"`
		Username string `json:"username"`
	} `json:"author"`
}

// ParsePush lê o corpo do aviso. provider é "github" ou "gitea".
func ParsePush(provider string, body []byte) (*Push, error) {
	var in struct {
		Ref          string   `json:"ref"`
		After        string   `json:"after"`
		Forced       bool     `json:"forced"`
		Deleted      bool     `json:"deleted"`
		TotalCommits int      `json:"total_commits"`
		Commits      []commit `json:"commits"`
		HeadCommit   *commit  `json:"head_commit"`
		Pusher       struct {
			Name     string `json:"name"`
			Login    string `json:"login"`
			Username string `json:"username"`
			Email    string `json:"email"`
		} `json:"pusher"`
		Sender struct {
			Login    string `json:"login"`
			Username string `json:"username"`
		} `json:"sender"`
	}
	if err := json.Unmarshal(body, &in); err != nil {
		return nil, fmt.Errorf("aviso de push inválido: %w", err)
	}
	if in.Ref == "" {
		return nil, fmt.Errorf("aviso de push sem ref")
	}
	p := &Push{Ref: in.Ref, Forced: in.Forced, Deleted: in.Deleted, Commits: len(in.Commits), PusherEmail: in.Pusher.Email}
	if in.TotalCommits > p.Commits {
		p.Commits = in.TotalCommits
	}
	if b, ok := strings.CutPrefix(in.Ref, "refs/heads/"); ok {
		p.Branch = b
	}
	// o remetente é o campo mais confiável nos dois provedores; os demais são reservas
	for _, v := range []string{in.Sender.Login, in.Sender.Username, in.Pusher.Login, in.Pusher.Username, in.Pusher.Name} {
		if v != "" {
			p.Pusher = v
			break
		}
	}
	head := in.HeadCommit
	if head == nil && len(in.Commits) > 0 {
		head = &in.Commits[len(in.Commits)-1]
	}
	if head != nil {
		p.HeadSHA = head.ID
		p.HeadMessage = firstLine(head.Message, 200)
		p.AuthorName, p.AuthorEmail = head.Author.Name, head.Author.Email
	}
	if p.HeadSHA == "" {
		p.HeadSHA = in.After
	}
	return p, nil
}

func firstLine(s string, n int) string {
	if i := strings.IndexByte(s, '\n'); i >= 0 {
		s = s[:i]
	}
	s = strings.TrimSpace(s)
	r := []rune(s)
	if len(r) > n {
		return string(r[:n])
	}
	return s
}
