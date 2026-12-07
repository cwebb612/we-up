package ui

import (
	"embed"
	"io/fs"
)

// "all:" keeps dist/.gitkeep, so the build works before the UI is built.
//
//go:embed all:dist
var dist embed.FS

func Dist() fs.FS {
	files, err := fs.Sub(dist, "dist")
	if err != nil {
		panic(err)
	}
	return files
}
