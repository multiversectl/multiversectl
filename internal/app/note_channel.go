package app

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"sort"
	"strings"
	"time"

	"github.com/multiversectl/multiversectl/internal/domain"
)

// Universes talking to each other
//
// A note is written in one universe's journal, and three things carry it
// further: a note left in another universe's journal (From) is for whoever
// works there; an answer (Re) goes back to the universe the question came
// from; and a note's topics reach every universe interested in one of them
// (Interests). Each of those universes' agents is handed the note — at once
// when it is idle and can be reached, else at its next stop — and every
// universe can read what reached it with Inbox. Nothing is required of anyone:
// it is a channel to use when there is something to say.

// NewNote is what a note is made of; the id and the time are filled in here.
type NewNote struct {
	Text, By string
	Kind     string
	Topics   []string
	// From is the universe the writer works in. Left empty, or naming the
	// universe written in, the note is that universe's own.
	From string
	// Re is the id of the note, in the same journal, that this one answers.
	Re string
	// Quiet keeps the note in the journal and tells no agent of it.
	Quiet bool
}

// NoteReach is one universe a note was carried to, and why.
type NoteReach struct {
	Universe string `json:"universe"`
	// Why: "to it" (written in its journal from elsewhere), "answers n4"
	// (answers a note it sent), or "about <topic>".
	Why string `json:"why"`
	// Agents is how many of its agents were handed the note or will be at
	// their next stop; none means it waits in the universe's inbox.
	Agents int `json:"agents"`
}

// PostNote writes a note and carries it to the universes it concerns. The
// note is written whatever happens after: telling the agents is a courtesy,
// and an agent that could not be reached still finds it in its inbox.
func (s *Service) PostNote(ctx context.Context, name string, in NewNote) (domain.Note, []NoteReach, error) {
	text, err := noteWords(in.Text)
	if err != nil {
		return domain.Note{}, nil, err
	}
	kind, err := domain.ParseNoteKind(in.Kind)
	if err != nil {
		return domain.Note{}, nil, err
	}
	st, err := s.Resolve(name)
	if err != nil {
		return domain.Note{}, nil, err
	}
	notes, err := s.Store.Notes(st.ID)
	if err != nil {
		return domain.Note{}, nil, err
	}
	made := domain.Note{By: strings.TrimSpace(in.By), Text: text, Kind: kind, Topics: domain.Topics(in.Topics...)}
	if from := strings.TrimSpace(in.From); from != "" {
		other, err := s.Resolve(from)
		if err != nil {
			return domain.Note{}, nil, fmt.Errorf("--from: %w", err)
		}
		if other.ID != st.ID {
			made.From = other.Name
		}
	}
	var asked *domain.Note
	if strings.TrimSpace(in.Re) != "" {
		at, ok := domain.FindNote(notes, in.Re)
		if !ok {
			return domain.Note{}, nil, fmt.Errorf("universe %s has no note %s to answer: %w", st.Name, in.Re, domain.ErrNotFound)
		}
		asked = &notes[at]
		made.Re = asked.ID
		if made.Kind == "" {
			made.Kind = domain.NoteAnswer
		}
		if len(made.Topics) == 0 {
			made.Topics = asked.Topics // an answer is about what was asked
		}
	}
	made, err = s.createNote(st, notes, made)
	if err != nil {
		return domain.Note{}, nil, err
	}
	if in.Quiet {
		return made, nil, nil
	}
	return made, s.carry(ctx, st, made, asked), nil
}

// createNote stores a note under the next free id; see AddNote for why it
// takes no lock.
func (s *Service) createNote(st domain.UniverseState, notes []domain.Note, made domain.Note) (domain.Note, error) {
	next := domain.HighestNoteNumber(notes) + 1
	for try := 0; try < noteTries; try++ {
		made.ID, made.At = domain.NoteID(next+try), time.Now().UTC()
		switch err := s.Store.CreateNote(st.ID, made); {
		case err == nil:
			return made, nil
		case errors.Is(err, domain.ErrExists): // taken since the journal was read: try the next
		default:
			return domain.Note{}, err
		}
	}
	return domain.Note{}, fmt.Errorf("universe %s: no id free for a note after %d tries, from %s", st.Name, noteTries, domain.NoteID(next))
}

// carry hands a note to the agents of the universes it concerns: the one it
// was written in when it came from elsewhere, the one whose question it
// answers, and those interested in its topics — never the writer's own.
func (s *Service) carry(ctx context.Context, st domain.UniverseState, n domain.Note, asked *domain.Note) []NoteReach {
	writer := st.Name
	if n.From != "" {
		writer = n.From
	}
	all, err := s.Store.List()
	if err != nil {
		return nil
	}
	byName := map[string]domain.UniverseState{}
	for _, u := range all {
		byName[u.Name] = u
	}
	var reach []NoteReach
	targets := map[string]bool{writer: true}
	add := func(name, why string) {
		if !targets[name] {
			if _, ok := byName[name]; ok {
				targets[name] = true
				reach = append(reach, NoteReach{Universe: name, Why: why})
			}
		}
	}
	if n.From != "" {
		add(st.Name, "to it")
	}
	if asked != nil && asked.From != "" {
		add(asked.From, "answers "+asked.ID)
	}
	names := make([]string, 0, len(byName))
	for name := range byName {
		names = append(names, name)
	}
	sort.Strings(names)
	for _, name := range names {
		u := byName[name]
		for _, t := range n.Topics {
			if slices.Contains(u.Interests, t) {
				add(name, "about "+t)
				break
			}
		}
	}
	for i, r := range reach {
		reach[i].Agents = s.tell(ctx, byName[r.Universe], writer, NotePrompt(st.Name, writer, r, n))
	}
	return reach
}

// tell hands text to every agent of a universe, as PromptAgent does for the
// web view: at once to one idle and reachable, else queued for its next stop.
// It is how many took it or will.
func (s *Service) tell(ctx context.Context, st domain.UniverseState, from, text string) int {
	agents, _ := s.universeAgentsOf(ctx, st)
	inbox, keeps := s.Store.(AgentInbox)
	told := 0
	for _, a := range agents {
		var waiting []Message
		if keeps {
			waiting, _ = inbox.Messages(st.ID, a.ID)
		}
		if s.Reachable(a) && a.State != "working" && len(waiting) == 0 {
			if s.deliver(ctx, a, text) == nil {
				told++
				continue
			}
		}
		if keeps && inbox.QueueMessage(st.ID, Message{Agent: a.ID, Text: text, From: from, At: time.Now().UTC()}) == nil {
			told++
		}
	}
	return told
}

// noteFrom begins every note handed to an agent, so a transcript tells it
// from a message the user typed.
const noteFrom = "multiversectl: universe "

// NotePrompt is what an agent of the universe reached is told of a note:
// who wrote it where, why it is told, the note itself, and how to answer.
func NotePrompt(journal, writer string, r NoteReach, n domain.Note) string {
	var b strings.Builder
	what := "a note"
	if n.Kind != "" {
		what = "a note (" + n.Kind + ")"
	}
	fmt.Fprintf(&b, "%s%s left %s", noteFrom, writer, what)
	if journal != writer {
		fmt.Fprintf(&b, " in universe %s's journal", journal)
	}
	switch {
	case r.Why == "to it":
		b.WriteString(" for your universe")
	case strings.HasPrefix(r.Why, "answers "):
		fmt.Fprintf(&b, ", answering your %s", strings.TrimPrefix(r.Why, "answers "))
	default:
		fmt.Fprintf(&b, " %s, which your universe %s is interested in", r.Why, r.Universe)
	}
	b.WriteString(":\n\n")
	head := n.ID
	if n.By != "" {
		head += " by " + n.By
	}
	if len(n.Topics) > 0 {
		head += " [" + strings.Join(n.Topics, ", ") + "]"
	}
	b.WriteString(head + "\n  " + strings.ReplaceAll(n.Text, "\n", "\n  ") + "\n\n")
	fmt.Fprintf(&b, "Take it into account if it touches your work. To answer: `multiversectl universe notes reply %s %s --from %s --by <your name> \"<answer>\"`. Nothing needs an answer unless it asks for one.", journal, n.ID, r.Universe)
	return b.String()
}

// NoteFromUniverse says a prompt is a note another universe sent, as
// NotePrompt writes it.
func NoteFromUniverse(text string) bool {
	return strings.HasPrefix(strings.TrimSpace(text), noteFrom)
}

// FeedEntry is a note with the universe whose journal holds it, and, in an
// inbox, why it is there.
type FeedEntry struct {
	Universe string      `json:"universe"`
	Why      string      `json:"why,omitempty"`
	Note     domain.Note `json:"note"`
}

// FeedFilter narrows Feed and Inbox. Zero values mean everything.
type FeedFilter struct {
	Kinds  []string
	Topics []string
	Since  time.Time
}

// Keeps says a note passes the filter.
func (f FeedFilter) Keeps(n domain.Note) bool {
	if !f.Since.IsZero() && n.At.Before(f.Since) {
		return false
	}
	if len(f.Kinds) > 0 && !slices.Contains(f.Kinds, n.Kind) {
		return false
	}
	return len(f.Topics) == 0 || domain.SharesTopic(n.Topics, f.Topics)
}

// Check says the filter's kinds are kinds of note.
func (f *FeedFilter) Check() error {
	for i, k := range f.Kinds {
		kind, err := domain.ParseNoteKind(k)
		if err != nil {
			return err
		}
		f.Kinds[i] = kind
	}
	f.Topics = domain.Topics(f.Topics...)
	return nil
}

// journals are every universe's live notes, by universe.
func (s *Service) journals() ([]domain.UniverseState, map[string][]domain.Note, error) {
	all, err := s.Store.List()
	if err != nil {
		return nil, nil, err
	}
	out := map[string][]domain.Note{}
	for _, u := range all {
		notes, err := s.Store.Notes(u.ID)
		if err != nil {
			return nil, nil, err
		}
		out[u.Name] = domain.LiveNotes(notes)
	}
	return all, out, nil
}

// Feed is every universe's notes in one stream, oldest first: the board where
// the intentions, expected results and questions of all the work going on in
// the multiverse can be read at once.
func (s *Service) Feed(f FeedFilter) ([]FeedEntry, error) {
	_, journals, err := s.journals()
	if err != nil {
		return nil, err
	}
	out := []FeedEntry{}
	for u, notes := range journals {
		for _, n := range notes {
			if f.Keeps(n) {
				out = append(out, FeedEntry{Universe: u, Note: n})
			}
		}
	}
	sortFeed(out)
	return out, nil
}

// Inbox is what reached a universe from the others, oldest first: notes left
// in its journal from elsewhere, answers to the notes it left elsewhere, and
// notes about a topic it is interested in.
func (s *Service) Inbox(name string, f FeedFilter) ([]FeedEntry, error) {
	st, err := s.Resolve(name)
	if err != nil {
		return nil, err
	}
	_, journals, err := s.journals()
	if err != nil {
		return nil, err
	}
	out := []FeedEntry{}
	for u, notes := range journals {
		mine := map[string]bool{} // ids in this journal of the notes this universe left there
		for _, n := range notes {
			if u != st.Name && n.From == st.Name {
				mine[n.ID] = true
			}
		}
		for _, n := range notes {
			if !f.Keeps(n) {
				continue
			}
			why := ""
			switch {
			case u == st.Name && n.From != "":
				why = "from " + n.From
			case u == st.Name || n.From == st.Name:
				continue // its own words
			case n.Re != "" && mine[n.Re]:
				why = "answers " + n.Re
			default:
				for _, t := range n.Topics {
					if slices.Contains(st.Interests, t) {
						why = "about " + t
						break
					}
				}
			}
			if why != "" {
				out = append(out, FeedEntry{Universe: u, Why: why, Note: n})
			}
		}
	}
	sortFeed(out)
	return out, nil
}

func sortFeed(es []FeedEntry) {
	sort.SliceStable(es, func(i, j int) bool {
		if !es[i].Note.At.Equal(es[j].Note.At) {
			return es[i].Note.At.Before(es[j].Note.At)
		}
		return es[i].Universe < es[j].Universe
	})
}

// Interests are the topics a universe listens for.
func (s *Service) Interests(name string) ([]string, error) {
	st, err := s.Resolve(name)
	return st.Interests, err
}

// Watch adds topics a universe listens for (add true) or drops them, and is
// what it listens for after.
func (s *Service) Watch(name string, topics []string, add bool) ([]string, error) {
	st, err := s.Resolve(name)
	if err != nil {
		return nil, err
	}
	topics = domain.Topics(topics...)
	if len(topics) == 0 {
		return nil, domain.Invalid("name a topic: a short word such as api, auth or a repository's name")
	}
	if add {
		st.Interests = domain.Topics(append(st.Interests, topics...)...)
	} else {
		st.Interests = slices.DeleteFunc(st.Interests, func(t string) bool { return slices.Contains(topics, t) })
	}
	if len(st.Interests) == 0 {
		st.Interests = nil
	}
	return st.Interests, s.Store.Save(st)
}
