package app

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/multiversectl/multiversectl/internal/adapters/fsx"
	"github.com/multiversectl/multiversectl/internal/domain"
)

// commentStore keeps comments the way the real store does: one at a time, under
// an id no second one can take.
type commentStore struct {
	journalStore
	comments []domain.Comment
}

func (c *commentStore) Comments(string) ([]domain.Comment, error) { return c.comments, nil }
func (c *commentStore) CreateComment(_ string, n domain.Comment) error {
	for _, had := range c.comments {
		if had.ID == n.ID {
			return domain.ErrExists
		}
	}
	c.comments = append(c.comments, n)
	return nil
}
func (c *commentStore) SaveComment(_ string, n domain.Comment) error {
	for i, had := range c.comments {
		if had.ID == n.ID {
			c.comments[i] = n
			return nil
		}
	}
	return domain.ErrNotFound
}

// A universe with one repository, api, checked out on disk with one file.
func codeUniverse(t *testing.T) (*Service, *commentStore, string) {
	t.Helper()
	root := t.TempDir()
	store := &commentStore{journalStore: journalStore{state: domain.UniverseState{Name: "3", ID: "3", Slug: "u3", Branches: map[string]string{"api": "fix/login"}}}}
	s := &Service{Deps: Deps{Store: store, Files: fsx.New()}, Multiverse: root}
	dir := s.checkoutDir(store.state, "api")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "auth.go"), []byte("package api\n\nfunc Verify() {}\n"), 0o640); err != nil {
		t.Fatal(err)
	}
	return s, store, dir
}

// The user comments on some lines in the page; the agent reads the open ones,
// answers and resolves in one go, and a resolved comment drops out of the list
// an agent works from but is still there for whoever asks for all of them.
func TestACommentIsAnsweredAndResolved(t *testing.T) {
	s, _, _ := codeUniverse(t)
	ctx := context.Background()
	c, err := s.AddComment(ctx, "3", NewComment{Repo: "api", Path: "./auth.go", Start: 3, Text: " check the expiry ", By: "me"})
	if err != nil {
		t.Fatal(err)
	}
	if c.ID != "c1" || c.Path != "auth.go" || c.End != 3 || c.Text != "check the expiry" || c.Quote != "func Verify() {}" {
		t.Fatalf("made %+v", c)
	}
	if _, err := s.AddComment(ctx, "3", NewComment{Repo: "api", Path: "auth.go", Text: "and the whole file"}); err != nil {
		t.Fatal(err)
	}
	yes := true
	got, err := s.ReplyComment(ctx, "3", "1", "done in Verify", "claude", &yes)
	if err != nil || !got.Resolved || got.ResolvedBy != "claude" || len(got.Replies) != 1 || got.Replies[0].By != "claude" {
		t.Fatalf("reply: %+v %v", got, err)
	}
	open, _ := s.Comments("3", CommentFilter{Open: true})
	if len(open) != 1 || open[0].ID != "c2" || open[0].Start != 0 || open[0].End != 0 {
		t.Fatalf("open comments: %+v", open)
	}
	all, _ := s.Comments("3", CommentFilter{})
	if len(all) != 2 {
		t.Fatalf("all comments: %+v", all)
	}
	if got, err := s.ResolveComment(ctx, "3", "c1", "", false); err != nil || got.Resolved || got.ResolvedAt != nil {
		t.Fatalf("reopen: %+v %v", got, err)
	}
	if _, err := s.RemoveComment(ctx, "3", "c2"); err != nil {
		t.Fatal(err)
	}
	if c, _ := s.AddComment(ctx, "3", NewComment{Repo: "api", Path: "auth.go", Text: "again"}); c.ID != "c3" {
		t.Errorf("a removed comment's id was given out again: %s", c.ID)
	}
}

func TestACommentNeedsARepositoryOfTheUniverseAndAFileInIt(t *testing.T) {
	s, _, _ := codeUniverse(t)
	ctx := context.Background()
	for _, in := range []NewComment{
		{Repo: "web", Path: "a.go", Text: "x"},
		{Repo: "api", Path: "../../secret", Text: "x"},
		{Repo: "api", Path: "auth.go", Text: "  "},
		{Repo: "api", Path: "auth.go", Start: 4, End: 2, Text: "x"},
		{Repo: "api", Path: "auth.go", Side: "left", Text: "x"},
		{Start: 3, Text: "lines, but of no file"},
		{Repo: "api", Text: "a repository, but no file"},
	} {
		if _, err := s.AddComment(ctx, "3", in); err == nil {
			t.Errorf("%+v was taken", in)
		}
	}
}

// A comment on no file is a task for the universe: the agent is told it as such.
func TestAGeneralCommentIsAboutTheUniverse(t *testing.T) {
	s, _, _ := codeUniverse(t)
	c, err := s.AddComment(context.Background(), "3", NewComment{Text: "write the release notes", By: "user"})
	if err != nil || !c.General() || c.Place() != "the universe" {
		t.Fatalf("general: %+v %v", c, err)
	}
	if p := CommentsPrompt("3", []domain.Comment{c}); !strings.Contains(p, c.ID+" on the universe:\n  write the release notes") {
		t.Errorf("prompt: %s", p)
	}
}

// The editor in the page saves only over the version it opened: an agent that
// wrote the file meanwhile is not undone.
func TestSavingAFileIsRefusedWhenItChangedSinceItWasOpened(t *testing.T) {
	s, _, dir := codeUniverse(t)
	ctx := context.Background()
	opened, err := s.UniverseFile(ctx, "3", "api", "auth.go", MaxFileBytes)
	if err != nil || opened.SHA256 == "" {
		t.Fatalf("read: %+v %v", opened, err)
	}
	saved, err := s.WriteUniverseFile(ctx, "3", "api", "auth.go", "package api\n", opened.SHA256)
	if err != nil || saved.Text != "package api\n" || saved.SHA256 == opened.SHA256 {
		t.Fatalf("save: %+v %v", saved, err)
	}
	if fi, _ := os.Stat(filepath.Join(dir, "auth.go")); fi.Mode().Perm() != 0o640 {
		t.Errorf("the file's mode changed to %v", fi.Mode().Perm())
	}
	cur, err := s.WriteUniverseFile(ctx, "3", "api", "auth.go", "lost\n", opened.SHA256)
	if !errors.Is(err, ErrFileChanged) || cur.Text != "package api\n" {
		t.Fatalf("a stale save: %+v %v", cur, err)
	}
}

func TestTheEditorWritesNothingOutsideTheCheckout(t *testing.T) {
	s, _, dir := codeUniverse(t)
	ctx := context.Background()
	outside := filepath.Join(t.TempDir(), "secret")
	if err := os.WriteFile(outside, []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outside, filepath.Join(dir, "link")); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(dir, ".git"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, ".git", "config"), []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	for _, f := range []string{"link", "../../escape", ".git/config", "missing.go", "."} {
		if _, err := s.WriteUniverseFile(ctx, "3", "api", f, "y", "any"); err == nil || errors.Is(err, ErrFileChanged) {
			t.Errorf("%s: %v", f, err)
		}
	}
	if b, _ := os.ReadFile(outside); string(b) != "x" {
		t.Error("the link was written through")
	}
}

func TestWhereReadsAPathAndItsLines(t *testing.T) {
	for in, want := range map[string]string{"a.go": "a.go", "a.go:12": "a.go:12", "dir/a.go:3-9": "dir/a.go:3-9", "c:/x": "c:/x"} {
		p, a, b, err := domain.ParseWhere(in)
		if err != nil {
			t.Fatalf("%s: %v", in, err)
		}
		if got := (domain.Comment{Path: p, Start: a, End: b}).Where(); got != want {
			t.Errorf("%s read as %s", in, got)
		}
	}
	if _, _, _, err := domain.ParseWhere("a.go:9-3"); err == nil || !strings.Contains(err.Error(), "first to a last") {
		t.Errorf("a backwards range: %v", err)
	}
}
