package localtools

import (
	"encoding/json"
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
	clamped, err := decodeCuaWaitFor(json.RawMessage(`{"pid":42,"text":"Save","interval_ms":1}`))
	if err != nil || clamped.Poll != minCuaWaitPoll {
		t.Fatalf("clamped poll = %v, %v", clamped.Poll, err)
	}
	for _, raw := range []string{
		`{}`,
		`{"pid":0,"text":"Save"}`,
		`{"pid":42}`,
		`{"pid":42,"text":"Save","timeout_ms":30001}`,
		`{"pid":42,"text":"Save","timeout_ms":-1}`,
		`{"pid":42,"text":"Save","interval_ms":2001}`,
		`{"pid":42,"text":"Save","interval_ms":-1}`,
		`{"pid":42,"window_id":-1,"text":"Save"}`,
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
	} {
		t.Run(tc.name, func(t *testing.T) {
			got, err := cuaWaitMatches(result, tc.condition)
			if err != nil {
				t.Fatalf("matches error = %v", err)
			}
			if got != tc.want {
				t.Fatalf("matches = %v, want %v", got, tc.want)
			}
		})
	}
}

func TestRunActionsValidatesWaitStepsBeforeSending(t *testing.T) {
	c := &cuaSession{}
	_, err := c.runActions(t.Context(), json.RawMessage(`{"actions":[{"tool":"click","pid":42},{"tool":"wait_for","pid":42}]}`))
	if err == nil || !strings.Contains(err.Error(), "step 2") {
		t.Fatalf("validation error = %v", err)
	}
}

func TestCuaWaitMatchesRejectsErrorAndUnreadableStates(t *testing.T) {
	for _, raw := range []string{
		`{"isError":true,"content":[{"type":"text","text":"Save"}]}`,
		`{"content":[{"type":"image","data":"AAAA"}],"structuredContent":{"degraded_reason":"ax_window_unresolved"}}`,
		`{"content":[]}`,
	} {
		if _, err := cuaWaitMatches(json.RawMessage(raw), cuaWaitFor{Text: "Save"}); err == nil {
			t.Fatalf("%s matched or was accepted", raw)
		}
	}
}

func TestCuaWaitSatisfied(t *testing.T) {
	if cuaWaitSatisfied(true, false) != true || cuaWaitSatisfied(false, false) != false {
		t.Fatal("present condition")
	}
	if cuaWaitSatisfied(true, true) != false || cuaWaitSatisfied(false, true) != true {
		t.Fatal("absent condition")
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
	if !strings.Contains(string(runActions.InputSchema), `"wait_for"`) {
		t.Fatalf("run_actions does not accept wait_for: %s", runActions.InputSchema)
	}
}
