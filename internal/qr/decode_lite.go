//go:build lite

package qr

import "io"

func Supported() bool {
	return false
}

func DecodeImage(io.Reader) (string, error) {
	return "", ErrUnsupported
}
