package web

import (
	"bytes"
	"compress/gzip"
	"encoding/json"
	"errors"
	"io"
	"mime"
	"net/http"
	"path"
	"strconv"
	"strings"
	"time"

	"github.com/ZYar-er/xdu-aircon/internal/aircon"
	"github.com/ZYar-er/xdu-aircon/internal/config"
	"github.com/ZYar-er/xdu-aircon/internal/qr"
	"github.com/ZYar-er/xdu-aircon/internal/scheduler"
	"github.com/ZYar-er/xdu-aircon/internal/web/static"
)

type Server struct {
	store     *config.Store
	service   *aircon.Service
	scheduler *scheduler.Scheduler
	version   string
	commit    string
	clock     func() time.Time
	limiter   *loginLimiter
	handler   http.Handler
}

func NewServer(store *config.Store, service *aircon.Service, sched *scheduler.Scheduler, version, commit string) *Server {
	s := &Server{
		store:     store,
		service:   service,
		scheduler: sched,
		version:   version,
		commit:    commit,
		clock:     time.Now,
		limiter:   newLoginLimiter(),
	}
	s.handler = s.routes()
	return s
}

func (s *Server) SetClock(fn func() time.Time) {
	s.clock = fn
}

func (s *Server) now() time.Time {
	return s.clock()
}

func (s *Server) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	s.handler.ServeHTTP(w, r)
}

func encodeJSON(w io.Writer, v any) error {
	enc := json.NewEncoder(w)
	enc.SetEscapeHTML(true)
	return enc.Encode(v)
}

func decodeJSONBody(r *http.Request, dst any, maxBytes int64) error {
	defer r.Body.Close()
	dec := json.NewDecoder(io.LimitReader(r.Body, maxBytes))
	dec.DisallowUnknownFields()
	if err := dec.Decode(dst); err != nil {
		return err
	}
	if err := dec.Decode(&struct{}{}); err != io.EOF {
		return errors.New("请求体包含多余内容")
	}
	return nil
}

func (s *Server) routes() http.Handler {
	mux := http.NewServeMux()

	mux.HandleFunc("GET /healthz", s.handleHealth)
	mux.HandleFunc("HEAD /healthz", s.handleHealth)

	mux.HandleFunc("GET /api/meta", s.handleMeta)
	mux.HandleFunc("POST /api/login", s.handleLogin)
	mux.HandleFunc("POST /api/logout", s.handleLogout)

	mux.HandleFunc("GET /api/status", s.requireRead(s.handleStatus))
	mux.HandleFunc("POST /api/refresh", s.requireWrite(s.handleRefresh))
	mux.HandleFunc("POST /api/control", s.requireWrite(s.handleControl))

	mux.HandleFunc("GET /api/schedules", s.requireRead(s.handleListSchedules))
	mux.HandleFunc("POST /api/schedules", s.requireWrite(s.handleCreateSchedule))
	mux.HandleFunc("PUT /api/schedules/{id}", s.requireWrite(s.handleUpdateSchedule))
	mux.HandleFunc("DELETE /api/schedules/{id}", s.requireWrite(s.handleDeleteSchedule))
	mux.HandleFunc("POST /api/schedules/{id}/toggle", s.requireWrite(s.handleToggleSchedule))
	mux.HandleFunc("POST /api/schedules/{id}/skip", s.requireWrite(s.handleSkipSchedule))
	mux.HandleFunc("POST /api/pause", s.requireWrite(s.handlePauseAll))

	mux.HandleFunc("GET /api/settings", s.requireRead(s.handleGetSettings))
	mux.HandleFunc("PUT /api/settings", s.requireWrite(s.handleUpdateSettings))
	mux.HandleFunc("POST /api/settings/test", s.requireWrite(s.handleTestSettings))
	mux.HandleFunc("POST /api/qr/decode", s.requireWrite(s.handleQRDecode))

	mux.HandleFunc("GET /", s.handleStatic)
	return mux
}

func (s *Server) handleHealth(w http.ResponseWriter, _ *http.Request) {
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) handleMeta(w http.ResponseWriter, r *http.Request) {
	cfg := s.store.Snapshot()
	loc, tzName := config.LoadLocation(cfg.Timezone)
	now := s.now()
	edition := "lite"
	if qr.Supported() {
		edition = "full"
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"version":         s.version,
		"commit":          s.commit,
		"edition":         edition,
		"qr_decode":       qr.Supported(),
		"auth_required":   cfg.HasPassword(),
		"authenticated":   s.isAuthenticated(r),
		"imei_configured": cfg.IMEI != "",
		"server_time":     now.In(loc).Format("2006-01-02 15:04:05"),
		"server_unix":     now.Unix(),
		"timezone":        tzName,
		"ntp_synced":      now.Year() >= 2024,
	})
}

func (s *Server) handleLogin(w http.ResponseWriter, r *http.Request) {
	if !hasCSRFHeader(r) {
		writeErr(w, http.StatusForbidden, "缺少请求头")
		return
	}
	ip := clientIP(r)
	now := s.now()
	if retryAfter, ok := s.limiter.check(ip, now); !ok {
		w.Header().Set("Retry-After", strconv.Itoa(retryAfter))
		writeErr(w, http.StatusTooManyRequests, "尝试次数过多，请稍后再试")
		return
	}
	if !s.store.HasPassword() {
		w.WriteHeader(http.StatusNoContent)
		return
	}
	var req struct {
		Password string `json:"password"`
	}
	if err := decodeJSONBody(r, &req, 4096); err != nil {
		writeErr(w, http.StatusBadRequest, "请求格式无效")
		return
	}
	if !s.store.VerifyPassword(req.Password) {
		if lockSecs, locked := s.limiter.fail(ip, now); locked {
			w.Header().Set("Retry-After", strconv.Itoa(lockSecs))
			writeErr(w, http.StatusTooManyRequests, "密码错误次数过多，已临时锁定 15 分钟")
			return
		}
		writeErr(w, http.StatusUnauthorized, "管理密码错误")
		return
	}
	s.limiter.reset(ip)
	setSessionCookie(w, r, s.store.SessionSecret(), now)
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) handleLogout(w http.ResponseWriter, r *http.Request) {
	if !hasCSRFHeader(r) {
		writeErr(w, http.StatusForbidden, "缺少请求头")
		return
	}
	clearSessionCookie(w, r)
	w.WriteHeader(http.StatusNoContent)
}

type statusPayload struct {
	aircon.StatusView
	PauseAll   bool   `json:"pause_all"`
	Timezone   string `json:"timezone"`
	ServerUnix int64  `json:"server_unix"`
}

func (s *Server) buildStatus(cfg config.Config) statusPayload {
	_, tzName := config.LoadLocation(cfg.Timezone)
	return statusPayload{
		StatusView: s.service.Status(cfg.IMEI, cfg.StaleAfterSec),
		PauseAll:   cfg.PauseAll,
		Timezone:   tzName,
		ServerUnix: s.now().Unix(),
	}
}

func (s *Server) handleStatus(w http.ResponseWriter, _ *http.Request) {
	cfg := s.store.Snapshot()
	writeJSON(w, http.StatusOK, s.buildStatus(cfg))
}

func (s *Server) handleRefresh(w http.ResponseWriter, r *http.Request) {
	cfg := s.store.Snapshot()
	if cfg.IMEI == "" {
		writeErr(w, http.StatusBadRequest, "请先在设置中配置空调 IMEI")
		return
	}
	view, _ := s.service.Refresh(r.Context(), cfg.IMEI, cfg.StaleAfterSec)
	_, tzName := config.LoadLocation(cfg.Timezone)
	writeJSON(w, http.StatusOK, statusPayload{
		StatusView: view,
		PauseAll:   cfg.PauseAll,
		Timezone:   tzName,
		ServerUnix: s.now().Unix(),
	})
}

func (s *Server) handleControl(w http.ResponseWriter, r *http.Request) {
	cfg := s.store.Snapshot()
	if cfg.IMEI == "" {
		writeErr(w, http.StatusBadRequest, "请先在设置中配置空调 IMEI")
		return
	}
	var action aircon.Action
	if err := decodeJSONBody(r, &action, 4096); err != nil {
		writeErr(w, http.StatusBadRequest, "控制指令格式无效")
		return
	}
	if err := action.Validate(); err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	if _, err := s.service.Apply(r.Context(), cfg.IMEI, action, cfg.StaleAfterSec, aircon.DefaultOpTimeout); err != nil {
		writeErr(w, http.StatusBadGateway, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, s.buildStatus(cfg))
}

func (s *Server) handleListSchedules(w http.ResponseWriter, _ *http.Request) {
	cfg := s.store.Snapshot()
	views, next := s.scheduler.SnapshotViews()
	_, tzName := config.LoadLocation(cfg.Timezone)
	writeJSON(w, http.StatusOK, map[string]any{
		"pause_all":                cfg.PauseAll,
		"imei_configured":          cfg.IMEI != "",
		"timezone":                 tzName,
		"server_unix":              s.now().Unix(),
		"default_retry_window_sec": cfg.DefaultRetryWindowSec,
		"next":                     next,
		"schedules":                views,
	})
}

type scheduleReq struct {
	Name             string        `json:"name"`
	Enabled          *bool         `json:"enabled"`
	Kind             string        `json:"kind"`
	Clock            string        `json:"clock"`
	Weekdays         []int         `json:"weekdays"`
	RunAt            string        `json:"run_at"`
	Action           aircon.Action `json:"action"`
	RetryWindowSec   int           `json:"retry_window_sec"`
	RetryIntervalSec int           `json:"retry_interval_sec"`
}

func (s *Server) findView(id string) (scheduler.ScheduleView, bool) {
	views, _ := s.scheduler.SnapshotViews()
	for _, v := range views {
		if v.ID == id {
			return v, true
		}
	}
	return scheduler.ScheduleView{}, false
}

func (s *Server) handleCreateSchedule(w http.ResponseWriter, r *http.Request) {
	var req scheduleReq
	if err := decodeJSONBody(r, &req, 16*1024); err != nil {
		writeErr(w, http.StatusBadRequest, "定时任务格式无效")
		return
	}
	enabled := true
	if req.Enabled != nil {
		enabled = *req.Enabled
	}
	sc, err := s.store.AddSchedule(config.Schedule{
		Name:             req.Name,
		Enabled:          enabled,
		Kind:             req.Kind,
		Clock:            req.Clock,
		Weekdays:         req.Weekdays,
		RunAt:            req.RunAt,
		Action:           req.Action,
		RetryWindowSec:   req.RetryWindowSec,
		RetryIntervalSec: req.RetryIntervalSec,
	}, s.now().Unix())
	if err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	if view, ok := s.findView(sc.ID); ok {
		writeJSON(w, http.StatusCreated, view)
		return
	}
	writeJSON(w, http.StatusCreated, sc)
}

func (s *Server) handleUpdateSchedule(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	var req scheduleReq
	if err := decodeJSONBody(r, &req, 16*1024); err != nil {
		writeErr(w, http.StatusBadRequest, "定时任务格式无效")
		return
	}
	enabled := true
	if req.Enabled != nil {
		enabled = *req.Enabled
	} else {
		for _, sc := range s.store.Snapshot().Schedules {
			if sc.ID == id {
				enabled = sc.Enabled
				break
			}
		}
	}
	sc, err := s.store.UpdateSchedule(id, config.Schedule{
		Name:             req.Name,
		Enabled:          enabled,
		Kind:             req.Kind,
		Clock:            req.Clock,
		Weekdays:         req.Weekdays,
		RunAt:            req.RunAt,
		Action:           req.Action,
		RetryWindowSec:   req.RetryWindowSec,
		RetryIntervalSec: req.RetryIntervalSec,
	})
	if err != nil {
		if errors.Is(err, config.ErrScheduleNotFound) {
			writeErr(w, http.StatusNotFound, err.Error())
			return
		}
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	s.scheduler.NotifyScheduleChanged(id)
	if view, ok := s.findView(sc.ID); ok {
		writeJSON(w, http.StatusOK, view)
		return
	}
	writeJSON(w, http.StatusOK, sc)
}

func (s *Server) handleDeleteSchedule(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	if err := s.store.DeleteSchedule(id); err != nil {
		if errors.Is(err, config.ErrScheduleNotFound) {
			writeErr(w, http.StatusNotFound, err.Error())
			return
		}
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	s.scheduler.NotifyScheduleDeleted(id)
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) handleToggleSchedule(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	var req struct {
		Enabled *bool `json:"enabled"`
	}
	// Allow empty body to toggle
	raw, _ := io.ReadAll(io.LimitReader(r.Body, 1024))
	if len(strings.TrimSpace(string(raw))) > 0 {
		if err := json.Unmarshal(raw, &req); err != nil {
			writeErr(w, http.StatusBadRequest, "请求格式无效")
			return
		}
	}
	sc, err := s.store.ToggleSchedule(id, req.Enabled)
	if err != nil {
		if errors.Is(err, config.ErrScheduleNotFound) {
			writeErr(w, http.StatusNotFound, err.Error())
			return
		}
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	if !sc.Enabled {
		s.scheduler.NotifyScheduleChanged(id)
	}
	if view, ok := s.findView(sc.ID); ok {
		writeJSON(w, http.StatusOK, view)
		return
	}
	writeJSON(w, http.StatusOK, sc)
}

func (s *Server) handleSkipSchedule(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	sc, err := s.scheduler.SkipNext(id)
	if err != nil {
		if errors.Is(err, config.ErrScheduleNotFound) {
			writeErr(w, http.StatusNotFound, err.Error())
			return
		}
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	if view, ok := s.findView(sc.ID); ok {
		writeJSON(w, http.StatusOK, view)
		return
	}
	writeJSON(w, http.StatusOK, sc)
}

func (s *Server) handlePauseAll(w http.ResponseWriter, r *http.Request) {
	var req struct {
		PauseAll bool `json:"pause_all"`
	}
	if err := decodeJSONBody(r, &req, 1024); err != nil {
		writeErr(w, http.StatusBadRequest, "请求格式无效")
		return
	}
	cfg, err := s.store.SetPauseAll(req.PauseAll)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]bool{"pause_all": cfg.PauseAll})
}

func (s *Server) handleGetSettings(w http.ResponseWriter, _ *http.Request) {
	cfg := s.store.Snapshot()
	writeJSON(w, http.StatusOK, map[string]any{
		"imei":                       cfg.IMEI,
		"timezone":                   cfg.Timezone,
		"default_retry_window_sec":   cfg.DefaultRetryWindowSec,
		"default_retry_interval_sec": cfg.DefaultRetryIntervalSec,
		"stale_after_sec":            cfg.StaleAfterSec,
		"has_password":               cfg.HasPassword(),
	})
}

func (s *Server) handleUpdateSettings(w http.ResponseWriter, r *http.Request) {
	var req struct {
		IMEI                    *string `json:"imei"`
		Timezone                *string `json:"timezone"`
		DefaultRetryWindowSec   *int    `json:"default_retry_window_sec"`
		DefaultRetryIntervalSec *int    `json:"default_retry_interval_sec"`
		StaleAfterSec           *int    `json:"stale_after_sec"`
		Password                *string `json:"password"`
		ClearPassword           bool    `json:"clear_password"`
	}
	if err := decodeJSONBody(r, &req, 8192); err != nil {
		writeErr(w, http.StatusBadRequest, "设置格式无效")
		return
	}

	var parsedIMEI *string
	if req.IMEI != nil {
		raw := strings.TrimSpace(*req.IMEI)
		if raw == "" {
			empty := ""
			parsedIMEI = &empty
		} else {
			extracted, ok := qr.ParseIMEI(raw)
			if !ok {
				writeErr(w, http.StatusBadRequest, "未能提取到有效的 15 位空调 IMEI")
				return
			}
			parsedIMEI = &extracted
		}
	}

	cfg, err := s.store.UpdateSettings(config.SettingsPatch{
		IMEI:                    parsedIMEI,
		Timezone:                req.Timezone,
		DefaultRetryWindowSec:   req.DefaultRetryWindowSec,
		DefaultRetryIntervalSec: req.DefaultRetryIntervalSec,
		StaleAfterSec:           req.StaleAfterSec,
	})
	if err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}

	if req.ClearPassword {
		if err := s.store.SetPassword(""); err != nil {
			writeErr(w, http.StatusBadRequest, err.Error())
			return
		}
		clearSessionCookie(w, r)
		cfg = s.store.Snapshot()
	} else if req.Password != nil && *req.Password != "" {
		if err := s.store.SetPassword(*req.Password); err != nil {
			writeErr(w, http.StatusBadRequest, err.Error())
			return
		}
		cfg = s.store.Snapshot()
		setSessionCookie(w, r, cfg.SessionSecret, s.now())
	}

	writeJSON(w, http.StatusOK, map[string]any{
		"imei":                       cfg.IMEI,
		"timezone":                   cfg.Timezone,
		"default_retry_window_sec":   cfg.DefaultRetryWindowSec,
		"default_retry_interval_sec": cfg.DefaultRetryIntervalSec,
		"stale_after_sec":            cfg.StaleAfterSec,
		"has_password":               cfg.HasPassword(),
	})
}

func (s *Server) handleTestSettings(w http.ResponseWriter, r *http.Request) {
	var req struct {
		IMEI string `json:"imei"`
	}
	raw, _ := io.ReadAll(io.LimitReader(r.Body, 4096))
	if len(strings.TrimSpace(string(raw))) > 0 {
		if err := json.Unmarshal(raw, &req); err != nil {
			writeErr(w, http.StatusBadRequest, "请求格式无效")
			return
		}
	}

	imei := strings.TrimSpace(req.IMEI)
	if imei == "" {
		imei = s.store.Snapshot().IMEI
	} else {
		parsed, ok := qr.ParseIMEI(imei)
		if !ok {
			writeErr(w, http.StatusBadRequest, "未能提取到有效的 15 位空调 IMEI")
			return
		}
		imei = parsed
	}
	if imei == "" {
		writeErr(w, http.StatusBadRequest, "请输入 15 位空调 IMEI 或二维码链接")
		return
	}

	snap, err := s.service.TestIMEI(r.Context(), imei)
	if err != nil {
		writeErr(w, http.StatusBadGateway, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"ok":    true,
		"imei":  imei,
		"state": snap,
	})
}

func (s *Server) handleQRDecode(w http.ResponseWriter, r *http.Request) {
	if !qr.Supported() {
		writeErr(w, http.StatusNotImplemented, qr.ErrUnsupported.Error())
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, 11<<20)

	var reader io.Reader = r.Body
	if strings.HasPrefix(strings.ToLower(r.Header.Get("Content-Type")), "multipart/form-data") {
		if err := r.ParseMultipartForm(10 << 20); err != nil {
			writeErr(w, http.StatusBadRequest, "读取上传图片失败")
			return
		}
		f, _, err := r.FormFile("file")
		if err != nil {
			writeErr(w, http.StatusBadRequest, "缺少 file 上传字段")
			return
		}
		defer f.Close()
		reader = f
	}

	imei, err := qr.DecodeImage(reader)
	if err != nil {
		writeErr(w, http.StatusUnprocessableEntity, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{"imei": imei})
}

func staticContentType(rel string) string {
	switch strings.ToLower(path.Ext(rel)) {
	case ".html":
		return "text/html; charset=utf-8"
	case ".css":
		return "text/css; charset=utf-8"
	case ".js", ".mjs":
		return "text/javascript; charset=utf-8"
	case ".svg":
		return "image/svg+xml"
	default:
		return mime.TypeByExtension(path.Ext(rel))
	}
}

func acceptsGzip(header string) bool {
	for _, part := range strings.Split(header, ",") {
		part = strings.TrimSpace(part)
		if part == "" {
			continue
		}
		enc := part
		qZero := false
		if semi := strings.IndexByte(part, ';'); semi >= 0 {
			enc = strings.TrimSpace(part[:semi])
			for _, param := range strings.Split(part[semi+1:], ";") {
				param = strings.TrimSpace(param)
				if strings.HasPrefix(strings.ToLower(param), "q=") {
					val := strings.TrimSpace(param[2:])
					if val == "0" || val == "0.0" || val == "0.00" || val == "0.000" {
						qZero = true
					}
				}
			}
		}
		if strings.EqualFold(enc, "gzip") && !qZero {
			return true
		}
	}
	return false
}

func (s *Server) handleStatic(w http.ResponseWriter, r *http.Request) {
	p := path.Clean("/" + r.URL.Path)
	if p == "/" {
		p = "/index.html"
	}
	rel := strings.TrimPrefix(p, "/")

	data, gzipped, ok := static.Read(rel)
	if !ok {
		http.NotFound(w, r)
		return
	}

	if ct := staticContentType(rel); ct != "" {
		w.Header().Set("Content-Type", ct)
	}
	w.Header().Set("Cache-Control", "no-cache")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	if gzipped {
		w.Header().Add("Vary", "Accept-Encoding")
		if acceptsGzip(r.Header.Get("Accept-Encoding")) {
			w.Header().Set("Content-Encoding", "gzip")
			w.Header().Set("Content-Length", strconv.Itoa(len(data)))
			_, _ = w.Write(data)
			return
		}
		gr, err := gzip.NewReader(bytes.NewReader(data))
		if err != nil {
			http.Error(w, "internal static decode error", http.StatusInternalServerError)
			return
		}
		defer gr.Close()
		_, _ = io.Copy(w, gr)
		return
	}
	_, _ = w.Write(data)
}
