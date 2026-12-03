package localtools

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"
)

const (
	defaultCuaWaitTimeout = 5 * time.Second
	maxCuaWaitTimeout     = 30 * time.Second
	defaultCuaWaitPoll    = 250 * time.Millisecond
	maxCuaWaitPoll        = 2 * time.Second
)

// cuaWaitFor is the wait_for input. It reads a window until a condition is
// visible (or no longer visible), without sending input.
type cuaWaitFor struct {
	PID      int
	WindowID float64
	Text     string
	Role     string
	Name     string
	Absent   bool
	Timeout  time.Duration
	Poll     time.Duration
}

func decodeCuaWaitFor(raw json.RawMessage) (cuaWaitFor, error) {
	var input struct {
		PID      *int    `json:"pid"`
		WindowID float64 `json:"window_id"`
		Text     string  `json:"text"`
		Role     string  `json:"role"`
		Name     string  `json:"name"`
		Absent   bool    `json:"absent"`
		Timeout  int     `json:"timeout_ms"`
		Poll     int     `json:"interval_ms"`
	}
	if err := json.Unmarshal(raw, &input); err != nil {
		return cuaWaitFor{}, fmt.Errorf("wait_for arguments: %w", err)
	}
	if input.PID == nil || *input.PID <= 0 {
		return cuaWaitFor{}, errors.New("wait_for needs a pid")
	}
	text := strings.TrimSpace(input.Text)
	role := strings.TrimSpace(input.Role)
	name := strings.TrimSpace(input.Name)
	if text == "" && role == "" && name == "" {
		return cuaWaitFor{}, errors.New("wait_for needs text, or role and name, to wait for")
	}
	timeout := defaultCuaWaitTimeout
	if input.Timeout > 0 {
		timeout = time.Duration(input.Timeout) * time.Millisecond
	}
	if timeout > maxCuaWaitTimeout {
		return cuaWaitFor{}, fmt.Errorf("wait_for timeout_ms must be at most %d", maxCuaWaitTimeout/time.Millisecond)
	}
	poll := defaultCuaWaitPoll
	if input.Poll > 0 {
		poll = time.Duration(input.Poll) * time.Millisecond
	}
	if poll > maxCuaWaitPoll {
		return cuaWaitFor{}, fmt.Errorf("wait_for interval_ms must be at most %d", maxCuaWaitPoll/time.Millisecond)
	}
	return cuaWaitFor{PID: *input.PID, WindowID: input.WindowID, Text: text, Role: role, Name: name, Absent: input.Absent, Timeout: timeout, Poll: poll}, nil
}

func (c *cuaSession) waitFor(ctx context.Context, raw json.RawMessage) (json.RawMessage, error) {
	condition, err := decodeCuaWaitFor(raw)
	if err != nil {
		return nil, err
	}
	read := map[string]any{"pid": condition.PID, "include_screenshot": false}
	if condition.WindowID > 0 {
		read["window_id"] = condition.WindowID
	}
	encoded, _ := json.Marshal(read)
	deadline := time.Now().Add(condition.Timeout)
	for polls := 1; ; polls++ {
		result, err := c.call(ctx, "get_window_state", encoded)
		if err != nil {
			return nil, fmt.Errorf("wait_for read %d failed: %w", polls, err)
		}
		if cuaWaitMatches(result, condition) != condition.Absent {
			return result, nil
		}
		remaining := time.Until(deadline)
		if remaining <= 0 {
			return nil, fmt.Errorf("COMPUTER_WAIT_TIMEOUT: the window did not %s the requested state within %s (%d reads)",
				map[bool]string{true: "leave", false: "reach"}[condition.Absent], condition.Timeout, polls)
		}
		if err := sleepContext(ctx, min(condition.Poll, remaining)); err != nil {
			return nil, err
		}
	}
}

// cuaWaitMatches reports whether the window state satisfies the condition.
func cuaWaitMatches(raw json.RawMessage, condition cuaWaitFor) bool {
	var result struct {
		Content []struct {
			Type string `json:"type"`
			Text string `json:"text"`
		} `json:"content"`
	}
	if json.Unmarshal(raw, &result) != nil {
		return false
	}
	var text strings.Builder
	for _, item := range result.Content {
		if item.Type == "text" && item.Text != "" {
			text.WriteString(item.Text)
			text.WriteByte('\n')
		}
	}
	body := text.String()
	if body == "" {
		return false
	}
	lower := strings.ToLower(body)
	if condition.Text != "" && !strings.Contains(lower, strings.ToLower(condition.Text)) {
		return false
	}
	if condition.Role == "" && condition.Name == "" {
		return true
	}
	role := strings.ToLower(condition.Role)
	name := strings.ToLower(condition.Name)
	for _, line := range strings.Split(body, "\n") {
		line = strings.ToLower(line)
		if (role == "" || strings.Contains(line, role)) && (name == "" || strings.Contains(line, name)) {
			return true
		}
	}
	return false
}
