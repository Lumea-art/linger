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
	minCuaWaitPoll        = 100 * time.Millisecond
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
	if input.WindowID < 0 {
		return cuaWaitFor{}, errors.New("wait_for window_id cannot be negative")
	}
	text := strings.TrimSpace(input.Text)
	role := strings.TrimSpace(input.Role)
	name := strings.TrimSpace(input.Name)
	if text == "" && role == "" && name == "" {
		return cuaWaitFor{}, errors.New("wait_for needs text, or role and name, to wait for")
	}
	timeout := defaultCuaWaitTimeout
	if input.Timeout != 0 {
		if input.Timeout < 0 {
			return cuaWaitFor{}, errors.New("wait_for timeout_ms cannot be negative")
		}
		timeout = time.Duration(input.Timeout) * time.Millisecond
	}
	if timeout > maxCuaWaitTimeout {
		return cuaWaitFor{}, fmt.Errorf("wait_for timeout_ms must be at most %d", maxCuaWaitTimeout/time.Millisecond)
	}
	poll := defaultCuaWaitPoll
	if input.Poll != 0 {
		if input.Poll < 0 {
			return cuaWaitFor{}, errors.New("wait_for interval_ms cannot be negative")
		}
		poll = time.Duration(input.Poll) * time.Millisecond
		if poll < minCuaWaitPoll {
			poll = minCuaWaitPoll
		}
	}
	if poll > maxCuaWaitPoll {
		return cuaWaitFor{}, fmt.Errorf("wait_for interval_ms must be at most %d", maxCuaWaitPoll/time.Millisecond)
	}
	return cuaWaitFor{PID: *input.PID, WindowID: input.WindowID, Text: text, Role: role, Name: name, Absent: input.Absent, Timeout: timeout, Poll: poll}, nil
}

func waitReadArguments(condition cuaWaitFor) map[string]any {
	read := map[string]any{"pid": condition.PID, "include_screenshot": false}
	if condition.WindowID > 0 {
		read["window_id"] = condition.WindowID
	}
	return read
}

// readWindowForWait is the read-only poll. It deliberately bypasses c.call:
// the wait loop must not write action receipts, probe modal panels or touch
// the Operation's snapshot bookkeeping on every poll.
func (c *cuaSession) readWindowForWait(ctx context.Context, arguments map[string]any) (json.RawMessage, error) {
	result, err := c.client.request(ctx, "tools/call", map[string]any{
		"name":      "get_window_state",
		"arguments": arguments,
	})
	if err != nil {
		return nil, err
	}
	if failed(result) {
		return nil, fmt.Errorf("COMPUTER_WAIT_UNREADABLE: get_window_state returned an error")
	}
	return result, nil
}

func (c *cuaSession) waitFor(ctx context.Context, raw json.RawMessage) (json.RawMessage, error) {
	condition, err := decodeCuaWaitFor(raw)
	if err != nil {
		return nil, err
	}
	read := waitReadArguments(condition)
	encoded, _ := json.Marshal(read)
	deadline := time.Now().Add(condition.Timeout)
	for polls := 1; ; polls++ {
		result, err := c.readWindowForWait(ctx, read)
		if err != nil {
			return nil, fmt.Errorf("wait_for read %d failed: %w", polls, err)
		}
		matched, err := cuaWaitMatches(result, condition)
		if err != nil {
			return nil, err
		}
		if cuaWaitSatisfied(matched, condition.Absent) {
			// One full read records the new snapshot the caller uses next.
			result, err := c.call(ctx, "get_window_state", encoded)
			if err != nil {
				return nil, err
			}
			if failed(result) {
				return nil, fmt.Errorf("COMPUTER_WAIT_UNREADABLE: the final window read returned an error")
			}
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

func cuaWaitSatisfied(matched, absent bool) bool {
	return matched != absent
}

// cuaWaitMatches reports whether a readable window state satisfies the
// condition. An isError or unreadable response is an error, never a match:
// otherwise absent: true would succeed on an error message, and a driver's
// error text could satisfy a text wait.
func cuaWaitMatches(raw json.RawMessage, condition cuaWaitFor) (bool, error) {
	var result struct {
		IsError bool `json:"isError"`
		Content []struct {
			Type string `json:"type"`
			Text string `json:"text"`
		} `json:"content"`
		StructuredContent struct {
			Degraded string `json:"degraded_reason"`
			Tree     string `json:"tree_markdown"`
		} `json:"structuredContent"`
	}
	if err := json.Unmarshal(raw, &result); err != nil {
		return false, fmt.Errorf("COMPUTER_WAIT_UNREADABLE: window state is not JSON")
	}
	if result.IsError {
		return false, fmt.Errorf("COMPUTER_WAIT_UNREADABLE: get_window_state returned an error")
	}
	if result.StructuredContent.Degraded != "" {
		return false, fmt.Errorf("COMPUTER_WAIT_UNREADABLE: window state is degraded (%s)", result.StructuredContent.Degraded)
	}
	var text strings.Builder
	for _, item := range result.Content {
		if item.Type == "text" && item.Text != "" {
			text.WriteString(item.Text)
			text.WriteByte('\n')
		}
	}
	if text.Len() == 0 {
		text.WriteString(result.StructuredContent.Tree)
	}
	body := text.String()
	if strings.TrimSpace(body) == "" {
		return false, fmt.Errorf("COMPUTER_WAIT_UNREADABLE: window state has no readable text")
	}
	lower := strings.ToLower(body)
	if condition.Text != "" && !strings.Contains(lower, strings.ToLower(condition.Text)) {
		return false, nil
	}
	if condition.Role == "" && condition.Name == "" {
		return true, nil
	}
	role := strings.ToLower(condition.Role)
	name := strings.ToLower(condition.Name)
	for _, line := range strings.Split(body, "\n") {
		line = strings.ToLower(line)
		if (role == "" || strings.Contains(line, role)) && (name == "" || strings.Contains(line, name)) {
			return true, nil
		}
	}
	return false, nil
}
