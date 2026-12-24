package webui

import (
	"embed"
	"io/fs"
)

//go:embed all:dist
var embeddedFiles embed.FS

// DistFS returns the embedded frontend build directory when real build assets
// (containing index.html) were embedded at compile time.
func DistFS() (fs.FS, bool) {
	sub, err := fs.Sub(embeddedFiles, "dist")
	if err != nil {
		return nil, false
	}
	info, err := fs.Stat(sub, "index.html")
	if err != nil || info.IsDir() {
		return nil, false
	}
	return sub, true
}

