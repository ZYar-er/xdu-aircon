package static

import (
	"os"
	"strings"
	"testing"
)

func TestAssembleIndexHTMLAndAppCSS(t *testing.T) {
	fsys := os.DirFS(".")

	htmlBytes, err := AssembleIndexHTML(fsys)
	if err != nil {
		t.Fatalf("AssembleIndexHTML failed: %v", err)
	}
	html := string(htmlBytes)
	if strings.Contains(html, "{{template ") || strings.Contains(html, "{{define ") {
		t.Fatalf("assembled index.html still contains template directives")
	}
	for _, want := range []string{`id="login-view"`, `id="tab-schedules"`, `id="tab-remote"`, `id="tab-settings"`, `id="sched-modal"`} {
		if !strings.Contains(html, want) {
			t.Fatalf("assembled index.html missing %s", want)
		}
	}

	cssBytes, err := AssembleAppCSS(fsys)
	if err != nil {
		t.Fatalf("AssembleAppCSS failed: %v", err)
	}
	css := string(cssBytes)
	if strings.Contains(css, "@import") {
		t.Fatalf("assembled app.css still contains @import directives")
	}
	if len(css) < 20000 {
		t.Fatalf("assembled app.css unexpectedly small: %d bytes", len(css))
	}
}
