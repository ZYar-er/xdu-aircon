package config

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/ZYar-er/xdu-aircon/internal/aircon"
)

func boolPtr(v bool) *bool { return &v }
func intPtr(v int) *int    { return &v }

func TestStoreRoundTripAndDefaults(t *testing.T) {
	dir := t.TempDir()
	store, err := OpenStore(dir, "")
	if err != nil {
		t.Fatalf("OpenStore failed: %v", err)
	}
	cfg := store.Snapshot()
	if cfg.Timezone != DefaultTimezone {
		t.Fatalf("expected default tz %s, got %s", DefaultTimezone, cfg.Timezone)
	}
	if cfg.DefaultRetryWindowSec != DefaultRetryWindowSec || cfg.DefaultRetryIntervalSec != DefaultRetryIntervalSec {
		t.Fatalf("unexpected retry defaults: %+v", cfg)
	}
	if cfg.SessionSecret == "" {
		t.Fatal("expected generated SessionSecret")
	}

	// Verify file permissions 0600
	info, err := os.Stat(filepath.Join(dir, "config.json"))
	if err != nil {
		t.Fatalf("stat config.json: %v", err)
	}
	if info.Mode().Perm() != 0o600 {
		t.Fatalf("expected 0600 perms, got %o", info.Mode().Perm())
	}

	imei := "861234567890126"
	if _, err := store.UpdateSettings(SettingsPatch{IMEI: &imei}); err != nil {
		t.Fatalf("UpdateSettings failed: %v", err)
	}

	mode := aircon.ModeHeat
	sched, err := store.AddSchedule(Schedule{
		Name:     "工作日早起制热",
		Enabled:  true,
		Kind:     "weekly",
		Clock:    "06:30",
		Weekdays: []int{5, 1, 2, 3, 4, 1}, // test dedup & sorting
		Action: aircon.Action{
			Power:       boolPtr(true),
			Mode:        &mode,
			Temperature: intPtr(25),
			Heating:     boolPtr(true),
		},
	}, 1766000000)
	if err != nil {
		t.Fatalf("AddSchedule failed: %v", err)
	}
	if len(sched.Weekdays) != 5 || sched.Weekdays[0] != 1 || sched.Weekdays[4] != 5 {
		t.Fatalf("unexpected normalized weekdays: %v", sched.Weekdays)
	}

	// Re-open from disk
	reopened, err := OpenStore(dir, "")
	if err != nil {
		t.Fatalf("re-open failed: %v", err)
	}
	rcfg := reopened.Snapshot()
	if rcfg.IMEI != imei || len(rcfg.Schedules) != 1 || rcfg.Schedules[0].Name != "工作日早起制热" {
		t.Fatalf("unexpected reopened config: %+v", rcfg)
	}
}

func TestPasswordSetVerifyClearAndSecretRotation(t *testing.T) {
	store, err := OpenStore(t.TempDir(), "")
	if err != nil {
		t.Fatalf("OpenStore failed: %v", err)
	}
	origSecret := store.SessionSecret()
	if store.HasPassword() {
		t.Fatal("expected no password initially")
	}
	if err := store.SetPassword("123"); err == nil {
		t.Fatal("expected short password rejection")
	}
	if err := store.SetPassword("dorm-secret-2026"); err != nil {
		t.Fatalf("SetPassword failed: %v", err)
	}
	if !store.HasPassword() {
		t.Fatal("expected HasPassword true")
	}
	if !store.VerifyPassword("dorm-secret-2026") {
		t.Fatal("expected VerifyPassword true")
	}
	if store.VerifyPassword("wrong-password") {
		t.Fatal("expected VerifyPassword false for wrong password")
	}
	if store.SessionSecret() == origSecret {
		t.Fatal("expected SessionSecret rotation when setting password")
	}
	setSecret := store.SessionSecret()

	if err := store.SetPassword(""); err != nil {
		t.Fatalf("clearing password failed: %v", err)
	}
	if store.HasPassword() || store.VerifyPassword("dorm-secret-2026") {
		t.Fatal("expected password cleared")
	}
	if store.SessionSecret() == setSecret {
		t.Fatal("expected SessionSecret rotation when clearing password")
	}
}

func TestLoadLocationFallback(t *testing.T) {
	loc, name := LoadLocation("Asia/Shanghai")
	if name != "Asia/Shanghai" {
		t.Fatalf("expected Asia/Shanghai, got %s", name)
	}
	_, off := time.Date(2026, 12, 18, 6, 30, 0, 0, loc).Zone()
	if off != 8*3600 {
		t.Fatalf("expected +8h offset, got %d", off)
	}

	loc2, name2, err := ValidateTimezone("UTC+8")
	if err != nil || name2 != "UTC+8" {
		t.Fatalf("expected UTC+8 valid, err=%v name=%s", err, name2)
	}
	_, off2 := time.Date(2026, 12, 18, 6, 30, 0, 0, loc2).Zone()
	if off2 != 8*3600 {
		t.Fatalf("expected +8h offset for UTC+8, got %d", off2)
	}

	if _, _, err := ValidateTimezone("Bogus/Nowhere"); err == nil {
		t.Fatal("expected invalid timezone error")
	}
}

func TestScheduleValidation(t *testing.T) {
	loc, _ := LoadLocation("Asia/Shanghai")
	validAct := aircon.Action{Power: boolPtr(false)}

	cases := []struct {
		name  string
		sched Schedule
		ok    bool
	}{
		{"valid daily", Schedule{Name: "Morning", Kind: "daily", Clock: "06:30", Action: validAct}, true},
		{"bad clock", Schedule{Name: "Morning", Kind: "daily", Clock: "25:00", Action: validAct}, false},
		{"weekly no days", Schedule{Name: "Week", Kind: "weekly", Clock: "06:30", Action: validAct}, false},
		{"weekly invalid day", Schedule{Name: "Week", Kind: "weekly", Clock: "06:30", Weekdays: []int{7}, Action: validAct}, false},
		{"valid once", Schedule{Name: "Once", Kind: "once", RunAt: "2026-12-18T06:30", Action: validAct}, true},
		{"bad once", Schedule{Name: "Once", Kind: "once", RunAt: "invalid", Action: validAct}, false},
		{"interval >= window", Schedule{Name: "Morning", Kind: "daily", Clock: "06:30", Action: validAct, RetryWindowSec: 60, RetryIntervalSec: 60}, false},
	}

	for _, tc := range cases {
		err := ValidateAndNormalizeSchedule(&tc.sched, loc)
		if (err == nil) != tc.ok {
			t.Errorf("case %q: expected ok=%v, got err=%v", tc.name, tc.ok, err)
		}
	}
}

func TestLoadLocationCached(t *testing.T) {
	loc1, name1 := LoadLocation("Asia/Shanghai")
	loc2, name2 := LoadLocation("Asia/Shanghai")
	if name1 != "Asia/Shanghai" || name2 != "Asia/Shanghai" {
		t.Fatalf("unexpected names: %q %q", name1, name2)
	}
	if loc1 != loc2 {
		t.Fatalf("expected cached *time.Location pointer equality, got %p vs %p", loc1, loc2)
	}
	if _, _, err := ValidateTimezone("Invalid/TZ_For_Cache_Test"); err == nil {
		t.Fatal("expected invalid timezone error")
	}
	if _, ok := locCache.Load("Invalid/TZ_For_Cache_Test"); ok {
		t.Fatal("invalid timezone must not be cached")
	}
}
