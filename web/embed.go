// Package web embute o frontend construído (web/dist) no binário do Averitor.
package web

import (
	"embed"
	"io/fs"
)

//go:embed all:dist
var dist embed.FS

// Dist devolve o conteúdo de web/dist na raiz do sistema de arquivos.
func Dist() (fs.FS, error) { return fs.Sub(dist, "dist") }
