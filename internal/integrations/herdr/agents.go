package herdr

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"strings"
)

// Agent is one entry of `multiversectl-herdr agents`: the contract with
// multiversectl's agent bridge (see app.AgentBridge in multiversectl), which
// this package does not import.
type Agent struct {
	ID      string `json:"id"`
	Name    string `json:"name,omitempty"`
	Tool    string `json:"tool,omitempty"`
	State   string `json:"state,omitempty"`
	Dir     string `json:"dir"`
	Focused bool   `json:"focused,omitempty"`
	// Session is the agent's own id for its conversation (Claude Code's
	// session, Codex's thread), as herdr learned it: how multiversectl knows
	// the pane holds the session it reads directly.
	Session string `json:"session,omitempty"`
}

// Agents lists the coding agents herdr has recognised in its panes — Claude
// Code, Codex, OpenCode and the rest — with the directory each runs in, so
// multiversectl can tell which universe each is working in.
func (p Plugin) Agents(_ context.Context) ([]Agent, error) {
	c, err := Dial(p.Socket)
	if err != nil {
		return nil, err
	}
	defer c.Close()
	raw, err := c.Call("agent.list", nil)
	if err != nil {
		return nil, err
	}
	out := []Agent{}
	// agent_status is what only an agent's record carries.
	for _, rec := range Records(raw, "agent_status") {
		tool := str(rec, "display_agent", "agent")
		id := ID(rec, "pane_id")
		if tool == "" || id == "" {
			continue // a pane herdr watches, with no agent in it
		}
		focused, _ := rec["focused"].(bool)
		out = append(out, Agent{ID: id, Name: str(rec, "name"), Tool: tool, State: status(rec["agent_status"]), Dir: Cwd(rec), Focused: focused, Session: session(rec)})
	}
	return out, nil
}

// Prompt submits text read from in to the agent in the pane, as though it had
// been typed and sent. herdr refuses it when the agent is blocked on a question.
func (p Plugin) Prompt(_ context.Context, id string, in io.Reader) error {
	text, err := io.ReadAll(in)
	if err != nil {
		return err
	}
	msg := strings.TrimSpace(string(text))
	if msg == "" {
		return fmt.Errorf("nothing to send: the prompt is read from standard input")
	}
	c, err := Dial(p.Socket)
	if err != nil {
		return err
	}
	defer c.Close()
	_, err = c.Call("agent.prompt", map[string]any{"target": id, "text": msg})
	return err
}

// Self is the agent in the pane this process runs in: herdr gives every
// process in a pane its id as HERDR_PANE_ID, and an agent's commands inherit it.
func (p Plugin) Self(_ context.Context) (Agent, error) {
	pane := os.Getenv("HERDR_PANE_ID")
	if pane == "" {
		return Agent{}, fmt.Errorf("not in a herdr pane: HERDR_PANE_ID is not set")
	}
	c, err := Dial(p.Socket)
	if err != nil {
		return Agent{}, err
	}
	defer c.Close()
	a := Agent{ID: pane}
	if raw, err := c.Call("agent.get", map[string]any{"target": pane}); err == nil {
		if recs := Records(raw, "agent_status"); len(recs) > 0 {
			rec := recs[0]
			a.Name, a.Tool, a.State, a.Dir, a.Session = str(rec, "name"), str(rec, "display_agent", "agent"), status(rec["agent_status"]), Cwd(rec), session(rec)
		}
	}
	if a.Dir == "" {
		a.Dir, _ = os.Getwd()
	}
	return a, nil
}

// Read is the recent text of the agent's terminal, without colours: the
// conversation as the person would read it in the pane.
func (p Plugin) Read(_ context.Context, id string, lines int) (string, error) {
	c, err := Dial(p.Socket)
	if err != nil {
		return "", err
	}
	defer c.Close()
	params := map[string]any{"target": id, "source": "recent", "format": "text", "strip_ansi": true}
	if lines > 0 {
		params["lines"] = lines
	}
	raw, err := c.Call("agent.read", params)
	if err != nil {
		return "", err
	}
	// truncated is what only a read's record carries.
	for _, rec := range Records(raw, "truncated") {
		return str(rec, "text"), nil
	}
	return "", fmt.Errorf("herdr agent.read: no text in the answer")
}

// WriteSelf prints Self as JSON, for the bridge contract.
func (p Plugin) WriteSelf(ctx context.Context) error {
	a, err := p.Self(ctx)
	if err != nil {
		return err
	}
	return json.NewEncoder(p.Out).Encode(a)
}

// WriteAgents prints the agents as the JSON list the bridge contract wants.
func (p Plugin) WriteAgents(ctx context.Context) error {
	list, err := p.Agents(ctx)
	if err != nil {
		return err
	}
	return json.NewEncoder(p.Out).Encode(list)
}

// session is the agent's session id herdr reports, when it is an id.
func session(rec map[string]any) string {
	if s, ok := rec["agent_session"].(map[string]any); ok && s["kind"] == "id" {
		v, _ := s["value"].(string)
		return v
	}
	return ""
}

func str(rec map[string]any, keys ...string) string {
	for _, k := range keys {
		if s, ok := rec[k].(string); ok && s != "" {
			return s
		}
	}
	return ""
}

// status reads agent_status whether herdr sends it as a word or an object.
func status(v any) string {
	switch t := v.(type) {
	case string:
		return t
	case map[string]any:
		for _, k := range []string{"status", "state", "kind"} {
			if s, ok := t[k].(string); ok {
				return s
			}
		}
	}
	return ""
}
