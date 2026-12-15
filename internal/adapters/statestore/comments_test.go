package statestore

import (
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/multiversectl/multiversectl/internal/app"
	"github.com/multiversectl/multiversectl/internal/domain"
)

// Comments are kept as notes are: a file each, read back in id order, an id
// never taken twice, and gone with the universe.
func TestCommentsAreADirectoryOfFiles(t *testing.T) {
	root := t.TempDir()
	s := saved(t, root, "3")
	if cs, err := s.Comments("3"); err != nil || cs != nil {
		t.Fatalf("none yet is no error: %v %v", cs, err)
	}
	at := time.Date(2026, 10, 30, 18, 50, 0, 0, time.UTC)
	for _, c := range []domain.Comment{{ID: "c10", At: at, Repo: "api", Path: "a.go", Text: "ten"}, {ID: "c2", At: at, Repo: "api", Path: "a.go", Start: 4, End: 6, Text: "two"}} {
		if err := s.CreateComment("3", c); err != nil {
			t.Fatal(err)
		}
	}
	if err := s.CreateComment("3", domain.Comment{ID: "c2", Text: "again"}); !errors.Is(err, domain.ErrExists) {
		t.Fatalf("an id taken twice: %v", err)
	}
	c := domain.Comment{ID: "c2", At: at, Repo: "api", Path: "a.go", Text: "two", Resolved: true, Replies: []domain.Reply{{At: at, By: "claude", Text: "done"}}}
	if err := s.SaveComment("3", c); err != nil {
		t.Fatal(err)
	}
	cs, err := s.Comments("3")
	if err != nil || len(cs) != 2 || cs[0].ID != "c2" || !cs[0].Resolved || cs[0].Replies[0].By != "claude" || cs[1].ID != "c10" {
		t.Fatalf("read back %+v %v", cs, err)
	}
	if err := s.Delete("3"); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(root, "universes", "3", ownDir, commentsDir)); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("the comments outlived their universe: %v", err)
	}
}

// An agent's binding is a file of its own, its id made safe for a file name.
func TestBindingsAreKeptPerAgent(t *testing.T) {
	s := saved(t, t.TempDir(), "3")
	if bs, err := s.Bindings("3"); err != nil || bs != nil {
		t.Fatalf("none yet is no error: %v %v", bs, err)
	}
	at := time.Date(2026, 12, 15, 9, 0, 0, 0, time.UTC)
	for _, b := range []app.Binding{{Agent: "w1:p1", Tool: "claude", As: "tax", At: at}, {Agent: "w1_p1", At: at.Add(time.Minute)}} {
		if err := s.SaveBinding("3", b); err != nil {
			t.Fatal(err)
		}
	}
	if err := s.SaveBinding("3", app.Binding{Agent: "w1:p1", Tool: "claude", As: "tax again", At: at}); err != nil {
		t.Fatal(err)
	}
	bs, err := s.Bindings("3")
	if err != nil || len(bs) != 2 || bs[0].Agent != "w1:p1" || bs[0].As != "tax again" || bs[1].Agent != "w1_p1" {
		t.Fatalf("read back %+v %v", bs, err)
	}
	if err := s.DeleteBinding("3", "w1:p1"); err != nil {
		t.Fatal(err)
	}
	if err := s.DeleteBinding("3", "never"); err != nil {
		t.Errorf("deleting none: %v", err)
	}
	if bs, _ := s.Bindings("3"); len(bs) != 1 || bs[0].Agent != "w1_p1" {
		t.Errorf("after delete: %+v", bs)
	}
}

// A message waits in the universe, in the order sent, until it is taken once.
func TestMessagesWaitUntilTaken(t *testing.T) {
	s := saved(t, t.TempDir(), "3")
	at := time.Date(2026, 12, 16, 9, 0, 0, 0, time.UTC)
	for i, text := range []string{"first", "second"} {
		if err := s.QueueMessage("3", app.Message{Agent: "claude:s1", Text: text, At: at.Add(time.Duration(i) * time.Second)}); err != nil {
			t.Fatal(err)
		}
	}
	if err := s.QueueMessage("3", app.Message{Agent: "codex:t1", Text: "other", At: at}); err != nil {
		t.Fatal(err)
	}
	ms, err := s.TakeMessages("3", "claude:s1")
	if err != nil || len(ms) != 2 || ms[0].Text != "first" || ms[1].Text != "second" {
		t.Fatalf("taken %+v %v", ms, err)
	}
	if ms, _ := s.TakeMessages("3", "claude:s1"); len(ms) != 0 {
		t.Errorf("taken twice: %+v", ms)
	}
	if ms, _ := s.TakeMessages("3", "codex:t1"); len(ms) != 1 {
		t.Errorf("another agent's: %+v", ms)
	}
}
