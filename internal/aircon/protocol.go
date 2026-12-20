// Protocol adapter derived from the XDYou (Traintime PDA) aircon implementation
// and xdyou-ac-server protocol layer.
// SPDX-License-Identifier: MPL-2.0

package aircon

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"
)

const (
	DefaultHost    = "https://gxkt.juhaolian.cn"
	StateEndpoint  = "/api/device/direct/state"
	CmdEndpoint    = "/api/device/direct/command"
	WeChatUA       = "Mozilla/5.0 (iPhone; CPU iPhone OS 26_5 like Mac OS X) AppleWebKit/605.1.15 (KHTML, like Gecko) Mobile/15E148 MicroMessenger/8.0.73(0x18004939) NetType/WIFI Language/zh_CN"
	maxBodyBytes   = 256 * 1024
	requestTimeout = 12 * time.Second
)

type DeviceError struct {
	Message string
}

func (e *DeviceError) Error() string {
	return e.Message
}

func redactLongDigits(s string) string {
	var b strings.Builder
	for i := 0; i < len(s); {
		if s[i] >= '0' && s[i] <= '9' {
			j := i + 1
			for j < len(s) && s[j] >= '0' && s[j] <= '9' {
				j++
			}
			if j-i >= 15 {
				if b.Len() == 0 {
					b.Grow(len(s))
					b.WriteString(s[:i])
				}
				b.WriteString("[已隐藏]")
			} else if b.Len() > 0 {
				b.WriteString(s[i:j])
			}
			i = j
			continue
		}
		if b.Len() > 0 {
			b.WriteByte(s[i])
		}
		i++
	}
	if b.Len() == 0 {
		return s
	}
	return b.String()
}

func SafeText(s string) string {
	collapsed := strings.Join(strings.Fields(s), " ")
	redacted := redactLongDigits(collapsed)
	runes := []rune(redacted)
	if len(runes) > 160 {
		return string(runes[:160])
	}
	return redacted
}

type Client struct {
	Host       string
	HTTPClient *http.Client
	Clock      func() time.Time
}

func NewClient() *Client {
	return &Client{
		Host: DefaultHost,
		HTTPClient: &http.Client{
			Timeout: requestTimeout,
			CheckRedirect: func(*http.Request, []*http.Request) error {
				return http.ErrUseLastResponse
			},
		},
		Clock: time.Now,
	}
}

func (c *Client) baseURL() string {
	if c.Host == "" {
		return DefaultHost
	}
	return strings.TrimRight(c.Host, "/")
}

func (c *Client) httpClient() *http.Client {
	if c.HTTPClient != nil {
		return c.HTTPClient
	}
	return http.DefaultClient
}

func (c *Client) now() time.Time {
	if c.Clock != nil {
		return c.Clock()
	}
	return time.Now()
}

func (c *Client) request(ctx context.Context, method, path string, query url.Values, jsonBody any) (any, error) {
	fullURL := c.baseURL() + path
	if len(query) > 0 {
		fullURL += "?" + query.Encode()
	}

	var bodyReader io.Reader
	if jsonBody != nil {
		raw, err := json.Marshal(jsonBody)
		if err != nil {
			return nil, &DeviceError{Message: "序列化请求失败"}
		}
		bodyReader = bytes.NewReader(raw)
	}

	req, err := http.NewRequestWithContext(ctx, method, fullURL, bodyReader)
	if err != nil {
		return nil, &DeviceError{Message: "构造请求失败"}
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("User-Agent", WeChatUA)

	resp, err := c.httpClient().Do(req)
	if err != nil {
		if errors.Is(err, context.DeadlineExceeded) || errors.Is(ctx.Err(), context.DeadlineExceeded) {
			return nil, &DeviceError{Message: "连接设备平台超时"}
		}
		if errors.Is(err, context.Canceled) {
			return nil, err
		}
		return nil, &DeviceError{Message: "无法连接设备平台"}
	}
	defer resp.Body.Close()

	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil, &DeviceError{Message: fmt.Sprintf("上游 HTTP %d", resp.StatusCode)}
	}

	rawResp, err := io.ReadAll(io.LimitReader(resp.Body, maxBodyBytes))
	if err != nil {
		return nil, &DeviceError{Message: "读取设备平台响应失败"}
	}

	var payload map[string]any
	if err := json.Unmarshal(rawResp, &payload); err != nil || payload == nil {
		return nil, &DeviceError{Message: "上游未返回有效 JSON"}
	}

	okVal, hasOK := payload["success"].(bool)
	if !hasOK || !okVal {
		msg := "设备平台拒绝了请求"
		if rawMsg, ok := payload["message"].(string); ok && strings.TrimSpace(rawMsg) != "" {
			msg = SafeText(rawMsg)
		}
		return nil, &DeviceError{Message: msg}
	}

	return payload["result"], nil
}

func (c *Client) State(ctx context.Context, imei string) (Snapshot, error) {
	if imei == "" {
		return Snapshot{}, &DeviceError{Message: "尚未配置空调 IMEI"}
	}
	q := url.Values{}
	q.Set("imei", imei)
	rawResult, err := c.request(ctx, http.MethodGet, StateEndpoint, q, nil)
	if err != nil {
		return Snapshot{}, err
	}
	result, ok := rawResult.(map[string]any)
	if !ok || result == nil {
		return Snapshot{}, &DeviceError{Message: "返回结果不是设备状态"}
	}
	respIMEI, _ := result["imei"].(string)
	if respIMEI != imei {
		return Snapshot{}, &DeviceError{Message: "上游回报的设备编号与配置不符"}
	}

	var errCode *string
	if rawErr, exists := result["errCode"]; exists && rawErr != nil {
		s, ok := rawErr.(string)
		if !ok {
			return Snapshot{}, &DeviceError{Message: "设备字段 errCode 无效"}
		}
		cleaned := SafeText(s)
		errCode = &cleaned
	}

	power, err := readSwitch(result, "switchStatus")
	if err != nil {
		return Snapshot{}, err
	}
	mode, err := readEnum(result, "runMode", modesByIndex)
	if err != nil {
		return Snapshot{}, err
	}
	temp, err := readInt(result, "tempSet")
	if err != nil {
		return Snapshot{}, err
	}
	indoorTemp, err := readNullableFloat(result, "indoorTemp")
	if err != nil {
		return Snapshot{}, err
	}
	speed, err := readEnum(result, "windSpeed", speedsByIndex)
	if err != nil {
		return Snapshot{}, err
	}
	swing, err := readSwitch(result, "verticalSwing")
	if err != nil {
		return Snapshot{}, err
	}
	strong, err := readSwitch(result, "strongMode")
	if err != nil {
		return Snapshot{}, err
	}
	heating, err := readSwitch(result, "electricHeating")
	if err != nil {
		return Snapshot{}, err
	}
	elecAmount, err := readNullableFloat(result, "electricAmount")
	if err != nil {
		return Snapshot{}, err
	}
	devTS, err := readNullableInt64(result, "timestamp")
	if err != nil {
		return Snapshot{}, err
	}

	snap := Snapshot{
		IMEI:              imei,
		Power:             power,
		Mode:              mode,
		Temperature:       temp,
		IndoorTemperature: indoorTemp,
		Speed:             speed,
		Swing:             swing,
		Strong:            strong,
		Heating:           heating,
		ElectricAmount:    elecAmount,
		DeviceTimestamp:   devTS,
		ErrorCode:         errCode,
		ObservedAt:        c.now().Unix(),
	}
	snap.EnergyKWh = snap.ComputeEnergyKWh()
	return snap, nil
}

func (c *Client) SendCommand(ctx context.Context, imei string, payload map[string]any) error {
	if imei == "" {
		return &DeviceError{Message: "尚未配置空调 IMEI"}
	}
	body := make(map[string]any, len(payload)+1)
	for k, v := range payload {
		body[k] = v
	}
	body["imei"] = imei
	_, err := c.request(ctx, http.MethodPost, CmdEndpoint, nil, body)
	return err
}

func readFloat(m map[string]any, field string) (float64, error) {
	raw, exists := m[field]
	if !exists || raw == nil {
		return 0, &DeviceError{Message: fmt.Sprintf("设备字段 %s 缺失", field)}
	}
	v, ok := raw.(float64)
	if !ok || math.IsNaN(v) || math.IsInf(v, 0) || math.Abs(v) > 1e15 {
		return 0, &DeviceError{Message: fmt.Sprintf("设备字段 %s 无效", field)}
	}
	return v, nil
}

func readNullableFloat(m map[string]any, field string) (*float64, error) {
	raw, exists := m[field]
	if !exists || raw == nil {
		return nil, nil
	}
	v, ok := raw.(float64)
	if !ok || math.IsNaN(v) || math.IsInf(v, 0) || math.Abs(v) > 1e15 {
		return nil, &DeviceError{Message: fmt.Sprintf("设备字段 %s 无效", field)}
	}
	return &v, nil
}

func readInt(m map[string]any, field string) (int, error) {
	v, err := readFloat(m, field)
	if err != nil {
		return 0, err
	}
	return int(v), nil
}

func readNullableInt64(m map[string]any, field string) (*int64, error) {
	v, err := readNullableFloat(m, field)
	if err != nil || v == nil {
		return nil, err
	}
	i := int64(*v)
	return &i, nil
}

func readSwitch(m map[string]any, field string) (bool, error) {
	v, err := readFloat(m, field)
	if err != nil {
		return false, err
	}
	if v == 0 {
		return false, nil
	}
	if v == 1 {
		return true, nil
	}
	return false, &DeviceError{Message: fmt.Sprintf("设备字段 %s 无效", field)}
}

func readEnum[T ~string](m map[string]any, field string, members []T) (T, error) {
	var zero T
	v, err := readFloat(m, field)
	if err != nil {
		return zero, err
	}
	idx := int(v)
	if v != float64(idx) || idx < 0 || idx >= len(members) {
		return zero, &DeviceError{Message: fmt.Sprintf("设备字段 %s 无效", field)}
	}
	return members[idx], nil
}

type NamedCommand struct {
	Field   string
	Payload map[string]any
	Matches func(Snapshot) bool
}

func RequestedCommands(a Action) []NamedCommand {
	var cmds []NamedCommand
	if a.Power != nil {
		on := *a.Power
		payload := map[string]any{"switchStatus": boolToInt(on)}
		if !on {
			payload["indoorClean"] = 0
			payload["outdoorClean"] = 0
			payload["electricHeating"] = 0
			cmds = append(cmds, NamedCommand{
				Field:   "power",
				Payload: payload,
				Matches: func(s Snapshot) bool { return !s.Power },
			})
			return cmds
		}
		cmds = append(cmds, NamedCommand{
			Field:   "power",
			Payload: payload,
			Matches: func(s Snapshot) bool { return s.Power },
		})
	}
	if a.Mode != nil {
		mode := *a.Mode
		temp := defaultTempForMode(mode)
		speed := defaultSpeedForMode(mode)
		cmds = append(cmds, NamedCommand{
			Field: "mode",
			Payload: map[string]any{
				"runMode":         strconv.Itoa(modeIndex[mode]),
				"indoorClean":     0,
				"outdoorClean":    0,
				"strongMode":      0,
				"electricHeating": 0,
				"tempView":        temp,
				"tempSet":         temp,
				"windSpeed":       speedIndex[speed],
			},
			Matches: func(s Snapshot) bool {
				return s.Mode == mode &&
					s.Temperature == temp &&
					s.Speed == speed &&
					!s.Strong &&
					!s.Heating
			},
		})
	}
	if a.Temperature != nil {
		temp := *a.Temperature
		cmds = append(cmds, NamedCommand{
			Field:   "temperature",
			Payload: map[string]any{"tempSet": temp},
			Matches: func(s Snapshot) bool { return s.Temperature == temp },
		})
	}
	if a.Speed != nil {
		speed := *a.Speed
		cmds = append(cmds, NamedCommand{
			Field: "speed",
			Payload: map[string]any{
				"windSpeed":  strconv.Itoa(speedIndex[speed]),
				"strongMode": 0,
			},
			Matches: func(s Snapshot) bool { return s.Speed == speed && !s.Strong },
		})
	}
	if a.Swing != nil {
		swing := *a.Swing
		cmds = append(cmds, NamedCommand{
			Field:   "swing",
			Payload: map[string]any{"verticalSwing": boolToInt(swing)},
			Matches: func(s Snapshot) bool { return s.Swing == swing },
		})
	}
	if a.Strong != nil {
		strong := *a.Strong
		payload := map[string]any{"strongMode": boolToInt(strong)}
		if strong {
			payload["windSpeed"] = 0
		}
		cmds = append(cmds, NamedCommand{
			Field:   "strong",
			Payload: payload,
			Matches: func(s Snapshot) bool {
				if strong {
					return s.Strong && s.Speed == SpeedAuto
				}
				return !s.Strong
			},
		})
	}
	if a.Heating != nil {
		heating := *a.Heating
		cmds = append(cmds, NamedCommand{
			Field:   "heating",
			Payload: map[string]any{"electricHeating": boolToInt(heating)},
			Matches: func(s Snapshot) bool { return s.Heating == heating },
		})
	}
	return cmds
}

func boolToInt(b bool) int {
	if b {
		return 1
	}
	return 0
}
