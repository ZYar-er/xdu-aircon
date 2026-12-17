package scheduler

import (
	"context"
	"errors"
	"sync"
	"testing"
	"time"

	"github.com/ZYar-er/xdu-aircon/internal/aircon"
	"github.com/ZYar-er/xdu-aircon/internal/config"
)

type fakeApplier struct {
	mu    sync.Mutex
	calls int
	fail  error
	fn    func(call int, action aircon.Action) error
}

func (f *fakeApplier) Apply(_ context.Context, imei string, action aircon.Action, _ int, _ time.Duration) (aircon.Snapshot, error) {
	f.mu.Lock()
	f.calls++
	c := f.calls
	fn := f.fn
	err := f.fail
	f.mu.Unlock()

	if fn != nil {
		err = fn(c, action)
	}
	if err != nil {
		return aircon.Snapshot{}, err
	}
	return aircon.Snapshot{IMEI: imei, Power: true}, nil
}

func (f *fakeApplier) Calls() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.calls
}

func bPtr(v bool) *bool { return &v }
func iPtr(v int) *int   { return &v }

func setupStore(t *testing.T) (*config.Store, *time.Location) {
	t.Helper()
	store, err := config.OpenStore(t.TempDir(), "Asia/Shanghai")
	if err != nil {
		t.Fatal(err)
	}
	imei := "861234567890127"
	if _, err := store.UpdateSettings(config.SettingsPatch{IMEI: &imei}); err != nil {
		t.Fatal(err)
	}
	loc, _ := store.Location()
	return store, loc
}

func TestRebootNTPJumpCatchupAndNoDoubleFire(t *testing.T) {
	store, loc := setupStore(t)
	mode := aircon.ModeHeat
	sched, err := store.AddSchedule(config.Schedule{
		Name:     "早晨提前制热",
		Enabled:  true,
		Kind:     "weekly",
		Clock:    "06:30",
		Weekdays: []int{1, 2, 3, 4, 5}, // Mon-Fri (2026-12-18 is Friday)
		Action: aircon.Action{
			Power:       bPtr(true),
			Mode:        &mode,
			Temperature: iPtr(25),
			Heating:     bPtr(true),
		},
		RetryWindowSec:   1200,
		RetryIntervalSec: 30,
	}, 1766000000)
	if err != nil {
		t.Fatal(err)
	}

	applier := &fakeApplier{}
	s := New(store, applier)

	// 1. Router just booted before NTP sync -> 1970-01-01 -> must NOT fire or mark failed
	now := time.Date(1970, 1, 1, 0, 0, 10, 0, time.UTC)
	s.SetClock(func() time.Time { return now })
	s.Tick(context.Background())
	s.WaitIdle()
	if applier.Calls() != 0 {
		t.Fatalf("expected 0 calls before NTP sync, got %d", applier.Calls())
	}

	// 2. NTP jumps to Friday 2026-12-18 06:32:00 CST (within 20m window of 06:30) -> must catch up!
	now = time.Date(2026, 12, 18, 6, 32, 0, 0, loc)
	s.Tick(context.Background())
	s.WaitIdle()
	if applier.Calls() != 1 {
		t.Fatalf("expected 1 catchup call after NTP jump, got %d", applier.Calls())
	}

	// 3. Simulate second unexpected router reboot at 06:36:00 -> reloaded from disk -> must NOT double-fire
	reopened, err := config.OpenStore(store.Path()[:len(store.Path())-len("/config.json")], "")
	if err != nil {
		t.Fatal(err)
	}
	s2 := New(reopened, applier)
	now = time.Date(2026, 12, 18, 6, 36, 0, 0, loc)
	s2.SetClock(func() time.Time { return now })
	s2.Tick(context.Background())
	s2.WaitIdle()
	if applier.Calls() != 1 {
		t.Fatalf("expected still 1 call after reboot, got %d", applier.Calls())
	}
	gotCfg := reopened.Snapshot()
	if gotCfg.Schedules[0].ID != sched.ID || gotCfg.Schedules[0].LastRun == nil || gotCfg.Schedules[0].LastRun.Status != "success" {
		t.Fatalf("expected persisted success outcome, got %+v", gotCfg.Schedules[0].LastRun)
	}
}

func TestDormPowerReturnRetriesUntilSuccess(t *testing.T) {
	store, loc := setupStore(t)
	_, err := store.AddSchedule(config.Schedule{
		Name:             "早起开机",
		Enabled:          true,
		Kind:             "daily",
		Clock:            "06:30",
		Action:           aircon.Action{Power: bPtr(true)},
		RetryWindowSec:   1200,
		RetryIntervalSec: 30,
	}, 1766000000)
	if err != nil {
		t.Fatal(err)
	}

	applier := &fakeApplier{
		fn: func(call int, _ aircon.Action) error {
			if call < 3 {
				return errors.New("设备上报已过期或离线")
			}
			return nil
		},
	}
	s := New(store, applier)

	now := time.Date(2026, 12, 18, 6, 30, 5, 0, loc)
	s.SetClock(func() time.Time { return now })

	// Attempt 1 fails
	s.Tick(context.Background())
	s.WaitIdle()
	if applier.Calls() != 1 {
		t.Fatalf("expected 1 call, got %d", applier.Calls())
	}

	// Only 10s elapsed (< 30s interval) -> should NOT retry yet
	now = now.Add(10 * time.Second)
	s.Tick(context.Background())
	s.WaitIdle()
	if applier.Calls() != 1 {
		t.Fatalf("expected still 1 call before retry interval, got %d", applier.Calls())
	}

	// 31s elapsed -> Attempt 2 fails
	now = now.Add(21 * time.Second)
	s.Tick(context.Background())
	s.WaitIdle()
	if applier.Calls() != 2 {
		t.Fatalf("expected 2 calls, got %d", applier.Calls())
	}

	// 31s later -> Attempt 3 succeeds
	now = now.Add(31 * time.Second)
	s.Tick(context.Background())
	s.WaitIdle()
	if applier.Calls() != 3 {
		t.Fatalf("expected 3 calls, got %d", applier.Calls())
	}

	cfg := store.Snapshot()
	if cfg.Schedules[0].LastRun == nil || cfg.Schedules[0].LastRun.Status != "success" || cfg.Schedules[0].LastRun.Attempts != 3 {
		t.Fatalf("expected success with 3 attempts, got %+v", cfg.Schedules[0].LastRun)
	}
}

func TestSkipNextPauseAllAndOnceAutoDisable(t *testing.T) {
	store, loc := setupStore(t)
	s1, err := store.AddSchedule(config.Schedule{
		Name:    "每日早起",
		Enabled: true,
		Kind:    "daily",
		Clock:   "07:00",
		Action:  aircon.Action{Power: bPtr(true)},
	}, 1766000000)
	if err != nil {
		t.Fatal(err)
	}

	applier := &fakeApplier{}
	sched := New(store, applier)

	// Before 07:00 on Dec 18, user clicks SkipNext
	now := time.Date(2026, 12, 18, 0, 30, 0, 0, loc)
	sched.SetClock(func() time.Time { return now })
	if _, err := sched.SkipNext(s1.ID); err != nil {
		t.Fatal(err)
	}
	views, _ := sched.SnapshotViews()
	if !views[0].SkippedNext {
		t.Fatal("expected SkippedNext == true")
	}

	// At 07:01 on Dec 18 -> skipped, no AC command sent
	now = time.Date(2026, 12, 18, 7, 1, 0, 0, loc)
	sched.Tick(context.Background())
	sched.WaitIdle()
	if applier.Calls() != 0 {
		t.Fatalf("expected 0 calls when skipped, got %d", applier.Calls())
	}
	if store.Snapshot().Schedules[0].LastRun.Status != "skipped" {
		t.Fatalf("expected skipped status, got %+v", store.Snapshot().Schedules[0].LastRun)
	}

	// PauseAll on Dec 19 07:01 -> should not run while paused, then resumes on unpause inside window!
	if _, err := store.SetPauseAll(true); err != nil {
		t.Fatal(err)
	}
	now = time.Date(2026, 12, 19, 7, 1, 0, 0, loc)
	sched.Tick(context.Background())
	sched.WaitIdle()
	if applier.Calls() != 0 {
		t.Fatalf("expected 0 calls while PauseAll=true, got %d", applier.Calls())
	}

	if _, err := store.SetPauseAll(false); err != nil {
		t.Fatal(err)
	}
	now = time.Date(2026, 12, 19, 7, 10, 0, 0, loc)
	sched.Tick(context.Background())
	sched.WaitIdle()
	if applier.Calls() != 1 {
		t.Fatalf("expected 1 call after unpausing inside window, got %d", applier.Calls())
	}

	// Once schedule (countdown off) fires and auto-disables
	onceSched, err := store.AddSchedule(config.Schedule{
		Name:    "1小时后关机",
		Enabled: true,
		Kind:    "once",
		RunAt:   "2026-12-19T08:10",
		Action:  aircon.Action{Power: bPtr(false)},
	}, 1766000000)
	if err != nil {
		t.Fatal(err)
	}
	now = time.Date(2026, 12, 19, 8, 10, 5, 0, loc)
	sched.Tick(context.Background())
	sched.WaitIdle()
	if applier.Calls() != 2 {
		t.Fatalf("expected 2 calls including once schedule, got %d", applier.Calls())
	}
	for _, sc := range store.Snapshot().Schedules {
		if sc.ID == onceSched.ID && sc.Enabled {
			t.Fatal("expected once schedule to auto-disable after completion")
		}
	}
}

func TestWindowExpiryMarksFailedAndStopsRetrying(t *testing.T) {
	store, loc := setupStore(t)
	_, err := store.AddSchedule(config.Schedule{
		Name:             "过期失败测试",
		Enabled:          true,
		Kind:             "daily",
		Clock:            "06:30",
		Action:           aircon.Action{Power: bPtr(true)},
		RetryWindowSec:   120,
		RetryIntervalSec: 60,
	}, 1766000000)
	if err != nil {
		t.Fatal(err)
	}

	applier := &fakeApplier{fail: errors.New("上游超时")}
	sched := New(store, applier)

	now := time.Date(2026, 12, 18, 6, 30, 10, 0, loc)
	sched.SetClock(func() time.Time { return now })
	sched.Tick(context.Background())
	sched.WaitIdle()

	// Next try at 06:31:10 (still <= 06:32:00)
	now = time.Date(2026, 12, 18, 6, 31, 15, 0, loc)
	sched.Tick(context.Background())
	sched.WaitIdle()

	// Next try would be 06:32:15 > 06:32:00 deadline -> marks failed!
	sc := store.Snapshot().Schedules[0]
	if sc.LastRun == nil || sc.LastRun.Status != "failed" || sc.LastDoneSlot != "2026-12-18@06:30" {
		t.Fatalf("expected failed outcome & LastDoneSlot set, got %+v slot=%q", sc.LastRun, sc.LastDoneSlot)
	}
}

func TestStartupGraceBlocksSysfixtimeAndLiftsOnNTPJump(t *testing.T) {
	store, loc := setupStore(t)
	if _, err := store.AddSchedule(config.Schedule{
		Name:    "昨晚关机",
		Enabled: true,
		Kind:    "daily",
		Clock:   "23:25",
		Action:  aircon.Action{Power: bPtr(false)},
	}, 1766000000); err != nil {
		t.Fatal(err)
	}
	if _, err := store.AddSchedule(config.Schedule{
		Name:    "早起开机",
		Enabled: true,
		Kind:    "daily",
		Clock:   "06:30",
		Action:  aircon.Action{Power: bPtr(true)},
	}, 1766000000); err != nil {
		t.Fatal(err)
	}

	applier := &fakeApplier{}
	sched := New(store, applier)

	monoNow := time.Unix(1000, 0)
	// OpenWrt sysfixtime sets clock to last night's file mtime (2026-12-17 23:26, within 23:25's window!)
	wallNow := time.Date(2026, 12, 17, 23, 26, 0, 0, loc)
	sched.SetMonoClock(func() time.Time { return monoNow })
	sched.SetClock(func() time.Time { return wallNow })
	sched.ArmStartupGrace()

	// t+0s and t+5s: must NOT trigger stale 23:25 sysfixtime slot
	sched.Tick(context.Background())
	sched.WaitIdle()
	monoNow = monoNow.Add(5 * time.Second)
	wallNow = wallNow.Add(5 * time.Second)
	sched.Tick(context.Background())
	sched.WaitIdle()
	if applier.Calls() != 0 {
		t.Fatalf("expected 0 calls during sysfixtime grace, got %d", applier.Calls())
	}

	// t+8s: NTP jumps wall clock to 2026-12-18 06:31 -> grace lifts immediately and 06:30 fires!
	monoNow = monoNow.Add(3 * time.Second)
	wallNow = time.Date(2026, 12, 18, 6, 31, 0, 0, loc)
	sched.Tick(context.Background())
	sched.WaitIdle()
	if applier.Calls() != 1 {
		t.Fatalf("expected 1 call for 06:30 after NTP jump, got %d", applier.Calls())
	}
	sc := store.Snapshot().Schedules
	if sc[0].LastRun != nil {
		t.Fatalf("23:25 schedule must not have run, got %+v", sc[0].LastRun)
	}
	if sc[1].LastRun == nil || sc[1].LastRun.Status != "success" {
		t.Fatalf("expected 06:30 schedule success, got %+v", sc[1].LastRun)
	}
}

func TestStartupGraceExpiresNaturallyWhenClockAlreadySynced(t *testing.T) {
	store, loc := setupStore(t)
	if _, err := store.AddSchedule(config.Schedule{
		Name:    "早起开机",
		Enabled: true,
		Kind:    "daily",
		Clock:   "06:30",
		Action:  aircon.Action{Power: bPtr(true)},
	}, 1766000000); err != nil {
		t.Fatal(err)
	}

	applier := &fakeApplier{}
	sched := New(store, applier)

	monoNow := time.Unix(2000, 0)
	wallNow := time.Date(2026, 12, 18, 6, 32, 0, 0, loc)
	sched.SetMonoClock(func() time.Time { return monoNow })
	sched.SetClock(func() time.Time { return wallNow })
	sched.SetStartupGrace(20 * time.Second)
	sched.ArmStartupGrace()

	// t+5s (< 20s): still in grace
	monoNow = monoNow.Add(5 * time.Second)
	wallNow = wallNow.Add(5 * time.Second)
	sched.Tick(context.Background())
	sched.WaitIdle()
	if applier.Calls() != 0 {
		t.Fatalf("expected 0 calls before grace expiry, got %d", applier.Calls())
	}

	// t+21s (>= 20s): grace expired naturally -> fires
	monoNow = monoNow.Add(16 * time.Second)
	wallNow = wallNow.Add(16 * time.Second)
	sched.Tick(context.Background())
	sched.WaitIdle()
	if applier.Calls() != 1 {
		t.Fatalf("expected 1 call after grace expiry, got %d", applier.Calls())
	}
}
