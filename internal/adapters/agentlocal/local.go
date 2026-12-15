// Package agentlocal reaches coding agents directly, through what each tool
// keeps on the machine, with no terminal manager in between (see
// app.AgentSessions):
//
//   - Claude Code registers each running session in ~/.claude/sessions/<pid>.json
//     (its id, folder and whether it is busy) and writes the conversation to
//     ~/.claude/projects/<folder>/<session>.jsonl. A command it runs gets the
//     session's id as CLAUDE_CODE_SESSION_ID. It offers no way to type into a
//     running session, so a message waits for its stop hook.
//   - Codex writes each thread to ~/.codex/sessions/<y>/<m>/<d>/rollout-<time>-<id>.jsonl,
//     its folder in the first line; a command it runs gets the thread's id as
//     CODEX_THREAD_ID; `codex queue` hands a running thread a message.
//
// Only what is needed is read: the registry, the first lines of a rollout, and
// the end of a transcript. Nothing else under those folders is touched.
package agentlocal

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"
	"syscall"
	"time"

	"github.com/multiversectl/multiversectl/internal/app"
)

// Local finds the agents in the user's home.
type Local struct {
	Home   string
	Getenv func(string) string
	Now    func() time.Time
	// Run runs a tool's own command (codex queue).
	Run func(ctx context.Context, name string, args ...string) error
	// Running are the folders interactive Codex sessions run in now, one entry
	// each; nil when it cannot be told (no /proc), when recent activity decides.
	Running func(tool string) []string
}

var _ app.AgentSessions = Local{}

// New reads the current user's home and processes.
func New() Local {
	home, _ := os.UserHomeDir()
	return Local{
		Home:   home,
		Getenv: os.Getenv,
		Now:    time.Now,
		Run: func(ctx context.Context, name string, args ...string) error {
			ctx, cancel := context.WithTimeout(ctx, 15*time.Second)
			defer cancel()
			out, err := exec.CommandContext(ctx, name, args...).CombinedOutput()
			if err != nil {
				return fmt.Errorf("%s %s: %s", name, args[0], strings.TrimSpace(firstLine(string(out), err.Error())))
			}
			return nil
		},
		Running: running,
	}
}

func (l Local) Agents(_ context.Context) ([]app.Agent, error) {
	out := l.claudeAgents()
	return append(out, l.codexAgents()...), nil
}

func (l Local) Self(_ context.Context) (app.Agent, bool) {
	if sid := l.Getenv("CLAUDE_CODE_SESSION_ID"); sid != "" {
		for _, a := range l.claudeAgents() {
			if a.Session == sid {
				return a, true
			}
		}
		wd, _ := os.Getwd()
		return app.Agent{ID: "claude:" + sid, Session: sid, Tool: "claude", Dir: wd}, true
	}
	if tid := l.Getenv("CODEX_THREAD_ID"); tid != "" {
		a := app.Agent{ID: "codex:" + tid, Session: tid, Tool: "codex", Promptable: true}
		if path := l.codexRollout(tid); path != "" {
			a.Dir, a.State = rolloutHead(path).cwd, rolloutState(path)
		}
		if a.Dir == "" {
			a.Dir, _ = os.Getwd()
		}
		return a, true
	}
	return app.Agent{}, false
}

func (l Local) Conversation(_ context.Context, id string, limit int) ([]app.Turn, error) {
	tool, sid, _ := strings.Cut(id, ":")
	var path string
	var parse func([]byte) []app.Turn
	switch tool {
	case "claude":
		path, parse = l.claudeTranscript(sid), claudeTurns
	case "codex":
		path, parse = l.codexRollout(sid), codexTurns
	default:
		return nil, fmt.Errorf("no transcript for %s", id)
	}
	if path == "" {
		return nil, fmt.Errorf("the conversation of %s is not on this machine", id)
	}
	data, err := tail(path, 4<<20)
	if err != nil {
		return nil, err
	}
	out := parse(data)
	if limit > 0 && len(out) > limit {
		out = out[len(out)-limit:]
	}
	return out, nil
}

func (l Local) Prompt(ctx context.Context, id, text string) error {
	tool, sid, _ := strings.Cut(id, ":")
	if tool == "codex" {
		return l.Run(ctx, "codex", "queue", "--thread", sid, "--message="+text)
	}
	return fmt.Errorf("%s takes nothing from outside mid-session: its stop hook hands it what waits", tool)
}

/* ---- Claude Code ------------------------------------------------------ */

type claudeSession struct {
	PID        int    `json:"pid"`
	SessionID  string `json:"sessionId"`
	Cwd        string `json:"cwd"`
	Status     string `json:"status"`
	Name       string `json:"name"`
	NameSource string `json:"nameSource"`
}

func (l Local) claudeAgents() []app.Agent {
	files, _ := filepath.Glob(filepath.Join(l.Home, ".claude", "sessions", "*.json"))
	out := []app.Agent{}
	for _, f := range files {
		data, err := os.ReadFile(f)
		if err != nil {
			continue
		}
		var s claudeSession
		if json.Unmarshal(data, &s) != nil || s.SessionID == "" || !alive(s.PID) {
			continue
		}
		a := app.Agent{ID: "claude:" + s.SessionID, Session: s.SessionID, Tool: "claude", Dir: s.Cwd, State: claudeState(s.Status)}
		if s.NameSource != "derived" {
			a.Name = s.Name // a name the person gave it
		}
		out = append(out, a)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].ID < out[j].ID })
	return out
}

func claudeState(s string) string {
	if s == "busy" {
		return "working"
	}
	return s
}

func (l Local) claudeTranscript(sid string) string {
	if sid == "" || strings.ContainsAny(sid, `/\`) {
		return ""
	}
	m, _ := filepath.Glob(filepath.Join(l.Home, ".claude", "projects", "*", sid+".jsonl"))
	if len(m) == 0 {
		return ""
	}
	return m[0]
}

// claudeTurns reads a Claude Code transcript as the conversation: what the
// person said, what the agent answered, and each tool it used (failed when
// its result was an error). Its thinking, subagents and bookkeeping are left out.
func claudeTurns(data []byte) []app.Turn {
	var out []app.Turn
	tools := map[string]int{} // tool_use id → its turn
	for _, raw := range bytes.Split(data, []byte("\n")) {
		var e struct {
			Type      string    `json:"type"`
			IsMeta    bool      `json:"isMeta"`
			Sidechain bool      `json:"isSidechain"`
			At        time.Time `json:"timestamp"`
			Message   struct {
				Content json.RawMessage `json:"content"`
			} `json:"message"`
		}
		if json.Unmarshal(raw, &e) != nil || e.IsMeta || e.Sidechain || (e.Type != "user" && e.Type != "assistant") {
			continue
		}
		var text string
		if json.Unmarshal(e.Message.Content, &text) == nil {
			if e.Type == "user" && said(text) {
				out = append(out, app.Turn{Role: "user", Text: strings.TrimSpace(text), At: e.At})
			}
			continue
		}
		var blocks []struct {
			Type    string          `json:"type"`
			Text    string          `json:"text"`
			ID      string          `json:"id"`
			Name    string          `json:"name"`
			Input   json.RawMessage `json:"input"`
			UseID   string          `json:"tool_use_id"`
			IsError bool            `json:"is_error"`
		}
		_ = json.Unmarshal(e.Message.Content, &blocks)
		for _, b := range blocks {
			switch {
			case b.Type == "text" && e.Type == "user" && said(b.Text):
				out = append(out, app.Turn{Role: "user", Text: strings.TrimSpace(b.Text), At: e.At})
			case b.Type == "text" && e.Type == "assistant" && strings.TrimSpace(b.Text) != "":
				out = append(out, app.Turn{Role: "agent", Text: strings.TrimSpace(b.Text), At: e.At})
			case b.Type == "tool_use":
				tools[b.ID] = len(out)
				out = append(out, app.Turn{Role: "tool", Tool: b.Name, Text: gist(b.Input), At: e.At})
			case b.Type == "tool_result" && b.IsError:
				if i, ok := tools[b.UseID]; ok {
					out[i].Failed = true
				}
			}
		}
	}
	return out
}

// said says whether a user's text is something the person said, not what the
// tool put in their place (a command's output, a reminder, an interruption).
func said(text string) bool {
	t := strings.TrimSpace(text)
	return t != "" && !strings.HasPrefix(t, "<") && !strings.HasPrefix(t, "[Request interrupted")
}

/* ---- Codex ------------------------------------------------------------ */

func (l Local) codexHome() string {
	if h := l.Getenv("CODEX_HOME"); h != "" {
		return h
	}
	return filepath.Join(l.Home, ".codex")
}

type rollout struct {
	path string
	at   time.Time
}

// codexRollouts are the rollouts of the last few days, newest first.
func (l Local) codexRollouts() []rollout {
	var files []rollout
	for _, day := range l.codexDays("rollout-*.jsonl") {
		files = append(files, rollout{day, modTime(day)})
	}
	sort.Slice(files, func(i, j int) bool { return files[i].at.After(files[j].at) })
	return files
}

// codexDays are the files matching pattern in the last few days' folders.
func (l Local) codexDays(pattern string) []string {
	var files []string
	now := l.Now()
	for d := 0; d < 3; d++ {
		day := now.AddDate(0, 0, -d)
		m, _ := filepath.Glob(filepath.Join(l.codexHome(), "sessions", day.Format("2006"), day.Format("01"), day.Format("02"), pattern))
		files = append(files, m...)
	}
	return files
}

func (l Local) codexRollout(tid string) string {
	if tid == "" || strings.ContainsAny(tid, `/\*?[`) {
		return ""
	}
	if m := l.codexDays("rollout-*-" + tid + ".jsonl"); len(m) > 0 {
		return m[0]
	}
	m, _ := filepath.Glob(filepath.Join(l.codexHome(), "sessions", "*", "*", "*", "rollout-*-"+tid+".jsonl"))
	if len(m) > 0 {
		return m[0]
	}
	return ""
}

// codexAgents are the threads running now: for each folder an interactive
// codex runs in, its most recent threads there, one to a process. Where
// processes cannot be seen, the threads that moved in the last half hour.
func (l Local) codexAgents() []app.Agent {
	var cwds []string
	known := false
	if l.Running != nil {
		cwds = l.Running("codex")
		known = cwds != nil
	}
	left := map[string]int{}
	for _, c := range cwds {
		left[c]++
	}
	out := []app.Agent{}
	for _, r := range l.codexRollouts() {
		f := r.path
		if known && len(left) == 0 {
			break
		}
		h := rolloutHead(f)
		if h.id == "" {
			continue
		}
		if known {
			if left[h.cwd] == 0 {
				continue
			}
			left[h.cwd]--
			if left[h.cwd] == 0 {
				delete(left, h.cwd)
			}
		} else if l.Now().Sub(r.at) > 30*time.Minute {
			break
		}
		out = append(out, app.Agent{ID: "codex:" + h.id, Session: h.id, Tool: "codex", Dir: h.cwd, State: rolloutState(f), Promptable: true})
	}
	return out
}

type head struct{ id, cwd string }

// rolloutHead reads a rollout's first line, its session_meta.
func rolloutHead(path string) head {
	f, err := os.Open(path)
	if err != nil {
		return head{}
	}
	defer f.Close()
	r := bufio.NewReaderSize(f, 1<<16)
	line, err := r.ReadBytes('\n')
	if err != nil && !errors.Is(err, io.EOF) {
		return head{}
	}
	var e struct {
		Type    string `json:"type"`
		Payload struct {
			ID  string `json:"id"`
			Cwd string `json:"cwd"`
		} `json:"payload"`
	}
	if json.Unmarshal(line, &e) != nil || e.Type != "session_meta" {
		return head{}
	}
	return head{id: e.Payload.ID, cwd: e.Payload.Cwd}
}

// rolloutState is whether the thread's last turn is still going.
func rolloutState(path string) string {
	data, err := tail(path, 256<<10)
	if err != nil {
		return ""
	}
	state := ""
	for _, raw := range bytes.Split(data, []byte("\n")) {
		if !bytes.Contains(raw, []byte(`"task_`)) {
			continue
		}
		var e struct {
			Type    string `json:"type"`
			Payload struct {
				Type string `json:"type"`
			} `json:"payload"`
		}
		if json.Unmarshal(raw, &e) != nil || e.Type != "event_msg" {
			continue
		}
		switch e.Payload.Type {
		case "task_started":
			state = "working"
		case "task_complete":
			state = "idle"
		}
	}
	return state
}

// codexTurns reads a rollout as the conversation.
func codexTurns(data []byte) []app.Turn {
	var out []app.Turn
	for _, raw := range bytes.Split(data, []byte("\n")) {
		var e struct {
			Type    string    `json:"type"`
			At      time.Time `json:"timestamp"`
			Payload struct {
				Type      string `json:"type"`
				Role      string `json:"role"`
				Name      string `json:"name"`
				Arguments string `json:"arguments"`
				Input     string `json:"input"`
				Content   []struct {
					Type string `json:"type"`
					Text string `json:"text"`
				} `json:"content"`
			} `json:"payload"`
		}
		if json.Unmarshal(raw, &e) != nil || e.Type != "response_item" {
			continue
		}
		p := e.Payload
		switch p.Type {
		case "message":
			for _, c := range p.Content {
				t := strings.TrimSpace(c.Text)
				switch {
				case p.Role == "user" && said(t) && !strings.HasPrefix(t, "# AGENTS.md"):
					out = append(out, app.Turn{Role: "user", Text: t, At: e.At})
				case p.Role == "assistant" && t != "":
					out = append(out, app.Turn{Role: "agent", Text: t, At: e.At})
				}
			}
		case "function_call", "custom_tool_call":
			args := p.Arguments
			if p.Type == "custom_tool_call" {
				args = p.Input
			}
			out = append(out, app.Turn{Role: "tool", Tool: p.Name, Text: codexGist(args), At: e.At})
		}
	}
	return out
}

// codexGist is what a Codex tool was asked: its command when the arguments are
// JSON with one, else their first line.
func codexGist(args string) string {
	if g := gist(json.RawMessage(args)); g != "" {
		return g
	}
	var m map[string]any
	if json.Unmarshal([]byte(args), &m) == nil {
		if c, ok := m["cmd"].([]any); ok {
			var parts []string
			for _, x := range c {
				parts = append(parts, fmt.Sprint(x))
			}
			return clip(oneLine(strings.Join(parts, " ")), 80)
		}
		if c, ok := m["cmd"].(string); ok {
			return clip(oneLine(c), 80)
		}
	}
	l, _, _ := strings.Cut(strings.TrimSpace(args), "\n")
	return clip(oneLine(l), 80)
}

/* ---- helpers ---------------------------------------------------------- */

// gist is what a tool was asked, in a few words: its command or file, else its
// first word-like argument.
func gist(input json.RawMessage) string {
	var m map[string]any
	if json.Unmarshal(input, &m) != nil {
		return ""
	}
	for _, k := range []string{"command", "file_path", "path", "pattern", "url", "description", "prompt"} {
		if v, ok := m[k].(string); ok && v != "" {
			return clip(oneLine(v), 80)
		}
	}
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	for _, k := range keys {
		if v, ok := m[k].(string); ok && v != "" {
			return clip(oneLine(v), 80)
		}
	}
	return ""
}

func oneLine(s string) string { return strings.Join(strings.Fields(s), " ") }

func clip(s string, n int) string {
	if r := []rune(s); len(r) > n {
		return string(r[:n-1]) + "…"
	}
	return s
}

func firstLine(s, fallback string) string {
	s = strings.TrimSpace(s)
	if s == "" {
		return fallback
	}
	l, _, _ := strings.Cut(s, "\n")
	return l
}

// tail is the last n bytes of a file, from the start of a line.
func tail(path string, n int64) ([]byte, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil {
		return nil, err
	}
	off := info.Size() - n
	if off < 0 {
		off = 0
	}
	data := make([]byte, info.Size()-off)
	if _, err := f.ReadAt(data, off); err != nil && !errors.Is(err, io.EOF) {
		return nil, err
	}
	if off > 0 {
		if i := bytes.IndexByte(data, '\n'); i >= 0 {
			data = data[i+1:]
		}
	}
	return data, nil
}

func modTime(path string) time.Time {
	info, err := os.Stat(path)
	if err != nil {
		return time.Time{}
	}
	return info.ModTime()
}

// alive says whether a process is running.
func alive(pid int) bool {
	if pid <= 0 {
		return false
	}
	err := syscall.Kill(pid, 0)
	return err == nil || errors.Is(err, syscall.EPERM)
}

// notASession are the codex subcommands that run no interactive session.
var notASession = map[string]bool{
	"exec": true, "e": true, "review": true, "login": true, "logout": true, "mcp": true, "mcp-server": true, "plugin": true,
	"app-server": true, "remote-control": true, "completion": true, "update": true, "doctor": true, "sandbox": true,
	"debug": true, "apply": true, "a": true, "queue": true, "archive": true, "delete": true, "unarchive": true,
	"cloud": true, "exec-server": true, "features": true, "migrate-rollouts": true, "migrate-nfs-db": true, "agents": true,
}

// running lists the folders the user's interactive sessions of a tool run in,
// from /proc; nil where there is no /proc to read.
func running(tool string) []string {
	procs, err := os.ReadDir("/proc")
	if err != nil {
		return nil
	}
	out := []string{}
	for _, p := range procs {
		if p.Name()[0] < '0' || p.Name()[0] > '9' {
			continue
		}
		dir := filepath.Join("/proc", p.Name())
		comm, err := os.ReadFile(filepath.Join(dir, "comm"))
		if err != nil || strings.TrimSpace(string(comm)) != tool {
			continue
		}
		cmd, _ := os.ReadFile(filepath.Join(dir, "cmdline"))
		args := strings.Split(strings.TrimRight(string(cmd), "\x00"), "\x00")
		if len(args) > 1 && notASession[args[1]] {
			continue // a subcommand (app-server, exec, queue…), not a session at a terminal
		}
		cwd, err := os.Readlink(filepath.Join(dir, "cwd"))
		if err != nil {
			continue // someone else's
		}
		out = append(out, cwd)
	}
	return out
}
