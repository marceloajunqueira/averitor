package publications

import (
	"regexp"
	"sort"
	"strings"
)

// MinSecretLen é o menor valor de segredo mascarado por correspondência exata (valores curtos mascarariam texto comum).
const MinSecretLen = 4

const redacted = "***"

// patterns são formatos comuns de credencial. O gitleaks fica fora do processo principal (internal/scan o roda em um
// subcomando de vida curta, por causa do orçamento de memória), então aqui há só um conjunto compacto.
var patterns = []*regexp.Regexp{
	regexp.MustCompile(`-----BEGIN [A-Z ]*PRIVATE KEY-----[\s\S]*?-----END [A-Z ]*PRIVATE KEY-----`),
	regexp.MustCompile(`\bAKIA[0-9A-Z]{16}\b`),
	regexp.MustCompile(`\bgh[pousr]_[A-Za-z0-9]{30,}\b`),
	regexp.MustCompile(`\bsk-[A-Za-z0-9_\-]{20,}\b`),
	regexp.MustCompile(`\bxox[baprs]-[A-Za-z0-9-]{10,}\b`),
	regexp.MustCompile(`(?i)(authorization:\s*(?:bearer|token|basic)\s+)[^\s"']+`),
	regexp.MustCompile(`(?i)(://[^/\s:@]+:)[^/\s@]+(@)`),
	regexp.MustCompile(`LS0tLS1CRUdJTi[A-Za-z0-9+/=]*`), // chave privada em base64 ("-----BEGIN" codificado)
}

// Masker troca valores de segredos por "***" em textos de log.
type Masker struct{ secrets []string }

// NewMasker cria o mascarador com os valores de segredos conhecidos do app; valores com menos de MinSecretLen
// caracteres são ignorados. Os mais longos entram primeiro, para que um segredo contido em outro não o deixe pela metade.
func NewMasker(values []string) *Masker {
	seen := map[string]bool{}
	var list []string
	for _, v := range values {
		if len(v) >= MinSecretLen && !seen[v] {
			seen[v] = true
			list = append(list, v)
		}
	}
	sort.Slice(list, func(i, j int) bool { return len(list[i]) > len(list[j]) })
	return &Masker{secrets: list}
}

// Mask devolve text sem os segredos conhecidos e sem formatos comuns de credencial.
func (m *Masker) Mask(text string) string {
	if text == "" {
		return text
	}
	for _, s := range m.secrets {
		text = strings.ReplaceAll(text, s, redacted)
	}
	for i, re := range patterns {
		switch i {
		case 5:
			text = re.ReplaceAllString(text, "${1}"+redacted)
		case 6:
			text = re.ReplaceAllString(text, "${1}"+redacted+"${2}")
		default:
			text = re.ReplaceAllString(text, redacted)
		}
	}
	return text
}
