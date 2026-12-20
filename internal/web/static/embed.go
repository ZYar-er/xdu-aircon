//go:build !embedgzip

package static

import (
	"embed"
	"fmt"
	"io/fs"
	"strings"
)

//go:embed index.html views/*.html assets
var rawFS embed.FS

var indexHTML []byte

func init() {
	var err error
	indexHTML, err = AssembleIndexHTML(rawFS)
	if err != nil {
		panic(fmt.Sprintf("assemble index.html: %v", err))
	}
}

// Read returns the payload for a static web asset.
// In default builds assets are served uncompressed directly from source files.
func Read(rel string) (data []byte, gzipped bool, ok bool) {
	if rel == "index.html" {
		return indexHTML, false, true
	}
	if !strings.HasPrefix(rel, "assets/") {
		return nil, false, false
	}
	b, err := fs.ReadFile(rawFS, rel)
	if err != nil {
		return nil, false, false
	}
	return b, false, true
}
