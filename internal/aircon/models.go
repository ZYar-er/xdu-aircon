package aircon

import (
	"errors"
	"fmt"
)

type Mode string

const (
	ModeFan  Mode = "fan"
	ModeHeat Mode = "heat"
	ModeCool Mode = "cool"
	ModeDry  Mode = "dry"
	ModeAuto Mode = "auto"
)

var modeIndex = map[Mode]int{
	ModeFan:  0,
	ModeHeat: 1,
	ModeCool: 2,
	ModeDry:  3,
	ModeAuto: 4,
}

var modesByIndex = []Mode{
	ModeFan,
	ModeHeat,
	ModeCool,
	ModeDry,
	ModeAuto,
}

func (m Mode) Valid() bool {
	_, ok := modeIndex[m]
	return ok
}

type WindSpeed string

const (
	SpeedAuto   WindSpeed = "auto"
	SpeedSilent WindSpeed = "silent"
	SpeedLow    WindSpeed = "low"
	SpeedMedium WindSpeed = "medium"
	SpeedHigh   WindSpeed = "high"
)

var speedIndex = map[WindSpeed]int{
	SpeedAuto:   0,
	SpeedSilent: 1,
	SpeedLow:    2,
	SpeedMedium: 3,
	SpeedHigh:   4,
}

var speedsByIndex = []WindSpeed{
	SpeedAuto,
	SpeedSilent,
	SpeedLow,
	SpeedMedium,
	SpeedHigh,
}

func (s WindSpeed) Valid() bool {
	_, ok := speedIndex[s]
	return ok
}

const (
	MinTemperature = 18
	MaxTemperature = 32
)

type Snapshot struct {
	IMEI              string    `json:"imei"`
	Power             bool      `json:"power"`
	Mode              Mode      `json:"mode"`
	Temperature       int       `json:"temperature"`
	IndoorTemperature *float64  `json:"indoor_temperature"`
	Speed             WindSpeed `json:"speed"`
	Swing             bool      `json:"swing"`
	Strong            bool      `json:"strong"`
	Heating           bool      `json:"heating"`
	ElectricAmount    *float64  `json:"electric_amount"`
	EnergyKWh         *float64  `json:"energy_kwh"`
	DeviceTimestamp   *int64    `json:"device_timestamp"`
	ErrorCode         *string   `json:"error_code"`
	ObservedAt        int64     `json:"observed_at"`
}

func (s Snapshot) ComputeEnergyKWh() *float64 {
	if s.ElectricAmount == nil || *s.ElectricAmount < 0 {
		return nil
	}
	v := *s.ElectricAmount / 100.0
	return &v
}

func (s Snapshot) Freshness(now int64, staleAfterSec int) string {
	if s.DeviceTimestamp == nil {
		return "unknown"
	}
	ts := *s.DeviceTimestamp
	if ts <= now+120 && now-ts <= int64(staleAfterSec) {
		return "recent"
	}
	return "stale"
}

type Action struct {
	Power       *bool      `json:"power,omitempty"`
	Mode        *Mode      `json:"mode,omitempty"`
	Temperature *int       `json:"temperature,omitempty"`
	Speed       *WindSpeed `json:"speed,omitempty"`
	Swing       *bool      `json:"swing,omitempty"`
	Strong      *bool      `json:"strong,omitempty"`
	Heating     *bool      `json:"heating,omitempty"`
}

func (a Action) HasAny() bool {
	return a.Power != nil ||
		a.Mode != nil ||
		a.Temperature != nil ||
		a.Speed != nil ||
		a.Swing != nil ||
		a.Strong != nil ||
		a.Heating != nil
}

func (a Action) Validate() error {
	if !a.HasAny() {
		return errors.New("至少需要指定一个控制动作")
	}
	if a.Power != nil && !*a.Power {
		if a.Mode != nil || a.Temperature != nil || a.Speed != nil || a.Swing != nil || a.Strong != nil || a.Heating != nil {
			return errors.New("关机动作需要独立设置，不能与其他参数同时使用")
		}
		return nil
	}
	if a.Mode != nil && !a.Mode.Valid() {
		return fmt.Errorf("无效的运行模式: %q", *a.Mode)
	}
	if a.Temperature != nil && (*a.Temperature < MinTemperature || *a.Temperature > MaxTemperature) {
		return fmt.Errorf("目标温度必须在 %d-%d °C 之间", MinTemperature, MaxTemperature)
	}
	if a.Speed != nil && !a.Speed.Valid() {
		return fmt.Errorf("无效的风速档位: %q", *a.Speed)
	}
	if a.Strong != nil && *a.Strong && a.Speed != nil && *a.Speed != SpeedAuto {
		return errors.New("强力模式仅支持自动风速")
	}
	return nil
}

type targetExpect struct {
	power       *bool
	mode        *Mode
	temperature *int
	speed       *WindSpeed
	swing       *bool
	strong      *bool
	heating     *bool
}

func computeTarget(a Action) targetExpect {
	var t targetExpect
	if a.Power != nil && !*a.Power {
		v := false
		t.power = &v
		return t
	}
	t.power = a.Power
	t.mode = a.Mode
	t.temperature = a.Temperature
	t.speed = a.Speed
	t.swing = a.Swing
	t.strong = a.Strong
	t.heating = a.Heating

	if a.Speed != nil && a.Strong == nil {
		f := false
		t.strong = &f
	}
	if a.Strong != nil && *a.Strong {
		auto := SpeedAuto
		t.speed = &auto
	}
	return t
}

func (t targetExpect) matches(s Snapshot) bool {
	if t.power != nil && s.Power != *t.power {
		return false
	}
	if t.mode != nil && s.Mode != *t.mode {
		return false
	}
	if t.temperature != nil && s.Temperature != *t.temperature {
		return false
	}
	if t.speed != nil && s.Speed != *t.speed {
		return false
	}
	if t.swing != nil && s.Swing != *t.swing {
		return false
	}
	if t.strong != nil && s.Strong != *t.strong {
		return false
	}
	if t.heating != nil && s.Heating != *t.heating {
		return false
	}
	return true
}

func AtTarget(a Action, s Snapshot) bool {
	return computeTarget(a).matches(s)
}

func defaultTempForMode(m Mode) int {
	switch m {
	case ModeHeat:
		return 23
	case ModeCool:
		return 26
	default:
		return 25
	}
}

func defaultSpeedForMode(m Mode) WindSpeed {
	if m == ModeFan {
		return SpeedMedium
	}
	return SpeedAuto
}
