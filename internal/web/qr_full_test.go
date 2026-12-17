//go:build !lite

package web

import (
	"bytes"
	"encoding/json"
	"image"
	"image/color"
	"image/png"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestQRDecodeEndpointFullBuildInvalidImageReturns422(t *testing.T) {
	env := newTestEnv(t)

	// Build a blank PNG that won't match an XDU sticker -> verifies endpoint parses multipart & invokes decoder
	img := image.NewGray(image.Rect(0, 0, 120, 120))
	for i := range img.Pix {
		img.Pix[i] = 200
	}
	var imgBuf bytes.Buffer
	_ = png.Encode(&imgBuf, img)

	var body bytes.Buffer
	mw := multipart.NewWriter(&body)
	fw, err := mw.CreateFormFile("file", "blank.png")
	if err != nil {
		t.Fatal(err)
	}
	_, _ = fw.Write(imgBuf.Bytes())
	_ = mw.Close()

	req := httptest.NewRequest("POST", "/api/qr/decode", &body)
	req.Header.Set("Content-Type", mw.FormDataContentType())
	req.Header.Set(csrfHeaderName, "1")
	rec := httptest.NewRecorder()
	env.srv.ServeHTTP(rec, req)

	if rec.Code != http.StatusUnprocessableEntity {
		t.Fatalf("expected 422 for blank image, got %d: %s", rec.Code, rec.Body.String())
	}
	var res map[string]string
	_ = json.Unmarshal(rec.Body.Bytes(), &res)
	if res["error"] == "" {
		t.Fatal("expected error message")
	}
	_ = color.White
}
