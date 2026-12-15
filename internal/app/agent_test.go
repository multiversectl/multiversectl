package app

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/multiversectl/multiversectl/internal/domain"
)

type fakeBridge struct {
	agents []Agent
	sent   []string
	self   string
}

func (b *fakeBridge) Self(context.Context) (Agent, error) {
	for _, a := range b.agents {
		if a.ID == b.self {
			return a, nil
		}
	}
	return Agent{}, errors.New("not in a pane")
}
func (b *fakeBridge) Read(_ context.Context, id string, _ int) (string, error) {
	return "screen of " + id, nil
}

func (b *fakeBridge) Program() string                         { return "multiversectl-test" }
func (b *fakeBridge) Agents(context.Context) ([]Agent, error) { return b.agents, nil }
func (b *fakeBridge) Candidates() []string                    { return nil }
func (b *fakeBridge) Prompt(_ context.Context, id, text string) error {
	b.sent = append(b.sent, id+": "+text)
	return nil
}

// Only the agents working inside a universe's folder are its own, and a
// message reaches no other: a page cannot type into a terminal elsewhere.
func TestOnlyAUniversesOwnAgentsAreReached(t *testing.T) {
	s, _, dir := codeUniverse(t)
	b := &fakeBridge{agents: []Agent{
		{ID: "in", Tool: "claude", Dir: dir},
		{ID: "root", Tool: "codex", Dir: filepath.Dir(dir)},
		{ID: "out", Tool: "codex", Dir: filepath.Dir(filepath.Dir(dir))},
		{ID: "near", Tool: "codex", Dir: filepath.Dir(dir) + "0"},
	}}
	s.Agents = b
	got, err := s.UniverseAgents(context.Background(), "3")
	if err != nil {
		t.Fatal(err)
	}
	var ids []string
	for _, a := range got {
		ids = append(ids, a.ID)
	}
	if strings.Join(ids, ",") != "in,root" {
		t.Fatalf("agents of universe 3: %v", ids)
	}
	if _, err := s.PromptAgent(context.Background(), "3", "out", "hello"); !errors.Is(err, domain.ErrNotFound) {
		t.Errorf("an agent elsewhere: %v", err)
	}
	if _, err := s.PromptAgent(context.Background(), "3", "in", "  "); !errors.Is(err, domain.ErrInvalid) {
		t.Errorf("an empty message: %v", err)
	}
	if q, err := s.PromptAgent(context.Background(), "3", "in", "hello"); err != nil || q || len(b.sent) != 1 || b.sent[0] != "in: hello" {
		t.Errorf("sent %v, %v", b.sent, err)
	}
	if s.UniverseAt(dir) != "3" || s.UniverseAt(filepath.Join(dir, "deep")) != "3" || s.UniverseAt(s.Multiverse) != "" {
		t.Errorf("UniverseAt: %q %q", s.UniverseAt(dir), s.UniverseAt(s.Multiverse))
	}
	s.Agents = nil
	if got, err := s.UniverseAgents(context.Background(), "3"); err != nil || len(got) != 0 {
		t.Errorf("with no source: %v %v", got, err)
	}
}

// A comment waits for an agent until someone other than its author speaks
// last; when the author comes back, it waits again.
func TestWaitingComments(t *testing.T) {
	s, _, _ := codeUniverse(t)
	ctx := context.Background()
	c, _ := s.AddComment(ctx, "3", NewComment{Repo: "api", Path: "auth.go", Start: 3, Text: "check the expiry", By: "user"})
	_, _ = s.AddComment(ctx, "3", NewComment{Repo: "api", Path: "auth.go", Text: "settled", By: "user"})
	_, _ = s.ResolveComment(ctx, "3", "c2", "user", true)
	waiting := func() int {
		w, err := s.WaitingComments("3")
		if err != nil {
			t.Fatal(err)
		}
		return len(w)
	}
	if waiting() != 1 {
		t.Fatalf("a new comment waits, a resolved one does not: %d", waiting())
	}
	_, _ = s.ReplyComment(ctx, "3", c.ID, "which expiry?", "claude", nil)
	if waiting() != 0 {
		t.Errorf("answered: still waiting")
	}
	_, _ = s.ReplyComment(ctx, "3", c.ID, "the token's", "user", nil)
	w, _ := s.WaitingComments("3")
	if len(w) != 1 {
		t.Fatalf("asked again: %d waiting", len(w))
	}
	msg := CommentsPrompt("3", w)
	for _, want := range []string{"c1 on api/auth.go:3", "| func Verify() {}", "the token's", "comments reply 3 <id>"} {
		if !strings.Contains(msg, want) {
			t.Errorf("prompt lacks %q:\n%s", want, msg)
		}
	}
}

func TestValidBridge(t *testing.T) {
	for _, ok := range []string{"", "multiversectl-herdr", "/usr/local/bin/multiversectl-herdr"} {
		if err := ValidBridge(ok); err != nil {
			t.Errorf("%q: %v", ok, err)
		}
	}
	for _, bad := range []string{"sh", "/bin/rm", "multiversectl-server", "multiversectl-", "multiversectl-x; rm -rf /", "herdr"} {
		if ValidBridge(bad) == nil {
			t.Errorf("%q was taken", bad)
		}
	}
}

// A suggestion in a comment is explained to the agent, and only then.
func TestCommentsPromptExplainsASuggestion(t *testing.T) {
	plain := domain.Comment{ID: "c1", Repo: "api", Path: "a.go", Start: 3, End: 3, Text: "why?"}
	sugg := domain.Comment{ID: "c2", Repo: "api", Path: "a.go", Start: 3, End: 3, Quote: "x := 1", Text: "```suggestion\nx := 2\n```"}
	if strings.Contains(CommentsPrompt("3", []domain.Comment{plain}), "suggestion block") {
		t.Error("explained a suggestion nobody made")
	}
	if msg := CommentsPrompt("3", []domain.Comment{plain, sugg}); !strings.Contains(msg, "suggestion block is the text proposed") || !strings.Contains(msg, "x := 2") {
		t.Errorf("prompt:\n%s", msg)
	}
}

// bindingStore keeps bindings in memory beside a test store.
type bindingStore struct {
	*commentStore
	b map[string][]Binding
}

func (s *bindingStore) Bindings(id string) ([]Binding, error) { return s.b[id], nil }
func (s *bindingStore) SaveBinding(id string, b Binding) error {
	s.b[id] = append(s.b[id], b)
	return nil
}
func (s *bindingStore) DeleteBinding(id, agent string) error {
	s.b[id] = slices.DeleteFunc(s.b[id], func(b Binding) bool { return b.Agent == agent })
	return nil
}

// An agent that binds itself is the universe's for certain, listed first and
// wherever it runs; the page can read its screen, and no other agent's.
func TestABoundAgentIsTheUniversesWhereverItRuns(t *testing.T) {
	s, cs, dir := codeUniverse(t)
	store := &bindingStore{commentStore: cs, b: map[string][]Binding{"elsewhere": {{Agent: "far"}}}}
	s.Store = store
	b := &fakeBridge{self: "far", agents: []Agent{
		{ID: "in", Tool: "claude", Dir: dir},
		{ID: "far", Tool: "codex", Dir: "/somewhere/else"},
		{ID: "out", Tool: "codex", Dir: "/out"},
	}}
	s.Agents = b
	ctx := context.Background()
	a, err := s.BindAgent(ctx, "3", " tax column ")
	if err != nil {
		t.Fatal(err)
	}
	if a.ID != "far" || a.Bound == nil || a.Bound.As != "tax column" {
		t.Fatalf("bound %+v", a)
	}
	got, err := s.UniverseAgents(ctx, "3")
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 2 || got[0].ID != "far" || got[0].Bound == nil || got[1].ID != "in" || got[1].Bound != nil {
		t.Fatalf("agents of universe 3: %+v", got)
	}
	if sc, err := s.AgentScreen(ctx, "3", "far", 0); err != nil || sc.Text != "screen of far" || sc.From != "terminal" {
		t.Errorf("screen: %+v %v", sc, err)
	}
	if _, err := s.AgentScreen(ctx, "3", "out", 0); !errors.Is(err, domain.ErrNotFound) {
		t.Errorf("the screen of an agent elsewhere: %v", err)
	}
	if err := s.UnbindAgent(ctx); err != nil || len(store.b["3"]) != 0 {
		t.Errorf("unbind: %v %v", store.b, err)
	}
	b.self = "nobody"
	if _, err := s.BindAgent(ctx, "3", ""); err == nil {
		t.Error("bound an agent the bridge could not name")
	}
}

// fakeSessions is the direct source: Claude Code and Codex sessions.
type fakeSessions struct {
	agents []Agent
	self   Agent
	sent   []string
}

func (f *fakeSessions) Agents(context.Context) ([]Agent, error) { return f.agents, nil }
func (f *fakeSessions) Self(context.Context) (Agent, bool)      { return f.self, f.self.ID != "" }
func (f *fakeSessions) Conversation(_ context.Context, id string, _ int) ([]Turn, error) {
	return []Turn{{Role: "user", Text: "transcript of " + id}, {Role: "user", Text: MessagesPrompt([]Message{{Text: "hi"}})}}, nil
}
func (f *fakeSessions) Prompt(_ context.Context, id, text string) error {
	if !strings.HasPrefix(id, "codex:") {
		return errors.New("not promptable")
	}
	f.sent = append(f.sent, id+": "+text)
	return nil
}

// inboxStore keeps messages in memory beside the bindings.
type inboxStore struct {
	*bindingStore
	msgs map[string][]Message
}

func (s *inboxStore) QueueMessage(id string, m Message) error {
	if m.ID == "" {
		m.ID = fmt.Sprint(len(s.msgs[id+"/"+m.Agent]) + 1)
	}
	s.msgs[id+"/"+m.Agent] = append(s.msgs[id+"/"+m.Agent], m)
	return nil
}
func (s *inboxStore) Messages(id, agent string) ([]Message, error) {
	return s.msgs[id+"/"+agent], nil
}
func (s *inboxStore) DropMessage(id, agent, msg string) error {
	k := id + "/" + agent
	s.msgs[k] = slices.DeleteFunc(s.msgs[k], func(m Message) bool { return m.ID == msg })
	return nil
}
func (s *inboxStore) TakeMessages(id, agent string) ([]Message, error) {
	m := s.msgs[id+"/"+agent]
	delete(s.msgs, id+"/"+agent)
	return m, nil
}

// Without a terminal manager the agents are found from their tools' own
// sessions: their conversation is read from the transcript, Codex takes a
// message at once, and Claude Code's waits for its stop hook. With one, the
// pane holding the same session is the same agent, and messages go through it.
func TestAgentsDirectlyAndThroughTheBridge(t *testing.T) {
	s, cs, dir := codeUniverse(t)
	store := &inboxStore{bindingStore: &bindingStore{commentStore: cs, b: map[string][]Binding{}}, msgs: map[string][]Message{}}
	s.Store = store
	direct := &fakeSessions{agents: []Agent{
		{ID: "claude:s1", Session: "s1", Tool: "claude", Dir: dir, State: "idle"},
		{ID: "codex:t1", Session: "t1", Tool: "codex", Dir: dir, Promptable: true},
		{ID: "claude:far", Session: "far", Tool: "claude", Dir: "/elsewhere"},
	}}
	s.Sessions = direct
	ctx := context.Background()

	got, err := s.UniverseAgents(ctx, "3")
	if err != nil || len(got) != 2 || got[0].ID != "claude:s1" || got[0].Via[0] != "direct" {
		t.Fatalf("direct agents: %+v %v", got, err)
	}
	if sc, err := s.AgentScreen(ctx, "3", "claude:s1", 0); err != nil || sc.From != "conversation" || len(sc.Turns) != 2 || sc.Turns[0].Text != "transcript of claude:s1" || sc.Turns[0].Web || !sc.Turns[1].Web {
		t.Errorf("read: %+v %v", sc, err)
	}
	if q, err := s.PromptAgent(ctx, "3", "codex:t1", "go on"); err != nil || q || len(direct.sent) != 1 {
		t.Errorf("codex: queued=%v %v %v", q, direct.sent, err)
	}
	if q, err := s.PromptAgent(ctx, "3", "claude:s1", "look at c1"); err != nil || !q {
		t.Errorf("claude without a bridge: queued=%v %v", q, err)
	}
	if ms, err := s.TakeMessages("claude:s1"); err != nil || len(ms) != 1 || ms[0].Text != "look at c1" {
		t.Errorf("taken: %+v %v", ms, err)
	}
	if ms, _ := s.TakeMessages("claude:s1"); len(ms) != 0 {
		t.Errorf("taken twice: %+v", ms)
	}
	if !strings.Contains(MessagesPrompt([]Message{{Text: "look at c1"}}), "look at c1") {
		t.Error("the message is not in what the agent is told")
	}

	b := &fakeBridge{agents: []Agent{
		{ID: "w1:p1", Tool: "Claude Code", Dir: dir, State: "working", Session: "s1", Focused: true},
		{ID: "w1:p2", Tool: "opencode", Dir: dir},
	}}
	s.Agents = b
	got, err = s.UniverseAgents(ctx, "3")
	if err != nil || len(got) != 3 {
		t.Fatalf("both: %+v %v", got, err)
	}
	if a := got[0]; a.ID != "claude:s1" || a.Pane != "w1:p1" || a.State != "working" || !a.Focused || len(a.Via) != 2 {
		t.Errorf("one agent seen by both: %+v", a)
	}
	if a := got[2]; a.ID != "w1:p2" || a.Pane != "w1:p2" || a.Via[0] != "bridge" {
		t.Errorf("seen by the bridge only: %+v", a)
	}
	// Working, it gets nothing mid-turn: messages wait, and go together.
	for _, text := range []string{"first", "second", "third"} {
		if q, err := s.PromptAgent(ctx, "3", "claude:s1", text); err != nil || !q || len(b.sent) != 0 {
			t.Fatalf("a working agent: queued=%v %v %v", q, b.sent, err)
		}
	}
	if queued, _ := s.QueuedFor("3", "claude:s1"); len(queued["claude:s1"]) != 3 || queued["claude:s1"][1].Text != "second" {
		t.Fatalf("queued: %+v", queued)
	}
	if err := s.UnqueueMessage("3", "claude:s1", "2"); err != nil {
		t.Fatal(err)
	}
	if n, err := s.FlushMessages(ctx, "3", "claude:s1"); err != nil || n != 2 || len(b.sent) != 1 ||
		!strings.Contains(b.sent[0], "2 messages") || !strings.Contains(b.sent[0], "\n- first\n- third") {
		t.Errorf("flushed: %d %v %v", n, b.sent, err)
	}
	// Queued while it works, it is handed over when it stops, page or not.
	if q, _ := s.PromptAgent(ctx, "3", "claude:s1", "fourth"); !q {
		t.Fatal("not queued while working")
	}
	b.agents[0].State = "idle"
	if still, err := s.FlushIdle(ctx, "3", []string{"claude:s1", "codex:t1"}); err != nil || len(still) != 0 || len(b.sent) != 2 || !strings.HasSuffix(b.sent[1], "fourth") {
		t.Errorf("delivered when free: %v %v", b.sent, err)
	}
	if q, err := s.PromptAgent(ctx, "3", "claude:s1", "now"); err != nil || q || len(b.sent) != 3 || b.sent[2] != "w1:p1: now" {
		t.Errorf("through the pane, idle: queued=%v %v %v", q, b.sent, err)
	}
	if sc, _ := s.AgentScreen(ctx, "3", "w1:p2", 0); sc.Text != "screen of w1:p2" || sc.From != "terminal" {
		t.Errorf("a bridge-only agent's screen: %+v", sc)
	}

	// The environment names the agent before the bridge does.
	direct.self = direct.agents[0]
	if a, err := s.BindAgent(ctx, "3", "tax"); err != nil || a.ID != "claude:s1" {
		t.Errorf("bound %+v %v", a, err)
	}
}
