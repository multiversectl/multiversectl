package app

import (
	"context"
	"errors"
	"path/filepath"
	"strings"
	"testing"

	"github.com/multiversectl/multiversectl/internal/domain"
)

type fakeBridge struct {
	agents []Agent
	sent   []string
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
	if err := s.PromptAgent(context.Background(), "3", "out", "hello"); !errors.Is(err, domain.ErrNotFound) {
		t.Errorf("an agent elsewhere: %v", err)
	}
	if err := s.PromptAgent(context.Background(), "3", "in", "  "); !errors.Is(err, domain.ErrInvalid) {
		t.Errorf("an empty message: %v", err)
	}
	if err := s.PromptAgent(context.Background(), "3", "in", "hello"); err != nil || len(b.sent) != 1 || b.sent[0] != "in: hello" {
		t.Errorf("sent %v, %v", b.sent, err)
	}
	if s.UniverseAt(dir) != "3" || s.UniverseAt(filepath.Join(dir, "deep")) != "3" || s.UniverseAt(s.Multiverse) != "" {
		t.Errorf("UniverseAt: %q %q", s.UniverseAt(dir), s.UniverseAt(s.Multiverse))
	}
	s.Agents = nil
	if _, err := s.UniverseAgents(context.Background(), "3"); !errors.Is(err, ErrNoBridge) {
		t.Errorf("without a bridge: %v", err)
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
