package web

import (
	"bytes"
	"compress/gzip"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/ZYar-er/xdu-aircon/internal/aircon"
	"github.com/ZYar-er/xdu-aircon/internal/config"
	"github.com/ZYar-er/xdu-aircon/internal/scheduler"
)

type webTestEnv struct {
	srv      *Server
	store    *config.Store
	upstream *httptest.Server
}

func newTestEnv(t *testing.T) *webTestEnv {
	t.Helper()
	now := int64(1766000000)
	power := 0
	temp := 23
	mode := 1

	upMux := http.NewServeMux()
	upMux.HandleFunc(aircon.StateEndpoint, func(w http.ResponseWriter, r *http.Request) {
		imei := r.URL.Query().Get("imei")
		_ = json.NewEncoder(w).Encode(map[string]any{
			"success": true,
			"result": map[string]any{
				"imei":            imei,
				"switchStatus":    power,
				"runMode":         mode,
				"tempSet":         temp,
				"indoorTemp":      14.5,
				"windSpeed":       0,
				"verticalSwing":   0,
				"strongMode":      0,
				"electricHeating": 0,
				"electricAmount":  1234,
				"timestamp":       now - 5,
			},
		})
	})
	upMux.HandleFunc(aircon.CmdEndpoint, func(w http.ResponseWriter, r *http.Request) {
		var body map[string]any
		_ = json.NewDecoder(r.Body).Decode(&body)
		if v, ok := body["switchStatus"].(float64); ok {
			power = int(v)
		}
		if v, ok := body["tempSet"].(float64); ok {
			temp = int(v)
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"success": true})
	})
	upstream := httptest.NewServer(upMux)
	t.Cleanup(upstream.Close)

	store, err := config.OpenStore(t.TempDir(), "Asia/Shanghai")
	if err != nil {
		t.Fatal(err)
	}
	client := aircon.NewClient()
	client.Host = upstream.URL
	client.Clock = func() time.Time { return time.Unix(now, 0) }
	svc := aircon.NewService(client)
	svc.SetClock(func() time.Time { return time.Unix(now, 0) })
	svc.SetSleep(func(context.Context, time.Duration) error { return nil })

	sched := scheduler.New(store, svc)
	sched.SetClock(func() time.Time { return time.Unix(now, 0) })

	srv := NewServer(store, svc, sched, "0.1.0-test", "abc123")
	srv.SetClock(func() time.Time { return time.Unix(now, 0) })
	return &webTestEnv{srv: srv, store: store, upstream: upstream}
}

func doReq(t *testing.T, h http.Handler, method, path string, body any, cookies []*http.Cookie, csrf bool, remoteAddr string) *httptest.ResponseRecorder {
	t.Helper()
	var reader *bytes.Reader
	if body != nil {
		b, err := json.Marshal(body)
		if err != nil {
			t.Fatal(err)
		}
		reader = bytes.NewReader(b)
	} else {
		reader = bytes.NewReader(nil)
	}
	req := httptest.NewRequest(method, path, reader)
	if remoteAddr != "" {
		req.RemoteAddr = remoteAddr
	} else {
		req.RemoteAddr = "192.168.1.50:54321"
	}
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	if csrf {
		req.Header.Set(csrfHeaderName, "1")
	}
	for _, c := range cookies {
		req.AddCookie(c)
	}
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	return rec
}

func TestStaticAndMetaAndHealth(t *testing.T) {
	env := newTestEnv(t)

	for _, p := range []string{"/", "/assets/app.css", "/assets/app.js", "/assets/favicon.svg"} {
		rec := doReq(t, env.srv, "GET", p, nil, nil, false, "")
		if rec.Code != http.StatusOK {
			t.Fatalf("GET %s expected 200, got %d", p, rec.Code)
		}
		if rec.Header().Get("Content-Encoding") != "" {
			t.Fatalf("GET %s without Accept-Encoding should not be gzip-encoded", p)
		}
		if p == "/" && !strings.Contains(rec.Body.String(), "xdu-aircon") {
			t.Fatalf("GET / expected readable HTML body")
		}
		if p == "/assets/app.css" && len(rec.Body.Bytes()) == 0 {
			t.Fatalf("GET /assets/app.css returned empty body")
		}

		// With Accept-Encoding: gzip
		req := httptest.NewRequest("GET", p, nil)
		req.Header.Set("Accept-Encoding", "gzip, deflate")
		gzRec := httptest.NewRecorder()
		env.srv.ServeHTTP(gzRec, req)
		if gzRec.Code != http.StatusOK {
			t.Fatalf("GET %s (gzip) expected 200, got %d", p, gzRec.Code)
		}
		if gzRec.Header().Get("Content-Encoding") == "gzip" {
			gr, err := gzip.NewReader(bytes.NewReader(gzRec.Body.Bytes()))
			if err != nil {
				t.Fatalf("GET %s invalid gzip payload: %v", p, err)
			}
			plain, err := io.ReadAll(gr)
			_ = gr.Close()
			if err != nil {
				t.Fatalf("GET %s gzip read error: %v", p, err)
			}
			if !bytes.Equal(plain, rec.Body.Bytes()) {
				t.Fatalf("GET %s gunzipped body differs from plain fallback", p)
			}
		}

		// With Accept-Encoding: gzip;q=0 -> must NOT return gzip
		reqNoGz := httptest.NewRequest("GET", p, nil)
		reqNoGz.Header.Set("Accept-Encoding", "gzip;q=0")
		noGzRec := httptest.NewRecorder()
		env.srv.ServeHTTP(noGzRec, reqNoGz)
		if noGzRec.Code != http.StatusOK || noGzRec.Header().Get("Content-Encoding") != "" {
			t.Fatalf("GET %s with gzip;q=0 expected plain 200, got %d encoding=%q", p, noGzRec.Code, noGzRec.Header().Get("Content-Encoding"))
		}
	}
	if rec := doReq(t, env.srv, "GET", "/healthz", nil, nil, false, ""); rec.Code != http.StatusNoContent {
		t.Fatalf("GET /healthz expected 204, got %d", rec.Code)
	}

	rec := doReq(t, env.srv, "GET", "/api/meta", nil, nil, false, "")
	if rec.Code != http.StatusOK {
		t.Fatalf("GET /api/meta expected 200, got %d", rec.Code)
	}
	var meta map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &meta); err != nil {
		t.Fatal(err)
	}
	if meta["auth_required"] != false || meta["imei_configured"] != false {
		t.Fatalf("unexpected initial meta: %+v", meta)
	}
}

func TestSettingsIMEIExtractionAndControlAndSchedules(t *testing.T) {
	env := newTestEnv(t)

	// CSRF check on mutating endpoint
	rec := doReq(t, env.srv, "POST", "/api/pause", map[string]any{"pause_all": true}, nil, false, "")
	if rec.Code != http.StatusForbidden {
		t.Fatalf("expected 403 without CSRF header, got %d", rec.Code)
	}

	// Paste full WeChat QR URL -> extracts 15-digit IMEI
	rec = doReq(t, env.srv, "PUT", "/api/settings", map[string]any{
		"imei": "https://gxkt.juhaolian.cn?imei=861234567890127",
	}, nil, true, "")
	if rec.Code != http.StatusOK {
		t.Fatalf("PUT /api/settings expected 200, got %d: %s", rec.Code, rec.Body.String())
	}
	if env.store.Snapshot().IMEI != "861234567890127" {
		t.Fatalf("expected extracted IMEI, got %q", env.store.Snapshot().IMEI)
	}

	// Test connectivity
	rec = doReq(t, env.srv, "POST", "/api/settings/test", map[string]any{}, nil, true, "")
	if rec.Code != http.StatusOK {
		t.Fatalf("POST /api/settings/test expected 200, got %d: %s", rec.Code, rec.Body.String())
	}

	// Refresh & Control
	rec = doReq(t, env.srv, "POST", "/api/refresh", map[string]any{}, nil, true, "")
	if rec.Code != http.StatusOK {
		t.Fatalf("POST /api/refresh expected 200, got %d", rec.Code)
	}
	rec = doReq(t, env.srv, "POST", "/api/control", map[string]any{"power": true, "temperature": 25}, nil, true, "")
	if rec.Code != http.StatusOK {
		t.Fatalf("POST /api/control expected 200, got %d: %s", rec.Code, rec.Body.String())
	}
	if !strings.Contains(rec.Body.String(), `"power":true`) || !strings.Contains(rec.Body.String(), `"temperature":25`) {
		t.Fatalf("unexpected control response: %s", rec.Body.String())
	}

	// Schedule CRUD + Toggle + Skip + PauseAll
	rec = doReq(t, env.srv, "POST", "/api/schedules", map[string]any{
		"name":     "冬早预热",
		"kind":     "weekly",
		"clock":    "06:35",
		"weekdays": []int{1, 2, 3, 4, 5},
		"action":   map[string]any{"power": true, "mode": "heat", "temperature": 25, "heating": true},
	}, nil, true, "")
	if rec.Code != http.StatusCreated {
		t.Fatalf("POST /api/schedules expected 201, got %d: %s", rec.Code, rec.Body.String())
	}
	var created struct {
		ID string `json:"id"`
	}
	_ = json.Unmarshal(rec.Body.Bytes(), &created)

	rec = doReq(t, env.srv, "POST", "/api/schedules/"+created.ID+"/skip", map[string]any{}, nil, true, "")
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"skipped_next":true`) {
		t.Fatalf("skip failed: %d %s", rec.Code, rec.Body.String())
	}

	rec = doReq(t, env.srv, "POST", "/api/schedules/"+created.ID+"/toggle", map[string]any{"enabled": false}, nil, true, "")
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"enabled":false`) {
		t.Fatalf("toggle failed: %d %s", rec.Code, rec.Body.String())
	}

	rec = doReq(t, env.srv, "DELETE", "/api/schedules/"+created.ID, nil, nil, true, "")
	if rec.Code != http.StatusNoContent {
		t.Fatalf("delete failed: %d", rec.Code)
	}
}

func TestPasswordAuthAndBruteForceLockout(t *testing.T) {
	env := newTestEnv(t)

	// Enable password -> returns session cookie
	rec := doReq(t, env.srv, "PUT", "/api/settings", map[string]any{"password": "dorm-password"}, nil, true, "")
	if rec.Code != http.StatusOK {
		t.Fatalf("set password expected 200, got %d", rec.Code)
	}
	cookies := rec.Result().Cookies()
	if len(cookies) == 0 {
		t.Fatal("expected session cookie after setting password")
	}

	// Unauthenticated request -> 401
	rec = doReq(t, env.srv, "GET", "/api/schedules", nil, nil, false, "")
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("expected 401 without cookie, got %d", rec.Code)
	}

	// Authenticated request -> 200
	rec = doReq(t, env.srv, "GET", "/api/schedules", nil, cookies, false, "")
	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200 with valid cookie, got %d", rec.Code)
	}

	// 5 wrong logins from IP A -> 5th triggers 429 lockout
	for i := 1; i <= 5; i++ {
		rec = doReq(t, env.srv, "POST", "/api/login", map[string]any{"password": "bad"}, nil, true, "10.0.0.9:1111")
		if i < 5 && rec.Code != http.StatusUnauthorized {
			t.Fatalf("attempt %d expected 401, got %d", i, rec.Code)
		}
		if i == 5 && rec.Code != http.StatusTooManyRequests {
			t.Fatalf("attempt 5 expected 429, got %d", rec.Code)
		}
	}

	// Correct login from IP B succeeds
	rec = doReq(t, env.srv, "POST", "/api/login", map[string]any{"password": "dorm-password"}, nil, true, "10.0.0.10:2222")
	if rec.Code != http.StatusNoContent {
		t.Fatalf("expected 204 on valid login, got %d", rec.Code)
	}
	ipBCookies := rec.Result().Cookies()

	// Clear password -> restores open access
	rec = doReq(t, env.srv, "PUT", "/api/settings", map[string]any{"clear_password": true}, ipBCookies, true, "10.0.0.10:2222")
	if rec.Code != http.StatusOK {
		t.Fatalf("clear password expected 200, got %d", rec.Code)
	}
	rec = doReq(t, env.srv, "GET", "/api/schedules", nil, nil, false, "")
	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200 after clearing password, got %d", rec.Code)
	}
}
