//go:build lite

package web

import (
	"bytes"
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestQRDecodeEndpointLiteReturns501(t *testing.T) {
	env := newTestEnv(t)
	req := httptest.NewRequest("POST", "/api/qr/decode", bytes.NewReader([]byte("x")))
	req.Header.Set(csrfHeaderName, "1")
	rec := httptest.NewRecorder()
	env.srv.ServeHTTP(rec, req)

	if rec.Code != http.StatusNotImplemented {
		t.Fatalf("expected 501 in lite build, got %d: %s", rec.Code, rec.Body.String())
	}
}
