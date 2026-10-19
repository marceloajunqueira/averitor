package workspaces

import (
	"fmt"
	"strings"
	"testing"
)

func TestParseNameStatus(t *testing.T) {
	got := parseNameStatus("A\x00novo.txt\x00M\x00src/a b.go\x00D\x00velho.md\x00")
	want := []FileChange{
		{Path: "novo.txt", Status: "added"},
		{Path: "src/a b.go", Status: "modified"},
		{Path: "velho.md", Status: "deleted"},
	}
	if fmt.Sprint(got) != fmt.Sprint(want) {
		t.Fatalf("parseNameStatus = %v, esperado %v", got, want)
	}
	if len(parseNameStatus("")) != 0 {
		t.Fatal("saída vazia deveria dar lista vazia")
	}
}

func TestCommitMessage(t *testing.T) {
	changes := []FileChange{{Path: "a.txt", Status: "added"}, {Path: "b.txt", Status: "modified"}, {Path: "c.txt", Status: "deleted"}}
	subject, body := commitMessage("pt-BR", changes)
	if subject != "Alterações feitas no Averitor: 3 arquivo(s) (novos: 1, alterados: 1, removidos: 1)" {
		t.Fatalf("assunto = %q", subject)
	}
	if body != "A a.txt\nM b.txt\nD c.txt" {
		t.Fatalf("corpo = %q", body)
	}
	if subject, _ := commitMessage("en-US", changes); !strings.HasPrefix(subject, "Changes made in Averitor: 3 file(s) (added: 1") {
		t.Fatalf("assunto em inglês = %q", subject)
	}
}

func TestCommitMessageLimitsFileList(t *testing.T) {
	var changes []FileChange
	for i := 0; i < maxCommitFiles+5; i++ {
		changes = append(changes, FileChange{Path: fmt.Sprintf("f%d.txt", i), Status: "modified"})
	}
	subject, body := commitMessage("pt-BR", changes)
	if !strings.Contains(subject, fmt.Sprintf("%d arquivo(s)", maxCommitFiles+5)) {
		t.Fatalf("o assunto deve contar todos os arquivos: %q", subject)
	}
	lines := strings.Split(body, "\n")
	if len(lines) != maxCommitFiles+1 || lines[len(lines)-1] != "… e mais 5 arquivo(s)" {
		t.Fatalf("corpo com %d linhas, última %q", len(lines), lines[len(lines)-1])
	}
}
