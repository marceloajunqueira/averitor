package audit

import (
	"strings"
	"testing"
)

func TestAgentActionNamesFollowTheDomainEventConvention(t *testing.T) {
	seen := map[string]bool{}
	for _, a := range []string{ActionSettingsLanguage, ActionWorkspaceSave, ActionWorkspacePreview, ActionAgentChanges, ActionAgentAction} {
		domain, event, ok := strings.Cut(a, ".")
		if !ok || domain == "" || event == "" || a != strings.ToLower(a) || seen[a] {
			t.Errorf("ação fora do padrão ou repetida: %q", a)
		}
		seen[a] = true
	}
}
