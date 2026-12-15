package app

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/multiversectl/multiversectl/internal/domain"
)

// Reaching the agent at work
//
// The agents are found two ways, merged into one list (see allAgents):
// directly, from what Claude Code and Codex keep on the machine (Sessions), and
// through an agent bridge, a terminal manager such as herdr (Agents). The
// bridge types a message in at once, whatever the tool; directly, Codex takes
// one at once and Claude Code's waits in the universe for its stop hook, which
// also hands over the comments waiting (see WaitingComments). The bridge is
// configured on the machine and named multiversectl-*, so the web view can
// only ever start one of the integrations made for it.

// ErrNoBridge says no agent bridge is configured.
var ErrNoBridge = errors.New("nothing here can reach the agents: choose an agent bridge in the web view's settings, or `multiversectl agents bridge <program>`")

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

// noAgents says neither way to reach an agent is there.
func (s *Service) noAgents() bool {
	return (s.Agents == nil || s.Agents.Program() == "") && s.Sessions == nil
}

// allAgents are the agents on the machine, as both sources see them: one
// agent seen by both (the same session) is one entry, with the session's id
// and the bridge's pane. An error from one source is returned beside what the
// other found.
func (s *Service) allAgents(ctx context.Context) ([]Agent, error) {
	var direct, bridged []Agent
	var errs []error
	if s.Sessions != nil {
		list, err := s.Sessions.Agents(ctx)
		if err != nil {
			errs = append(errs, err)
		}
		direct = list
	}
	if s.Agents != nil && s.Agents.Program() != "" {
		list, err := s.Agents.Agents(ctx)
		if err != nil {
			errs = append(errs, err)
		}
		bridged = list
	}
	out := make([]Agent, 0, len(direct)+len(bridged))
	bySession := map[string]int{}
	for _, a := range direct {
		a.Via = []string{"direct"}
		if a.Session != "" {
			bySession[a.Session] = len(out)
		}
		out = append(out, a)
	}
	for _, b := range bridged {
		if i, ok := bySession[b.Session]; ok && b.Session != "" {
			a := &out[i]
			a.Pane, a.Via = b.ID, append(a.Via, "bridge")
			if b.State != "" {
				a.State = b.State // the terminal manager watches it live
			}
			a.Focused = b.Focused
			if a.Name == "" {
				a.Name = b.Name
			}
			continue
		}
		b.Pane, b.Via = b.ID, []string{"bridge"}
		out = append(out, b)
	}
	return out, errors.Join(errs...)
}

// UniverseAgents are a universe's agents: those that said they work in it
// (bound, first) and those running inside its folder. When one source fails,
// what the other found is returned with the error.
func (s *Service) UniverseAgents(ctx context.Context, name string) ([]Agent, error) {
	if s.noAgents() {
		return nil, ErrNoBridge
	}
	st, err := s.Resolve(name)
	if err != nil {
		return nil, err
	}
	all, srcErr := s.allAgents(ctx)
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
		b, ok := bound[a.ID]
		if !ok && a.Pane != "" {
			b, ok = bound[a.Pane] // bound by the bridge's id before the session was known
		}
		if ok {
			a.Bound = &b
			mine = append(mine, a)
		} else if a.Dir != "" && inside(realDir(s, a.Dir), dir) {
			near = append(near, a)
		}
	}
	return append(append([]Agent{}, mine...), near...), srcErr
}

// self is the agent running this process: told by its tool's environment
// first, else by the bridge.
func (s *Service) self(ctx context.Context) (Agent, error) {
	if s.Sessions != nil {
		if a, ok := s.Sessions.Self(ctx); ok {
			return a, nil
		}
	}
	if s.Agents != nil && s.Agents.Program() != "" {
		a, err := s.Agents.Self(ctx)
		if err != nil {
			return Agent{}, fmt.Errorf("which agent is this? %w", err)
		}
		if a.ID != "" {
			return a, nil
		}
	}
	return Agent{}, errors.New("which agent is this? Run it from the agent's own session: Claude Code and Codex say so to the commands they run, and an agent bridge such as multiversectl-herdr knows its panes")
}

// BindAgent records that the agent running this process works in the universe,
// as what (as, optional): the web view then knows it for certain rather than by
// its folder. An agent is bound to one universe at a time, so binding it here
// unbinds it anywhere else.
func (s *Service) BindAgent(ctx context.Context, name, as string) (Agent, error) {
	bs, ok := s.Store.(BindingStore)
	if !ok {
		return Agent{}, errors.New("this store keeps no agent bindings")
	}
	st, err := s.Resolve(name)
	if err != nil {
		return Agent{}, err
	}
	me, err := s.self(ctx)
	if err != nil {
		return Agent{}, err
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
	if !ok {
		return nil
	}
	me, err := s.self(ctx)
	if err != nil {
		return err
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

// Screen is what the page shows of an agent's conversation: its turns, from
// its transcript (From "conversation"), or what its terminal shows lately (From
// "terminal", Text) for an agent only the bridge sees.
type Screen struct {
	From  string `json:"from"`
	Turns []Turn `json:"turns,omitempty"`
	Text  string `json:"text,omitempty"`
}

// AgentScreen is one of a universe's agents' conversation, lately.
func (s *Service) AgentScreen(ctx context.Context, name, id string, limit int) (Screen, error) {
	a, err := s.universeAgent(ctx, name, id)
	if err != nil {
		return Screen{}, err
	}
	if s.Sessions != nil && a.Session != "" && slices.Contains(a.Via, "direct") {
		if limit <= 0 || limit > 1000 {
			limit = 200
		}
		turns, err := s.Sessions.Conversation(ctx, a.ID, limit)
		for i := range turns {
			if turns[i].Role == "user" && FromWebView(turns[i].Text) {
				turns[i].Web = true
			}
		}
		return Screen{From: "conversation", Turns: turns}, err
	}
	if a.Pane != "" && s.Agents != nil {
		if limit <= 0 || limit > 2000 {
			limit = 400
		}
		text, err := s.Agents.Read(ctx, a.Pane, limit)
		return Screen{From: "terminal", Text: text}, err
	}
	return Screen{}, fmt.Errorf("nothing can read agent %s", id)
}

// FromWebView says whether a prompt is one this package wrote for the web view:
// comments waiting, or a message sent from the page.
func FromWebView(text string) bool {
	t := strings.TrimSpace(text)
	return strings.HasPrefix(t, "The user left a comment on the code of universe") ||
		strings.HasPrefix(t, "The user left ") && strings.Contains(t, " comments on the code of universe") ||
		strings.HasPrefix(t, "The user sent you a message from the multiversectl web view") ||
		strings.HasPrefix(t, "The user sent you ") && strings.Contains(t, " messages from the multiversectl web view")
}

func (s *Service) universeAgent(ctx context.Context, name, id string) (Agent, error) {
	agents, err := s.UniverseAgents(ctx, name)
	for _, a := range agents {
		if a.ID == id {
			return a, nil
		}
	}
	if err != nil {
		return Agent{}, err
	}
	return Agent{}, fmt.Errorf("no agent %s is working in universe %s: %w", id, name, domain.ErrNotFound)
}

// Reachable says whether a message can be handed to the agent now: through
// the bridge's pane, or Codex's own queue. Claude Code alone takes nothing
// from outside mid-session.
func (s *Service) Reachable(a Agent) bool {
	return (a.Pane != "" && s.Agents != nil && s.Agents.Program() != "") ||
		(s.Sessions != nil && slices.Contains(a.Via, "direct") && strings.HasPrefix(a.ID, "codex:"))
}

// deliver hands the agent text now.
func (s *Service) deliver(ctx context.Context, a Agent, text string) error {
	if a.Pane != "" && s.Agents != nil && s.Agents.Program() != "" {
		return s.Agents.Prompt(ctx, a.Pane, text)
	}
	if _, err := s.Sessions.Prompt(ctx, a.ID, text); err != nil {
		return err
	}
	return nil
}

// PromptAgent sends text to one of a universe's agents, and only to one of
// them: a page cannot reach an agent working anywhere else. An idle agent that
// can be reached gets it at once; otherwise — it is working, or it is Claude
// Code with nothing in between — the message waits in the universe's queue,
// and queued says so. What waits goes as one message, the next time the agent
// can take it (see FlushMessages and the stop hook).
func (s *Service) PromptAgent(ctx context.Context, name, id, text string) (queued bool, err error) {
	text = strings.TrimSpace(text)
	if text == "" {
		return false, domain.Invalid("a message needs something to say")
	}
	a, err := s.universeAgent(ctx, name, id)
	if err != nil {
		return false, err
	}
	waiting, _ := s.QueuedMessages(name, a.ID)
	if s.Reachable(a) && a.State != "working" && len(waiting) == 0 {
		return false, s.deliver(ctx, a, text)
	}
	inbox, st, err := s.inbox(name)
	if err != nil {
		return false, err
	}
	return true, inbox.QueueMessage(st.ID, Message{Agent: a.ID, Text: text, At: time.Now().UTC()})
}

func (s *Service) inbox(name string) (AgentInbox, domain.UniverseState, error) {
	inbox, ok := s.Store.(AgentInbox)
	if !ok {
		return nil, domain.UniverseState{}, errors.New("this store keeps no messages")
	}
	st, err := s.Resolve(name)
	return inbox, st, err
}

// QueuedMessages are the messages waiting for one of a universe's agents.
func (s *Service) QueuedMessages(name, agent string) ([]Message, error) {
	inbox, st, err := s.inbox(name)
	if err != nil {
		return nil, err
	}
	return inbox.Messages(st.ID, agent)
}

// UnqueueMessage takes a message back before the agent gets it.
func (s *Service) UnqueueMessage(name, agent, msg string) error {
	inbox, st, err := s.inbox(name)
	if err != nil {
		return err
	}
	return inbox.DropMessage(st.ID, agent, msg)
}

// DeliverWhenFree waits, looking every so often, until the agent stops working
// and hands it what is queued; it gives up when the agent is gone, cannot be
// reached, or ctx ends. Nothing queued is nothing to do.
func (s *Service) DeliverWhenFree(ctx context.Context, name, id string, every time.Duration) error {
	t := time.NewTicker(every)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-t.C:
		}
		a, err := s.universeAgent(ctx, name, id)
		if err != nil {
			return err
		}
		if !s.Reachable(a) {
			return nil
		}
		if a.State != "working" {
			_, err := s.FlushMessages(ctx, name, id)
			return err
		}
	}
}

// FlushMessages hands an agent what waits for it, as one message, when it can
// be reached; sent is how many went. Taken before they are sent, they are put
// back if sending fails.
func (s *Service) FlushMessages(ctx context.Context, name, id string) (sent int, err error) {
	a, err := s.universeAgent(ctx, name, id)
	if err != nil {
		return 0, err
	}
	if !s.Reachable(a) {
		return 0, domain.Invalid("%s takes messages only when it stops, through its stop hook", a.Tool)
	}
	inbox, st, err := s.inbox(name)
	if err != nil {
		return 0, err
	}
	ms, err := inbox.TakeMessages(st.ID, a.ID)
	if err != nil || len(ms) == 0 {
		return 0, err
	}
	if err := s.deliver(ctx, a, MessagesPrompt(ms)); err != nil {
		for _, m := range ms {
			_ = inbox.QueueMessage(st.ID, m)
		}
		return 0, err
	}
	return len(ms), nil
}

// TakeMessages are the messages left for an agent in any universe, taken: its
// stop hook hands them over and they are gone.
func (s *Service) TakeMessages(agent string) ([]Message, error) {
	inbox, ok := s.Store.(AgentInbox)
	if !ok || agent == "" {
		return nil, nil
	}
	all, err := s.Store.List()
	if err != nil {
		return nil, err
	}
	var out []Message
	for _, st := range all {
		ms, err := inbox.TakeMessages(st.ID, agent)
		if err != nil {
			return out, err
		}
		out = append(out, ms...)
	}
	return out, nil
}

// MessagesPrompt is what an agent is told of the messages left for it: one as
// it was written, several as a list, in the order they were sent.
func MessagesPrompt(ms []Message) string {
	if len(ms) == 1 {
		return "The user sent you a message from the multiversectl web view:\n\n" + strings.TrimSpace(ms[0].Text)
	}
	var b strings.Builder
	fmt.Fprintf(&b, "The user sent you %d messages from the multiversectl web view:\n", len(ms))
	for _, m := range ms {
		b.WriteString("\n- " + strings.ReplaceAll(strings.TrimSpace(m.Text), "\n", "\n  "))
	}
	return b.String()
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
		if c.Task() {
			fmt.Fprintf(&b, "\n%s, a task:\n", c.ID)
		} else {
			fmt.Fprintf(&b, "\n%s on %s:\n", c.ID, c.Place())
		}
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

// realDir is p with its links resolved, as far as it exists: a folder not made
// yet is its nearest existing parent's real path and the rest, so it compares
// with others (on macOS /var is /private/var).
func realDir(s *Service, p string) string {
	p = filepath.Clean(p)
	if s.Files == nil {
		return p
	}
	for at, rest := p, ""; ; {
		if r, err := s.Files.RealPath(at); err == nil {
			return filepath.Join(r, rest)
		}
		up := filepath.Dir(at)
		if up == at {
			return p
		}
		rest = filepath.Join(filepath.Base(at), rest)
		at = up
	}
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
