package web

import (
	"embed"
	"io/fs"
)

//go:embed all:dist
var embeddedDist embed.FS

// DistFS returns a filesystem rooted at web/dist for serving the compiled SPA.
func DistFS() (fs.FS, error) {
	return fs.Sub(embeddedDist, "dist")
}
