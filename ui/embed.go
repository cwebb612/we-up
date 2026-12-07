// Package ui embeds the built web UI (ui/dist) into the binary.
//
// Build the UI with `make ui` before `go build`. Without a build, dist holds
// only .gitkeep and the server answers UI requests with a short
// "UI not built" message.
package ui

import (
	"embed"
	"io/fs"
)

//go:embed all:dist
var dist embed.FS

// Dist returns the contents of ui/dist with "dist/" stripped from paths.
func Dist() fs.FS {
	sub, err := fs.Sub(dist, "dist")
	if err != nil {
		panic(err) // "dist" is a fixed, valid path
	}
	return sub
}
