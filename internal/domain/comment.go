package domain

import (
	"strconv"
	"strings"
	"time"
)

// A Comment is a remark left on a repository's code in a universe: on some
// lines of a file, or on the file as a whole. It is how a person reading a
// change in the web view asks the agent working in the universe for something,
// and how the agent answers: it replies, and resolves the comment once it is
// dealt with. The journal (see Note) is the universe's account; comments are
// about one place in the code each.
type Comment struct {
	ID   string    `json:"id"`
	At   time.Time `json:"at"`
	By   string    `json:"by,omitempty"`
	Repo string    `json:"repo"`
	// Path is the file, relative to the repository's checkout.
	Path string `json:"path"`
	// Start and End are the lines, counted from 1, on the side the comment was
	// made: none means the file as a whole.
	Start int `json:"start,omitempty"`
	End   int `json:"end,omitempty"`
	// Side says which text the lines count in: "new" is the file as it is now,
	// "old" the file before the change, for a comment on lines it removed.
	Side string `json:"side,omitempty"`
	// Quote is the text of the lines when the comment was made. Lines move as
	// the file is edited, and the comment should still say what it was about.
	Quote string `json:"quote,omitempty"`
	Text  string `json:"text"`
	// Replies are the conversation under it, oldest first.
	Replies    []Reply    `json:"replies,omitempty"`
	Resolved   bool       `json:"resolved,omitempty"`
	ResolvedAt *time.Time `json:"resolvedAt,omitempty"`
	ResolvedBy string     `json:"resolvedBy,omitempty"`
	// Removed is a tombstone, as for a note: the id stays spent.
	Removed bool `json:"removed,omitempty"`
}

// A Reply is one answer under a comment.
type Reply struct {
	At   time.Time `json:"at"`
	By   string    `json:"by,omitempty"`
	Text string    `json:"text"`
}

// Comment sides.
const (
	SideNew = "new"
	SideOld = "old"
)

// CommentQuoteLimit bounds the text kept from the lines commented on: enough to
// recognise them, not a copy of the file.
const CommentQuoteLimit = 4 << 10

// commentPrefix sets comments apart from notes in anything that quotes them.
const commentPrefix = "c"

// CommentID is the id of the nth comment a universe has been given.
func CommentID(number int) string { return commentPrefix + strconv.Itoa(number) }

// CommentNumber is which comment an id denotes, or 0 when it is in another shape.
func CommentNumber(id string) int {
	number, err := strconv.Atoi(strings.TrimPrefix(strings.TrimSpace(id), commentPrefix))
	if err != nil {
		return 0
	}
	return number
}

// HighestCommentNumber is the largest id given out, removed ones included.
func HighestCommentNumber(cs []Comment) int {
	highest := 0
	for _, c := range cs {
		if n := CommentNumber(c.ID); n > highest {
			highest = n
		}
	}
	return highest
}

// LiveComments are the comments not removed, in order.
func LiveComments(cs []Comment) []Comment {
	out := make([]Comment, 0, len(cs))
	for _, c := range cs {
		if !c.Removed {
			out = append(out, c)
		}
	}
	return out
}

// FindComment is where the live comment with that id is; the prefix is optional.
func FindComment(cs []Comment, id string) (int, bool) {
	id = strings.TrimPrefix(strings.TrimSpace(id), commentPrefix)
	for i, c := range cs {
		if !c.Removed && strings.TrimPrefix(c.ID, commentPrefix) == id {
			return i, true
		}
	}
	return 0, false
}

// Where is how a comment names its place: path, path:12 or path:12-18, with
// "(before the change)" for lines that only the old text has.
func (c Comment) Where() string {
	if c.Task() {
		return "a task"
	}
	w := c.Path
	switch {
	case c.Start > 0 && c.End > c.Start:
		w += ":" + strconv.Itoa(c.Start) + "-" + strconv.Itoa(c.End)
	case c.Start > 0:
		w += ":" + strconv.Itoa(c.Start)
	}
	if c.Side == SideOld {
		w += " (before the change)"
	}
	return w
}

// Place is where the comment is: the repository and Where, or a task.
func (c Comment) Place() string {
	if c.Task() {
		return "a task"
	}
	return c.Repo + "/" + c.Where()
}

// Task says the comment is about no file: something for the agent to do, a
// prompt left where the work is reviewed. It is answered and resolved like any
// other. (What the person must know about the universe is a note, the other way.)
func (c Comment) Task() bool { return c.Repo == "" && c.Path == "" }

// ParseWhere reads "path", "path:12" or "path:12-18" as a comment's place.
func ParseWhere(s string) (path string, start, end int, err error) {
	s = strings.TrimSpace(s)
	path = s
	if i := strings.LastIndex(s, ":"); i > 0 {
		lines := s[i+1:]
		a, b, ranged := strings.Cut(lines, "-")
		if n, e := strconv.Atoi(a); e == nil {
			path, start, end = s[:i], n, n
			if ranged {
				m, e := strconv.Atoi(b)
				if e != nil {
					return "", 0, 0, Invalid("%q: the lines are a number or two joined by '-'", s)
				}
				end = m
			}
		}
	}
	if path == "" {
		return "", 0, 0, Invalid("a comment needs a file to be about")
	}
	if start < 0 || end < start {
		return "", 0, 0, Invalid("%q: lines run from a first to a last, counted from 1", s)
	}
	return path, start, end, nil
}

// Waiting says the asker spoke last on an open comment: nobody has answered,
// or the asker came back after an answer. That is a comment an agent owes a
// reply to; one where the agent asked something back waits on the person.
func Waiting(c Comment) bool {
	if c.Resolved || c.Removed {
		return false
	}
	if n := len(c.Replies); n > 0 {
		return c.Replies[n-1].By == c.By
	}
	return true
}
