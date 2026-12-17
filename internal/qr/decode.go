//go:build !lite

package qr

import (
	"bytes"
	"image"
	_ "image/gif"
	_ "image/jpeg"
	_ "image/png"
	"io"
)

const (
	maxImageBytes = 10 << 20 // 10 MiB
	maxImageSide  = 2400
)

func Supported() bool {
	return true
}

func DecodeImage(r io.Reader) (string, error) {
	raw, err := io.ReadAll(io.LimitReader(r, maxImageBytes+1))
	if err != nil {
		return "", err
	}
	if len(raw) > maxImageBytes {
		return "", ErrNoQRFound
	}
	img, _, err := image.Decode(bytes.NewReader(raw))
	if err != nil {
		return "", ErrNoQRFound
	}

	pixels, w, h := toGray(img)
	if w*h == 0 {
		return "", ErrNoQRFound
	}
	if maxInt(w, h) > maxImageSide {
		scale := float64(maxImageSide) / float64(maxInt(w, h))
		pixels, w, h = scaleGray(pixels, w, h, scale)
	}

	if imei, ok := tryAllPasses(pixels, w, h); ok {
		return imei, nil
	}

	// Fallback for very tight crops without quiet zone: pad with white border
	padded, pw, ph := padWhite(pixels, w, h)
	if imei, ok := tryAllPasses(padded, pw, ph); ok {
		return imei, nil
	}

	// Fallback for close-up photos where finder patterns span too many pixels
	if maxInt(w, h) > 600 {
		s60, w60, h60 := scaleGray(pixels, w, h, 0.6)
		if imei, ok := tryAllPasses(s60, w60, h60); ok {
			return imei, nil
		}
	}

	return "", ErrNoQRFound
}

func tryAllPasses(pixels []uint8, w, h int) (string, bool) {
	for _, pass := range DefaultPasses {
		if imei, ok := ReadIMEIByTemplate(pixels, w, h, pass); ok {
			return imei, true
		}
	}
	return "", false
}

func toGray(img image.Image) ([]uint8, int, int) {
	b := img.Bounds()
	w, h := b.Dx(), b.Dy()
	out := make([]uint8, w*h)

	switch src := img.(type) {
	case *image.Gray:
		for y := 0; y < h; y++ {
			rowOff := (b.Min.Y+y-src.Rect.Min.Y)*src.Stride + (b.Min.X - src.Rect.Min.X)
			copy(out[y*w:(y+1)*w], src.Pix[rowOff:rowOff+w])
		}
		return out, w, h
	case *image.NRGBA:
		for y := 0; y < h; y++ {
			p := (b.Min.Y+y-src.Rect.Min.Y)*src.Stride + (b.Min.X-src.Rect.Min.X)*4
			dst := y * w
			for x := 0; x < w; x, p = x+1, p+4 {
				a := int(src.Pix[p+3])
				l := (299*int(src.Pix[p]) + 587*int(src.Pix[p+1]) + 114*int(src.Pix[p+2])) / 1000
				out[dst+x] = uint8((l*a + 255*(255-a)) / 255)
			}
		}
		return out, w, h
	default:
		for y := 0; y < h; y++ {
			dst := y * w
			for x := 0; x < w; x++ {
				r, g, bl, a := img.At(b.Min.X+x, b.Min.Y+y).RGBA()
				// RGBA() returns premultiplied 16-bit values in [0..65535].
				// Composite over white: c_over_white = c + (65535 - a)
				r8 := int(r + (65535 - a))
				g8 := int(g + (65535 - a))
				b8 := int(bl + (65535 - a))
				l16 := (299*r8 + 587*g8 + 114*b8) / 1000
				if l16 > 65535 {
					l16 = 65535
				}
				out[dst+x] = uint8(l16 >> 8)
			}
		}
		return out, w, h
	}
}

func scaleGray(src []uint8, srcW, srcH int, scale float64) ([]uint8, int, int) {
	if scale == 1.0 {
		return src, srcW, srcH
	}
	w := maxInt(1, int(mathRound(float64(srcW)*scale)))
	h := maxInt(1, int(mathRound(float64(srcH)*scale)))
	out := make([]uint8, w*h)
	for y := 0; y < h; y++ {
		y0 := y * srcH / h
		y1 := maxInt(y0+1, (y+1)*srcH/h)
		for x := 0; x < w; x++ {
			x0 := x * srcW / w
			x1 := maxInt(x0+1, (x+1)*srcW/w)
			sum := 0
			for sy := y0; sy < y1; sy++ {
				row := sy * srcW
				for sx := x0; sx < x1; sx++ {
					sum += int(src[row+sx])
				}
			}
			out[y*w+x] = uint8(sum / ((x1 - x0) * (y1 - y0)))
		}
	}
	return out, w, h
}

func padWhite(src []uint8, w, h int) ([]uint8, int, int) {
	border := maxInt(8, maxInt(w, h)/8)
	pw, ph := w+border*2, h+border*2
	out := make([]uint8, pw*ph)
	for i := range out {
		out[i] = 255
	}
	for y := 0; y < h; y++ {
		copy(out[(y+border)*pw+border:], src[y*w:(y+1)*w])
	}
	return out, pw, ph
}

func mathRound(x float64) float64 {
	if x < 0 {
		return float64(int(x - 0.5))
	}
	return float64(int(x + 0.5))
}
