// Pure-Go port of the XDU aircon QR template reader from Traintime PDA (PR #209).
// Originally in Dart: lib/page/setting/aircon_qr_template_reader.dart
// SPDX-License-Identifier: MPL-2.0

//go:build !lite

package qr

import (
	"fmt"
	"math"
	"math/bits"
	"sort"
	"strings"
)

// TemplatePass configures one search pass over the grayscale image.
type TemplatePass struct {
	Halve  bool
	Window int
}

// DefaultPasses covers typical camera/photo sticker scales.
var DefaultPasses = []TemplatePass{
	{Halve: false, Window: 15},
	{Halve: true, Window: 15},
	{Halve: false, Window: 31},
}

const (
	qrPrefix             = "https://gxkt.juhaolian.cn?imei="
	qrN                  = 45 // Version 7 code side
	qrLogoFrom           = 17
	qrLogoTo             = 28
	qrBlockData          = 78
	qrBlockEc            = 20
	qrImeiStart          = 4 + 8 + len(qrPrefix)*8 + 4 + 10
	qrImeiBits           = 50
	qrMargin             = 2
	qrSampledSide        = qrN + 2*qrMargin
	minTemplateAgreement = 0.85
	minTemplateScore     = 0.75
	minTemplateLead      = 0.2
)

var qrAlignments = [3]int{6, 22, 38}

var formatModules = [2][15][2]int{
	{
		{8, 0}, {8, 1}, {8, 2}, {8, 3}, {8, 4}, {8, 5}, {8, 7}, {8, 8},
		{7, 8}, {5, 8}, {4, 8}, {3, 8}, {2, 8}, {1, 8}, {0, 8},
	},
	{
		{44, 8}, {43, 8}, {42, 8}, {41, 8}, {40, 8}, {39, 8}, {38, 8},
		{8, 37}, {8, 38}, {8, 39}, {8, 40}, {8, 41}, {8, 42}, {8, 43}, {8, 44},
	},
}

type qrTemplate struct {
	known        [qrN * qrN]int8
	knownModules []int
	data         []int
	bits         []uint8
	dependent    []int
	columns      []uint64
	isDependent  []uint8
}

var stickerTemplate = buildTemplate()

func inLogo(r, c int) bool {
	return r >= qrLogoFrom && r < qrLogoTo && c >= qrLogoFrom && c < qrLogoTo
}

func cornerAlignment(r, c int) bool {
	return (r == 6 && c == 6) || (r == 6 && c == 38) || (r == 38 && c == 6)
}

func buildTemplate() *qrTemplate {
	t := &qrTemplate{}
	for i := range t.known {
		t.known[i] = -1
	}

	var function [qrN * qrN]bool
	set := func(r, c int, colour int8) {
		function[r*qrN+c] = true
		t.known[r*qrN+c] = colour
	}

	corners := [3][2]int{{0, 0}, {0, qrN - 7}, {qrN - 7, 0}}
	for _, corner := range corners {
		top, left := corner[0], corner[1]
		for i := -1; i <= 7; i++ {
			for j := -1; j <= 7; j++ {
				r, c := top+i, left+j
				if r < 0 || r >= qrN || c < 0 || c >= qrN {
					continue
				}
				ring := maxInt(absInt(i-3), absInt(j-3))
				if ring == 2 || ring == 4 {
					set(r, c, 0)
				} else {
					set(r, c, 1)
				}
			}
		}
	}

	for i := 8; i < qrN-8; i++ {
		val := int8(1 - i%2)
		set(6, i, val)
		set(i, 6, val)
	}

	for _, r := range qrAlignments {
		for _, c := range qrAlignments {
			if cornerAlignment(r, c) {
				continue
			}
			for i := -2; i <= 2; i++ {
				for j := -2; j <= 2; j++ {
					if maxInt(absInt(i), absInt(j)) == 1 {
						set(r+i, c+j, 0)
					} else {
						set(r+i, c+j, 1)
					}
				}
			}
		}
	}
	set(qrN-8, 8, 1)

	for i := 0; i < 9; i++ {
		function[8*qrN+i] = true
		function[i*qrN+8] = true
	}
	for i := qrN - 8; i < qrN; i++ {
		function[8*qrN+i] = true
		function[i*qrN+8] = true
	}
	for i := 0; i < 6; i++ {
		for j := qrN - 11; j < qrN-8; j++ {
			function[i*qrN+j] = true
			function[j*qrN+i] = true
		}
	}

	for r := 0; r < qrN; r++ {
		for c := 0; c < qrN; c++ {
			if t.known[r*qrN+c] >= 0 && !inLogo(r, c) {
				t.knownModules = append(t.knownModules, r*qrN+c)
			}
		}
	}

	upward := true
	for c := qrN - 1; c > 0; c -= 2 {
		if c == 6 {
			c--
		}
		for k := 0; k < qrN; k++ {
			r := k
			if upward {
				r = qrN - 1 - k
			}
			for _, cc := range [2]int{c, c - 1} {
				if !function[r*qrN+cc] {
					t.data = append(t.data, r*qrN+cc)
				}
			}
		}
		upward = !upward
	}

	codewords := interleaveCodewords(dataWithZeroIMEI())
	t.bits = make([]uint8, len(t.data))
	for i := range t.bits {
		t.bits[i] = (codewords[i>>3] >> uint(7-(i&7))) & 1
	}

	for k := 0; k < qrImeiBits; k++ {
		bit := qrImeiStart + k
		t.dependent = append(t.dependent, (bit>>3)*2*8+(bit&7))
		t.columns = append(t.columns, uint64(1)<<uint(k))
	}
	for e := 0; e < qrBlockEc; e++ {
		for b := 0; b < 8; b++ {
			t.dependent = append(t.dependent, (2*qrBlockData+2*e)*8+b)
			t.columns = append(t.columns, 0)
		}
	}
	for k := 0; k < qrImeiBits; k++ {
		block := make([]uint8, qrBlockData)
		bit := qrImeiStart + k
		block[bit>>3] = 0x80 >> uint(bit&7)
		ec := reedSolomonEC(block)
		for e := 0; e < qrBlockEc; e++ {
			for b := 0; b < 8; b++ {
				if (ec[e]>>uint(7-b))&1 == 1 {
					t.columns[qrImeiBits+e*8+b] |= uint64(1) << uint(k)
				}
			}
		}
	}

	t.isDependent = make([]uint8, len(t.data))
	for _, i := range t.dependent {
		t.isDependent[i] = 1
	}
	return t
}

func dataWithZeroIMEI() []uint8 {
	bitList := make([]uint8, 0, 2*qrBlockData*8)
	writeBits := func(value, length int) {
		for i := length - 1; i >= 0; i-- {
			bitList = append(bitList, uint8((value>>uint(i))&1))
		}
	}
	writeBits(0x4, 4)
	writeBits(len(qrPrefix), 8)
	for i := 0; i < len(qrPrefix); i++ {
		writeBits(int(qrPrefix[i]), 8)
	}
	writeBits(0x1, 4)
	writeBits(15, 10)
	for i := 0; i < 5; i++ {
		writeBits(0, 10)
	}
	writeBits(0, 4)

	out := make([]uint8, 2*qrBlockData)
	for i, b := range bitList {
		if b != 0 {
			out[i>>3] |= 1 << uint(7-(i&7))
		}
	}
	pad := 0
	for i := (len(bitList) + 7) >> 3; i < len(out); i++ {
		if pad%2 == 0 {
			out[i] = 0xEC
		} else {
			out[i] = 0x11
		}
		pad++
	}
	return out
}

func interleaveCodewords(data []uint8) []uint8 {
	first := data[:qrBlockData]
	second := data[qrBlockData:]
	ec0 := reedSolomonEC(first)
	ec1 := reedSolomonEC(second)
	out := make([]uint8, 2*(qrBlockData+qrBlockEc))
	for i := 0; i < qrBlockData; i++ {
		out[2*i] = first[i]
		out[2*i+1] = second[i]
	}
	for i := 0; i < qrBlockEc; i++ {
		out[2*qrBlockData+2*i] = ec0[i]
		out[2*qrBlockData+2*i+1] = ec1[i]
	}
	return out
}

func reedSolomonEC(data []uint8) []uint8 {
	var exp [512]uint8
	var logTbl [256]uint8
	x := 1
	for i := 0; i < 255; i++ {
		exp[i] = uint8(x)
		exp[i+255] = uint8(x)
		logTbl[x] = uint8(i)
		x <<= 1
		if x&0x100 != 0 {
			x ^= 0x11d
		}
	}
	mul := func(a, b uint8) uint8 {
		if a == 0 || b == 0 {
			return 0
		}
		return exp[int(logTbl[a])+int(logTbl[b])]
	}

	generator := []uint8{1}
	for i := 0; i < qrBlockEc; i++ {
		next := make([]uint8, len(generator)+1)
		for j := 0; j < len(generator); j++ {
			next[j] ^= generator[j]
			next[j+1] ^= mul(generator[j], exp[i])
		}
		generator = next
	}

	rem := make([]uint8, qrBlockEc)
	for _, b := range data {
		factor := b ^ rem[0]
		copy(rem, rem[1:])
		rem[qrBlockEc-1] = 0
		for j := 0; j < qrBlockEc; j++ {
			rem[j] ^= mul(generator[j+1], factor)
		}
	}
	return rem
}

func qrMasked(mask, r, c int) bool {
	switch mask {
	case 0:
		return (r+c)%2 == 0
	case 1:
		return r%2 == 0
	case 2:
		return c%3 == 0
	case 3:
		return (r+c)%3 == 0
	case 4:
		return (r/2+c/3)%2 == 0
	case 5:
		return (r*c)%2+(r*c)%3 == 0
	case 6:
		return ((r*c)%2+(r*c)%3)%2 == 0
	default:
		return ((r+c)%2+(r*c)%3)%2 == 0
	}
}

func formatBits(mask int) int {
	data := 1<<3 | mask
	rem := data << 10
	for i := 14; i >= 10; i-- {
		if (rem>>uint(i))&1 == 1 {
			rem ^= 0x537 << uint(i-10)
		}
	}
	return (data<<10 | rem) ^ 0x5412
}

// ReadIMEIByTemplate tries to locate and decode the XDU aircon sticker QR code
// from a grayscale pixel buffer (one byte per pixel).
func ReadIMEIByTemplate(pixels []uint8, width, height int, pass TemplatePass) (string, bool) {
	img := grayImage{pixels: pixels, width: width, height: height}
	searched := img
	if pass.Halve {
		searched = halveImage(img)
	}
	if searched.width < 64 || searched.height < 64 {
		return "", false
	}

	transform, ok := locateCode(searched, binarizeLocal(searched, pass.Window))
	if !ok {
		return "", false
	}
	if pass.Halve {
		transform = homography{2, 0, 0.5, 0, 2, 0.5, 0, 0, 1}.then(transform)
	}

	samples, ok := sampleModules(img, transform)
	if !ok {
		return "", false
	}
	values, mask, ok := equaliseModules(samples)
	if !ok {
		return "", false
	}
	return readIMEI(values, mask)
}

type grayImage struct {
	pixels []uint8
	width  int
	height int
}

func (g grayImage) at(x, y float64) (float64, bool) {
	if x < -2 || y < -2 || x >= float64(g.width)+1 || y >= float64(g.height)+1 {
		return 0, false
	}
	x = clampFloat(x, 0, float64(g.width)-1.001)
	y = clampFloat(y, 0, float64(g.height)-1.001)
	x0, y0 := int(x), int(y)
	fx, fy := x-float64(x0), y-float64(y0)
	i := y0*g.width + x0
	p00 := float64(g.pixels[i])
	p10 := float64(g.pixels[i+1])
	p01 := float64(g.pixels[i+g.width])
	p11 := float64(g.pixels[i+g.width+1])
	top := p00 + (p10-p00)*fx
	bottom := p01 + (p11-p01)*fx
	return top + (bottom-top)*fy, true
}

func halveImage(img grayImage) grayImage {
	w, h := img.width/2, img.height/2
	out := make([]uint8, w*h)
	src, stride := img.pixels, img.width
	for y := 0; y < h; y++ {
		row := 2 * y * stride
		for x := 0; x < w; x++ {
			i := row + 2*x
			sum := int(src[i]) + int(src[i+1]) + int(src[i+stride]) + int(src[i+stride+1]) + 2
			out[y*w+x] = uint8(sum >> 2)
		}
	}
	return grayImage{pixels: out, width: w, height: h}
}

func integralTable(src []uint8, width, height int) []uint64 {
	stride := width + 1
	out := make([]uint64, stride*(height+1))
	for y := 0; y < height; y++ {
		var rowSum uint64
		for x := 0; x < width; x++ {
			rowSum += uint64(src[y*width+x])
			out[(y+1)*stride+x+1] = out[y*stride+x+1] + rowSum
		}
	}
	return out
}

func binarizeLocal(img grayImage, window int) []uint8 {
	w, h, stride := img.width, img.height, img.width+1
	raw := integralTable(img.pixels, w, h)
	smooth := make([]uint8, w*h)
	for y := 0; y < h; y++ {
		top, bottom := maxInt(0, y-1), minInt(h, y+2)
		for x := 0; x < w; x++ {
			left, right := maxInt(0, x-1), minInt(w, x+2)
			sum := raw[bottom*stride+right] - raw[top*stride+right] - raw[bottom*stride+left] + raw[top*stride+left]
			area := uint64((bottom - top) * (right - left))
			smooth[y*w+x] = uint8(sum / area)
		}
	}

	integ := integralTable(smooth, w, h)
	half := window / 2
	out := make([]uint8, w*h)
	for y := 0; y < h; y++ {
		top, bottom := maxInt(0, y-half), minInt(h, y+half+1)
		for x := 0; x < w; x++ {
			left, right := maxInt(0, x-half), minInt(w, x+half+1)
			sum := integ[bottom*stride+right] - integ[top*stride+right] - integ[bottom*stride+left] + integ[top*stride+left]
			area := uint64((bottom - top) * (right - left))
			if uint64(smooth[y*w+x])*area <= sum {
				out[y*w+x] = 1
			}
		}
	}
	return out
}

type homography [9]float64

func (h homography) apply(x, y float64) (float64, float64) {
	w := h[6]*x + h[7]*y + h[8]
	return (h[0]*x + h[1]*y + h[2]) / w, (h[3]*x + h[4]*y + h[5]) / w
}

func (h homography) then(other homography) homography {
	var out homography
	for i := 0; i < 3; i++ {
		for j := 0; j < 3; j++ {
			for k := 0; k < 3; k++ {
				out[i*3+j] += h[i*3+k] * other[k*3+j]
			}
		}
	}
	return out
}

type pt2 struct {
	x, y float64
}

func fitHomography(from, to []pt2) (homography, bool) {
	if len(from) == 3 {
		a1 := make([][]float64, 3)
		a2 := make([][]float64, 3)
		bu := make([]float64, 3)
		bv := make([]float64, 3)
		for i := 0; i < 3; i++ {
			a1[i] = []float64{from[i].x, from[i].y, 1}
			a2[i] = []float64{from[i].x, from[i].y, 1}
			bu[i] = to[i].x
			bv[i] = to[i].y
		}
		u, ok1 := solveLinear(a1, bu)
		v, ok2 := solveLinear(a2, bv)
		if !ok1 || !ok2 {
			return homography{}, false
		}
		return homography{u[0], u[1], u[2], v[0], v[1], v[2], 0, 0, 1}, true
	}

	normal := make([][]float64, 8)
	for i := range normal {
		normal[i] = make([]float64, 8)
	}
	rhs := make([]float64, 8)
	addRow := func(row [8]float64, val float64) {
		for i := 0; i < 8; i++ {
			for j := 0; j < 8; j++ {
				normal[i][j] += row[i] * row[j]
			}
			rhs[i] += row[i] * val
		}
	}
	for i := range from {
		x, y := from[i].x, from[i].y
		u, v := to[i].x, to[i].y
		addRow([8]float64{x, y, 1, 0, 0, 0, -u * x, -u * y}, u)
		addRow([8]float64{0, 0, 0, x, y, 1, -v * x, -v * y}, v)
	}
	h, ok := solveLinear(normal, rhs)
	if !ok {
		return homography{}, false
	}
	return homography{h[0], h[1], h[2], h[3], h[4], h[5], h[6], h[7], 1}, true
}

func solveLinear(a [][]float64, b []float64) ([]float64, bool) {
	n := len(b)
	for col := 0; col < n; col++ {
		pivot := col
		for r := col + 1; r < n; r++ {
			if math.Abs(a[r][col]) > math.Abs(a[pivot][col]) {
				pivot = r
			}
		}
		if math.Abs(a[pivot][col]) < 1e-12 {
			return nil, false
		}
		a[pivot], a[col] = a[col], a[pivot]
		b[pivot], b[col] = b[col], b[pivot]
		for r := col + 1; r < n; r++ {
			f := a[r][col] / a[col][col]
			if f == 0 {
				continue
			}
			for c := col; c < n; c++ {
				a[r][c] -= f * a[col][c]
			}
			b[r] -= f * b[col]
		}
	}
	x := make([]float64, n)
	for r := n - 1; r >= 0; r-- {
		sum := b[r]
		for c := r + 1; c < n; c++ {
			sum -= a[r][c] * x[c]
		}
		x[r] = sum / a[r][r]
	}
	return x, true
}

type finder struct {
	x, y, module float64
	support      int
}

func finderRatio(a, b, c, d, e int) bool {
	module := float64(a+b+c+d+e) / 7.0
	if module < 1 {
		return false
	}
	tol := module * 0.7
	return math.Abs(float64(a)-module) < tol &&
		math.Abs(float64(b)-module) < tol &&
		math.Abs(float64(c)-3*module) < 2.1*tol &&
		math.Abs(float64(d)-module) < tol &&
		math.Abs(float64(e)-module) < tol
}

func crossCheck(dark []uint8, width, height, x, y int, vertical bool) (float64, float64, bool) {
	limit := width
	centre := x
	if vertical {
		limit = height
		centre = y
	}
	at := func(t int) uint8 {
		if vertical {
			return dark[t*width+x]
		}
		return dark[y*width+t]
	}
	if at(centre) != 1 {
		return 0, 0, false
	}

	walk := func(step int) (int, int, int, int, bool) {
		var counts [3]int
		state := 0
		for t := centre; t >= 0 && t < limit; t += step {
			want := uint8(1)
			if state == 1 {
				want = 0
			}
			if at(t) == want {
				counts[state]++
				continue
			}
			state++
			if state == 3 {
				return counts[0], counts[1], counts[2], t, true
			}
			counts[state]++
		}
		return 0, 0, 0, 0, false
	}

	b0, b1, b2, bStop, ok1 := walk(-1)
	f0, f1, f2, _, ok2 := walk(1)
	if !ok1 || !ok2 {
		return 0, 0, false
	}
	runs := [5]int{b2, b1, b0 + f0 - 1, f1, f2}
	if !finderRatio(runs[0], runs[1], runs[2], runs[3], runs[4]) {
		return 0, 0, false
	}
	start := float64(bStop + 1 + runs[0] + runs[1])
	total := float64(runs[0]+runs[1]+runs[2]+runs[3]+runs[4]) / 7.0
	return start + float64(runs[2])/2.0, total, true
}

func findFinders(dark []uint8, width, height int) []*finder {
	var found []*finder
	starts := make([]int, width+1)
	lengths := make([]int, width+1)
	for y := 0; y < height; y++ {
		row := y * width
		count := 0
		for x := 0; x < width; {
			colour := dark[row+x]
			end := x + 1
			for end < width && dark[row+end] == colour {
				end++
			}
			starts[count] = x
			lengths[count] = end - x
			count++
			x = end
		}
		firstDark := 1
		if dark[row] == 1 {
			firstDark = 0
		}
		for i := firstDark; i+4 < count; i += 2 {
			if !finderRatio(lengths[i], lengths[i+1], lengths[i+2], lengths[i+3], lengths[i+4]) {
				continue
			}
			cx := int(float64(starts[i+2]) + float64(lengths[i+2])/2.0)
			dy, dMod, ok := crossCheck(dark, width, height, cx, y, true)
			if !ok {
				continue
			}
			ax, aMod, ok := crossCheck(dark, width, height, cx, int(dy), false)
			if !ok {
				continue
			}
			rowMod := float64(lengths[i]+lengths[i+1]+lengths[i+2]+lengths[i+3]+lengths[i+4]) / 7.0
			found = append(found, &finder{
				x:       ax,
				y:       dy,
				module:  (dMod + aMod + rowMod) / 3.0,
				support: 1,
			})
		}
	}

	var merged []*finder
	for _, f := range found {
		var same *finder
		for _, m := range merged {
			sup := float64(m.support)
			if math.Abs(m.x/sup-f.x) < f.module*2 && math.Abs(m.y/sup-f.y) < f.module*2 {
				same = m
				break
			}
		}
		if same == nil {
			merged = append(merged, f)
		} else {
			same.x += f.x
			same.y += f.y
			same.module += f.module
			same.support++
		}
	}
	for _, m := range merged {
		sup := float64(m.support)
		m.x /= sup
		m.y /= sup
		m.module /= sup
	}
	sort.Slice(merged, func(i, j int) bool {
		return merged[i].support > merged[j].support
	})
	return merged
}

func pickTriples(finders []*finder) [][3]*finder {
	limit := minInt(8, len(finders))
	top := finders[:limit]
	type scoredTriple struct {
		cost   float64
		triple [3]*finder
	}
	var triples []scoredTriple
	for i, a := range top {
		for j, b := range top {
			if i == j {
				continue
			}
			for k, c := range top {
				if k == i || k == j {
					continue
				}
				ab := math.Hypot(b.x-a.x, b.y-a.y)
				ac := math.Hypot(c.x-a.x, c.y-a.y)
				bc := math.Hypot(c.x-b.x, c.y-b.y)
				if bc < math.Max(ab, ac) || ab == 0 || ac == 0 {
					continue
				}
				cross := (b.x-a.x)*(c.y-a.y) - (b.y-a.y)*(c.x-a.x)
				if cross <= 0 {
					continue
				}
				minMod := math.Min(a.module, math.Min(b.module, c.module))
				maxMod := math.Max(a.module, math.Max(b.module, c.module))
				if maxMod > 1.8*minMod || minMod <= 0 {
					continue
				}
				ratio := ab / ac
				if ratio < 0.6 || ratio > 1.6 {
					continue
				}
				cosVal := ((b.x-a.x)*(c.x-a.x) + (b.y-a.y)*(c.y-a.y)) / (ab * ac)
				if math.Abs(cosVal) > 0.5 {
					continue
				}
				apart := (ab + ac) / 2.0 / ((a.module + b.module + c.module) / 3.0)
				if apart < 25 || apart > 55 {
					continue
				}
				cost := math.Abs(math.Log(apart/38.0)) + math.Abs(cosVal) + math.Abs(math.Log(ab/ac))
				triples = append(triples, scoredTriple{cost: cost, triple: [3]*finder{a, b, c}})
			}
		}
	}
	sort.Slice(triples, func(i, j int) bool {
		return triples[i].cost < triples[j].cost
	})
	n := minInt(6, len(triples))
	out := make([][3]*finder, n)
	for i := 0; i < n; i++ {
		out[i] = triples[i].triple
	}
	return out
}

type patternPoint struct {
	dx, dy int
	weight float64
}

var (
	finderPoints = makePatternPoints(4, func(ring int) bool {
		return ring == 2 || ring == 4
	})
	alignmentPoints = makePatternPoints(2, func(ring int) bool {
		return ring == 1
	})
)

func makePatternPoints(radius int, light func(int) bool) []patternPoint {
	pts := make([]patternPoint, 0, (2*radius+1)*(2*radius+1))
	sum := 0.0
	for i := -radius; i <= radius; i++ {
		for j := -radius; j <= radius; j++ {
			w := 1.0
			if light(maxInt(absInt(i), absInt(j))) {
				w = 0.0
			}
			pts = append(pts, patternPoint{dx: j, dy: i, weight: w})
			sum += w
		}
	}
	mean := sum / float64(len(pts))
	for i := range pts {
		pts[i].weight -= mean
	}
	return pts
}

func refinePattern(img grayImage, tr homography, points []patternPoint, mx, my int, search, step float64) (float64, pt2, bool) {
	steps := int(math.Round(search / step))
	var weightNorm float64
	for _, p := range points {
		weightNorm += p.weight * p.weight
	}
	weightNorm = math.Sqrt(weightNorm * float64(len(points)))

	bestScore := math.Inf(-1)
	var bestDx, bestDy float64
	hasBest := false

	for sy := -steps; sy <= steps; sy++ {
		for sx := -steps; sx <= steps; sx++ {
			dx, dy := float64(sx)*step, float64(sy)*step
			var sum, sq, weighted float64
			for _, p := range points {
				x, y := tr.apply(float64(mx+p.dx)+0.5+dx, float64(my+p.dy)+0.5+dy)
				v, ok := img.at(x, y)
				if !ok {
					return 0, pt2{}, false
				}
				sum += v
				sq += v * v
				weighted += p.weight * v
			}
			n := float64(len(points))
			mean := sum / n
			dev := math.Sqrt(math.Max(0, sq/n-mean*mean))
			if dev < 1e-6 {
				continue
			}
			score := -weighted / (dev * weightNorm)
			if !hasBest || score > bestScore {
				hasBest = true
				bestScore = score
				bestDx, bestDy = dx, dy
			}
		}
	}
	if !hasBest {
		return 0, pt2{}, false
	}
	cx, cy := tr.apply(float64(mx)+0.5+bestDx, float64(my)+0.5+bestDy)
	return bestScore, pt2{x: cx, y: cy}, true
}

func fitQuality(img grayImage, tr homography) float64 {
	known := stickerTemplate.known
	var n float64
	var sv, sk, svv, skk, svk float64
	for _, idx := range stickerTemplate.knownModules {
		x, y := tr.apply(float64(idx%qrN)+0.5, float64(idx/qrN)+0.5)
		v, ok := img.at(x, y)
		if !ok {
			return -1
		}
		k := -float64(known[idx])
		n++
		sv += v
		sk += k
		svv += v * v
		skk += k * k
		svk += v * k
	}
	cov := svk - sv*sk/n
	vv := svv - sv*sv/n
	kk := skk - sk*sk/n
	if vv <= 0 || kk <= 0 {
		return -1
	}
	return cov / math.Sqrt(vv*kk)
}

func locateCode(img grayImage, dark []uint8) (homography, bool) {
	finders := findFinders(dark, img.width, img.height)
	if len(finders) < 3 {
		return homography{}, false
	}
	corners := [3][2]int{{3, 3}, {41, 3}, {3, 41}}
	cornerCentres := []pt2{{3.5, 3.5}, {41.5, 3.5}, {3.5, 41.5}}

	bestScore := math.Inf(-1)
	var best []pt2
	for _, triple := range pickTriples(finders) {
		tr, ok := fitHomography(cornerCentres, []pt2{
			{triple[0].x, triple[0].y},
			{triple[1].x, triple[1].y},
			{triple[2].x, triple[2].y},
		})
		if !ok {
			continue
		}
		worst := math.Inf(1)
		centres := make([]pt2, 0, 3)
		for _, c := range corners {
			score, pt, ok := refinePattern(img, tr, finderPoints, c[0], c[1], 1, 0.25)
			if !ok {
				break
			}
			if score < worst {
				worst = score
			}
			centres = append(centres, pt)
		}
		if len(centres) < 3 {
			continue
		}
		if best == nil || worst > bestScore {
			bestScore = worst
			best = centres
		}
	}
	if best == nil || bestScore < 0.3 {
		return homography{}, false
	}

	rough, ok := fitHomography(cornerCentres, best)
	if !ok {
		return homography{}, false
	}
	var from, to []pt2
	for _, c := range corners {
		_, pt, ok := refinePattern(img, rough, finderPoints, c[0], c[1], 0.25, 0.125)
		if !ok {
			return homography{}, false
		}
		from = append(from, pt2{float64(c[0]) + 0.5, float64(c[1]) + 0.5})
		to = append(to, pt)
	}

	tr, ok := fitHomography(from, to)
	if !ok {
		return homography{}, false
	}
	fits := []homography{tr}

	if score, pt, ok := refinePattern(img, tr, alignmentPoints, 38, 38, 1.5, 0.125); ok && score > 0.5 {
		from = append(from, pt2{38.5, 38.5})
		to = append(to, pt)
		if fit, ok := fitHomography(from, to); ok {
			tr = fit
			fits = append(fits, fit)
		}
	}

	before := len(from)
	for _, a := range [][2]int{{22, 6}, {6, 22}, {38, 22}, {22, 38}} {
		if score, pt, ok := refinePattern(img, tr, alignmentPoints, a[0], a[1], 0.5, 0.125); ok && score > 0.4 {
			from = append(from, pt2{float64(a[0]) + 0.5, float64(a[1]) + 0.5})
			to = append(to, pt)
		}
	}
	if len(from) > before && len(from) >= 4 {
		if fit, ok := fitHomography(from, to); ok {
			fits = append(fits, fit)
		}
	}

	bestFit := fits[0]
	chosenQuality := fitQuality(img, fits[0])
	for _, fit := range fits[1:] {
		if q := fitQuality(img, fit); q > chosenQuality {
			chosenQuality = q
			bestFit = fit
		}
	}
	return bestFit, true
}

func sampleModules(img grayImage, tr homography) ([]float64, bool) {
	offsets := [3]float64{-0.2, 0.0, 0.2}
	out := make([]float64, qrSampledSide*qrSampledSide)
	for r := -qrMargin; r < qrN+qrMargin; r++ {
		for c := -qrMargin; c < qrN+qrMargin; c++ {
			sum := 0.0
			for _, dy := range offsets {
				for _, dx := range offsets {
					x, y := tr.apply(float64(c)+0.5+dx, float64(r)+0.5+dy)
					v, ok := img.at(x, y)
					if !ok {
						return nil, false
					}
					sum += v
				}
			}
			out[(r+qrMargin)*qrSampledSide+c+qrMargin] = sum / 9.0
		}
	}
	return out, true
}

func equaliseModules(samples []float64) ([]float64, int, bool) {
	tpl := stickerTemplate
	sampleAt := func(r, c int) float64 {
		return samples[(r+qrMargin)*qrSampledSide+c+qrMargin]
	}

	var dark, light float64
	var darkCount, lightCount int
	for _, idx := range tpl.knownModules {
		v := sampleAt(idx/qrN, idx%qrN)
		if tpl.known[idx] == 1 {
			dark += v
			darkCount++
		} else {
			light += v
			lightCount++
		}
	}
	dark /= float64(darkCount)
	light /= float64(lightCount)
	if light-dark < 5 {
		return nil, 0, false
	}
	plain := func(r, c int) float64 {
		return clampFloat(((dark+light)/2-sampleAt(r, c))/(light-dark)*2, -1.5, 1.5)
	}

	bestMask := 0
	maskScore := math.Inf(-1)
	for m := 0; m < 8; m++ {
		fb := formatBits(m)
		score := 0.0
		for _, copyLocs := range formatModules {
			for k := 0; k < 15; k++ {
				r, c := copyLocs[k][0], copyLocs[k][1]
				sign := -1.0
				if (fb>>uint(14-k))&1 == 1 {
					sign = 1.0
				}
				score += plain(r, c) * sign
			}
		}
		if score > maskScore {
			maskScore = score
			bestMask = m
		}
	}

	type pilot struct {
		idx    int
		target float64
	}
	pilots := make([]pilot, 0, len(tpl.knownModules)+len(tpl.data))
	for _, idx := range tpl.knownModules {
		t := -1.0
		if tpl.known[idx] == 1 {
			t = 1.0
		}
		pilots = append(pilots, pilot{idx: idx, target: t})
	}
	for k, idx := range tpl.data {
		if tpl.isDependent[k] == 1 || inLogo(idx/qrN, idx%qrN) {
			continue
		}
		bit := int(tpl.bits[k])
		if qrMasked(bestMask, idx/qrN, idx%qrN) {
			bit ^= 1
		}
		t := -1.0
		if bit == 1 {
			t = 1.0
		}
		pilots = append(pilots, pilot{idx: idx, target: t})
	}

	var mean, squares float64
	for _, v := range samples {
		mean += v
		squares += v * v
	}
	nSamples := float64(len(samples))
	mean /= nSamples
	dev := math.Sqrt(math.Max(1e-9, squares/nSamples-mean*mean))
	z := make([]float64, len(samples))
	for i, v := range samples {
		z[i] = (v - mean) / dev
	}

	const features = 26
	featuresOf := func(idx int, out *[features]float64) {
		r, c := idx/qrN, idx%qrN
		k := 0
		for dr := -2; dr <= 2; dr++ {
			row := (r+dr+qrMargin)*qrSampledSide + qrMargin + c
			for dc := -2; dc <= 2; dc++ {
				out[k] = z[row+dc]
				k++
			}
		}
		out[k] = 1
	}

	normal := make([][]float64, features)
	for i := range normal {
		normal[i] = make([]float64, features)
	}
	rhs := make([]float64, features)
	var f [features]float64
	for _, p := range pilots {
		featuresOf(p.idx, &f)
		for a := 0; a < features; a++ {
			fa := f[a]
			row := normal[a]
			for b := a; b < features; b++ {
				row[b] += fa * f[b]
			}
			rhs[a] += fa * p.target
		}
	}
	for a := 0; a < features; a++ {
		normal[a][a] += 1e-3
		for b := 0; b < a; b++ {
			normal[a][b] = normal[b][a]
		}
	}
	weights, ok := solveLinear(normal, rhs)
	if !ok {
		return nil, 0, false
	}

	values := make([]float64, qrN*qrN)
	for i := 0; i < qrN*qrN; i++ {
		if inLogo(i/qrN, i%qrN) {
			continue
		}
		featuresOf(i, &f)
		v := 0.0
		for a := 0; a < features; a++ {
			v += f[a] * weights[a]
		}
		values[i] = clampFloat(v, -1.5, 1.5)
	}
	return values, bestMask, true
}

func digitsFromBits(b uint64) (string, bool) {
	var sb strings.Builder
	sb.Grow(15)
	luhn := 0
	for g := 0; g < 5; g++ {
		val := 0
		for i := 0; i < 10; i++ {
			val = (val << 1) | int((b>>uint(10*g+i))&1)
		}
		if val > 999 {
			return "", false
		}
		group := fmt.Sprintf("%03d", val)
		sb.WriteString(group)
		for i := 0; i < 3; i++ {
			d := int(group[i] - '0')
			if (14-(3*g+i))%2 == 1 {
				d *= 2
				if d > 9 {
					d -= 9
				}
			}
			luhn += d
		}
	}
	if luhn%10 != 0 {
		return "", false
	}
	return sb.String(), true
}

func readIMEI(values []float64, mask int) (string, bool) {
	tpl := stickerTemplate
	depCount := len(tpl.dependent)

	agree, total := 0.0, 0.0
	for k, idx := range tpl.data {
		if tpl.isDependent[k] == 1 {
			continue
		}
		v := values[idx]
		if v == 0 {
			continue
		}
		dark := int(tpl.bits[k])
		if qrMasked(mask, idx/qrN, idx%qrN) {
			dark ^= 1
		}
		absV := math.Abs(v)
		total += absV
		if (v > 0) == (dark == 1) {
			agree += absV
		}
	}
	if total == 0 || agree/total < minTemplateAgreement {
		return "", false
	}

	evidence := make([]float64, depCount)
	base := make([]uint8, depCount)
	observed := make([]uint8, depCount)
	absSum := 0.0
	for p := 0; p < depCount; p++ {
		k := tpl.dependent[p]
		idx := tpl.data[k]
		v := values[idx]
		if qrMasked(mask, idx/qrN, idx%qrN) {
			evidence[p] = -v
		} else {
			evidence[p] = v
		}
		base[p] = tpl.bits[k]
		obsBit := uint8(0)
		if evidence[p] > 0 {
			obsBit = 1
		}
		observed[p] = obsBit ^ base[p]
		absSum += math.Abs(v)
	}
	if absSum == 0 {
		return "", false
	}

	order := make([]int, depCount)
	for i := range order {
		order[i] = i
	}
	sort.Slice(order, func(i, j int) bool {
		return math.Abs(evidence[order[i]]) > math.Abs(evidence[order[j]])
	})

	type pivotEntry struct {
		vector  uint64
		sources uint64
	}
	pivots := make(map[int]pivotEntry, qrImeiBits)
	chosen := make([]int, 0, qrImeiBits)
	for _, p := range order {
		vec := tpl.columns[p]
		src := uint64(1) << uint(len(chosen))
		for bit, pe := range pivots {
			if (vec>>uint(bit))&1 == 1 {
				vec ^= pe.vector
				src ^= pe.sources
			}
		}
		if vec == 0 {
			continue
		}
		bit := bits.Len64(vec) - 1
		for key, pe := range pivots {
			if (pe.vector>>uint(bit))&1 == 1 {
				pivots[key] = pivotEntry{
					vector:  pe.vector ^ vec,
					sources: pe.sources ^ src,
				}
			}
		}
		pivots[bit] = pivotEntry{vector: vec, sources: src}
		chosen = append(chosen, p)
		if len(chosen) == qrImeiBits {
			break
		}
	}
	if len(chosen) < qrImeiBits {
		return "", false
	}

	var flips [qrImeiBits]uint64
	for bit, pe := range pivots {
		for j := 0; j < qrImeiBits; j++ {
			if (pe.sources>>uint(j))&1 == 1 {
				flips[j] |= uint64(1) << uint(bit)
			}
		}
	}
	var solved uint64
	for j := 0; j < qrImeiBits; j++ {
		if observed[chosen[j]] == 1 {
			solved ^= flips[j]
		}
	}

	score := func(candidate uint64) float64 {
		sum := 0.0
		for p := 0; p < depCount; p++ {
			parity := uint8(bits.OnesCount64(tpl.columns[p]&candidate) & 1)
			bit := parity ^ base[p]
			if bit == 1 {
				sum += evidence[p]
			} else {
				sum -= evidence[p]
			}
		}
		return sum / absSum
	}

	best := ""
	bestScore := math.Inf(-1)
	secondScore := math.Inf(-1)
	consider := func(candidate uint64) {
		digits, ok := digitsFromBits(candidate)
		if !ok {
			return
		}
		s := score(candidate)
		if s > bestScore {
			secondScore = bestScore
			bestScore = s
			best = digits
		} else if s > secondScore {
			secondScore = s
		}
	}

	consider(solved)
	for a := 0; a < qrImeiBits; a++ {
		consider(solved ^ flips[a])
		for b := a + 1; b < qrImeiBits; b++ {
			consider(solved ^ flips[a] ^ flips[b])
		}
	}

	if best == "" || bestScore < minTemplateScore || bestScore-secondScore < minTemplateLead {
		return "", false
	}
	return best, true
}

func absInt(x int) int {
	if x < 0 {
		return -x
	}
	return x
}

func minInt(a, b int) int {
	if a < b {
		return a
	}
	return b
}

func maxInt(a, b int) int {
	if a > b {
		return a
	}
	return b
}

func clampFloat(v, lo, hi float64) float64 {
	if v < lo {
		return lo
	}
	if v > hi {
		return hi
	}
	return v
}
