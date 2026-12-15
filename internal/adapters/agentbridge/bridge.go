// Package agentbridge runs the configured agent bridge program (see
// app.AgentBridge): `<bridge> agents` for the agents, `<bridge> prompt <id>`
// with the text on standard input to send one a message, `<bridge> self` for
// the agent the caller runs in, `<bridge> read <id>` for its terminal's text.
package agentbridge

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/multiversectl/multiversectl/internal/app"
)

// timeout bounds one call: a bridge asks a local terminal manager over a
// socket, and a page is waiting on the answer.
const timeout = 10 * time.Second

// Bridge reads which program to run each time it is used, so a bridge chosen
// in the settings applies without a restart.
type Bridge struct{ program func() string }

var _ app.AgentBridge = Bridge{}

func New(program func() string) Bridge { return Bridge{program: program} }

func (b Bridge) Program() string {
	if b.program == nil {
		return ""
	}
	p := b.program()
	if app.ValidBridge(p) != nil {
		return ""
	}
	return p
}

func (b Bridge) run(ctx context.Context, stdin string, args ...string) ([]byte, error) {
	p := b.Program()
	if p == "" {
		return nil, app.ErrNoBridge
	}
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	var out, errb bytes.Buffer
	cmd := exec.CommandContext(ctx, p, args...)
	cmd.Stdin = strings.NewReader(stdin)
	cmd.Stdout, cmd.Stderr = &out, &errb
	if err := cmd.Run(); err != nil {
		msg := strings.TrimSpace(errb.String())
		if msg == "" {
			msg = err.Error()
		}
		return nil, fmt.Errorf("%s %s: %s", p, args[0], msg)
	}
	return out.Bytes(), nil
}

func (b Bridge) Agents(ctx context.Context) ([]app.Agent, error) {
	out, err := b.run(ctx, "", "agents")
	if err != nil {
		return nil, err
	}
	var list []app.Agent
	if err := json.Unmarshal(out, &list); err != nil {
		return nil, fmt.Errorf("%s agents: not a JSON list of agents: %w", b.Program(), err)
	}
	return list, nil
}

func (b Bridge) Prompt(ctx context.Context, id, text string) error {
	_, err := b.run(ctx, text, "prompt", "--", id)
	return err
}

// Self asks the bridge which agent this process runs in: the bridge inherits
// the agent's environment, which is how a terminal manager tells its panes apart.
func (b Bridge) Self(ctx context.Context) (app.Agent, error) {
	out, err := b.run(ctx, "", "self")
	if err != nil {
		return app.Agent{}, err
	}
	var a app.Agent
	if err := json.Unmarshal(out, &a); err != nil {
		return app.Agent{}, fmt.Errorf("%s self: not a JSON agent: %w", b.Program(), err)
	}
	return a, nil
}

func (b Bridge) Read(ctx context.Context, id string, lines int) (string, error) {
	out, err := b.run(ctx, "", "read", "--lines", strconv.Itoa(lines), "--", id)
	return string(out), err
}

// Candidates are the multiversectl-* programs on PATH, multiversectl-server
// aside: whichever of them answers `agents` can be the bridge.
func (Bridge) Candidates() []string {
	seen := map[string]bool{}
	for _, dir := range filepath.SplitList(os.Getenv("PATH")) {
		entries, err := os.ReadDir(dir)
		if err != nil {
			continue
		}
		for _, e := range entries {
			n := e.Name()
			if !strings.HasPrefix(n, app.BridgePrefix) || strings.HasPrefix(n, app.BridgePrefix+"server") || strings.Contains(n, ".") || seen[n] {
				continue
			}
			if info, err := os.Stat(filepath.Join(dir, n)); err == nil && !info.IsDir() && info.Mode()&0o111 != 0 {
				seen[n] = true
			}
		}
	}
	out := make([]string, 0, len(seen))
	for n := range seen {
		out = append(out, n)
	}
	sort.Strings(out)
	return out
}
