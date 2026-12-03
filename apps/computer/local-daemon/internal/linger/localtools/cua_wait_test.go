package localtools

import (
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"
)

func TestDecodeCuaWaitFor(t *testing.T) {
	wait, err := decodeCuaWaitFor(json.RawMessage(`{"pid":42,"window_id":7,"text":"Saved","timeout_ms":1500,"interval_ms":100}`))
	if err != nil {
		t.Fatal(err)
	}
	if wait.PID != 42 || wait.WindowID != 7 || wait.Text != "Saved" || wait.Timeout != 1500*time.Millisecond || wait.Poll != 100*time.Millisecond {
		t.Fatalf("decoded = %+v", wait)
	}
	defaults, err := decodeCuaWaitFor(json.RawMessage(`{"pid":42,"role":"AXButton","name":"Save"}`))
	if err != nil {
		t.Fatal(err)
	}
	if defaults.Timeout != defaultCuaWaitTimeout || defaults.Poll != defaultCuaWaitPoll {
		t.Fatalf("defaults = %+v", defaults)
	}
	for _, raw := range []string{
		`{}`,
		`{"pid":0,"text":"Save"}`,
		`{"pid":42}`,
		`{"pid":42,"text":"Save","timeout_ms":30001}`,
		`{"pid":42,"text":"Save","interval_ms":2001}`,
	} {
		if _, err := decodeCuaWaitFor(json.RawMessage(raw)); err == nil {
			t.Fatalf("%s was accepted", raw)
		}
	}
}

func TestCuaWaitMatches(t *testing.T) {
	result := json.RawMessage(`{"content":[{"type":"text","text":"AXWindow \"Document\"\n- AXButton \"Save\"\n- AXStaticText \"Saved\""}]}`)
	for _, tc := range []struct {
		name      string
		condition cuaWaitFor
		want      bool
	}{
		{"text", cuaWaitFor{Text: "saved"}, true},
		{"text missing", cuaWaitFor{Text: "Failed"}, false},
		{"role and name", cuaWaitFor{Role: "AXButton", Name: "save"}, true},
		{"role on another line", cuaWaitFor{Role: "AXButton", Name: "Saved"}, false},
		{"name only", cuaWaitFor{Name: "Document"}, true},
		{"image only", cuaWaitFor{Text: "anything"}, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			raw := result
			if tc.name == "image only" {
				raw = json.RawMessage(`{"content":[{"type":"image","data":"AAAA"}]}`)
			}
			if got := cuaWaitMatches(raw, tc.condition); got != tc.want {
				t.Fatalf("matches = %v, want %v", got, tc.want)
			}
		})
	}
}

func TestWaitForRejectsInvalidArgumentsBeforeReading(t *testing.T) {
	c := &cuaSession{}
	if _, err := c.waitFor(t.Context(), json.RawMessage(`{"pid":42}`)); err == nil || !strings.Contains(err.Error(), "needs text") {
		t.Fatalf("error = %v", err)
	}
	if _, err := c.waitFor(t.Context(), json.RawMessage(`{"text":"Save"}`)); err == nil || !strings.Contains(err.Error(), "pid") {
		t.Fatalf("error = %v", err)
	}
}

func TestBuildWaitForTool(t *testing.T) {
	tool := buildWaitForTool()
	if tool.Name != "wait_for" || !strings.Contains(string(tool.InputSchema), `"pid"`) {
		t.Fatalf("tool = %+v", tool)
	}
	runActions := buildRunActionsTool("darwin")
	for _, step := range []string{`"wait_for"`, `"expect"`} {
		if !strings.Contains(string(runActions.InputSchema), step) {
			t.Fatalf("run_actions does not accept %s: %s", step, runActions.InputSchema)
		}
	}
}

func TestShouldRetryUnsent(t *testing.T) {
	if !shouldRetryUnsent(fmt.Errorf("wrapped: %w", errNotSent), 0) {
		t.Fatal("a first unsent step was not retried")
	}
	if !shouldRetryUnsent(errNotSent, maxUnsentRetries-1) {
		t.Fatal("the last retry was refused")
	}
	if shouldRetryUnsent(errNotSent, maxUnsentRetries) {
		t.Fatal("an unsent step exceeded the retry bound")
	}
	if shouldRetryUnsent(errOutcomeUnknown, 0) || shouldRetryUnsent(errors.New("sent"), 0) {
		t.Fatal("a non-unsent step was retried")
	}
}
