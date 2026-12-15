package app

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"strings"
	"time"

	"github.com/multiversectl/multiversectl/internal/domain"
)

// Reaching the agent at work
//
// A comment waits in its file until an agent reads it. Two things shorten the
// wait: a hook an agent runs when it stops (see WaitingComments), and a
// message sent straight into the agent's terminal through a bridge. The bridge
// is configured on the machine and named multiversectl-*, so the web view can
// only ever start one of the integrations made for it.

// ErrNoBridge says no agent bridge is configured.
var ErrNoBridge = errors.New("no agent bridge is configured: choose one in the web view's settings, or `multiversectl agents bridge <program>`")

// BridgePrefix is what a bridge program's name starts with.
const BridgePrefix = "multiversectl-"

// ValidBridge says whether a program may be configured as the bridge.
func ValidBridge(program string) error {
	if program == "" {
		return nil
	}
	base := filepath.Base(program)
	if !strings.HasPrefix(base, BridgePrefix) || base == BridgePrefix || strings.HasPrefix(base, BridgePrefix+"server") || strings.ContainsAny(program, " \t\n;|&$`") {
		return domain.Invalid("%q cannot be the agent bridge: it is a program named %s<something>, such as multiversectl-herdr", program, BridgePrefix)
	}
	return nil
}

// UniverseAgents are a universe's agents: those that said they work in it
// (bound, first) and those running inside its folder.
func (s *Service) UniverseAgents(ctx context.Context, name string) ([]Agent, error) {
	if s.Agents == nil || s.Agents.Program() == "" {
		return nil, ErrNoBridge
	}
	st, err := s.Resolve(name)
	if err != nil {
		return nil, err
	}
	all, err := s.Agents.Agents(ctx)
	if err != nil {
		return nil, err
	}
	bound := map[string]Binding{}
	if bs, ok := s.Store.(BindingStore); ok {
		list, _ := bs.Bindings(st.ID)
		for _, b := range list {
			bound[b.Agent] = b
		}
	}
	dir := realDir(s, s.UniverseOf(st).Dir())
	var mine, near []Agent
	for _, a := range all {
		if b, ok := bound[a.ID]; ok {
			a.Bound = &b
			mine = append(mine, a)
		} else if a.Dir != "" && inside(realDir(s, a.Dir), dir) {
			near = append(near, a)
		}
	}
	return append(append([]Agent{}, mine...), near...), nil
}

// BindAgent records that the agent running this process works in the universe,
// as what (as, optional): the web view then knows it for certain rather than by
// its folder. An agent is bound to one universe at a time, so binding it here
// unbinds it anywhere else.
func (s *Service) BindAgent(ctx context.Context, name, as string) (Agent, error) {
	bs, ok := s.Store.(BindingStore)
	if s.Agents == nil || s.Agents.Program() == "" {
		return Agent{}, ErrNoBridge
	}
	if !ok {
		return Agent{}, errors.New("this store keeps no agent bindings")
	}
	st, err := s.Resolve(name)
	if err != nil {
		return Agent{}, err
	}
	me, err := s.Agents.Self(ctx)
	if err != nil {
		return Agent{}, fmt.Errorf("which agent is this? %w", err)
	}
	if me.ID == "" {
		return Agent{}, errors.New("the bridge cannot tell which agent this is: run it from the agent's own terminal")
	}
	if err := s.unbind(bs, me.ID); err != nil {
		return Agent{}, err
	}
	b := Binding{Agent: me.ID, Tool: me.Tool, As: strings.TrimSpace(as), At: time.Now().UTC()}
	if err := bs.SaveBinding(st.ID, b); err != nil {
		return Agent{}, err
	}
	me.Bound = &b
	return me, nil
}

// UnbindAgent undoes BindAgent for the agent running this process.
func (s *Service) UnbindAgent(ctx context.Context) error {
	bs, ok := s.Store.(BindingStore)
	if s.Agents == nil || s.Agents.Program() == "" {
		return ErrNoBridge
	}
	if !ok {
		return nil
	}
	me, err := s.Agents.Self(ctx)
	if err != nil {
		return fmt.Errorf("which agent is this? %w", err)
	}
	return s.unbind(bs, me.ID)
}

func (s *Service) unbind(bs BindingStore, agent string) error {
	all, err := s.Store.List()
	if err != nil {
		return err
	}
	for _, st := range all {
		if err := bs.DeleteBinding(st.ID, agent); err != nil {
			return err
		}
	}
	return nil
}

// AgentScreen is what one of a universe's agents shows in its terminal lately:
// its side of the conversation, as the person would see it there.
func (s *Service) AgentScreen(ctx context.Context, name, id string, lines int) (string, error) {
	if _, err := s.universeAgent(ctx, name, id); err != nil {
		return "", err
	}
	if lines <= 0 || lines > 2000 {
		lines = 400
	}
	return s.Agents.Read(ctx, id, lines)
}

func (s *Service) universeAgent(ctx context.Context, name, id string) (Agent, error) {
	agents, err := s.UniverseAgents(ctx, name)
	if err != nil {
		return Agent{}, err
	}
	for _, a := range agents {
		if a.ID == id {
			return a, nil
		}
	}
	return Agent{}, fmt.Errorf("no agent %s is working in universe %s: %w", id, name, domain.ErrNotFound)
}

// PromptAgent sends text to one of a universe's agents, and only to one of
// them: a page cannot reach an agent working anywhere else.
func (s *Service) PromptAgent(ctx context.Context, name, id, text string) error {
	text = strings.TrimSpace(text)
	if text == "" {
		return domain.Invalid("a message needs something to say")
	}
	if _, err := s.universeAgent(ctx, name, id); err != nil {
		return err
	}
	return s.Agents.Prompt(ctx, id, text)
}

// CommentsPrompt is what an agent is told about comments waiting for it: enough
// to act on without a second look, and the commands to answer with.
func CommentsPrompt(universe string, cs []domain.Comment) string {
	var b strings.Builder
	if len(cs) == 1 {
		fmt.Fprintf(&b, "The user left a comment on the code of universe %s, waiting for you:\n", universe)
	} else {
		fmt.Fprintf(&b, "The user left %d comments on the code of universe %s, waiting for you:\n", len(cs), universe)
	}
	for _, c := range cs {
		fmt.Fprintf(&b, "\n%s on %s/%s:\n", c.ID, c.Repo, c.Where())
		if c.Quote != "" {
			for _, l := range strings.Split(c.Quote, "\n") {
				b.WriteString("  | " + l + "\n")
			}
		}
		b.WriteString("  " + strings.ReplaceAll(lastWord(c), "\n", "\n  ") + "\n")
	}
	if suggests(cs) {
		b.WriteString("\nA ```suggestion block is the text proposed to replace the lines quoted (the whole lines, even when only part of them is quoted).\n")
	}
	fmt.Fprintf(&b, "\nDo what each asks, then answer it: `multiversectl universe comments reply %s <id> --by <your name> --resolve \"<what you did>\"` (leave out --resolve to ask a question back). `multiversectl universe comments %s` lists them all.", universe, universe)
	return b.String()
}

func suggests(cs []domain.Comment) bool {
	for _, c := range cs {
		if strings.Contains(c.Text, "```suggestion") {
			return true
		}
	}
	return false
}

// lastWord is the comment, or the last reply when the asker spoke again.
func lastWord(c domain.Comment) string {
	if n := len(c.Replies); n > 0 {
		return c.Text + "\n(then, in reply) " + c.Replies[n-1].Text
	}
	return c.Text
}

// WaitingComments are the open comments whose asker spoke last: nobody has
// answered them yet, or the asker came back after an answer. They are what an
// agent should be told about.
func (s *Service) WaitingComments(name string) ([]domain.Comment, error) {
	all, err := s.Comments(name, CommentFilter{Open: true})
	if err != nil {
		return nil, err
	}
	out := []domain.Comment{}
	for _, c := range all {
		if domain.Waiting(c) {
			out = append(out, c)
		}
	}
	return out, nil
}

// UniverseAt is the universe whose folder holds dir, "" when it is in none of
// this multiverse's. It is read off the path alone, which is quick enough to
// run each time an agent stops.
func (s *Service) UniverseAt(dir string) string {
	base := realDir(s, filepath.Join(s.Multiverse, "universes"))
	rel, err := filepath.Rel(base, realDir(s, dir))
	if err != nil || rel == "." || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
		return ""
	}
	id, _, _ := strings.Cut(rel, string(filepath.Separator))
	st, err := s.Resolve(id)
	if err != nil {
		return ""
	}
	return st.Name
}

func inside(path, dir string) bool {
	return path == dir || strings.HasPrefix(path, dir+string(filepath.Separator))
}

func realDir(s *Service, p string) string {
	if s.Files != nil {
		if r, err := s.Files.RealPath(p); err == nil {
			return r
		}
	}
	return filepath.Clean(p)
}

// SetAgentBridge chooses the bridge for this machine; "" turns it off.
func (s *Service) SetAgentBridge(program string) error {
	program = strings.TrimSpace(program)
	if err := ValidBridge(program); err != nil {
		return err
	}
	if s.Config == nil {
		return errors.New("no configuration to keep the bridge in")
	}
	c, err := s.Config.Load()
	if err != nil {
		return err
	}
	c.AgentBridge = program
	return s.Config.Save(c)
}

// AgentBridgeOf is the bridge configured and the programs that could be it.
func (s *Service) AgentBridgeOf() (program string, candidates []string) {
	if s.Agents == nil {
		return "", nil
	}
	return s.Agents.Program(), s.Agents.Candidates()
}
