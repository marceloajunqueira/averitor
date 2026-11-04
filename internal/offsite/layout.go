package offsite

// Layout de pastas dos backups nos destinos externos (spec 007, FR-025 a FR-027): dentro da pasta (ou prefixo) configurada, os backups dos
// workspaces ficam em workspaces/{app}/ e os dos apps publicados em apps/{app}/; o backup do próprio Averitor continua na raiz. No
// multi-tenant, a raiz de cada tenant é a pasta dele (TenantStandard), com apps/ e workspaces/ dentro.
const (
	SectionApps       = "apps"
	SectionWorkspaces = "workspaces"
	// InstanceFolder é a pasta do backup do próprio Averitor (instancebackup.AppID), que fica na raiz.
	InstanceFolder = "averitor-instance"
)

// ReservedAppID diz se o nome é de uma pasta do layout e, portanto, não pode ser id de app.
func ReservedAppID(id string) bool {
	return id == SectionApps || id == SectionWorkspaces || id == InstanceFolder
}

// Section devolve o destino restrito a uma seção (apps ou workspaces). Quando o destino não sabe se separar, devolve ele mesmo.
func Section(s Store, name string) Store { return Scoped(s, name, name) }
