// Package web serves the single page that edits attributes.
package web

import (
	"embed"
	"io/fs"
	"net/http"
)

// files is baked into the binary so the page ships with the service: one
// image, one deploy, no second pipeline to keep in step.
//
//go:embed static
var files embed.FS

// Handler serves the page and its assets.
func Handler() http.Handler {
	sub, err := fs.Sub(files, "static")
	if err != nil {
		// Only reachable if the embed directive and this path disagree,
		// which is a build-time mistake, not a runtime condition.
		panic(err)
	}
	return http.FileServer(http.FS(sub))
}
