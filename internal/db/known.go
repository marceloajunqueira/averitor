package db

import (
	"sort"
	"strings"
)

// KnownMigrations devolve os nomes das migrações do esquema do tenant que esta versão conhece, em ordem. Serve para recusar um
// banco de outra instalação cujo esquema é mais novo que o deste programa.
func KnownMigrations() []string {
	entries, _ := migrationsFS.ReadDir("migrations")
	var names []string
	for _, e := range entries {
		if strings.HasSuffix(e.Name(), ".sql") {
			names = append(names, e.Name())
		}
	}
	sort.Strings(names)
	return names
}
