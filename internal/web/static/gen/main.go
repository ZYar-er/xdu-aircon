package main

import (
	"bytes"
	"compress/gzip"
	"flag"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"

	"github.com/ZYar-er/xdu-aircon/internal/web/static"
)

func main() {
	srcDir := flag.String("src", "", "Source static directory (auto-detected if empty)")
	outDir := flag.String("out", "", "Output directory for pre-gzipped assets (defaults to <src>/dist)")
	flag.Parse()

	src := *srcDir
	if src == "" {
		if _, err := os.Stat("index.html"); err == nil {
			src = "."
		} else {
			src = filepath.Join("internal", "web", "static")
		}
	}
	out := *outDir
	if out == "" {
		out = filepath.Join(src, "dist")
	}

	if err := run(src, out); err != nil {
		fmt.Fprintf(os.Stderr, "static gen: %v\n", err)
		os.Exit(1)
	}
}

func run(srcDir, outDir string) error {
	fsys := os.DirFS(srcDir)

	if err := os.RemoveAll(outDir); err != nil {
		return fmt.Errorf("clean output dir %s: %w", outDir, err)
	}

	indexHTML, err := static.AssembleIndexHTML(fsys)
	if err != nil {
		return err
	}
	if err := writeGzipFile(filepath.Join(outDir, "index.html.gz"), indexHTML); err != nil {
		return err
	}

	appCSS, err := static.AssembleAppCSS(fsys)
	if err != nil {
		return err
	}
	if err := writeGzipFile(filepath.Join(outDir, "assets", "app.css.gz"), appCSS); err != nil {
		return err
	}

	return fs.WalkDir(fsys, "assets", func(rel string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			// Individual CSS partials are already merged into assets/app.css.gz.
			if rel == "assets/css" {
				return fs.SkipDir
			}
			return nil
		}
		if rel == "assets/app.css" {
			return nil
		}
		raw, err := fs.ReadFile(fsys, rel)
		if err != nil {
			return err
		}
		dst := filepath.Join(outDir, filepath.FromSlash(rel)+".gz")
		return writeGzipFile(dst, raw)
	})
}

func writeGzipFile(dst string, data []byte) error {
	if err := os.MkdirAll(filepath.Dir(dst), 0o755); err != nil {
		return err
	}
	var buf bytes.Buffer
	zw, err := gzip.NewWriterLevel(&buf, gzip.BestCompression)
	if err != nil {
		return err
	}
	// Keep gzip header deterministic across builds and platforms.
	zw.OS = 255
	if _, err := zw.Write(data); err != nil {
		_ = zw.Close()
		return err
	}
	if err := zw.Close(); err != nil {
		return err
	}
	return os.WriteFile(dst, buf.Bytes(), 0o644)
}
