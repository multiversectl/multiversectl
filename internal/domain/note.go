package domain

import (
	"slices"
	"strconv"
	"strings"
	"time"
)

// A Note is one line of a universe's journal: what was done in it, when, and
// who says so. Nothing has to write one — the journal is a place, not a duty —
// but when several agents and a person share a multiverse for a week, the
// order the lines were added in is the only account of what happened.
type Note struct {
	ID   string    `json:"id"`
	At   time.Time `json:"at"`
	By   string    `json:"by,omitempty"`
	Text string    `json:"text"`
	// Kind says what sort of note it is (see NoteKinds), so a reader — most
	// often another agent — can pick out what concerns it: the intentions and
	// expected results of the work going on, the questions, what is blocked.
	// Empty is a plain note.
	Kind string `json:"kind,omitempty"`
	// Topics are what the note is about, in short words (`api`, `auth`,
	// `invoices-schema`, a repository's name). A universe interested in one of
	// them is told of the note (see UniverseState.Interests).
	Topics []string `json:"topics,omitempty"`
	// From is the universe the writer works in, when it is not this one: a note
	// left in another universe's journal is how one universe speaks to another.
	From string `json:"from,omitempty"`
	// Re is the note this one answers: an id of the same journal.
	Re string `json:"re,omitempty"`
	// Removed marks a note taken out: the words go, the id stays. It is what
	// keeps an id from being handed out twice without counting the journal's
	// notes anywhere outside the journal — an id quoted in a pull request
	// should never come to mean a different note.
	Removed bool `json:"removed,omitempty"`
}

// NoteLimit is as long as one note may be. A journal is an account of the
// work, not a place to paste a log into: what is kept short stays readable,
// and nothing can be written that is too long to be read back and removed.
const NoteLimit = 8 << 10

// notePrefix keeps an id short enough to type at a terminal and unmistakable
// for a date or a count: n1, n7, n12.
const notePrefix = "n"

// NoteID is the id of the nth note a universe has been given.
func NoteID(number int) string { return notePrefix + strconv.Itoa(number) }

// NoteNumber is which note an id denotes, or 0 when it is in another shape —
// written by hand, or by a later version that numbers them differently.
func NoteNumber(id string) int {
	number, err := strconv.Atoi(strings.TrimPrefix(strings.TrimSpace(id), notePrefix))
	if err != nil {
		return 0
	}
	return number
}

// LiveNotes are the notes that are still there, in order: what a journal says.
// A removed one keeps its place on disk and its id, and is not one of these.
func LiveNotes(notes []Note) []Note {
	out := make([]Note, 0, len(notes))
	for _, n := range notes {
		if !n.Removed {
			out = append(out, n)
		}
	}
	return out
}

// HighestNoteNumber is the largest id a journal has given out, as a number,
// counting the notes that were removed: their ids are spent. An id in another
// shape, put there by hand or by a later version, is counted out.
func HighestNoteNumber(notes []Note) int {
	highest := 0
	for _, n := range notes {
		if number := NoteNumber(n.ID); number > highest {
			highest = number
		}
	}
	return highest
}

// FindNote is where the note with that id is, and whether it is there to be
// changed. An id is taken with or without its prefix, so `rm 7` works as well
// as `rm n7`; one that was removed is not found, its id being spent.
func FindNote(notes []Note, id string) (int, bool) {
	id = strings.TrimPrefix(strings.TrimSpace(id), notePrefix)
	for i, n := range notes {
		if !n.Removed && strings.TrimPrefix(n.ID, notePrefix) == id {
			return i, true
		}
	}
	return 0, false
}

// The kinds of note. They are few on purpose: each says what a reader should
// do with the note, and a reader that has to learn a long list reads none.
const (
	// NoteIntent is the change about to be made and why: posted before the
	// work, so another universe touching the same thing hears of it first.
	NoteIntent = "intent"
	// NoteExpect is the result the change should have once it lands: what
	// others will see, and what to check it against.
	NoteExpect = "expect"
	// NoteStatus is where the work stands.
	NoteStatus = "status"
	// NoteDecision is a choice made that others should follow or know of.
	NoteDecision = "decision"
	// NoteBlocked is what stops the work, and what would unblock it.
	NoteBlocked = "blocked"
	// NoteAsk is a question or a request that wants an answer.
	NoteAsk = "ask"
	// NoteHeadsUp is a change others may be hurt by: an API, a schema, a
	// shared fixture.
	NoteHeadsUp = "heads-up"
	// NoteAnswer answers another note (see Note.Re).
	NoteAnswer = "answer"
)

// NoteKinds are the kinds a note may have, in the order a reader cares
// about them.
var NoteKinds = []string{NoteIntent, NoteExpect, NoteStatus, NoteDecision, NoteBlocked, NoteAsk, NoteHeadsUp, NoteAnswer}

// ParseNoteKind is a kind as written, checked: "" is a plain note.
func ParseNoteKind(s string) (string, error) {
	s = strings.ToLower(strings.TrimSpace(s))
	if s == "" || slices.Contains(NoteKinds, s) {
		return s, nil
	}
	return "", Invalid("%q is no kind of note: one of %s", s, strings.Join(NoteKinds, ", "))
}

// Topics are topics as written — repeated, comma-separated or both — made
// comparable: lowercased, trimmed, each once, in the order first given.
func Topics(in ...string) []string {
	var out []string
	for _, s := range in {
		for _, t := range strings.FieldsFunc(s, func(r rune) bool { return r == ',' || r == ' ' }) {
			if t = strings.ToLower(strings.Trim(t, "#")); t != "" && !slices.Contains(out, t) {
				out = append(out, t)
			}
		}
	}
	return out
}

// SharesTopic says a note is about something a universe is interested in.
func SharesTopic(topics, interests []string) bool {
	for _, t := range topics {
		if slices.Contains(interests, t) {
			return true
		}
	}
	return false
}
