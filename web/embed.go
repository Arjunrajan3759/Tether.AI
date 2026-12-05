package webassets

import (
	"embed"
	"io/fs"
)

// Only the production build output is embedded, never frontend source or dependencies.
// The committed index.html placeholder permits a fresh Go-only scaffold build.
//
//go:embed all:dist
var assets embed.FS

func Assets() (fs.FS, error) { return fs.Sub(assets, "dist") }
