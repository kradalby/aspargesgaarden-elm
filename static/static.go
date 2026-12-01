// Package static embeds the site's own files (stylesheets, fonts, logo, icons,
// fixed-page photos, the Elm apps' scripts) and serves them under /static/
// with content-hashed URLs, through kra/assets.
//
// files/ is committed as is. dist/ is built by build.sh: in the Nix build
// before go:embed runs, and locally through `go generate ./static`.
package static

import (
	"embed"
	"io/fs"

	"github.com/kradalby/kra/assets"
)

//go:generate ./build.sh

//go:embed files dist
var embedded embed.FS

// Prefix is where Assets.Handler is mounted.
const Prefix = "/static/"

// Assets are the embedded files, by their name under files/ or dist/.
var Assets = mustLoad(embedded)

func mustLoad(fsys fs.FS) *assets.Set {
	s, err := load(fsys)
	if err != nil {
		panic("static: " + err.Error())
	}

	return s
}

// load reads files/ and dist/ into one namespace; the photo manifest is read
// by Photo, not served.
func load(fsys fs.FS) (*assets.Set, error) {
	return assets.New(fsys, assets.Config{
		Prefix:   Prefix,
		Roots:    []string{"files", "dist"},
		Required: []string{"site.css"},
		Missing:  "run go generate ./static",
		Skip:     func(name string) bool { return name == photoManifest },
	})
}
