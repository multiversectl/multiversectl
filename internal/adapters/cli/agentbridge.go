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
	"github.com/multiversectl/multiversectl/internal/domain"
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
			"                  with the messages sent to its session from the web view and the\n" +
			"                  comments as its next instruction (comments once per stop, so it\n" +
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
		var in hookInput
		if hook != "" {
			in = readHookInput(os.Stdin)
		}
		quiet := hook != ""
		err := r.withService(func(_ context.Context, s *app.Service) error {
			// Messages sent to this very session from the web view come first:
			// taken once, so handing them over even on a stop our answer caused
			// cannot loop.
			var msgs []app.Message
			if hook == "claude" && in.Session != "" {
				msgs, _ = s.TakeMessages("claude:" + in.Session)
			}
			if in.Active && len(msgs) == 0 {
				return nil // this stop already came from our answer: let the agent rest
			}
			name := universeHere(s, args)
			var list []domain.Comment
			if name != "" && !in.Active {
				var err error
				if list, err = s.WaitingComments(name); err != nil && !quiet {
					return err
				}
			}
			if name == "" && !quiet {
				return fmt.Errorf("the current directory is in no universe of this multiverse: name one")
			}
			if wantsJSON(cmd) {
				return writeCompactJSON(cmd.OutOrStdout(), map[string]any{"universe": name, "comments": list})
			}
			var parts []string
			if len(msgs) > 0 {
				parts = append(parts, app.MessagesPrompt(msgs))
			}
			if len(list) > 0 {
				parts = append(parts, app.CommentsPrompt(name, list))
			}
			if len(parts) == 0 {
				return nil
			}
			msg := strings.Join(parts, "\n\n")
			if hook == "claude" {
				return json.NewEncoder(cmd.OutOrStdout()).Encode(map[string]string{"decision": "block", "reason": msg})
			}
			fmt.Fprintln(cmd.OutOrStdout(), msg)
			return nil
		})(cmd, args)
		if quiet && err != nil {
			// A stop hook runs in every session, most of them in no multiverse:
			// nothing waits for those, and an error after every turn helps no one.
			return nil
		}
		return err
	}
	return cmd
}

// hookInput is what Claude Code passes a Stop hook on standard input: whether
// the agent is already going on because a stop hook said so, and its session.
type hookInput struct {
	Active  bool   `json:"stop_hook_active"`
	Session string `json:"session_id"`
}

func readHookInput(in io.Reader) hookInput {
	var v hookInput
	if f, ok := in.(*os.File); ok {
		if info, err := f.Stat(); err != nil || info.Mode()&os.ModeCharDevice != 0 {
			return v // a terminal: no hook input
		}
	}
	data, err := io.ReadAll(io.LimitReader(in, 1<<20))
	if err == nil {
		_ = json.Unmarshal(data, &v)
	}
	return v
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

// universeHere is the universe named, else the one the current folder is in
// ("" for none).
func universeHere(s *app.Service, args []string) string {
	if len(args) == 1 {
		return args[0]
	}
	if wd, err := os.Getwd(); err == nil {
		return s.UniverseAt(wd)
	}
	return ""
}

// bindCmd is an agent saying which universe it works in, so the web view lists
// it there for certain and a message from the page reaches the right session.
func (r runner) bindCmd() *cobra.Command {
	var as string
	var off bool
	cmd := &cobra.Command{
		Use:               "bind [universe]",
		ValidArgsFunction: r.completeUniverse,
		Short:             "Say, from an agent's own session, which universe it works in",
		Long: "Run by a coding agent from its own session. Claude Code and Codex tell the commands\n" +
			"they run which session they are; elsewhere the agent bridge (herdr) tells by the\n" +
			"pane. The universe (the current directory's, when none is named) records it, and\n" +
			"the web view lists it there as bound — certain, where an agent found only by its\n" +
			"folder is a guess — shows its conversation and sends it messages. An agent is\n" +
			"bound to one universe at a time.",
		Example: "  multiversectl agents bind\n" +
			"  multiversectl agents bind 3 --as \"tax column\"\n" +
			"  multiversectl agents bind --off",
		Args: cobra.MaximumNArgs(1),
	}
	cmd.Flags().StringVar(&as, "as", "", "what the agent is doing there, shown beside it")
	cmd.Flags().BoolVar(&off, "off", false, "unbind this agent from its universe")
	cmd.RunE = func(cmd *cobra.Command, args []string) error {
		return r.withService(func(ctx context.Context, s *app.Service) error {
			if off {
				if err := s.UnbindAgent(ctx); err != nil {
					return err
				}
				r.out.OK("unbound")
				return nil
			}
			name := universeHere(s, args)
			if name == "" {
				return fmt.Errorf("the current directory is in no universe of this multiverse: name one")
			}
			a, err := s.BindAgent(ctx, name, as)
			if err != nil {
				return err
			}
			if wantsJSON(cmd) {
				return writeCompactJSON(cmd.OutOrStdout(), map[string]any{"universe": name, "agent": a})
			}
			who := a.Tool
			if who == "" {
				who = "agent"
			}
			r.out.OK("%s %s is bound to universe %s", who, a.ID, name)
			return nil
		})(cmd, args)
	}
	return cmd
}

// hookCmd prints how to make an agent read its comments whenever it stops.
func (r runner) hookCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "hook",
		Short: "How to make an agent pick up messages and comments left for it, whenever it stops",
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
