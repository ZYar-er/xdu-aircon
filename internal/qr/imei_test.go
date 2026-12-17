package qr

import "testing"

func TestParseIMEIAndLuhn(t *testing.T) {
	if imei, ok := ParseIMEI("https://gxkt.juhaolian.cn?imei=861234567890127&foo=bar"); !ok || imei != "861234567890127" {
		t.Fatalf("expected 861234567890127 from URL, got %q ok=%v", imei, ok)
	}
	if imei, ok := ParseIMEI("  861234567890127 "); !ok || imei != "861234567890127" {
		t.Fatalf("expected 861234567890127, got %q ok=%v", imei, ok)
	}
	if _, ok := ParseIMEI("12345"); ok {
		t.Fatal("short number should not parse as IMEI")
	}
	if !IsValidLuhn("861234567890127") {
		t.Fatal("expected 861234567890127 to pass Luhn")
	}
	if IsValidLuhn("861234567890128") {
		t.Fatal("expected 861234567890128 to fail Luhn")
	}
}
