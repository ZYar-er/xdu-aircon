package scheduler

import (
	"context"
	"fmt"
	"slices"
	"sync"
	"time"

	"github.com/ZYar-er/xdu-aircon/internal/aircon"
	"github.com/ZYar-er/xdu-aircon/internal/config"
)

const (
	defaultTickInterval = 10 * time.Second
	defaultStartupGrace = 20 * time.Second
	ntpJumpThreshold    = 30 * time.Second
	minValidYear        = 2024
)

type Applier interface {
	Apply(ctx context.Context, imei string, action aircon.Action, staleAfterSec int, timeout time.Duration) (aircon.Snapshot, error)
}

type ActiveState struct {
	Slot        string
	ScheduledAt time.Time
	Deadline    time.Time
	Attempts    int
	Running     bool
	NextTryAt   time.Time
	LastError   string
}

type LiveStatus struct {
	State      string `json:"state"` // "idle" | "retrying" | "running" | "skipped_next"
	Attempts   int    `json:"attempts,omitempty"`
	NextTryAt  *int64 `json:"next_try_at,omitempty"`
	DeadlineAt *int64 `json:"deadline_at,omitempty"`
	LastError  string `json:"last_error,omitempty"`
	ActiveSlot string `json:"active_slot,omitempty"`
}

type ScheduleView struct {
	config.Schedule
	NextSlot        string      `json:"next_slot,omitempty"`
	NextRunAt       *int64      `json:"next_run_at,omitempty"`
	SkippedNext     bool        `json:"skipped_next"`
	EffectiveNextAt *int64      `json:"effective_next_at,omitempty"`
	Live            *LiveStatus `json:"live,omitempty"`
}

type NextSummary struct {
	ScheduleID   string        `json:"schedule_id"`
	ScheduleName string        `json:"schedule_name"`
	Slot         string        `json:"slot"`
	RunAt        int64         `json:"run_at"`
	Skipped      bool          `json:"skipped"`
	Action       aircon.Action `json:"action"`
	Retrying     bool          `json:"retrying"`
}

type Scheduler struct {
	store        *config.Store
	applier      Applier
	clock        func() time.Time
	monoClock    func() time.Time
	tickInterval time.Duration
	startupGrace time.Duration

	mu             sync.Mutex
	graceArmed     bool
	graceStartMono time.Time
	graceStartWall time.Time
	active         map[string]*ActiveState
	cancelMap      map[string]context.CancelFunc
	wg             sync.WaitGroup
	rootCtx        context.Context
}

func New(store *config.Store, applier Applier) *Scheduler {
	return &Scheduler{
		store:        store,
		applier:      applier,
		clock:        time.Now,
		monoClock:    time.Now,
		tickInterval: defaultTickInterval,
		startupGrace: defaultStartupGrace,
		active:       make(map[string]*ActiveState),
		cancelMap:    make(map[string]context.CancelFunc),
		rootCtx:      context.Background(),
	}
}

func (s *Scheduler) SetClock(fn func() time.Time) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.clock = fn
}

func (s *Scheduler) SetMonoClock(fn func() time.Time) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.monoClock = fn
}

func (s *Scheduler) SetTickInterval(d time.Duration) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if d > 0 {
		s.tickInterval = d
	}
}

func (s *Scheduler) SetStartupGrace(d time.Duration) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if d < 0 {
		d = 0
	}
	s.startupGrace = d
}

func (s *Scheduler) ArmStartupGrace() {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.startupGrace <= 0 {
		s.graceArmed = false
		return
	}
	s.graceArmed = true
	s.graceStartMono = s.monoClock()
	s.graceStartWall = s.clock().Round(0)
}

func (s *Scheduler) WaitIdle() {
	s.wg.Wait()
}

func (s *Scheduler) Run(ctx context.Context) {
	s.ArmStartupGrace()

	s.mu.Lock()
	s.rootCtx = ctx
	interval := s.tickInterval
	s.mu.Unlock()

	// Catch up immediately on startup (or right after NTP grace lifts).
	s.Tick(ctx)

	ticker := time.NewTicker(interval)
	defer ticker.Stop()

	for {
		select {
		case <-ctx.Done():
			s.WaitIdle()
			return
		case <-ticker.C:
			s.Tick(ctx)
		}
	}
}

func (s *Scheduler) NotifyScheduleChanged(id string) {
	s.mu.Lock()
	if cancel, ok := s.cancelMap[id]; ok {
		cancel()
		delete(s.cancelMap, id)
	}
	delete(s.active, id)
	s.mu.Unlock()
}

func (s *Scheduler) NotifyScheduleDeleted(id string) {
	s.NotifyScheduleChanged(id)
}

func (s *Scheduler) SkipNext(id string) (config.Schedule, error) {
	s.mu.Lock()
	now := s.clock()
	cfg := s.store.Snapshot()
	loc, _ := config.LoadLocation(cfg.Timezone)

	var target *config.Schedule
	for i := range cfg.Schedules {
		if cfg.Schedules[i].ID == id {
			target = &cfg.Schedules[i]
			break
		}
	}
	if target == nil {
		s.mu.Unlock()
		return config.Schedule{}, config.ErrScheduleNotFound
	}

	// If currently skipped for next occurrence and user toggles skip off, clear SkipSlot.
	var slot string
	if activeSlot, _, _, ok := ActiveOccurrence(*target, now, loc, cfg.DefaultRetryWindowSec); ok && target.LastDoneSlot != activeSlot {
		slot = activeSlot
	} else if nextSlot, _, ok := NextOccurrence(*target, now, loc); ok {
		slot = nextSlot
	}

	if slot == "" {
		s.mu.Unlock()
		return *target, nil
	}

	newSkip := slot
	if target.SkipSlot == slot {
		newSkip = ""
	}
	// If skipping an active slot that is currently retrying/running, cancel its active retry.
	if newSkip != "" {
		if cancel, ok := s.cancelMap[id]; ok {
			cancel()
			delete(s.cancelMap, id)
		}
		delete(s.active, id)
	}
	s.mu.Unlock()

	return s.store.SetSkipSlot(id, newSkip)
}

func (s *Scheduler) Tick(ctx context.Context) {
	s.mu.Lock()
	now := s.clock()
	cfg := s.store.Snapshot()
	loc, _ := config.LoadLocation(cfg.Timezone)

	if now.Year() < minValidYear {
		// Wait for NTP sync on RTC-less OpenWrt routers without marking schedules failed.
		s.mu.Unlock()
		return
	}

	if s.graceArmed {
		monoElapsed := s.monoClock().Sub(s.graceStartMono)
		wallDelta := now.Round(0).Sub(s.graceStartWall)
		diff := wallDelta - monoElapsed
		if diff < 0 {
			diff = -diff
		}
		if monoElapsed >= s.startupGrace || diff > ntpJumpThreshold {
			s.graceArmed = false
		} else {
			s.mu.Unlock()
			return
		}
	}

	schedByID := make(map[string]config.Schedule, len(cfg.Schedules))
	for _, sc := range cfg.Schedules {
		schedByID[sc.ID] = sc
	}

	// Finalize any active state whose schedule was deleted/disabled or whose window expired.
	for id, st := range s.active {
		sc, exists := schedByID[id]
		if !exists || !sc.Enabled {
			if !st.Running {
				delete(s.active, id)
			}
			continue
		}
		if !st.Running && now.After(st.Deadline) {
			errMsg := st.LastError
			if errMsg == "" {
				errMsg = "重试窗口已超时"
			}
			_ = s.store.RecordScheduleOutcome(id, st.Slot, "failed", st.Attempts, now.Unix(), errMsg, true)
			delete(s.active, id)
		}
	}

	if cfg.PauseAll || cfg.IMEI == "" {
		s.mu.Unlock()
		return
	}

	for _, sc := range cfg.Schedules {
		if !sc.Enabled {
			continue
		}
		slot, scheduledAt, deadline, ok := ActiveOccurrence(sc, now, loc, cfg.DefaultRetryWindowSec)
		if !ok {
			continue
		}
		if sc.LastDoneSlot == slot {
			continue
		}
		if sc.SkipSlot == slot {
			if cancel, ok := s.cancelMap[sc.ID]; ok {
				cancel()
				delete(s.cancelMap, sc.ID)
			}
			delete(s.active, sc.ID)
			_ = s.store.RecordScheduleOutcome(sc.ID, slot, "skipped", 0, now.Unix(), "", true)
			continue
		}

		st, exists := s.active[sc.ID]
		if !exists || st.Slot != slot {
			st = &ActiveState{
				Slot:        slot,
				ScheduledAt: scheduledAt,
				Deadline:    deadline,
				NextTryAt:   now,
			}
			s.active[sc.ID] = st
		}

		if st.Running || now.Before(st.NextTryAt) {
			continue
		}

		remaining := deadline.Sub(now)
		if remaining <= 0 {
			errMsg := st.LastError
			if errMsg == "" {
				errMsg = "重试窗口已超时"
			}
			_ = s.store.RecordScheduleOutcome(sc.ID, slot, "failed", st.Attempts, now.Unix(), errMsg, true)
			delete(s.active, sc.ID)
			continue
		}

		attemptTimeout := aircon.DefaultOpTimeout
		if remaining < attemptTimeout {
			attemptTimeout = remaining
		}
		if attemptTimeout < 2*time.Second {
			attemptTimeout = 2 * time.Second
		}

		retryInterval := sc.RetryIntervalSec
		if retryInterval <= 0 {
			retryInterval = cfg.DefaultRetryIntervalSec
		}

		st.Running = true
		st.Attempts++
		attemptNum := st.Attempts

		attemptCtx, cancel := context.WithTimeout(ctx, attemptTimeout)
		s.cancelMap[sc.ID] = cancel
		s.wg.Add(1)

		go s.runAttempt(ctx, attemptCtx, cancel, sc, cfg.IMEI, cfg.StaleAfterSec, slot, deadline, retryInterval, attemptTimeout, attemptNum)
	}
	s.mu.Unlock()
}

func (s *Scheduler) runAttempt(
	rootCtx context.Context,
	attemptCtx context.Context,
	cancel context.CancelFunc,
	sc config.Schedule,
	imei string,
	staleAfterSec int,
	slot string,
	deadline time.Time,
	retryInterval int,
	attemptTimeout time.Duration,
	attemptNum int,
) {
	defer s.wg.Done()
	defer cancel()

	_, err := s.applier.Apply(attemptCtx, imei, sc.Action, staleAfterSec, attemptTimeout)

	s.mu.Lock()
	defer s.mu.Unlock()

	// If daemon is shutting down and context was canceled before completion, leave disk untouched so reboot catches up.
	if rootCtx.Err() != nil {
		if st, ok := s.active[sc.ID]; ok && st.Slot == slot {
			st.Running = false
		}
		delete(s.cancelMap, sc.ID)
		return
	}

	st, exists := s.active[sc.ID]
	if !exists || st.Slot != slot {
		return
	}
	delete(s.cancelMap, sc.ID)
	st.Running = false

	finishedAt := s.clock()
	if err == nil {
		_ = s.store.RecordScheduleOutcome(sc.ID, slot, "success", attemptNum, finishedAt.Unix(), "", true)
		delete(s.active, sc.ID)
		return
	}

	st.LastError = err.Error()
	nextTry := finishedAt.Add(time.Duration(retryInterval) * time.Second)
	if nextTry.After(deadline) || !finishedAt.Before(deadline) {
		_ = s.store.RecordScheduleOutcome(sc.ID, slot, "failed", attemptNum, finishedAt.Unix(), err.Error(), true)
		delete(s.active, sc.ID)
		return
	}
	st.NextTryAt = nextTry
}

func (s *Scheduler) SnapshotViews() ([]ScheduleView, *NextSummary) {
	s.mu.Lock()
	now := s.clock()
	cfg := s.store.Snapshot()
	loc, _ := config.LoadLocation(cfg.Timezone)

	views := make([]ScheduleView, 0, len(cfg.Schedules))
	var best *NextSummary

	for _, sc := range cfg.Schedules {
		v := ScheduleView{Schedule: sc}

		if st, ok := s.active[sc.ID]; ok {
			state := "retrying"
			if st.Running {
				state = "running"
			}
			nextTry := st.NextTryAt.Unix()
			dl := st.Deadline.Unix()
			v.Live = &LiveStatus{
				State:      state,
				Attempts:   st.Attempts,
				NextTryAt:  &nextTry,
				DeadlineAt: &dl,
				LastError:  st.LastError,
				ActiveSlot: st.Slot,
			}
			if best == nil || !best.Retrying {
				best = &NextSummary{
					ScheduleID:   sc.ID,
					ScheduleName: sc.Name,
					Slot:         st.Slot,
					RunAt:        st.ScheduledAt.Unix(),
					Action:       sc.Action,
					Retrying:     true,
				}
			}
		}

		if sc.Enabled && now.Year() >= minValidYear {
			// Check if an active un-done occurrence should be referenced for skip-next if not already active
			activeSlot, activeAt, _, hasActive := ActiveOccurrence(sc, now, loc, cfg.DefaultRetryWindowSec)
			if hasActive && sc.LastDoneSlot != activeSlot {
				v.NextSlot = activeSlot
				ts := activeAt.Unix()
				v.NextRunAt = &ts
				if sc.SkipSlot == activeSlot {
					v.SkippedNext = true
					if _, effAt, ok := NextOccurrence(sc, activeAt, loc); ok {
						effTS := effAt.Unix()
						v.EffectiveNextAt = &effTS
					}
				}
			} else if nextSlot, nextAt, ok := NextOccurrence(sc, now, loc); ok {
				v.NextSlot = nextSlot
				ts := nextAt.Unix()
				v.NextRunAt = &ts
				if sc.SkipSlot == nextSlot {
					v.SkippedNext = true
					if _, effAt, ok2 := NextOccurrence(sc, nextAt, loc); ok2 {
						effTS := effAt.Unix()
						v.EffectiveNextAt = &effTS
					}
				}
				if best == nil || (!best.Retrying && ts < best.RunAt) {
					best = &NextSummary{
						ScheduleID:   sc.ID,
						ScheduleName: sc.Name,
						Slot:         nextSlot,
						RunAt:        ts,
						Skipped:      v.SkippedNext,
						Action:       sc.Action,
					}
				}
			}
		}

		views = append(views, v)
	}
	s.mu.Unlock()
	return views, best
}

func ActiveOccurrence(sc config.Schedule, now time.Time, loc *time.Location, defaultWindowSec int) (string, time.Time, time.Time, bool) {
	if now.Year() < minValidYear {
		return "", time.Time{}, time.Time{}, false
	}
	winSec := sc.RetryWindowSec
	if winSec <= 0 {
		winSec = defaultWindowSec
	}
	if winSec <= 0 {
		winSec = config.DefaultRetryWindowSec
	}
	winDur := time.Duration(winSec) * time.Second

	switch sc.Kind {
	case "once":
		t, err := time.ParseInLocation(config.OnceRunAtLayout, sc.RunAt, loc)
		if err != nil {
			return "", time.Time{}, time.Time{}, false
		}
		dl := t.Add(winDur)
		if !now.Before(t) && !now.After(dl) {
			return "once:" + sc.RunAt, t, dl, true
		}
		return "", time.Time{}, time.Time{}, false

	case "daily", "weekly":
		hour, minute, ok := parseClock(sc.Clock)
		if !ok {
			return "", time.Time{}, time.Time{}, false
		}
		localNow := now.In(loc)
		base := time.Date(localNow.Year(), localNow.Month(), localNow.Day(), 0, 0, 0, 0, loc)
		for _, offset := range [2]int{-1, 0} {
			day := base.AddDate(0, 0, offset)
			if sc.Kind == "weekly" && !slices.Contains(sc.Weekdays, int(day.Weekday())) {
				continue
			}
			cand := time.Date(day.Year(), day.Month(), day.Day(), hour, minute, 0, 0, loc)
			dl := cand.Add(winDur)
			if !now.Before(cand) && !now.After(dl) {
				slot := fmt.Sprintf("%04d-%02d-%02d@%s", day.Year(), int(day.Month()), day.Day(), sc.Clock)
				return slot, cand, dl, true
			}
		}
	}
	return "", time.Time{}, time.Time{}, false
}

func NextOccurrence(sc config.Schedule, now time.Time, loc *time.Location) (string, time.Time, bool) {
	if !sc.Enabled || now.Year() < minValidYear {
		return "", time.Time{}, false
	}
	switch sc.Kind {
	case "once":
		t, err := time.ParseInLocation(config.OnceRunAtLayout, sc.RunAt, loc)
		if err != nil || !t.After(now) {
			return "", time.Time{}, false
		}
		return "once:" + sc.RunAt, t, true

	case "daily", "weekly":
		hour, minute, ok := parseClock(sc.Clock)
		if !ok {
			return "", time.Time{}, false
		}
		localNow := now.In(loc)
		base := time.Date(localNow.Year(), localNow.Month(), localNow.Day(), 0, 0, 0, 0, loc)
		for offset := 0; offset <= 8; offset++ {
			day := base.AddDate(0, 0, offset)
			if sc.Kind == "weekly" && !slices.Contains(sc.Weekdays, int(day.Weekday())) {
				continue
			}
			cand := time.Date(day.Year(), day.Month(), day.Day(), hour, minute, 0, 0, loc)
			if cand.After(now) {
				slot := fmt.Sprintf("%04d-%02d-%02d@%s", day.Year(), int(day.Month()), day.Day(), sc.Clock)
				return slot, cand, true
			}
		}
	}
	return "", time.Time{}, false
}

func parseClock(s string) (int, int, bool) {
	if len(s) != 5 || s[2] != ':' {
		return 0, 0, false
	}
	h := int(s[0]-'0')*10 + int(s[1]-'0')
	m := int(s[3]-'0')*10 + int(s[4]-'0')
	if h < 0 || h > 23 || m < 0 || m > 59 {
		return 0, 0, false
	}
	return h, m, true
}
