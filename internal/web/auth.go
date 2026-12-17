package web

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"net"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"
)

const (
	sessionCookieName = "xdu_ac_session"
	sessionMaxAgeSec  = 30 * 24 * 3600
	csrfHeaderName    = "X-Requested-With"

	loginMaxFailures = 5
	loginWindow      = 10 * time.Minute
	loginLockout     = 15 * time.Minute
	maxTrackedIPs    = 512
)

func signSession(secret string, expUnix int64) string {
	expStr := strconv.FormatInt(expUnix, 10)
	mac := hmac.New(sha256.New, []byte(secret))
	mac.Write([]byte(expStr))
	return expStr + "." + hex.EncodeToString(mac.Sum(nil))
}

func verifySessionCookie(token, secret string, now time.Time) bool {
	if token == "" || secret == "" {
		return false
	}
	dot := strings.IndexByte(token, '.')
	if dot <= 0 || dot == len(token)-1 {
		return false
	}
	expStr := token[:dot]
	sigHex := token[dot+1:]

	expUnix, err := strconv.ParseInt(expStr, 10, 64)
	if err != nil || expUnix < now.Unix() {
		return false
	}
	gotSig, err := hex.DecodeString(sigHex)
	if err != nil {
		return false
	}

	mac := hmac.New(sha256.New, []byte(secret))
	mac.Write([]byte(expStr))
	wantSig := mac.Sum(nil)
	return hmac.Equal(gotSig, wantSig)
}

func isSecureRequest(r *http.Request) bool {
	if r.TLS != nil {
		return true
	}
	return strings.EqualFold(r.Header.Get("X-Forwarded-Proto"), "https")
}

func setSessionCookie(w http.ResponseWriter, r *http.Request, secret string, now time.Time) {
	exp := now.Add(sessionMaxAgeSec * time.Second).Unix()
	http.SetCookie(w, &http.Cookie{
		Name:     sessionCookieName,
		Value:    signSession(secret, exp),
		Path:     "/",
		MaxAge:   sessionMaxAgeSec,
		HttpOnly: true,
		SameSite: http.SameSiteStrictMode,
		Secure:   isSecureRequest(r),
	})
}

func clearSessionCookie(w http.ResponseWriter, r *http.Request) {
	http.SetCookie(w, &http.Cookie{
		Name:     sessionCookieName,
		Value:    "",
		Path:     "/",
		MaxAge:   -1,
		Expires:  time.Unix(0, 0),
		HttpOnly: true,
		SameSite: http.SameSiteStrictMode,
		Secure:   isSecureRequest(r),
	})
}

func (s *Server) isAuthenticated(r *http.Request) bool {
	if !s.store.HasPassword() {
		return true
	}
	c, err := r.Cookie(sessionCookieName)
	if err != nil {
		return false
	}
	return verifySessionCookie(c.Value, s.store.SessionSecret(), s.now())
}

func hasCSRFHeader(r *http.Request) bool {
	return r.Header.Get(csrfHeaderName) == "1"
}

func clientIP(r *http.Request) string {
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		return r.RemoteAddr
	}
	return host
}

type failRecord struct {
	count       int
	windowStart time.Time
	lockedUntil time.Time
}

type loginLimiter struct {
	mu      sync.Mutex
	records map[string]*failRecord
}

func newLoginLimiter() *loginLimiter {
	return &loginLimiter{
		records: make(map[string]*failRecord),
	}
}

func (l *loginLimiter) check(ip string, now time.Time) (int, bool) {
	l.mu.Lock()
	defer l.mu.Unlock()
	rec, ok := l.records[ip]
	if !ok {
		return 0, true
	}
	if now.Before(rec.lockedUntil) {
		secs := int(rec.lockedUntil.Sub(now).Seconds())
		if secs < 1 {
			secs = 1
		}
		return secs, false
	}
	if now.Sub(rec.windowStart) > loginWindow {
		delete(l.records, ip)
	}
	return 0, true
}

func (l *loginLimiter) fail(ip string, now time.Time) (int, bool) {
	l.mu.Lock()
	defer l.mu.Unlock()

	if len(l.records) >= maxTrackedIPs {
		for k, v := range l.records {
			if now.After(v.lockedUntil) && now.Sub(v.windowStart) > loginWindow {
				delete(l.records, k)
			}
		}
		if len(l.records) >= maxTrackedIPs {
			for k := range l.records {
				delete(l.records, k)
				break
			}
		}
	}

	rec, ok := l.records[ip]
	if !ok || now.Sub(rec.windowStart) > loginWindow {
		rec = &failRecord{windowStart: now}
		l.records[ip] = rec
	}
	rec.count++
	if rec.count >= loginMaxFailures {
		rec.lockedUntil = now.Add(loginLockout)
		rec.count = 0
		return int(loginLockout.Seconds()), true
	}
	return 0, false
}

func (l *loginLimiter) reset(ip string) {
	l.mu.Lock()
	defer l.mu.Unlock()
	delete(l.records, ip)
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(status)
	if v != nil {
		_ = encodeJSON(w, v)
	}
}

func writeErr(w http.ResponseWriter, status int, msg string) {
	writeJSON(w, status, map[string]string{"error": msg})
}

func (s *Server) requireWrite(next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if !hasCSRFHeader(r) {
			writeErr(w, http.StatusForbidden, fmt.Sprintf("缺少 %s 请求头", csrfHeaderName))
			return
		}
		if !s.isAuthenticated(r) {
			writeErr(w, http.StatusUnauthorized, "请先输入管理密码登录")
			return
		}
		next(w, r)
	}
}

func (s *Server) requireRead(next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if !s.isAuthenticated(r) {
			writeErr(w, http.StatusUnauthorized, "请先输入管理密码登录")
			return
		}
		next(w, r)
	}
}
