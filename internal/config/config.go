package config

import (
	"crypto/pbkdf2"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/ZYar-er/xdu-aircon/internal/aircon"
)

const (
	DefaultTimezone         = "Asia/Shanghai"
	DefaultRetryWindowSec   = 600
	DefaultRetryIntervalSec = 30
	DefaultStaleAfterSec    = 600
	pbkdf2Iterations        = 100000
	pbkdf2KeyLen            = 32
	MinRetryWindowSec       = 60
	MaxRetryWindowSec       = 7200
	MinRetryIntervalSec     = 10
	MaxRetryIntervalSec     = 300
	MinStaleAfterSec        = 60
	MaxStaleAfterSec        = 3600
	clockLayout             = "15:04"
	OnceRunAtLayout         = "2006-01-02T15:04"
)

var ErrScheduleNotFound = errors.New("定时任务不存在")

func isASCIIDigits(s string) bool {
	if s == "" {
		return false
	}
	for i := 0; i < len(s); i++ {
		if s[i] < '0' || s[i] > '9' {
			return false
		}
	}
	return true
}

func isValidClock(s string) bool {
	if len(s) != 5 || s[2] != ':' {
		return false
	}
	h1, h2, m1, m2 := s[0], s[1], s[3], s[4]
	if h1 < '0' || h1 > '2' || h2 < '0' || h2 > '9' || m1 < '0' || m1 > '5' || m2 < '0' || m2 > '9' {
		return false
	}
	return !(h1 == '2' && h2 > '3')
}

func parseUTCOffset(tz string) (int, bool) {
	s := strings.ToUpper(tz)
	if strings.HasPrefix(s, "UTC") || strings.HasPrefix(s, "GMT") {
		s = s[3:]
	}
	if len(s) < 2 || (s[0] != '+' && s[0] != '-') {
		return 0, false
	}
	sign := 1
	if s[0] == '-' {
		sign = -1
	}
	rest := s[1:]
	var hourStr, minStr string
	if colon := strings.IndexByte(rest, ':'); colon >= 0 {
		hourStr = rest[:colon]
		minStr = rest[colon+1:]
		if len(hourStr) < 1 || len(hourStr) > 2 || len(minStr) != 2 {
			return 0, false
		}
		if !isASCIIDigits(hourStr) || !isASCIIDigits(minStr) {
			return 0, false
		}
	} else {
		if !isASCIIDigits(rest) {
			return 0, false
		}
		switch len(rest) {
		case 1, 2:
			hourStr = rest
		case 3:
			hourStr = rest[:1]
			minStr = rest[1:]
		case 4:
			hourStr = rest[:2]
			minStr = rest[2:]
		default:
			return 0, false
		}
	}
	hours, err := strconv.Atoi(hourStr)
	if err != nil || hours > 14 {
		return 0, false
	}
	mins := 0
	if minStr != "" {
		mins, err = strconv.Atoi(minStr)
		if err != nil || mins >= 60 {
			return 0, false
		}
	}
	return sign * (hours*3600 + mins*60), true
}

type RunRecord struct {
	Slot       string `json:"slot"`
	Status     string `json:"status"` // "success" | "failed" | "skipped"
	Attempts   int    `json:"attempts"`
	FinishedAt int64  `json:"finished_at"`
	Error      string `json:"error,omitempty"`
}

type Schedule struct {
	ID               string        `json:"id"`
	Name             string        `json:"name"`
	Enabled          bool          `json:"enabled"`
	Kind             string        `json:"kind"` // "daily" | "weekly" | "once"
	Clock            string        `json:"clock,omitempty"`
	Weekdays         []int         `json:"weekdays,omitempty"` // 0=Sun .. 6=Sat
	RunAt            string        `json:"run_at,omitempty"`   // "2006-01-02T15:04" in configured local timezone
	Action           aircon.Action `json:"action"`
	RetryWindowSec   int           `json:"retry_window_sec,omitempty"`
	RetryIntervalSec int           `json:"retry_interval_sec,omitempty"`
	SkipSlot         string        `json:"skip_slot,omitempty"`
	LastDoneSlot     string        `json:"last_done_slot,omitempty"`
	LastRun          *RunRecord    `json:"last_run,omitempty"`
	CreatedAt        int64         `json:"created_at"`
}

type Config struct {
	IMEI                    string     `json:"imei"`
	Timezone                string     `json:"timezone"`
	DefaultRetryWindowSec   int        `json:"default_retry_window_sec"`
	DefaultRetryIntervalSec int        `json:"default_retry_interval_sec"`
	StaleAfterSec           int        `json:"stale_after_sec"`
	PauseAll                bool       `json:"pause_all"`
	PasswordSalt            string     `json:"password_salt,omitempty"`
	PasswordHash            string     `json:"password_hash,omitempty"`
	SessionSecret           string     `json:"session_secret"`
	Schedules               []Schedule `json:"schedules"`
}

func DefaultConfig() Config {
	return Config{
		Timezone:                DefaultTimezone,
		DefaultRetryWindowSec:   DefaultRetryWindowSec,
		DefaultRetryIntervalSec: DefaultRetryIntervalSec,
		StaleAfterSec:           DefaultStaleAfterSec,
		SessionSecret:           randomHex(32),
		Schedules:               []Schedule{},
	}
}

func randomHex(nBytes int) string {
	buf := make([]byte, nBytes)
	if _, err := rand.Read(buf); err != nil {
		// Fallback deterministic-free enough using time if urandom fails unexpectedly
		return fmt.Sprintf("%016x%016x", time.Now().UnixNano(), time.Now().UnixMicro())
	}
	return hex.EncodeToString(buf)
}

// LoadLocation resolves tz with a built-in fallback for OpenWrt systems lacking tzdata.
func LoadLocation(tz string) (*time.Location, string) {
	tz = strings.TrimSpace(tz)
	if tz == "" {
		tz = DefaultTimezone
	}
	if loc, name, err := parseLocation(tz); err == nil {
		return loc, name
	}
	return time.FixedZone("UTC+8", 8*3600), DefaultTimezone
}

func ValidateTimezone(tz string) (*time.Location, string, error) {
	tz = strings.TrimSpace(tz)
	if tz == "" {
		tz = DefaultTimezone
	}
	return parseLocation(tz)
}

type cachedLocation struct {
	loc  *time.Location
	name string
}

var locCache sync.Map

func parseLocation(tz string) (*time.Location, string, error) {
	if cached, ok := locCache.Load(tz); ok {
		c := cached.(cachedLocation)
		return c.loc, c.name, nil
	}

	loc, name, err := resolveLocationUncached(tz)
	if err != nil {
		return nil, "", err
	}
	locCache.Store(tz, cachedLocation{loc: loc, name: name})
	return loc, name, nil
}

func resolveLocationUncached(tz string) (*time.Location, string, error) {
	switch strings.ToUpper(tz) {
	case "UTC", "GMT", "Z":
		return time.UTC, "UTC", nil
	case "CST-8", "UTC+8", "GMT+8", "+08:00", "+0800":
		return time.FixedZone("UTC+8", 8*3600), tz, nil
	}
	if tz == DefaultTimezone || strings.EqualFold(tz, "Asia/Chongqing") || strings.EqualFold(tz, "PRC") {
		if loc, err := time.LoadLocation(tz); err == nil {
			return loc, tz, nil
		}
		return time.FixedZone("UTC+8", 8*3600), tz, nil
	}
	if loc, err := time.LoadLocation(tz); err == nil {
		return loc, tz, nil
	}
	if offset, ok := parseUTCOffset(tz); ok {
		return time.FixedZone(tz, offset), tz, nil
	}
	return nil, "", fmt.Errorf("无效的时区: %q", tz)
}

func cloneAction(a aircon.Action) aircon.Action {
	out := aircon.Action{}
	if a.Power != nil {
		v := *a.Power
		out.Power = &v
	}
	if a.Mode != nil {
		v := *a.Mode
		out.Mode = &v
	}
	if a.Temperature != nil {
		v := *a.Temperature
		out.Temperature = &v
	}
	if a.Speed != nil {
		v := *a.Speed
		out.Speed = &v
	}
	if a.Swing != nil {
		v := *a.Swing
		out.Swing = &v
	}
	if a.Strong != nil {
		v := *a.Strong
		out.Strong = &v
	}
	if a.Heating != nil {
		v := *a.Heating
		out.Heating = &v
	}
	return out
}

func cloneSchedule(s Schedule) Schedule {
	out := s
	out.Action = cloneAction(s.Action)
	if s.Weekdays != nil {
		out.Weekdays = append([]int(nil), s.Weekdays...)
	}
	if s.LastRun != nil {
		cp := *s.LastRun
		out.LastRun = &cp
	}
	return out
}

func (c Config) Clone() Config {
	out := c
	out.Schedules = make([]Schedule, len(c.Schedules))
	for i, s := range c.Schedules {
		out.Schedules[i] = cloneSchedule(s)
	}
	return out
}

func (c Config) HasPassword() bool {
	return c.PasswordSalt != "" && c.PasswordHash != ""
}

func hashPassword(password string, saltHex string) (string, error) {
	salt, err := hex.DecodeString(saltHex)
	if err != nil {
		return "", err
	}
	dk, err := pbkdf2.Key(sha256.New, password, salt, pbkdf2Iterations, pbkdf2KeyLen)
	if err != nil {
		return "", err
	}
	return hex.EncodeToString(dk), nil
}

func (c Config) VerifyPassword(password string) bool {
	if !c.HasPassword() || password == "" {
		return false
	}
	computed, err := hashPassword(password, c.PasswordSalt)
	if err != nil {
		return false
	}
	return subtle.ConstantTimeCompare([]byte(computed), []byte(c.PasswordHash)) == 1
}

func ValidateAndNormalizeSchedule(s *Schedule, loc *time.Location) error {
	s.Name = strings.TrimSpace(s.Name)
	if s.Name == "" {
		return errors.New("请输入定时任务名称")
	}
	if len([]rune(s.Name)) > 60 {
		return errors.New("任务名称不能超过 60 个字符")
	}
	if err := s.Action.Validate(); err != nil {
		return err
	}

	switch s.Kind {
	case "daily":
		if !isValidClock(s.Clock) {
			return errors.New("时间格式必须为 HH:MM（例如 06:30）")
		}
		s.Weekdays = nil
		s.RunAt = ""
	case "weekly":
		if !isValidClock(s.Clock) {
			return errors.New("时间格式必须为 HH:MM（例如 06:30）")
		}
		if len(s.Weekdays) == 0 {
			return errors.New("按星期重复的任务至少需要选择一天")
		}
		seen := make(map[int]bool, len(s.Weekdays))
		cleaned := make([]int, 0, len(s.Weekdays))
		for _, d := range s.Weekdays {
			if d < 0 || d > 6 {
				return errors.New("星期值必须在 0（周日）到 6（周六）之间")
			}
			if !seen[d] {
				seen[d] = true
				cleaned = append(cleaned, d)
			}
		}
		slices.Sort(cleaned)
		s.Weekdays = cleaned
		s.RunAt = ""
	case "once":
		if _, err := time.ParseInLocation(OnceRunAtLayout, s.RunAt, loc); err != nil {
			return errors.New("单次定时时间格式必须为 YYYY-MM-DDTHH:MM")
		}
		s.Clock = ""
		s.Weekdays = nil
	default:
		return fmt.Errorf("无效的任务类型: %q", s.Kind)
	}

	if s.RetryWindowSec != 0 && (s.RetryWindowSec < MinRetryWindowSec || s.RetryWindowSec > MaxRetryWindowSec) {
		return fmt.Errorf("重试窗口必须在 %d-%d 秒之间", MinRetryWindowSec, MaxRetryWindowSec)
	}
	if s.RetryIntervalSec != 0 && (s.RetryIntervalSec < MinRetryIntervalSec || s.RetryIntervalSec > MaxRetryIntervalSec) {
		return fmt.Errorf("重试间隔必须在 %d-%d 秒之间", MinRetryIntervalSec, MaxRetryIntervalSec)
	}
	if s.RetryWindowSec > 0 && s.RetryIntervalSec > 0 && s.RetryIntervalSec >= s.RetryWindowSec {
		return errors.New("重试间隔必须小于重试窗口")
	}
	return nil
}

type Store struct {
	mu   sync.Mutex
	path string
	cfg  Config
}

func OpenStore(dataDir string, defaultTZ string) (*Store, error) {
	if err := os.MkdirAll(dataDir, 0o700); err != nil {
		return nil, fmt.Errorf("创建数据目录失败: %w", err)
	}
	path := filepath.Join(dataDir, "config.json")
	cfg := DefaultConfig()
	if defaultTZ != "" {
		if _, name, err := ValidateTimezone(defaultTZ); err == nil {
			cfg.Timezone = name
		}
	}

	raw, err := os.ReadFile(path)
	created := false
	if err != nil {
		if !os.IsNotExist(err) {
			return nil, fmt.Errorf("读取配置文件失败: %w", err)
		}
		created = true
	} else if len(strings.TrimSpace(string(raw))) > 0 {
		if err := json.Unmarshal(raw, &cfg); err != nil {
			return nil, fmt.Errorf("解析配置文件失败: %w", err)
		}
	}

	if cfg.Timezone == "" {
		cfg.Timezone = DefaultTimezone
	}
	if cfg.DefaultRetryWindowSec <= 0 {
		cfg.DefaultRetryWindowSec = DefaultRetryWindowSec
	}
	if cfg.DefaultRetryIntervalSec <= 0 {
		cfg.DefaultRetryIntervalSec = DefaultRetryIntervalSec
	}
	if cfg.StaleAfterSec <= 0 {
		cfg.StaleAfterSec = DefaultStaleAfterSec
	}
	if cfg.SessionSecret == "" {
		cfg.SessionSecret = randomHex(32)
		created = true
	}
	if cfg.Schedules == nil {
		cfg.Schedules = []Schedule{}
	}

	s := &Store{path: path, cfg: cfg}
	if created {
		if err := s.saveLocked(); err != nil {
			return nil, err
		}
	}
	return s, nil
}

func (s *Store) Path() string {
	return s.path
}

func (s *Store) Snapshot() Config {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.cfg.Clone()
}

func (s *Store) Location() (*time.Location, string) {
	s.mu.Lock()
	tz := s.cfg.Timezone
	s.mu.Unlock()
	return LoadLocation(tz)
}

func (s *Store) HasPassword() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.cfg.HasPassword()
}

func (s *Store) VerifyPassword(password string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.cfg.VerifyPassword(password)
}

func (s *Store) SessionSecret() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.cfg.SessionSecret
}

func (s *Store) SetPassword(password string) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	prev := s.cfg.Clone()
	if password == "" {
		s.cfg.PasswordSalt = ""
		s.cfg.PasswordHash = ""
	} else {
		if len(password) < 4 || len(password) > 128 {
			return errors.New("密码长度需在 4-128 个字符之间")
		}
		salt := randomHex(16)
		hash, err := hashPassword(password, salt)
		if err != nil {
			return err
		}
		s.cfg.PasswordSalt = salt
		s.cfg.PasswordHash = hash
	}
	s.cfg.SessionSecret = randomHex(32)
	if err := s.saveLocked(); err != nil {
		s.cfg = prev
		return err
	}
	return nil
}

type SettingsPatch struct {
	IMEI                    *string
	Timezone                *string
	DefaultRetryWindowSec   *int
	DefaultRetryIntervalSec *int
	StaleAfterSec           *int
}

func (s *Store) UpdateSettings(patch SettingsPatch) (Config, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	next := s.cfg.Clone()
	if patch.IMEI != nil {
		next.IMEI = strings.TrimSpace(*patch.IMEI)
	}
	if patch.Timezone != nil {
		_, normTZ, err := ValidateTimezone(*patch.Timezone)
		if err != nil {
			return Config{}, err
		}
		next.Timezone = normTZ
	}
	if patch.DefaultRetryWindowSec != nil {
		v := *patch.DefaultRetryWindowSec
		if v < MinRetryWindowSec || v > MaxRetryWindowSec {
			return Config{}, fmt.Errorf("默认重试窗口必须在 %d-%d 秒之间", MinRetryWindowSec, MaxRetryWindowSec)
		}
		next.DefaultRetryWindowSec = v
	}
	if patch.DefaultRetryIntervalSec != nil {
		v := *patch.DefaultRetryIntervalSec
		if v < MinRetryIntervalSec || v > MaxRetryIntervalSec {
			return Config{}, fmt.Errorf("默认重试间隔必须在 %d-%d 秒之间", MinRetryIntervalSec, MaxRetryIntervalSec)
		}
		next.DefaultRetryIntervalSec = v
	}
	if next.DefaultRetryIntervalSec >= next.DefaultRetryWindowSec {
		return Config{}, errors.New("默认重试间隔必须小于重试窗口")
	}
	if patch.StaleAfterSec != nil {
		v := *patch.StaleAfterSec
		if v < MinStaleAfterSec || v > MaxStaleAfterSec {
			return Config{}, fmt.Errorf("上报有效期必须在 %d-%d 秒之间", MinStaleAfterSec, MaxStaleAfterSec)
		}
		next.StaleAfterSec = v
	}

	prev := s.cfg
	s.cfg = next
	if err := s.saveLocked(); err != nil {
		s.cfg = prev
		return Config{}, err
	}
	return s.cfg.Clone(), nil
}

func (s *Store) SetPauseAll(paused bool) (Config, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.cfg.PauseAll == paused {
		return s.cfg.Clone(), nil
	}
	prev := s.cfg.PauseAll
	s.cfg.PauseAll = paused
	if err := s.saveLocked(); err != nil {
		s.cfg.PauseAll = prev
		return Config{}, err
	}
	return s.cfg.Clone(), nil
}

func (s *Store) AddSchedule(sched Schedule, now int64) (Schedule, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	loc, _ := LoadLocation(s.cfg.Timezone)
	if err := ValidateAndNormalizeSchedule(&sched, loc); err != nil {
		return Schedule{}, err
	}
	if sched.ID == "" {
		sched.ID = randomHex(8)
	}
	sched.CreatedAt = now
	sched.SkipSlot = ""
	sched.LastDoneSlot = ""
	sched.LastRun = nil

	prev := s.cfg.Schedules
	s.cfg.Schedules = append(append([]Schedule(nil), s.cfg.Schedules...), cloneSchedule(sched))
	if err := s.saveLocked(); err != nil {
		s.cfg.Schedules = prev
		return Schedule{}, err
	}
	return cloneSchedule(sched), nil
}

func (s *Store) UpdateSchedule(id string, updated Schedule) (Schedule, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	idx := -1
	for i := range s.cfg.Schedules {
		if s.cfg.Schedules[i].ID == id {
			idx = i
			break
		}
	}
	if idx < 0 {
		return Schedule{}, ErrScheduleNotFound
	}

	loc, _ := LoadLocation(s.cfg.Timezone)
	if err := ValidateAndNormalizeSchedule(&updated, loc); err != nil {
		return Schedule{}, err
	}
	existing := s.cfg.Schedules[idx]
	updated.ID = existing.ID
	updated.CreatedAt = existing.CreatedAt
	updated.SkipSlot = ""
	updated.LastDoneSlot = ""
	updated.LastRun = existing.LastRun

	prev := s.cfg.Schedules[idx]
	s.cfg.Schedules[idx] = cloneSchedule(updated)
	if err := s.saveLocked(); err != nil {
		s.cfg.Schedules[idx] = prev
		return Schedule{}, err
	}
	return cloneSchedule(s.cfg.Schedules[idx]), nil
}

func (s *Store) DeleteSchedule(id string) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	idx := -1
	for i := range s.cfg.Schedules {
		if s.cfg.Schedules[i].ID == id {
			idx = i
			break
		}
	}
	if idx < 0 {
		return ErrScheduleNotFound
	}

	prev := s.cfg.Schedules
	next := make([]Schedule, 0, len(prev)-1)
	next = append(next, prev[:idx]...)
	next = append(next, prev[idx+1:]...)
	s.cfg.Schedules = next
	if err := s.saveLocked(); err != nil {
		s.cfg.Schedules = prev
		return err
	}
	return nil
}

func (s *Store) ToggleSchedule(id string, enabled *bool) (Schedule, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	idx := -1
	for i := range s.cfg.Schedules {
		if s.cfg.Schedules[i].ID == id {
			idx = i
			break
		}
	}
	if idx < 0 {
		return Schedule{}, ErrScheduleNotFound
	}

	prev := s.cfg.Schedules[idx]
	nextVal := !prev.Enabled
	if enabled != nil {
		nextVal = *enabled
	}
	s.cfg.Schedules[idx].Enabled = nextVal
	if err := s.saveLocked(); err != nil {
		s.cfg.Schedules[idx] = prev
		return Schedule{}, err
	}
	return cloneSchedule(s.cfg.Schedules[idx]), nil
}

func (s *Store) SetSkipSlot(id, slot string) (Schedule, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	idx := -1
	for i := range s.cfg.Schedules {
		if s.cfg.Schedules[i].ID == id {
			idx = i
			break
		}
	}
	if idx < 0 {
		return Schedule{}, ErrScheduleNotFound
	}

	prev := s.cfg.Schedules[idx]
	s.cfg.Schedules[idx].SkipSlot = slot
	if err := s.saveLocked(); err != nil {
		s.cfg.Schedules[idx] = prev
		return Schedule{}, err
	}
	return cloneSchedule(s.cfg.Schedules[idx]), nil
}

func (s *Store) RecordScheduleOutcome(id, slot, status string, attempts int, finishedAt int64, errMsg string, disableOnce bool) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	idx := -1
	for i := range s.cfg.Schedules {
		if s.cfg.Schedules[i].ID == id {
			idx = i
			break
		}
	}
	if idx < 0 {
		return ErrScheduleNotFound
	}

	prev := cloneSchedule(s.cfg.Schedules[idx])
	sched := &s.cfg.Schedules[idx]
	sched.LastDoneSlot = slot
	if sched.SkipSlot == slot {
		sched.SkipSlot = ""
	}
	sched.LastRun = &RunRecord{
		Slot:       slot,
		Status:     status,
		Attempts:   attempts,
		FinishedAt: finishedAt,
		Error:      errMsg,
	}
	if disableOnce && sched.Kind == "once" {
		sched.Enabled = false
	}
	if err := s.saveLocked(); err != nil {
		s.cfg.Schedules[idx] = prev
		return err
	}
	return nil
}

func (s *Store) saveLocked() error {
	data, err := json.MarshalIndent(s.cfg, "", "  ")
	if err != nil {
		return fmt.Errorf("序列化配置失败: %w", err)
	}
	data = append(data, '\n')

	tmpPath := s.path + ".tmp"
	f, err := os.OpenFile(tmpPath, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o600)
	if err != nil {
		return fmt.Errorf("写入临时配置失败: %w", err)
	}
	if _, err := f.Write(data); err != nil {
		f.Close()
		_ = os.Remove(tmpPath)
		return fmt.Errorf("写入配置失败: %w", err)
	}
	if err := f.Sync(); err != nil {
		f.Close()
		_ = os.Remove(tmpPath)
		return fmt.Errorf("同步配置到磁盘失败: %w", err)
	}
	if err := f.Close(); err != nil {
		_ = os.Remove(tmpPath)
		return fmt.Errorf("关闭临时配置失败: %w", err)
	}
	if err := os.Rename(tmpPath, s.path); err != nil {
		_ = os.Remove(tmpPath)
		return fmt.Errorf("替换配置文件失败: %w", err)
	}
	return nil
}
