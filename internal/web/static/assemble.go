package static

import (
	"bytes"
	"fmt"
	"io/fs"
	"path"
	"sort"
	"strings"
)

//go:generate go run ./gen

// AssembleIndexHTML renders index.html by expanding {{template "name"}} directives
// using {{define "name"}}...{{end}} blocks from views/*.html without text/template.
func AssembleIndexHTML(fsys fs.FS) ([]byte, error) {
	indexBytes, err := fs.ReadFile(fsys, "index.html")
	if err != nil {
		return nil, fmt.Errorf("read index.html: %w", err)
	}
	viewFiles, err := fs.Glob(fsys, "views/*.html")
	if err != nil {
		return nil, fmt.Errorf("glob views: %w", err)
	}
	sort.Strings(viewFiles)

	blocks := make(map[string]string, len(viewFiles))
	for _, vf := range viewFiles {
		raw, err := fs.ReadFile(fsys, vf)
		if err != nil {
			return nil, fmt.Errorf("read %s: %w", vf, err)
		}
		if err := parseDefineBlocks(string(raw), vf, blocks); err != nil {
			return nil, err
		}
	}

	out := string(indexBytes)
	for name, body := range blocks {
		out = strings.ReplaceAll(out, `{{template "`+name+`"}}`, body)
	}
	if idx := strings.Index(out, "{{template "); idx >= 0 {
		end := strings.Index(out[idx:], "}}")
		token := out[idx:]
		if end >= 0 {
			token = out[idx : idx+end+2]
		}
		return nil, fmt.Errorf("unresolved template directive: %s", token)
	}
	return []byte(out), nil
}

func parseDefineBlocks(src, filename string, dst map[string]string) error {
	rest := src
	for {
		start := strings.Index(rest, `{{define "`)
		if start < 0 {
			return nil
		}
		rest = rest[start+len(`{{define "`):]
		nameEnd := strings.Index(rest, `"}}`)
		if nameEnd < 0 {
			return fmt.Errorf("%s: malformed define directive", filename)
		}
		name := rest[:nameEnd]
		rest = rest[nameEnd+len(`"}}`):]
		endIdx := strings.Index(rest, "{{end}}")
		if endIdx < 0 {
			return fmt.Errorf("%s: missing {{end}} for %q", filename, name)
		}
		dst[name] = rest[:endIdx]
		rest = rest[endIdx+len("{{end}}"):]
	}
}

// AssembleAppCSS inlines local @import url("./...") directives in assets/app.css
// into a single stylesheet to reduce HTTP/1.1 round-trips and improve gzip ratio.
func AssembleAppCSS(fsys fs.FS) ([]byte, error) {
	raw, err := fs.ReadFile(fsys, "assets/app.css")
	if err != nil {
		return nil, fmt.Errorf("read assets/app.css: %w", err)
	}
	var out bytes.Buffer
	lines := strings.Split(strings.ReplaceAll(string(raw), "\r\n", "\n"), "\n")
	for _, line := range lines {
		trimmed := strings.TrimSpace(line)
		if rel, ok := parseLocalCSSImport(trimmed); ok {
			target := path.Clean(path.Join("assets", rel))
			if !strings.HasPrefix(target, "assets/") {
				return nil, fmt.Errorf("invalid css import path %q", rel)
			}
			part, err := fs.ReadFile(fsys, target)
			if err != nil {
				return nil, fmt.Errorf("read imported css %s: %w", target, err)
			}
			part = bytes.TrimPrefix(part, []byte{0xEF, 0xBB, 0xBF})
			out.Write(part)
			if len(part) > 0 && part[len(part)-1] != '\n' {
				out.WriteByte('\n')
			}
			continue
		}
		if trimmed != "" {
			out.WriteString(line)
			out.WriteByte('\n')
		}
	}
	return out.Bytes(), nil
}

func parseLocalCSSImport(line string) (string, bool) {
	if !strings.HasPrefix(line, "@import") {
		return "", false
	}
	rest := strings.TrimSpace(strings.TrimPrefix(line, "@import"))
	rest = strings.TrimSuffix(rest, ";")
	rest = strings.TrimSpace(rest)
	if strings.HasPrefix(rest, "url(") && strings.HasSuffix(rest, ")") {
		rest = strings.TrimSpace(rest[4 : len(rest)-1])
	}
	if len(rest) >= 2 && ((rest[0] == '"' && rest[len(rest)-1] == '"') || (rest[0] == '\'' && rest[len(rest)-1] == '\'')) {
		rest = rest[1 : len(rest)-1]
	}
	if !strings.HasPrefix(rest, "./") {
		return "", false
	}
	return strings.TrimPrefix(rest, "./"), true
}
