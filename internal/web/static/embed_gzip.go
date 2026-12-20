//go:build embedgzip

package static

import (
	"embed"
	"io/fs"
	"strings"
)

//go:embed dist
var gzFS embed.FS

// Read returns the pre-gzipped payload for a static web asset generated into dist/.
func Read(rel string) (data []byte, gzipped bool, ok bool) {
	if rel != "index.html" && !strings.HasPrefix(rel, "assets/") {
		return nil, false, false
	}
	b, err := fs.ReadFile(gzFS, "dist/"+rel+".gz")
	if err != nil {
		return nil, false, false
	}
	return b, true, true
}
