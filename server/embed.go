package main

import (
	"embed"
	"io/fs"
)

// The production build embeds the compiled Vue app so the final image is a
// single static binary plus its data volume.
//
//go:embed all:web/dist
var embeddedWeb embed.FS

func embeddedStatic() (fs.FS, error) {
	return fs.Sub(embeddedWeb, "web/dist")
}
