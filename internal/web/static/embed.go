package static

import (
	"bytes"
	"embed"
	"fmt"
	"text/template"
)

//go:embed index.html views/*.html assets
var FS embed.FS

// IndexHTML holds the pre-assembled index.html rendered from index.html and views/*.html.
var IndexHTML []byte

func init() {
	tmpl, err := template.ParseFS(FS, "index.html", "views/*.html")
	if err != nil {
		panic(fmt.Sprintf("parse web templates: %v", err))
	}
	var buf bytes.Buffer
	if err := tmpl.ExecuteTemplate(&buf, "index.html", nil); err != nil {
		panic(fmt.Sprintf("render index.html: %v", err))
	}
	IndexHTML = buf.Bytes()
}
