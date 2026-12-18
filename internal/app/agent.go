package app

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"slices"
	"strings"
	"sync"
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
var ErrNoBridge = errors.New("no agent bridge is chosen: choose one in the web view's settings, or `multiversectl agents bridge <program>`")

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

// bridged says an agent bridge is chosen.
func (s *Service) bridged() bool { return s.Agents != nil && s.Agents.Program() != "" }

// allAgents are the agents on the machine, as both sources see them: one
// agent seen by both (the same session) is one entry, with the session's id
// and the bridge's pane. An error from one source is returned beside what the
// other found.
func (s *Service) allAgents(ctx context.Context) ([]Agent, error) {
	// The two sources are asked at once: the bridge is a program to start.
	var direct, bridged []Agent
	var directErr, bridgeErr error
	var wg sync.WaitGroup
	if s.Sessions != nil {
		wg.Go(func() { direct, directErr = s.Sessions.Agents(ctx) })
	}
	if s.bridged() {
		wg.Go(func() { bridged, bridgeErr = s.Agents.Agents(ctx) })
	}
	wg.Wait()
	errs := []error{directErr, bridgeErr}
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
	st, err := s.Resolve(name)
	if err != nil {
		return nil, err
	}
	return s.universeAgentsOf(ctx, st)
}

func (s *Service) universeAgentsOf(ctx context.Context, st domain.UniverseState) ([]Agent, error) {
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
		} else if a.Dir != "" && within(realDir(s, a.Dir), dir) {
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
	if s.bridged() {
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
	head, _, _ := strings.Cut(strings.TrimSpace(text), "\n")
	return strings.HasPrefix(head, webComments) && strings.Contains(head, onTheCode) ||
		strings.HasPrefix(head, webMessages) && strings.Contains(head, fromWebView)
}

// How the prompts written for an agent from the web view begin, so that
// FromWebView knows them in a transcript: the first line starts with one of
// the two and says where from.
const (
	webMessages = "The user sent you "
	fromWebView = " from the multiversectl web view"
	webComments = "The user left "
	onTheCode   = " on the code of universe "
)

func (s *Service) universeAgent(ctx context.Context, name, id string) (Agent, error) {
	st, err := s.Resolve(name)
	if err != nil {
		return Agent{}, err
	}
	return s.agentIn(ctx, st, id)
}

func (s *Service) agentIn(ctx context.Context, st domain.UniverseState, id string) (Agent, error) {
	agents, err := s.universeAgentsOf(ctx, st)
	for _, a := range agents {
		if a.ID == id {
			return a, nil
		}
	}
	if err != nil {
		return Agent{}, err
	}
	return Agent{}, fmt.Errorf("no agent %s is working in universe %s: %w", id, st.Name, domain.ErrNotFound)
}

// Reachable says whether a message can be handed to the agent now: through
// the bridge's pane, or its own session when that takes one (Codex's queue).
// Otherwise it waits for the agent's stop hook (Claude Code on its own).
func (s *Service) Reachable(a Agent) bool {
	return (a.Pane != "" && s.bridged()) || (a.Promptable && s.Sessions != nil)
}

// deliver hands the agent text now.
func (s *Service) deliver(ctx context.Context, a Agent, text string) error {
	if a.Pane != "" && s.bridged() {
		return s.Agents.Prompt(ctx, a.Pane, text)
	}
	return s.Sessions.Prompt(ctx, a.ID, text)
}

// PromptAgent sends text to one of a universe's agents, and only to one of
// them: a page cannot reach an agent working anywhere else. An idle agent that
// can be reached gets it at once; otherwise — it is working, or it is Claude
// Code with nothing in between — the message waits in the universe's queue,
// and queued says so. What waits goes as one message, the next time the agent
// can take it (see FlushIdle and the stop hook).
func (s *Service) PromptAgent(ctx context.Context, name, id, text string) (queued bool, err error) {
	text = strings.TrimSpace(text)
	if text == "" {
		return false, domain.Invalid("a message needs something to say")
	}
	st, err := s.Resolve(name)
	if err != nil {
		return false, err
	}
	a, err := s.agentIn(ctx, st, id)
	if err != nil {
		return false, err
	}
	inbox, keeps := s.Store.(AgentInbox)
	var waiting []Message
	if keeps {
		waiting, _ = inbox.Messages(st.ID, a.ID)
	}
	if s.Reachable(a) && a.State != "working" && len(waiting) == 0 {
		return false, s.deliver(ctx, a, text)
	}
	if !keeps {
		return false, errors.New("this store keeps no messages")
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

// QueuedFor are the messages waiting for some of a universe's agents, by agent.
func (s *Service) QueuedFor(name string, agents ...string) (map[string][]Message, error) {
	inbox, st, err := s.inbox(name)
	if err != nil {
		return nil, err
	}
	out := map[string][]Message{}
	for _, a := range agents {
		if ms, err := inbox.Messages(st.ID, a); err == nil && len(ms) > 0 {
			out[a] = ms
		}
	}
	return out, nil
}

// UnqueueMessage takes a message back before the agent gets it.
func (s *Service) UnqueueMessage(name, agent, msg string) error {
	inbox, st, err := s.inbox(name)
	if err != nil {
		return err
	}
	return inbox.DropMessage(st.ID, agent, msg)
}

// FlushMessages hands an agent what waits for it now, as one message; sent is
// how many went.
func (s *Service) FlushMessages(ctx context.Context, name, id string) (sent int, err error) {
	inbox, st, err := s.inbox(name)
	if err != nil {
		return 0, err
	}
	a, err := s.agentIn(ctx, st, id)
	if err != nil {
		return 0, err
	}
	if !s.Reachable(a) {
		return 0, domain.Invalid("%s takes messages only when it stops, through its stop hook", a.Tool)
	}
	return s.flush(ctx, inbox, st, a)
}

// FlushIdle hands what waits to those of the agents named that stopped
// working, reading the universe's agents once; waiting are the ones still
// worth looking at again (working, with messages for them).
func (s *Service) FlushIdle(ctx context.Context, name string, ids []string) (waiting []string, err error) {
	inbox, st, err := s.inbox(name)
	if err != nil {
		return nil, err
	}
	agents, err := s.universeAgentsOf(ctx, st)
	if err != nil && len(agents) == 0 {
		return ids, err // the sources failed: try again later
	}
	var errs []error
	for _, id := range ids {
		i := slices.IndexFunc(agents, func(a Agent) bool { return a.ID == id })
		if i < 0 || !s.Reachable(agents[i]) {
			continue // gone, or only its stop hook reaches it
		}
		if agents[i].State == "working" {
			waiting = append(waiting, id)
			continue
		}
		if _, err := s.flush(ctx, inbox, st, agents[i]); err != nil {
			errs = append(errs, err)
		}
	}
	return waiting, errors.Join(errs...)
}

// flush takes what waits for the agent and hands it over as one message; what
// fails to go is put back.
func (s *Service) flush(ctx context.Context, inbox AgentInbox, st domain.UniverseState, a Agent) (int, error) {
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

// MessagesPrompt is what an agent is told of the messages left for it: the
// user's from the web view, one as it was written and several as a list, in
// the order they were sent; then the notes other universes sent, each whole.
func MessagesPrompt(ms []Message) string {
	var web []Message
	var parts []string
	for _, m := range ms {
		if m.From == "" {
			web = append(web, m)
		}
	}
	switch len(web) {
	case 0:
	case 1:
		parts = append(parts, webMessages+"a message"+fromWebView+":\n\n"+strings.TrimSpace(web[0].Text))
	default:
		var b strings.Builder
		fmt.Fprintf(&b, "%s%d messages%s:\n", webMessages, len(web), fromWebView)
		for _, m := range web {
			b.WriteString("\n- " + strings.ReplaceAll(strings.TrimSpace(m.Text), "\n", "\n  "))
		}
		parts = append(parts, b.String())
	}
	for _, m := range ms {
		if m.From != "" {
			parts = append(parts, strings.TrimSpace(m.Text))
		}
	}
	return strings.Join(parts, "\n\n")
}

// CommentsPrompt is what an agent is told about comments waiting for it: enough
// to act on without a second look, and the commands to answer with.
func CommentsPrompt(universe string, cs []domain.Comment) string {
	var b strings.Builder
	if len(cs) == 1 {
		fmt.Fprintf(&b, "%sa comment%s%s, waiting for you:\n", webComments, onTheCode, universe)
	} else {
		fmt.Fprintf(&b, "%s%d comments%s%s, waiting for you:\n", webComments, len(cs), onTheCode, universe)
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
	configMu.Lock()
	defer configMu.Unlock()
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
