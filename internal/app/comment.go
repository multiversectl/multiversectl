package app

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/multiversectl/multiversectl/internal/domain"
)

// Comments on the code
//
// A person reading a universe's change in the web view leaves a comment on some
// lines of a file, or on the file; the agent working in the universe reads the
// open ones with `universe comments`, does the work, replies to say what it did
// and resolves them. They are kept like the journal: a file each, beside the
// checkouts, gone with the universe.

// CommentFilter narrows what Comments returns. Zero values mean everything.
type CommentFilter struct {
	Repo string
	Path string
	// Open leaves out the resolved ones.
	Open bool
}

// NewComment is what a comment is made of; the id, the time and the quote of
// the lines are filled in here.
type NewComment struct {
	Repo, Path string
	Start, End int
	Side       string
	Text, By   string
	// Quote is the text of the lines, when the caller has it at hand (the web
	// view does: it shows them). Left empty it is read from the file.
	Quote string
}

// Comments is what has been said about a universe's code, oldest first.
func (s *Service) Comments(name string, f CommentFilter) ([]domain.Comment, error) {
	st, err := s.Resolve(name)
	if err != nil {
		return nil, err
	}
	all, err := s.Store.Comments(st.ID)
	if err != nil {
		return nil, err
	}
	out := []domain.Comment{}
	for _, c := range domain.LiveComments(all) {
		if (f.Repo != "" && c.Repo != f.Repo) || (f.Path != "" && c.Path != f.Path) || (f.Open && c.Resolved) {
			continue
		}
		out = append(out, c)
	}
	return out, nil
}

// AddComment leaves a comment on a file of one of the universe's repositories,
// or, with neither repository nor path, a task: something for the agent to do
// that no line of the code is about.
// Like a note it takes no lock: the id is the only thing two writers contend
// for, and the store refuses to hand one out twice.
func (s *Service) AddComment(ctx context.Context, name string, in NewComment) (domain.Comment, error) {
	text, err := noteWords(in.Text)
	if err != nil {
		return domain.Comment{}, err
	}
	st, err := s.Resolve(name)
	if err != nil {
		return domain.Comment{}, err
	}
	if strings.TrimSpace(in.Repo) == "" && strings.TrimSpace(in.Path) == "" {
		if in.Start != 0 || in.End != 0 || in.Side != "" {
			return domain.Comment{}, domain.Invalid("lines belong to a file: name its repository and path")
		}
		return s.createComment(st, domain.Comment{By: strings.TrimSpace(in.By), Text: text})
	}
	dir := s.checkoutDir(st, in.Repo)
	if dir == "" {
		return domain.Comment{}, fmt.Errorf("repository %s is not checked out in universe %s: %w", in.Repo, st.Name, domain.ErrNotFound)
	}
	path := strings.TrimPrefix(strings.TrimSpace(in.Path), "./")
	if _, ok := safeJoin(dir, path); !ok || path == "" {
		return domain.Comment{}, domain.Invalid("%q is not a file of %s", in.Path, in.Repo)
	}
	side := in.Side
	switch side {
	case "", domain.SideNew:
		side = ""
	case domain.SideOld:
	default:
		return domain.Comment{}, domain.Invalid("side is %s or %s", domain.SideNew, domain.SideOld)
	}
	if in.Start < 0 || (in.Start == 0 && in.End != 0) || (in.End != 0 && in.End < in.Start) {
		return domain.Comment{}, domain.Invalid("lines are counted from 1")
	}
	end := max(in.End, in.Start)
	quote := in.Quote
	if quote == "" && in.Start > 0 && side == "" {
		quote = s.quoteLines(ctx, st.Name, in.Repo, path, in.Start, end)
	}
	if len(quote) > domain.CommentQuoteLimit {
		cut := domain.CommentQuoteLimit
		for cut > 0 && !utf8.RuneStart(quote[cut]) {
			cut--
		}
		quote = quote[:cut]
	}
	made := domain.Comment{By: strings.TrimSpace(in.By), Repo: in.Repo, Path: path, Start: in.Start, End: end, Side: side, Quote: quote, Text: text}
	if in.Start == 0 {
		made.End = 0
	}
	return s.createComment(st, made)
}

// createComment stores a comment under the next free id.
func (s *Service) createComment(st domain.UniverseState, made domain.Comment) (domain.Comment, error) {
	all, err := s.Store.Comments(st.ID)
	if err != nil {
		return domain.Comment{}, err
	}
	next := domain.HighestCommentNumber(all) + 1
	for try := 0; try < noteTries; try++ {
		made.ID, made.At = domain.CommentID(next+try), time.Now().UTC()
		switch err := s.Store.CreateComment(st.ID, made); {
		case err == nil:
			return made, nil
		case errors.Is(err, domain.ErrExists):
		default:
			return domain.Comment{}, err
		}
	}
	return domain.Comment{}, fmt.Errorf("universe %s: no id free for a comment after %d tries", st.Name, noteTries)
}

// quoteLines is the text of some lines of a file as it is now, or nothing when
// it cannot be read: a quote is a help, not a condition.
func (s *Service) quoteLines(ctx context.Context, name, repo, path string, start, end int) string {
	fc, err := s.UniverseFile(ctx, name, repo, path, MaxFileBytes)
	if err != nil || fc.Binary {
		return ""
	}
	lines := strings.Split(fc.Text, "\n")
	if start > len(lines) {
		return ""
	}
	return strings.Join(lines[start-1:min(end, len(lines))], "\n")
}

// ReplyComment adds an answer under a comment; resolve, when set, also settles
// it (true) or opens it again (false) in the same write, so an agent can say
// what it did and close the comment at once.
func (s *Service) ReplyComment(ctx context.Context, name, id, text, by string, resolve *bool) (domain.Comment, error) {
	text, err := noteWords(text)
	if err != nil {
		return domain.Comment{}, err
	}
	return s.changeComment(ctx, name, id, func(c domain.Comment) domain.Comment {
		now := time.Now().UTC()
		c.Replies = append(c.Replies, domain.Reply{At: now, By: strings.TrimSpace(by), Text: text})
		if resolve != nil {
			c = settle(c, *resolve, by, now)
		}
		return c
	})
}

// ResolveComment marks a comment dealt with, or with resolved false opens it again.
func (s *Service) ResolveComment(ctx context.Context, name, id, by string, resolved bool) (domain.Comment, error) {
	return s.changeComment(ctx, name, id, func(c domain.Comment) domain.Comment {
		return settle(c, resolved, by, time.Now().UTC())
	})
}

func settle(c domain.Comment, resolved bool, by string, at time.Time) domain.Comment {
	c.Resolved = resolved
	if resolved {
		c.ResolvedAt, c.ResolvedBy = &at, strings.TrimSpace(by)
	} else {
		c.ResolvedAt, c.ResolvedBy = nil, ""
	}
	return c
}

// RemoveComment takes a comment out; its id stays spent.
func (s *Service) RemoveComment(ctx context.Context, name, id string) (domain.Comment, error) {
	var removed domain.Comment
	_, err := s.changeComment(ctx, name, id, func(c domain.Comment) domain.Comment {
		removed = c
		return domain.Comment{ID: c.ID, At: c.At, Removed: true}
	})
	return removed, err
}

// changeComment rewrites one comment under a lock of the comments' own, not
// the universe's: `up` holds that one for as long as it builds, and an agent
// replying to a comment meanwhile should not be told the universe is busy.
// The lock only keeps two replies to one comment from losing one of them.
func (s *Service) changeComment(ctx context.Context, name, id string, change func(domain.Comment) domain.Comment) (domain.Comment, error) {
	st, err := s.Resolve(name)
	if err != nil {
		return domain.Comment{}, err
	}
	unlock, err := s.lock(ctx, "comments-"+st.ID, "the comments of universe "+st.Name)
	if err != nil {
		return domain.Comment{}, err
	}
	defer unlock()
	all, err := s.Store.Comments(st.ID)
	if err != nil {
		return domain.Comment{}, err
	}
	at, ok := domain.FindComment(all, id)
	if !ok {
		return domain.Comment{}, fmt.Errorf("universe %s has no comment %s: %w", st.Name, id, domain.ErrNotFound)
	}
	changed := change(all[at])
	return changed, s.Store.SaveComment(st.ID, changed)
}

// checkoutDir is where a repository is checked out in a universe, or "".
func (s *Service) checkoutDir(st domain.UniverseState, repo string) string {
	for _, c := range s.checkouts(st) {
		if c.Repo == repo {
			return c.Path
		}
	}
	return ""
}

// CheckoutDir is the folder a repository is checked out in, in a universe.
func (s *Service) CheckoutDir(name, repo string) (string, error) {
	st, err := s.Resolve(name)
	if err != nil {
		return "", err
	}
	if dir := s.checkoutDir(st, repo); dir != "" {
		return dir, nil
	}
	return "", fmt.Errorf("repository %s is not checked out in universe %s: %w", repo, st.Name, domain.ErrNotFound)
}
