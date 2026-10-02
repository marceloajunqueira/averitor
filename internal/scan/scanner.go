// Package scan detecta segredos expostos nos repositórios dos apps. A detecção usa as regras do gitleaks e roda
// em um subcomando de vida curta (`craftero scan`), com teto de memória, para não pesar no processo principal.
package scan

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"sort"

	"github.com/zricethezav/gitleaks/v8/detect"
	"github.com/zricethezav/gitleaks/v8/sources"
)

// Finding é um achado sem o valor do segredo: só a regra, o arquivo e a linha.
type Finding struct {
	RuleID      string `json:"ruleId"`
	Description string `json:"description"`
	File        string `json:"file"`
	Line        int    `json:"line"`
}

// MaxFileBytes é o maior arquivo analisado.
const MaxFileBytes = 5_000_000

// ScanDir analisa os arquivos de dir com as regras padrão do gitleaks. O valor do segredo nunca sai desta função.
func ScanDir(ctx context.Context, dir string) ([]Finding, error) {
	d, err := detect.NewDetectorDefaultConfig()
	if err != nil {
		return nil, err
	}
	d.Redact = 100
	found, err := d.DetectSource(ctx, &sources.Files{Config: &d.Config, MaxFileSize: MaxFileBytes, Path: dir, Sema: d.Sema})
	if err != nil {
		return nil, err
	}
	out := make([]Finding, 0, len(found))
	for _, f := range found {
		out = append(out, Finding{RuleID: f.RuleID, Description: f.Description, File: relativize(dir, f.File), Line: f.StartLine})
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].File != out[j].File {
			return out[i].File < out[j].File
		}
		return out[i].Line < out[j].Line
	})
	return out, nil
}

func relativize(dir, file string) string {
	if len(file) > len(dir) && file[:len(dir)] == dir {
		file = file[len(dir):]
	}
	for len(file) > 0 && file[0] == '/' {
		file = file[1:]
	}
	return file
}

// RunCLI é o subcomando `craftero scan <diretório>`: imprime os achados (sem segredos) em JSON.
func RunCLI(ctx context.Context, args []string, stdout io.Writer) error {
	if len(args) != 1 {
		return fmt.Errorf("uso: craftero scan <diretório>")
	}
	findings, err := ScanDir(ctx, args[0])
	if err != nil {
		return err
	}
	return json.NewEncoder(stdout).Encode(findings)
}
