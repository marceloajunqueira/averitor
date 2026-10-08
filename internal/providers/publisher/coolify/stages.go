package coolify

import "strings"

// stageMarkers lista, em ordem de avanço, trechos do log do Coolify que indicam cada etapa. São heurísticas
// (research.md V6): sem marcadores conhecidos, a publicação em andamento aparece como "building".
var stageMarkers = []struct {
	stage string
	marks []string
}{
	{"fetching", []string{"importing", "git clone", "cloning", "pulling latest"}},
	{"building", []string{"building docker image", "docker compose build", "building"}},
	{"starting", []string{"rolling update started", "starting new application", "new container started", "docker compose up", "starting"}},
	{"verifying", []string{"health check", "healthcheck", "waiting for healthcheck"}},
}

// stageOf devolve a etapa de uma publicação pelo estado e pelo log (texto simples).
func stageOf(state, log string) string {
	switch state {
	case "queued":
		return "queued"
	case "success":
		return "live"
	}
	lower := strings.ToLower(log)
	best, bestPos := "", -1
	for _, m := range stageMarkers {
		for _, mark := range m.marks {
			if i := strings.LastIndex(lower, mark); i > bestPos {
				best, bestPos = m.stage, i
			}
		}
	}
	if best == "" {
		best = "building"
	}
	if state == "failed" || state == "cancelled" {
		return "failed"
	}
	return best
}

// failedStageOf devolve a etapa em que uma publicação falhou (a última etapa alcançada antes da falha).
func failedStageOf(log string) string {
	return stageOf("running", log)
}
