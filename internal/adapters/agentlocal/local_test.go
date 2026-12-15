package agentlocal

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func write(t *testing.T, path, data string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(data), 0o644); err != nil {
		t.Fatal(err)
	}
}

// home lays out what Claude Code and Codex keep: a Claude session running
// (this test's own pid) and one whose process is gone, and a Codex thread.
func home(t *testing.T, now time.Time) Local {
	t.Helper()
	h := t.TempDir()
	write(t, filepath.Join(h, ".claude", "sessions", "1.json"), fmt.Sprintf(`{"pid":%d,"sessionId":"s1","cwd":"/m/universes/3/api","status":"busy","name":"tax","nameSource":"user"}`, os.Getpid()))
	write(t, filepath.Join(h, ".claude", "sessions", "1.abc.key"), "secret, never read")
	write(t, filepath.Join(h, ".claude", "sessions", "2.json"), `{"pid":999999999,"sessionId":"gone","cwd":"/m"}`)
	write(t, filepath.Join(h, ".claude", "projects", "-m-universes-3-api", "s1.jsonl"), strings.Join([]string{
		`{"type":"user","timestamp":"2026-12-16T09:00:00Z","message":{"role":"user","content":"Add a tax column"}}`,
		`{"type":"user","message":{"role":"user","content":"[Request interrupted by user]"}}`,
		`{"type":"user","isMeta":true,"message":{"role":"user","content":"<system-reminder>x</system-reminder>"}}`,
		`{"type":"assistant","message":{"role":"assistant","content":[{"type":"thinking","thinking":"hm"},{"type":"text","text":"I'll split total.\nInto net and tax."}]}}`,
		`{"type":"assistant","message":{"role":"assistant","content":[{"type":"tool_use","id":"tu1","name":"Bash","input":{"command":"go test ./...","description":"run"}}]}}`,
		`{"type":"user","message":{"role":"user","content":[{"type":"tool_result","tool_use_id":"tu1","is_error":true,"content":"FAIL"}]}}`,
		`{"type":"assistant","isSidechain":true,"message":{"role":"assistant","content":[{"type":"text","text":"a subagent"}]}}`,
		`{"type":"ai-title","title":"x"}`,
		``,
	}, "\n"))
	day := filepath.Join(h, ".codex", "sessions", now.Format("2006"), now.Format("01"), now.Format("02"))
	write(t, filepath.Join(day, "rollout-2026-12-16T09-00-00-t1.jsonl"), strings.Join([]string{
		`{"type":"session_meta","payload":{"id":"t1","cwd":"/m/universes/3/ui","base_instructions":{"text":"long"}}}`,
		`{"type":"response_item","payload":{"type":"message","role":"developer","content":[{"type":"input_text","text":"You are Codex"}]}}`,
		`{"type":"response_item","payload":{"type":"message","role":"user","content":[{"type":"input_text","text":"<environment_context>x</environment_context>"}]}}`,
		`{"type":"response_item","payload":{"type":"message","role":"user","content":[{"type":"input_text","text":"Show the tax column"}]}}`,
		`{"type":"event_msg","payload":{"type":"task_started"}}`,
		`{"type":"response_item","payload":{"type":"function_call","name":"exec","arguments":"{\"cmd\":\"ls\"}"}}`,
		`{"type":"response_item","payload":{"type":"message","role":"assistant","content":[{"type":"output_text","text":"Done."}]}}`,
		`{"type":"event_msg","payload":{"type":"task_complete"}}`,
		``,
	}, "\n"))
	return Local{Home: h, Getenv: func(string) string { return "" }, Now: func() time.Time { return now }}
}

func TestClaudeAndCodexAreFoundFromWhatTheyKeep(t *testing.T) {
	now := time.Now()
	l := home(t, now)
	l.Running = func(string) []string { return []string{"/m/universes/3/ui"} }
	got, err := l.Agents(context.Background())
	if err != nil || len(got) != 2 {
		t.Fatalf("agents: %+v %v", got, err)
	}
	if a := got[0]; a.ID != "claude:s1" || a.Session != "s1" || a.Dir != "/m/universes/3/api" || a.State != "working" || a.Name != "tax" {
		t.Errorf("claude: %+v", a)
	}
	if a := got[1]; a.ID != "codex:t1" || a.Dir != "/m/universes/3/ui" || a.State != "idle" {
		t.Errorf("codex: %+v", a)
	}
	// No codex running there: none listed, however recent its thread.
	l.Running = func(string) []string { return []string{} }
	if got, _ := l.Agents(context.Background()); len(got) != 1 {
		t.Errorf("a thread with no codex running: %+v", got)
	}
	// Where processes cannot be seen, a thread that moved lately is running.
	l.Running = nil
	if got, _ := l.Agents(context.Background()); len(got) != 2 {
		t.Errorf("recent thread, no /proc: %+v", got)
	}
}

func TestTheConversationIsReadFromTheTranscript(t *testing.T) {
	l := home(t, time.Now())
	turns, err := l.Conversation(context.Background(), "claude:s1", 0)
	if err != nil || len(turns) != 3 {
		t.Fatalf("claude: %+v %v", turns, err)
	}
	if u := turns[0]; u.Role != "user" || u.Text != "Add a tax column" || u.At.IsZero() {
		t.Errorf("what the person said: %+v", u)
	}
	if a := turns[1]; a.Role != "agent" || a.Text != "I'll split total.\nInto net and tax." {
		t.Errorf("the answer: %+v", a)
	}
	if tl := turns[2]; tl.Role != "tool" || tl.Tool != "Bash" || tl.Text != "go test ./..." || !tl.Failed {
		t.Errorf("the tool, failed: %+v", tl)
	}
	turns, err = l.Conversation(context.Background(), "codex:t1", 0)
	if err != nil || len(turns) != 3 || turns[0].Text != "Show the tax column" || turns[1].Tool != "exec" || turns[1].Text != "ls" || turns[2].Role != "agent" || turns[2].Text != "Done." {
		t.Errorf("codex: %+v %v", turns, err)
	}
	if turns, _ := l.Conversation(context.Background(), "claude:s1", 1); len(turns) != 1 || turns[0].Role != "tool" {
		t.Errorf("the last turn: %+v", turns)
	}
	if _, err := l.Conversation(context.Background(), "claude:../../x", 0); err == nil {
		t.Error("read a path out of the projects")
	}
}

func TestAnAgentIsNamedByItsEnvironment(t *testing.T) {
	l := home(t, time.Now())
	env := map[string]string{"CLAUDE_CODE_SESSION_ID": "s1"}
	l.Getenv = func(k string) string { return env[k] }
	if a, ok := l.Self(context.Background()); !ok || a.ID != "claude:s1" || a.Dir != "/m/universes/3/api" {
		t.Errorf("claude: %+v %v", a, ok)
	}
	env = map[string]string{"CODEX_THREAD_ID": "t1"}
	if a, ok := l.Self(context.Background()); !ok || a.ID != "codex:t1" || a.Dir != "/m/universes/3/ui" || a.State != "idle" {
		t.Errorf("codex: %+v %v", a, ok)
	}
	env = nil
	if _, ok := l.Self(context.Background()); ok {
		t.Error("named an agent outside any")
	}
}

func TestCodexTakesAMessageAndClaudeWaits(t *testing.T) {
	l := home(t, time.Now())
	var ran []string
	l.Run = func(_ context.Context, name string, args ...string) error {
		ran = append(ran, name+" "+strings.Join(args, " "))
		return nil
	}
	if ok, err := l.Prompt(context.Background(), "codex:t1", "go on"); !ok || err != nil || len(ran) != 1 || ran[0] != "codex queue --thread t1 --message go on" {
		t.Errorf("codex: %v %v %v", ok, ran, err)
	}
	if ok, err := l.Prompt(context.Background(), "claude:s1", "go on"); ok || err != nil || len(ran) != 1 {
		t.Errorf("claude: %v %v %v", ok, ran, err)
	}
}
