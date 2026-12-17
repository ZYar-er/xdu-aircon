package aircon

import (
	"context"
	"errors"
	"sync"
	"time"
)

const (
	confirmMaxAttempts = 12
	confirmInterval    = 300 * time.Millisecond
	DefaultOpTimeout   = 45 * time.Second
)

type StatusView struct {
	IMEIConfigured bool      `json:"imei_configured"`
	LastCheckAt    *int64    `json:"last_check_at"`
	LastError      string    `json:"last_error,omitempty"`
	Freshness      string    `json:"freshness"`
	State          *Snapshot `json:"state"`
}

type Service struct {
	client *Client
	clock  func() time.Time
	sleep  func(context.Context, time.Duration) error

	mu          sync.Mutex
	cachedIMEI  string
	lastCheckAt *int64
	lastError   string
	lastSnap    *Snapshot
}

func NewService(client *Client) *Service {
	if client == nil {
		client = NewClient()
	}
	return &Service{
		client: client,
		clock:  time.Now,
		sleep:  sleepWithContext,
	}
}

func (s *Service) SetClock(fn func() time.Time) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.clock = fn
	if s.client != nil {
		s.client.Clock = fn
	}
}

func (s *Service) SetSleep(fn func(context.Context, time.Duration) error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.sleep = fn
}

func sleepWithContext(ctx context.Context, d time.Duration) error {
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-t.C:
		return nil
	}
}

func (s *Service) resetIfIMEIChangedLocked(imei string) {
	if s.cachedIMEI != imei {
		s.cachedIMEI = imei
		s.lastCheckAt = nil
		s.lastError = ""
		s.lastSnap = nil
	}
}

func (s *Service) Status(imei string, staleAfterSec int) StatusView {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.statusLocked(imei, staleAfterSec)
}

func (s *Service) statusLocked(imei string, staleAfterSec int) StatusView {
	s.resetIfIMEIChangedLocked(imei)
	now := s.clock().Unix()
	view := StatusView{
		IMEIConfigured: imei != "",
		LastCheckAt:    s.lastCheckAt,
		LastError:      s.lastError,
		Freshness:      "unknown",
	}
	if s.lastSnap != nil {
		cp := *s.lastSnap
		view.State = &cp
		view.Freshness = cp.Freshness(now, staleAfterSec)
	}
	return view
}

func (s *Service) Refresh(ctx context.Context, imei string, staleAfterSec int) (StatusView, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	s.resetIfIMEIChangedLocked(imei)
	if imei == "" {
		return s.statusLocked(imei, staleAfterSec), &DeviceError{Message: "尚未配置空调 IMEI"}
	}
	snap, err := s.client.State(ctx, imei)
	now := s.clock().Unix()
	s.lastCheckAt = &now
	if err != nil {
		s.lastError = err.Error()
		return s.statusLocked(imei, staleAfterSec), err
	}
	s.lastError = ""
	s.lastSnap = &snap
	return s.statusLocked(imei, staleAfterSec), nil
}

func (s *Service) TestIMEI(ctx context.Context, imei string) (Snapshot, error) {
	if imei == "" {
		return Snapshot{}, &DeviceError{Message: "请输入有效的 15 位 IMEI"}
	}
	opCtx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	return s.client.State(opCtx, imei)
}

func (s *Service) Apply(ctx context.Context, imei string, action Action, staleAfterSec int, timeout time.Duration) (Snapshot, error) {
	if err := action.Validate(); err != nil {
		return Snapshot{}, err
	}
	if imei == "" {
		return Snapshot{}, &DeviceError{Message: "尚未配置空调 IMEI"}
	}
	if timeout <= 0 {
		timeout = DefaultOpTimeout
	}

	s.mu.Lock()
	defer s.mu.Unlock()
	s.resetIfIMEIChangedLocked(imei)

	opCtx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()

	state, err := s.applyLocked(opCtx, imei, action, staleAfterSec)
	now := s.clock().Unix()
	s.lastCheckAt = &now
	if err != nil {
		s.lastError = err.Error()
		return Snapshot{}, err
	}
	s.lastError = ""
	s.lastSnap = &state
	return state, nil
}

func (s *Service) applyLocked(ctx context.Context, imei string, action Action, staleAfterSec int) (Snapshot, error) {
	isRecent := func(st Snapshot) bool {
		return st.Freshness(s.clock().Unix(), staleAfterSec) == "recent"
	}

	state, err := s.client.State(ctx, imei)
	if err != nil {
		return Snapshot{}, mapTimeoutErr(ctx, err)
	}

	if !(isRecent(state) && AtTarget(action, state)) {
		for _, cmd := range RequestedCommands(action) {
			if isRecent(state) && (cmd.Matches(state) || (cmd.Field == "mode" && action.Mode != nil && state.Mode == *action.Mode)) {
				continue
			}
			if err := s.client.SendCommand(ctx, imei, cmd.Payload); err != nil {
				return Snapshot{}, mapTimeoutErr(ctx, err)
			}
			confirmed, err := s.confirmLocked(ctx, imei, cmd, state, staleAfterSec)
			if err != nil {
				return Snapshot{}, mapTimeoutErr(ctx, err)
			}
			state = confirmed
		}
	}

	if !isRecent(state) || !AtTarget(action, state) {
		if !isRecent(state) {
			return Snapshot{}, &DeviceError{Message: "设备上报已过期或离线，无法确认操作已生效"}
		}
		return Snapshot{}, &DeviceError{Message: "最终回读未达到目标状态"}
	}
	return state, nil
}

func (s *Service) confirmLocked(ctx context.Context, imei string, cmd NamedCommand, previous Snapshot, staleAfterSec int) (Snapshot, error) {
	reason := "设备回读与指令不一致"
	prevRecent := previous.Freshness(s.clock().Unix(), staleAfterSec) == "recent"

	for attempt := 0; attempt < confirmMaxAttempts; attempt++ {
		if attempt > 0 {
			if err := s.sleep(ctx, confirmInterval); err != nil {
				return Snapshot{}, err
			}
		}
		observed, err := s.client.State(ctx, imei)
		if err != nil {
			if errors.Is(err, context.Canceled) {
				return Snapshot{}, err
			}
			reason = err.Error()
			continue
		}
		if observed.Freshness(s.clock().Unix(), staleAfterSec) != "recent" {
			reason = "设备上报过期或缺少有效时间"
			continue
		}
		if prevRecent && previous.DeviceTimestamp != nil && observed.DeviceTimestamp != nil &&
			*observed.DeviceTimestamp < *previous.DeviceTimestamp {
			reason = "设备回读时间早于指令前的状态"
			continue
		}
		if cmd.Matches(observed) {
			return observed, nil
		}
		reason = "设备回读与指令不一致"
	}
	return Snapshot{}, &DeviceError{Message: reason}
}

func mapTimeoutErr(ctx context.Context, err error) error {
	if errors.Is(ctx.Err(), context.DeadlineExceeded) {
		return &DeviceError{Message: "设备响应超时，操作未确认"}
	}
	return err
}
