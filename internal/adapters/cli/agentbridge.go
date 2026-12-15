package cli

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"strings"

	"github.com/spf13/cobra"

	"github.com/multiversectl/multiversectl/internal/app"
)

// commentsWaitingCmd is what an agent, or a hook it runs when it stops, asks:
// is anything waiting for me here? It prints the comments as a prompt the agent
// can act on, and nothing when there are none.
func (r runner) commentsWaitingCmd() *cobra.Command {
	var hook string
	cmd := &cobra.Command{
		Use:               "waiting [universe]",
		ValidArgsFunction: r.completeUniverse,
		Short:             "The comments waiting for an answer, as a message to an agent",
		Long: "The open comments whose author spoke last — nobody has answered them, or the\n" +
			"author came back after an answer — written as a message an agent can act on,\n" +
			"with the commands to answer with. The universe is the one the current directory\n" +
			"is in when none is named. It prints nothing and exits 0 when nothing waits, so\n" +
			"it fits a hook an agent runs whenever it stops:\n\n" +
			"  --hook claude   prints Claude Code's Stop-hook answer: it keeps the agent going\n" +
			"                  with the comments as its next instruction (once per stop, so it\n" +
			"                  never loops). See `multiversectl agents hook`.",
		Example: "  multiversectl universe comments waiting\n" +
			"  multiversectl universe comments waiting 3 --json\n" +
			"  multiversectl universe comments waiting --hook claude",
		Args: cobra.MaximumNArgs(1),
	}
	cmd.Flags().StringVar(&hook, "hook", "", "answer as this agent's stop hook: claude")
	cmd.RunE = func(cmd *cobra.Command, args []string) error {
		if hook != "" && hook != "claude" {
			return fmt.Errorf("--hook must be claude, not %q", hook)
		}
		if hook != "" && stopHookActive(os.Stdin) {
			return nil // this stop already came from our answer: let the agent rest
		}
		quiet := hook != ""
		return r.withService(func(_ context.Context, s *app.Service) error {
			name := ""
			if len(args) == 1 {
				name = args[0]
			} else if wd, err := os.Getwd(); err == nil {
				name = s.UniverseAt(wd)
			}
			if name == "" {
				if quiet {
					return nil // an agent working outside any universe
				}
				return fmt.Errorf("the current directory is in no universe of this multiverse: name one")
			}
			list, err := s.WaitingComments(name)
			if err != nil {
				if quiet {
					return nil // a hook must never stop the agent from stopping
				}
				return err
			}
			if wantsJSON(cmd) {
				return writeCompactJSON(cmd.OutOrStdout(), map[string]any{"universe": name, "comments": list})
			}
			if len(list) == 0 {
				return nil
			}
			msg := app.CommentsPrompt(name, list)
			if hook == "claude" {
				return json.NewEncoder(cmd.OutOrStdout()).Encode(map[string]string{"decision": "block", "reason": msg})
			}
			fmt.Fprintln(cmd.OutOrStdout(), msg)
			return nil
		})(cmd, args)
	}
	return cmd
}

// stopHookActive reads Claude Code's Stop-hook input: true when the agent is
// already continuing because a stop hook told it to.
func stopHookActive(in io.Reader) bool {
	if f, ok := in.(*os.File); ok {
		if info, err := f.Stat(); err != nil || info.Mode()&os.ModeCharDevice != 0 {
			return false // a terminal: no hook input
		}
	}
	data, err := io.ReadAll(io.LimitReader(in, 1<<20))
	if err != nil {
		return false
	}
	var v struct {
		Active bool `json:"stop_hook_active"`
	}
	_ = json.Unmarshal(data, &v)
	return v.Active
}

// bridgeCmd chooses the program that reaches the agents running in terminals.
func (r runner) bridgeCmd() *cobra.Command {
	var off bool
	cmd := &cobra.Command{
		Use:   "bridge [program]",
		Short: "Choose how multiversectl reaches the agents running in your terminals",
		Long: "An agent bridge lets the web view send a message straight into a coding agent's\n" +
			"session — Claude Code, Codex, OpenCode, whatever runs in a terminal the bridge can\n" +
			"see — and list the agents working in each universe. It is a separate program\n" +
			"named multiversectl-<something>: multiversectl-herdr is one, for herdr. With no\n" +
			"argument this says which is chosen and which are installed.",
		Example: "  multiversectl agents bridge\n  multiversectl agents bridge multiversectl-herdr\n  multiversectl agents bridge --off",
		Args:    cobra.MaximumNArgs(1),
	}
	cmd.Flags().BoolVar(&off, "off", false, "use no bridge")
	cmd.RunE = func(cmd *cobra.Command, args []string) error {
		s, err := r.f.Bare(*r.g, r.out)
		if err != nil {
			return err
		}
		if off || len(args) == 1 {
			p := ""
			if len(args) == 1 {
				p = args[0]
			}
			if err := s.SetAgentBridge(p); err != nil {
				return err
			}
			if p == "" {
				r.out.OK("no agent bridge")
			} else {
				r.out.OK("agent bridge: %s", p)
			}
			return nil
		}
		cur, cands := s.AgentBridgeOf()
		if wantsJSON(cmd) {
			return writeCompactJSON(cmd.OutOrStdout(), map[string]any{"bridge": cur, "installed": cands})
		}
		if cur == "" {
			r.out.Plain("no agent bridge is chosen")
		} else {
			r.out.Plain("agent bridge: %s", cur)
		}
		if len(cands) > 0 {
			r.out.Plain("installed: %s", strings.Join(cands, ", "))
		}
		return nil
	}
	return cmd
}

// hookCmd prints how to make an agent read its comments whenever it stops.
func (r runner) hookCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "hook",
		Short: "How to make an agent pick up comments left for it, whenever it stops",
		Long: "An agent reads the comments on its universe when it is told to. A stop hook tells\n" +
			"it: each time it finishes a turn, the hook asks for the comments waiting in the\n" +
			"universe its folder is in, and when there are some, the agent carries on with them.\n" +
			"This prints the Claude Code setting; add it to ~/.claude/settings.json, or to a\n" +
			"project's .claude/settings.json. Other agents can run\n" +
			"`multiversectl universe comments waiting` the same way.",
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			fmt.Fprintln(cmd.OutOrStdout(), claudeHook)
			return nil
		},
	}
}

const claudeHook = `{
  "hooks": {
    "Stop": [
      { "hooks": [ { "type": "command", "command": "multiversectl universe comments waiting --hook claude" } ] }
    ]
  }
}`
