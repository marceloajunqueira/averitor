// Package i18n traduz os textos gerados no servidor (mensagem de commit e instruções adicionais à IA). A interface do
// navegador tem os seus próprios catálogos em web/src/i18n; a API só emite códigos de erro.
package i18n

import (
	"embed"
	"encoding/json"
	"fmt"
	"sort"
	"strings"
)

// Idiomas entregues; pt-BR é o padrão e a base completa.
const (
	PTBR    = "pt-BR"
	ENUS    = "en-US"
	Default = PTBR
)

//go:embed catalogs/*.json
var catalogFS embed.FS

var catalogs = mustLoad()

func mustLoad() map[string]map[string]string {
	out := map[string]map[string]string{}
	for _, lang := range Languages() {
		raw, err := catalogFS.ReadFile("catalogs/" + lang + ".json")
		if err != nil {
			panic(fmt.Sprintf("i18n: catálogo %s: %v", lang, err))
		}
		var c map[string]string
		if err := json.Unmarshal(raw, &c); err != nil {
			panic(fmt.Sprintf("i18n: catálogo %s inválido: %v", lang, err))
		}
		out[lang] = c
	}
	return out
}

// Languages lista os idiomas entregues.
func Languages() []string { return []string{PTBR, ENUS} }

// Valid diz se o idioma é um dos entregues.
func Valid(lang string) bool {
	_, ok := catalogs[lang]
	return ok
}

// T devolve o texto da chave no idioma, trocando cada {param} pelo valor informado. Chave ausente no idioma cai para pt-BR
// e, por fim, para a própria chave.
func T(lang, key string, params map[string]string) string {
	text, ok := catalogs[lang][key]
	if !ok {
		if text, ok = catalogs[Default][key]; !ok {
			return key
		}
	}
	for _, name := range sortedKeys(params) {
		text = strings.ReplaceAll(text, "{"+name+"}", params[name])
	}
	return text
}

func sortedKeys(m map[string]string) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	return keys
}
