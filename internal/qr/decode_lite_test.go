//go:build lite

package qr

import (
	"bytes"
	"errors"
	"testing"
)

func TestLiteBuildDisabledDecode(t *testing.T) {
	if Supported() {
		t.Fatal("expected Supported() == false in lite build")
	}
	_, err := DecodeImage(bytes.NewReader([]byte("dummy")))
	if !errors.Is(err, ErrUnsupported) {
		t.Fatalf("expected ErrUnsupported, got %v", err)
	}
}
