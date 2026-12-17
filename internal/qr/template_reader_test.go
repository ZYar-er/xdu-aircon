//go:build !lite

package qr

import (
	"bytes"
	"errors"
	"image"
	"image/color"
	"image/png"
	"math"
	"strconv"
	"testing"
)

func renderSyntheticStickerPNG(t *testing.T, imei string, mask int, pad int, tiltRad float64, blurRadius int) []byte {
	t.Helper()
	if !IsValidLuhn(imei) {
		t.Fatalf("test IMEI %s must pass Luhn", imei)
	}

	// Build raw data bits matching Version 7-L byte URL + numeric 15 digits
	var bitList []uint8
	writeBits := func(val, length int) {
		for i := length - 1; i >= 0; i-- {
			bitList = append(bitList, uint8((val>>uint(i))&1))
		}
	}
	writeBits(0x4, 4)
	writeBits(len(qrPrefix), 8)
	for i := 0; i < len(qrPrefix); i++ {
		writeBits(int(qrPrefix[i]), 8)
	}
	writeBits(0x1, 4)
	writeBits(15, 10)
	for g := 0; g < 5; g++ {
		val, err := strconv.Atoi(imei[g*3 : g*3+3])
		if err != nil {
			t.Fatal(err)
		}
		writeBits(val, 10)
	}
	writeBits(0, 4)

	data := make([]uint8, 2*qrBlockData)
	for i, b := range bitList {
		if b != 0 {
			data[i>>3] |= 1 << uint(7-(i&7))
		}
	}
	padIdx := 0
	for i := (len(bitList) + 7) >> 3; i < len(data); i++ {
		if padIdx%2 == 0 {
			data[i] = 0xEC
		} else {
			data[i] = 0x11
		}
		padIdx++
	}

	codewords := interleaveCodewords(data)
	var modules [qrN * qrN]uint8
	for i, idx := range stickerTemplate.data {
		bit := (codewords[i>>3] >> uint(7-(i&7))) & 1
		if qrMasked(mask, idx/qrN, idx%qrN) {
			bit ^= 1
		}
		modules[idx] = bit
	}

	for idx, v := range stickerTemplate.known {
		if v >= 0 {
			modules[idx] = uint8(v)
		}
	}

	fb := formatBits(mask)
	for _, copyLocs := range formatModules {
		for k := 0; k < 15; k++ {
			b := uint8((fb >> uint(14-k)) & 1)
			r, c := copyLocs[k][0], copyLocs[k][1]
			modules[r*qrN+c] = b
		}
	}

	// Render modules to RGBA image with logo obscuring center, sticker dots, rotation, and blur
	const modPx = 10
	side := qrN*modPx + 2*pad
	raw := make([]float64, side*side)
	for i := range raw {
		raw[i] = 248 // slightly off-white sticker paper
	}

	cx, cy := float64(side)/2.0, float64(side)/2.0
	cosT, sinT := math.Cos(tiltRad), math.Sin(tiltRad)

	for y := 0; y < side; y++ {
		for x := 0; x < side; x++ {
			// Inverse transform with slight perspective compression on x/y
			dx := float64(x) - cx
			dy := float64(y) - cy
			sx := dx*cosT + dy*sinT + cx
			sy := -dx*sinT + dy*cosT + cy

			mc := int(math.Floor((sx - float64(pad)) / modPx))
			mr := int(math.Floor((sy - float64(pad)) / modPx))
			if mr < 0 || mr >= qrN || mc < 0 || mc >= qrN {
				continue
			}
			// Simulate central brand logo covering [17..28, 17..28]
			if inLogo(mr, mc) {
				raw[y*side+x] = 170
				continue
			}
			if modules[mr*qrN+mc] == 1 {
				raw[y*side+x] = 24
			} else {
				// Simulate faint colored dots printed inside light modules on real stickers
				if ((x+y)%5 == 0) && ((x*y)%3 == 0) {
					raw[y*side+x] = 185
				} else {
					raw[y*side+x] = 245
				}
			}
		}
	}

	// Box blur to simulate out-of-focus camera sticker shot
	blurred := make([]float64, side*side)
	for y := 0; y < side; y++ {
		for x := 0; x < side; x++ {
			sum, cnt := 0.0, 0
			for dy := -blurRadius; dy <= blurRadius; dy++ {
				yy := y + dy
				if yy < 0 || yy >= side {
					continue
				}
				for dx := -blurRadius; dx <= blurRadius; dx++ {
					xx := x + dx
					if xx < 0 || xx >= side {
						continue
					}
					sum += raw[yy*side+xx]
					cnt++
				}
			}
			blurred[y*side+x] = sum / float64(cnt)
		}
	}

	img := image.NewNRGBA(image.Rect(0, 0, side, side))
	for y := 0; y < side; y++ {
		for x := 0; x < side; x++ {
			v := uint8(clampFloat(blurred[y*side+x], 0, 255))
			img.SetNRGBA(x, y, color.NRGBA{R: v, G: v, B: v, A: 255})
		}
	}

	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func TestTemplateReaderRecoversBlurryLogoQR(t *testing.T) {
	if !Supported() {
		t.Fatal("expected Supported() == true in full build")
	}

	cases := []struct {
		name string
		imei string
		mask int
		pad  int
		tilt float64
		blur int
	}{
		{"mask2 tilted blurry with logo & dots", "861234567890127", 2, 48, 0.06, 2},
		{"mask5 tighter crop blurry", "869876543210986", 5, 16, -0.04, 2},
		{"mask0 tight crop fallback", "861234567890127", 0, 0, 0.0, 1},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			pngBytes := renderSyntheticStickerPNG(t, tc.imei, tc.mask, tc.pad, tc.tilt, tc.blur)
			got, err := DecodeImage(bytes.NewReader(pngBytes))
			if err != nil {
				t.Fatalf("DecodeImage failed: %v", err)
			}
			if got != tc.imei {
				t.Fatalf("expected %s, got %s", tc.imei, got)
			}
		})
	}
}

func TestTemplateReaderRejectsBlankOrNoiseImage(t *testing.T) {
	img := image.NewGray(image.Rect(0, 0, 320, 320))
	for i := range img.Pix {
		img.Pix[i] = uint8((i * 73) % 256)
	}
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		t.Fatal(err)
	}
	_, err := DecodeImage(bytes.NewReader(buf.Bytes()))
	if !errors.Is(err, ErrNoQRFound) {
		t.Fatalf("expected ErrNoQRFound, got %v", err)
	}
}
