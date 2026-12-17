package aircon

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"
)

type mockUpstream struct {
	mu          sync.Mutex
	imei        string
	switchState int
	runMode     int
	tempSet     int
	indoorTemp  float64
	windSpeed   int
	swing       int
	strong      int
	heating     int
	elecAmount  float64
	timestamp   int64
	commands    []map[string]any
	delayReads  int
	readCount   int
}

func (m *mockUpstream) handler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc(StateEndpoint, func(w http.ResponseWriter, r *http.Request) {
		m.mu.Lock()
		defer m.mu.Unlock()
		imei := r.URL.Query().Get("imei")
		if imei == "" {
			_ = json.NewEncoder(w).Encode(map[string]any{
				"success": false,
				"message": "操作失败",
				"code":    500,
			})
			return
		}
		m.readCount++
		state := map[string]any{
			"imei":            m.imei,
			"switchStatus":    m.switchState,
			"runMode":         m.runMode,
			"tempSet":         m.tempSet,
			"indoorTemp":      m.indoorTemp,
			"windSpeed":       m.windSpeed,
			"verticalSwing":   m.swing,
			"strongMode":      m.strong,
			"electricHeating": m.heating,
			"electricAmount":  m.elecAmount,
			"timestamp":       m.timestamp,
			"errCode":         nil,
		}
		if m.delayReads > 0 {
			m.delayReads--
			// Return previous stale state before applying latest command visually
			_ = json.NewEncoder(w).Encode(map[string]any{
				"success": true,
				"result":  state,
			})
			return
		}
		_ = json.NewEncoder(w).Encode(map[string]any{
			"success": true,
			"result":  state,
		})
	})

	mux.HandleFunc(CmdEndpoint, func(w http.ResponseWriter, r *http.Request) {
		var body map[string]any
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		m.mu.Lock()
		defer m.mu.Unlock()
		m.commands = append(m.commands, body)

		// Only apply to device state if not intentionally delaying
		applyNow := func() {
			if v, ok := body["switchStatus"].(float64); ok {
				m.switchState = int(v)
			}
			if v, ok := body["runMode"].(string); ok {
				switch v {
				case "0":
					m.runMode = 0
				case "1":
					m.runMode = 1
				case "2":
					m.runMode = 2
				case "3":
					m.runMode = 3
				case "4":
					m.runMode = 4
				}
			}
			if v, ok := body["tempSet"].(float64); ok {
				m.tempSet = int(v)
			}
			if v, ok := body["windSpeed"].(float64); ok {
				m.windSpeed = int(v)
			} else if v, ok := body["windSpeed"].(string); ok {
				switch v {
				case "0":
					m.windSpeed = 0
				case "1":
					m.windSpeed = 1
				case "2":
					m.windSpeed = 2
				case "3":
					m.windSpeed = 3
				case "4":
					m.windSpeed = 4
				}
			}
			if v, ok := body["verticalSwing"].(float64); ok {
				m.swing = int(v)
			}
			if v, ok := body["strongMode"].(float64); ok {
				m.strong = int(v)
			}
			if v, ok := body["electricHeating"].(float64); ok {
				m.heating = int(v)
			}
			m.timestamp++
		}
		applyNow()
		_ = json.NewEncoder(w).Encode(map[string]any{"success": true, "result": nil})
	})
	return mux
}

func ptr[T any](v T) *T { return &v }

func TestApplySequenceAndPayloadTypes(t *testing.T) {
	now := int64(1766000000)
	up := &mockUpstream{
		imei:        "861234567890126",
		switchState: 0,
		runMode:     2, // cool
		tempSet:     26,
		indoorTemp:  12.5,
		windSpeed:   2,
		timestamp:   now - 30,
	}
	srv := httptest.NewServer(up.handler())
	defer srv.Close()

	client := NewClient()
	client.Host = srv.URL
	svc := NewService(client)
	svc.SetClock(func() time.Time { return time.Unix(now, 0) })
	svc.SetSleep(func(context.Context, time.Duration) error { return nil })

	act := Action{
		Power:       ptr(true),
		Mode:        ptr(ModeHeat),
		Temperature: ptr(25),
		Speed:       ptr(SpeedLow),
		Swing:       ptr(true),
		Heating:     ptr(true),
	}
	snap, err := svc.Apply(context.Background(), up.imei, act, 600, 10*time.Second)
	if err != nil {
		t.Fatalf("Apply failed: %v", err)
	}
	if !snap.Power || snap.Mode != ModeHeat || snap.Temperature != 25 || snap.Speed != SpeedLow || !snap.Swing || !snap.Heating {
		t.Fatalf("unexpected final snapshot: %+v", snap)
	}

	if len(up.commands) != 6 {
		t.Fatalf("expected 6 upstream commands (power, mode, temp, speed, swing, heating), got %d: %#v", len(up.commands), up.commands)
	}
	// Verify runMode is JSON string in mode command and windSpeed is JSON int
	modeCmd := up.commands[1]
	if _, ok := modeCmd["runMode"].(string); !ok {
		t.Fatalf("expected runMode to be string in mode cmd, got %T", modeCmd["runMode"])
	}
	if _, ok := modeCmd["windSpeed"].(float64); !ok {
		t.Fatalf("expected windSpeed to be number in mode cmd, got %T", modeCmd["windSpeed"])
	}
	// Verify windSpeed is JSON string in speed command
	speedCmd := up.commands[3]
	if _, ok := speedCmd["windSpeed"].(string); !ok {
		t.Fatalf("expected windSpeed to be string in speed cmd, got %T", speedCmd["windSpeed"])
	}
}

func TestApplySkipsWhenAlreadyAtTarget(t *testing.T) {
	now := int64(1766000000)
	up := &mockUpstream{
		imei:        "861234567890126",
		switchState: 1,
		runMode:     1,
		tempSet:     25,
		windSpeed:   0,
		heating:     1,
		timestamp:   now - 20,
	}
	srv := httptest.NewServer(up.handler())
	defer srv.Close()

	client := NewClient()
	client.Host = srv.URL
	svc := NewService(client)
	svc.SetClock(func() time.Time { return time.Unix(now, 0) })

	act := Action{Power: ptr(true), Mode: ptr(ModeHeat), Temperature: ptr(25), Heating: ptr(true)}
	if _, err := svc.Apply(context.Background(), up.imei, act, 600, 10*time.Second); err != nil {
		t.Fatalf("Apply failed: %v", err)
	}
	if len(up.commands) != 0 {
		t.Fatalf("expected 0 commands when already at target, got %d", len(up.commands))
	}
}

func TestApplyRejectsStaleTimestampWhenDormPowerOff(t *testing.T) {
	now := int64(1766000000)
	up := &mockUpstream{
		imei:        "861234567890126",
		switchState: 1,
		runMode:     1,
		tempSet:     25,
		windSpeed:   0,
		heating:     1,
		timestamp:   now - 3600, // 1 hour old -> stale
	}
	// Override cmd endpoint not to advance timestamp (simulating cached stale platform state while dorm powered off)
	mux := http.NewServeMux()
	mux.HandleFunc(StateEndpoint, func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewEncoder(w).Encode(map[string]any{
			"success": true,
			"result": map[string]any{
				"imei":            up.imei,
				"switchStatus":    1,
				"runMode":         1,
				"tempSet":         25,
				"windSpeed":       0,
				"verticalSwing":   0,
				"strongMode":      0,
				"electricHeating": 1,
				"timestamp":       now - 3600,
			},
		})
	})
	mux.HandleFunc(CmdEndpoint, func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewEncoder(w).Encode(map[string]any{"success": true})
	})
	srv := httptest.NewServer(mux)
	defer srv.Close()

	client := NewClient()
	client.Host = srv.URL
	svc := NewService(client)
	svc.SetClock(func() time.Time { return time.Unix(now, 0) })
	svc.SetSleep(func(context.Context, time.Duration) error { return nil })

	act := Action{Power: ptr(true), Mode: ptr(ModeHeat), Temperature: ptr(25), Heating: ptr(true)}
	if _, err := svc.Apply(context.Background(), up.imei, act, 600, 10*time.Second); err == nil {
		t.Fatal("expected error for stale timestamp, got nil")
	}
}

func TestConfirmRetriesAndSucceedsOnThirdPoll(t *testing.T) {
	now := int64(1766000000)
	imei := "861234567890126"
	pollsAfterCmd := 0
	cmdReceived := false

	mux := http.NewServeMux()
	mux.HandleFunc(StateEndpoint, func(w http.ResponseWriter, r *http.Request) {
		power := 0
		ts := now - 20
		if cmdReceived {
			pollsAfterCmd++
			if pollsAfterCmd >= 3 {
				power = 1
				ts = now
			}
		}
		_ = json.NewEncoder(w).Encode(map[string]any{
			"success": true,
			"result": map[string]any{
				"imei":            imei,
				"switchStatus":    power,
				"runMode":         1,
				"tempSet":         23,
				"windSpeed":       0,
				"verticalSwing":   0,
				"strongMode":      0,
				"electricHeating": 0,
				"timestamp":       ts,
			},
		})
	})
	mux.HandleFunc(CmdEndpoint, func(w http.ResponseWriter, r *http.Request) {
		cmdReceived = true
		_ = json.NewEncoder(w).Encode(map[string]any{"success": true})
	})
	srv := httptest.NewServer(mux)
	defer srv.Close()

	client := NewClient()
	client.Host = srv.URL
	svc := NewService(client)
	svc.SetClock(func() time.Time { return time.Unix(now, 0) })
	svc.SetSleep(func(context.Context, time.Duration) error { return nil })

	snap, err := svc.Apply(context.Background(), imei, Action{Power: ptr(true)}, 600, 10*time.Second)
	if err != nil {
		t.Fatalf("expected confirmation on 3rd poll, got err: %v", err)
	}
	if !snap.Power || pollsAfterCmd != 3 {
		t.Fatalf("unexpected state: power=%v pollsAfterCmd=%d", snap.Power, pollsAfterCmd)
	}
}

func TestIMEIMismatchAndSafeTextRedaction(t *testing.T) {
	now := int64(1766000000)
	mux := http.NewServeMux()
	mux.HandleFunc(StateEndpoint, func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewEncoder(w).Encode(map[string]any{
			"success": true,
			"result": map[string]any{
				"imei":            "999999999999999",
				"switchStatus":    0,
				"runMode":         0,
				"tempSet":         25,
				"windSpeed":       0,
				"verticalSwing":   0,
				"strongMode":      0,
				"electricHeating": 0,
				"timestamp":       now,
			},
		})
	})
	srv := httptest.NewServer(mux)
	defer srv.Close()

	client := NewClient()
	client.Host = srv.URL
	if _, err := client.State(context.Background(), "861234567890126"); err == nil {
		t.Fatal("expected mismatch error")
	}

	redacted := SafeText("device 861234567890126   not\nfound")
	if strings.Contains(redacted, "861234567890126") || !strings.Contains(redacted, "[已隐藏]") {
		t.Fatalf("unexpected SafeText output: %q", redacted)
	}
}

func TestActionValidation(t *testing.T) {
	if err := (Action{}).Validate(); err == nil {
		t.Fatal("empty action should fail validation")
	}
	if err := (Action{Power: ptr(false), Temperature: ptr(22)}).Validate(); err == nil {
		t.Fatal("power=false with extra fields should fail validation")
	}
	if err := (Action{Temperature: ptr(17)}).Validate(); err == nil {
		t.Fatal("temperature 17 should fail validation")
	}
	if err := (Action{Strong: ptr(true), Speed: ptr(SpeedLow)}).Validate(); err == nil {
		t.Fatal("strong=true with non-auto speed should fail validation")
	}
	if err := (Action{Power: ptr(true), Mode: ptr(ModeHeat), Temperature: ptr(25), Heating: ptr(true)}).Validate(); err != nil {
		t.Fatalf("valid winter heat action failed: %v", err)
	}
}

func TestApplyModeAlreadyActivePreservesCustomTemp(t *testing.T) {
	now := int64(1766000000)
	up := &mockUpstream{
		imei:        "861234567890126",
		switchState: 1,
		runMode:     1, // heat
		tempSet:     25,
		windSpeed:   2,
		heating:     1,
		timestamp:   now - 10,
	}
	srv := httptest.NewServer(up.handler())
	defer srv.Close()

	client := NewClient()
	client.Host = srv.URL
	svc := NewService(client)
	svc.SetClock(func() time.Time { return time.Unix(now, 0) })

	snap, err := svc.Apply(context.Background(), up.imei, Action{Mode: ptr(ModeHeat)}, 600, 10*time.Second)
	if err != nil {
		t.Fatalf("expected Apply(ModeHeat) to succeed without resetting custom temp/heating, got: %v", err)
	}
	if snap.Temperature != 25 || !snap.Heating {
		t.Fatalf("expected preserved temp=25 heating=true, got %+v", snap)
	}
	if len(up.commands) != 0 {
		t.Fatalf("expected 0 commands when already in heat mode, got %d", len(up.commands))
	}
}
