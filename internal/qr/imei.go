package qr

import "errors"

var (
	ErrUnsupported = errors.New("当前精简版未内置二维码图片解析，请直接粘贴二维码链接或输入 15 位 IMEI")
	ErrNoQRFound   = errors.New("未能从图片中识别出空调二维码，请确认照片清晰或直接输入 15 位 IMEI")
)

// ParseIMEI extracts the first 15-digit IMEI from a raw IMEI string or scanned QR URL.
func ParseIMEI(raw string) (string, bool) {
	run := 0
	for i := 0; i < len(raw); i++ {
		if raw[i] >= '0' && raw[i] <= '9' {
			run++
			if run == 15 {
				return raw[i-14 : i+1], true
			}
		} else {
			run = 0
		}
	}
	return "", false
}

// IsValidLuhn checks standard 15-digit IMEI Luhn checksum.
func IsValidLuhn(digits string) bool {
	if len(digits) != 15 {
		return false
	}
	sum := 0
	for i := 0; i < 15; i++ {
		c := digits[i]
		if c < '0' || c > '9' {
			return false
		}
		d := int(c - '0')
		if (14-i)%2 == 1 {
			d *= 2
			if d > 9 {
				d -= 9
			}
		}
		sum += d
	}
	return sum%10 == 0
}
