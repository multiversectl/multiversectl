package cli

import (
	"context"
	"fmt"
	"io"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/spf13/cobra"

	"github.com/multiversectl/multiversectl/internal/app"
	"github.com/multiversectl/multiversectl/internal/domain"
)

// notesCmd is a universe's notes: short messages, in order, from whoever works
// in it to the user and to other agents. `about` is the one line saying what the
// universe is for; these are what the next reader needs to know.
func (r runner) notesCmd() *cobra.Command {
	cmd := &cobra.Command{
		Use:               "notes <universe>",
		ValidArgsFunction: r.completeUniverse,
		Short:             "Short messages left in a universe for the user and other agents",
		Long: "Every note with its id, when it was added and who by. A note is a line or two\n" +
			"the next reader needs — what is blocked, what is asked of someone, a decision,\n" +
			"where things stand — not an account of the work, which the commits already\n" +
			"are. Read them before working in a universe; add one to another universe to\n" +
			"reach whoever works there. `universe about` is the single line saying what the\n" +
			"universe is for. The web page shows the same notes.\n\n" +
			"A note may have a kind, so that other agents can pick out what concerns them:\n" + noteKindsHelp + "\n" +
			"and topics (--topic api): a universe that watches a topic (`notes watch`) is\n" +
			"told of every note about it, and finds it in `notes inbox`. `notes feed` is\n" +
			"every universe's notes in one stream.",
		Example: "  multiversectl universe notes 3\n" +
			"  multiversectl universe notes add 3 --kind intent --topic invoices \"make invoices.tax nullable for imports\"\n" +
			"  multiversectl universe notes add 3 --kind expect --topic invoices \"GET /invoices returns tax: null for imported rows\"\n" +
			"  multiversectl universe notes add 5 --kind ask \"will the invoices API keep tax a number?\"   # from universe 3's folder\n" +
			"  multiversectl universe notes reply 5 n4 \"yes, null only for imports\"\n" +
			"  multiversectl universe notes watch 3 invoices auth\n" +
			"  multiversectl universe notes inbox 3\n" +
			"  multiversectl universe notes feed --kind intent,expect",
		Args: cobra.ExactArgs(1),
	}
	var f app.FeedFilter
	feedFlags(cmd, &f)
	cmd.RunE = func(cmd *cobra.Command, args []string) error {
		return r.withService(func(_ context.Context, s *app.Service) error {
			if err := f.Check(); err != nil {
				return err
			}
			all, err := s.Journal(args[0])
			if err != nil {
				return err
			}
			notes := []domain.Note{}
			for _, n := range all {
				if f.Keeps(n) {
					notes = append(notes, n)
				}
			}
			if wantsJSON(cmd) {
				// A note is prose and may have several lines, so the journal is a
				// document rather than a table: the text goes over whole.
				return writeCompactJSON(cmd.OutOrStdout(), map[string]any{"notes": notes})
			}
			if len(notes) == 0 {
				r.out.Info("no notes on %s: `multiversectl universe notes add %s \"<what the next reader needs>\"`", args[0], args[0])
				return nil
			}
			r.out.Plain("%s", journalLines(notes))
			return nil
		})(cmd, args)
	}
	cmd.AddCommand(r.notesAddCmd(), r.notesReplyCmd(), r.notesSetCmd(), r.notesRmCmd(),
		r.notesInboxCmd(), r.notesFeedCmd(), r.notesWatchCmd(true), r.notesWatchCmd(false))
	return cmd
}

// noteKindsHelp says what each kind of note is for, as the help shows it.
const noteKindsHelp = "  intent    the change about to be made, and why: before the work starts\n" +
	"  expect    the result it should have once it lands: what others will see\n" +
	"  status    where the work stands\n" +
	"  decision  a choice made that others should follow or know of\n" +
	"  blocked   what stops the work, and what would unblock it\n" +
	"  ask       a question or a request that wants an answer\n" +
	"  heads-up  a change others may be hurt by: an API, a schema, shared data\n" +
	"  answer    an answer to another note (what `notes reply` writes)"

// noteFlags are what add and reply share: who is writing, from where, of what
// kind and about what.
type noteFlags struct {
	by, kind, from string
	topics         []string
	quiet          bool
}

func (nf *noteFlags) bind(cmd *cobra.Command, universes cobra.CompletionFunc) {
	cmd.Flags().StringVar(&nf.by, "by", "", "who is saying it: an agent's name, a person's (default: nobody)")
	cmd.Flags().StringVar(&nf.kind, "kind", "", "what sort of note: "+strings.Join(domain.NoteKinds, ", "))
	cmd.Flags().StringSliceVar(&nf.topics, "topic", nil, "what it is about, in a short word (repeatable, or comma-separated): universes watching it are told")
	cmd.Flags().StringVar(&nf.from, "from", "", "the universe you work in (default: the one the current directory is in)")
	cmd.Flags().BoolVar(&nf.quiet, "quiet", false, "only write it: tell no agent of other universes")
	_ = cmd.RegisterFlagCompletionFunc("kind", cobra.FixedCompletions(domain.NoteKinds, cobra.ShellCompDirectiveNoFileComp))
	_ = cmd.RegisterFlagCompletionFunc("from", universes)
}

func (nf noteFlags) note(s *app.Service, text, re string) app.NewNote {
	from := nf.from
	if from == "" {
		from = universeHere(s, nil)
	}
	return app.NewNote{Text: text, By: nf.by, Kind: nf.kind, Topics: nf.topics, From: from, Re: re, Quiet: nf.quiet}
}

// sayPosted is what a note written says back: its id, and who was told.
func (r runner) sayPosted(cmd *cobra.Command, universe string, n domain.Note, reach []app.NoteReach) error {
	if wantsJSON(cmd) {
		if reach == nil {
			reach = []app.NoteReach{}
		}
		return writeCompactJSON(cmd.OutOrStdout(), map[string]any{"universe": universe, "note": n, "reached": reach})
	}
	r.out.OK("universe %s: %s %s", universe, n.ID, firstLine(n.Text))
	for _, t := range reach {
		switch t.Agents {
		case 0:
			r.out.Info("universe %s (%s): no agent there now; it is in its inbox", t.Universe, t.Why)
		case 1:
			r.out.Info("universe %s (%s): told its agent", t.Universe, t.Why)
		default:
			r.out.Info("universe %s (%s): told its %d agents", t.Universe, t.Why, t.Agents)
		}
	}
	return nil
}

func (r runner) notesAddCmd() *cobra.Command {
	var nf noteFlags
	cmd := &cobra.Command{
		Use:               "add <universe> <text>",
		ValidArgsFunction: r.completeUniverse,
		Short:             "Leave a note in a universe for the user or another agent",
		Long: "The id and the time are the tool's to fill in. `-` as the text reads it from\n" +
			"standard input, for a note longer than a command line wants.\n\n" +
			"Written in another universe than the one you work in (--from, by default the\n" +
			"current directory's), the note is for whoever works there, and its agents are\n" +
			"told. With --topic, so is every universe watching one of the topics. Kinds:\n" + noteKindsHelp,
		Example: "  multiversectl universe notes add 3 \"migrations run, mail still failing\"\n" +
			"  multiversectl universe notes add 3 --by claude --kind blocked \"needs SMTP creds in .env\"\n" +
			"  multiversectl universe notes add 3 --kind intent --topic invoices,api \"make invoices.tax nullable\"",
		Args: cobra.MinimumNArgs(2),
	}
	nf.bind(cmd, r.completeUniverse)
	cmd.RunE = func(cmd *cobra.Command, args []string) error {
		return r.withService(func(ctx context.Context, s *app.Service) error {
			text, err := noteText(cmd, args[1:])
			if err != nil {
				return err
			}
			n, reach, err := s.PostNote(ctx, args[0], nf.note(s, text, ""))
			if err != nil {
				return err
			}
			return r.sayPosted(cmd, args[0], n, reach)
		})(cmd, args)
	}
	return cmd
}

func (r runner) notesReplyCmd() *cobra.Command {
	var nf noteFlags
	cmd := &cobra.Command{
		Use:               "reply <universe> <id> <text>",
		ValidArgsFunction: r.completeNoteIDs,
		Short:             "Answer a note, in the journal it is in",
		Long: "The answer is a note of kind answer in the same journal, saying which note it\n" +
			"answers, about the same topics unless --topic says otherwise. The universe the\n" +
			"note came from is told, and so is the universe written in when you work in\n" +
			"another one: a question and its answers read as one thread.",
		Example: "  multiversectl universe notes reply 3 n4 \"yes, tax stays a number; null only for imports\"\n" +
			"  multiversectl universe notes reply 3 n4 --from 5 --by codex \"thanks, adapting the client\"",
		Args: cobra.MinimumNArgs(3),
	}
	nf.bind(cmd, r.completeUniverse)
	cmd.RunE = func(cmd *cobra.Command, args []string) error {
		return r.withService(func(ctx context.Context, s *app.Service) error {
			text, err := noteText(cmd, args[2:])
			if err != nil {
				return err
			}
			n, reach, err := s.PostNote(ctx, args[0], nf.note(s, text, args[1]))
			if err != nil {
				return err
			}
			return r.sayPosted(cmd, args[0], n, reach)
		})(cmd, args)
	}
	return cmd
}

// feedFlags filter a journal, an inbox or the feed.
func feedFlags(cmd *cobra.Command, f *app.FeedFilter) {
	cmd.Flags().StringSliceVar(&f.Kinds, "kind", nil, "only notes of these kinds (comma-separated): "+strings.Join(domain.NoteKinds, ", "))
	cmd.Flags().StringSliceVar(&f.Topics, "topic", nil, "only notes about one of these topics")
	cmd.Flags().Var(sinceFlag{&f.Since}, "since", "only notes from this long ago (30m, 2h, 3d) or since this time (RFC 3339)")
	_ = cmd.RegisterFlagCompletionFunc("kind", cobra.FixedCompletions(domain.NoteKinds, cobra.ShellCompDirectiveNoFileComp))
}

// sinceFlag reads a time as a span back from now, or as itself.
type sinceFlag struct{ t *time.Time }

func (f sinceFlag) String() string {
	if f.t == nil || f.t.IsZero() {
		return ""
	}
	return f.t.Format(time.RFC3339)
}

func (f sinceFlag) Type() string { return "when" }

func (f sinceFlag) Set(v string) error {
	v = strings.TrimSpace(v)
	if days, ok := strings.CutSuffix(v, "d"); ok {
		if n, err := strconv.Atoi(days); err == nil && n >= 0 {
			*f.t = time.Now().Add(-time.Duration(n) * 24 * time.Hour)
			return nil
		}
	}
	if d, err := time.ParseDuration(v); err == nil {
		*f.t = time.Now().Add(-d)
		return nil
	}
	t, err := time.Parse(time.RFC3339, v)
	if err != nil {
		return fmt.Errorf("%q is a span (30m, 2h, 3d) or a time (2026-12-18T09:00:00Z)", v)
	}
	*f.t = t
	return nil
}

func (r runner) notesInboxCmd() *cobra.Command {
	var f app.FeedFilter
	cmd := &cobra.Command{
		Use:               "inbox [universe]",
		ValidArgsFunction: r.completeUniverse,
		Short:             "What other universes said to this one, or about what it watches",
		Long: "The notes left in this universe's journal from another universe, the answers to\n" +
			"the notes it left elsewhere, and every note about a topic it watches (`notes\n" +
			"watch`), oldest first, each with the universe whose journal holds it. The\n" +
			"universe is the current directory's when none is named. Agents are told of\n" +
			"these as they are written; this is where to read them again, or catch up.",
		Example: "  multiversectl universe notes inbox\n  multiversectl universe notes inbox 3 --since 1d --json",
		Args:    cobra.MaximumNArgs(1),
	}
	feedFlags(cmd, &f)
	cmd.RunE = func(cmd *cobra.Command, args []string) error {
		return r.withService(func(_ context.Context, s *app.Service) error {
			if err := f.Check(); err != nil {
				return err
			}
			name := universeHere(s, args)
			if name == "" {
				return fmt.Errorf("the current directory is in no universe of this multiverse: name one")
			}
			es, err := s.Inbox(name, f)
			if err != nil {
				return err
			}
			if wantsJSON(cmd) {
				return writeCompactJSON(cmd.OutOrStdout(), map[string]any{"universe": name, "notes": es})
			}
			if len(es) == 0 {
				r.out.Info("nothing for universe %s from the others; `multiversectl universe notes watch %s <topic>` to hear of notes about a topic", name, name)
				return nil
			}
			r.out.Plain("%s", feedLines(es))
			return nil
		})(cmd, args)
	}
	return cmd
}

func (r runner) notesFeedCmd() *cobra.Command {
	var f app.FeedFilter
	cmd := &cobra.Command{
		Use:   "feed",
		Short: "Every universe's notes in one stream",
		Long: "The notes of all the universes of this multiverse, oldest first, each with its\n" +
			"universe: the intentions, expected results, questions and decisions of all the\n" +
			"work going on, to read before starting something that may overlap it.",
		Example: "  multiversectl universe notes feed\n" +
			"  multiversectl universe notes feed --kind intent,expect,heads-up --since 2d\n" +
			"  multiversectl universe notes feed --topic invoices --json",
		Args: cobra.NoArgs,
	}
	feedFlags(cmd, &f)
	cmd.RunE = func(cmd *cobra.Command, args []string) error {
		return r.withService(func(_ context.Context, s *app.Service) error {
			if err := f.Check(); err != nil {
				return err
			}
			es, err := s.Feed(f)
			if err != nil {
				return err
			}
			if wantsJSON(cmd) {
				return writeCompactJSON(cmd.OutOrStdout(), map[string]any{"notes": es})
			}
			if len(es) == 0 {
				r.out.Info("no notes in any universe")
				return nil
			}
			r.out.Plain("%s", feedLines(es))
			return nil
		})(cmd, args)
	}
	return cmd
}

// notesWatchCmd is watch (add true) or unwatch.
func (r runner) notesWatchCmd(add bool) *cobra.Command {
	cmd := &cobra.Command{
		Use:               "watch <universe> [topic...]",
		ValidArgsFunction: r.completeUniverse,
		Short:             "Hear of the notes other universes write about a topic",
		Long: "A topic is a short word a note is tagged with (--topic): a part of the system\n" +
			"(api, auth, invoices), a repository's name, a shared schema. Every note another\n" +
			"universe writes about a topic this one watches is handed to its agents and\n" +
			"kept in its inbox. With no topic, this says what the universe watches.",
		Example: "  multiversectl universe notes watch 3 invoices api\n  multiversectl universe notes watch 3",
		Args:    cobra.MinimumNArgs(1),
	}
	if !add {
		cmd.Use = "unwatch <universe> <topic...>"
		cmd.Short = "Stop hearing of notes about a topic"
		cmd.Long = ""
		cmd.Example = "  multiversectl universe notes unwatch 3 api"
		cmd.Args = cobra.MinimumNArgs(2)
	}
	cmd.RunE = func(cmd *cobra.Command, args []string) error {
		return r.withService(func(_ context.Context, s *app.Service) error {
			var topics []string
			var err error
			if add && len(args) == 1 {
				topics, err = s.Interests(args[0])
			} else {
				topics, err = s.Watch(args[0], args[1:], add)
			}
			if err != nil {
				return err
			}
			if wantsJSON(cmd) {
				if topics == nil {
					topics = []string{}
				}
				return writeCompactJSON(cmd.OutOrStdout(), map[string]any{"universe": args[0], "interests": topics})
			}
			if len(topics) == 0 {
				r.out.Info("universe %s watches no topic", args[0])
				return nil
			}
			r.out.OK("universe %s watches %s", args[0], strings.Join(topics, ", "))
			return nil
		})(cmd, args)
	}
	return cmd
}

func (r runner) notesSetCmd() *cobra.Command {
	cmd := &cobra.Command{
		Use:               "set <universe> <id> <text>",
		Short:             "Replace what one note says, keeping its id and its time",
		Example:           "  multiversectl universe notes set 3 n2 \"fixed in api and in web\"",
		Args:              cobra.MinimumNArgs(3),
		ValidArgsFunction: r.completeNoteIDs,
	}
	cmd.RunE = func(cmd *cobra.Command, args []string) error {
		return r.withService(func(ctx context.Context, s *app.Service) error {
			text, err := noteText(cmd, args[2:])
			if err != nil {
				return err
			}
			n, err := s.EditNote(ctx, args[0], args[1], text)
			if err != nil {
				return err
			}
			r.out.OK("universe %s: %s %s", args[0], n.ID, n.Text)
			return nil
		})(cmd, args)
	}
	return cmd
}

func (r runner) notesRmCmd() *cobra.Command {
	cmd := &cobra.Command{
		Use:               "rm <universe> <id>",
		Short:             "Take one note out",
		Example:           "  multiversectl universe notes rm 3 n2",
		Args:              cobra.ExactArgs(2),
		ValidArgsFunction: r.completeNoteIDs,
	}
	cmd.RunE = func(cmd *cobra.Command, args []string) error {
		return r.withService(func(ctx context.Context, s *app.Service) error {
			n, err := s.RemoveNote(ctx, args[0], args[1])
			if err != nil {
				return err
			}
			r.out.OK("universe %s: %s removed (%s)", args[0], n.ID, n.Text)
			return nil
		})(cmd, args)
	}
	return cmd
}

// journalLines is the journal as a person reads it: a note a line, its id,
// when it was made and who by lined up, and the second and later lines of a
// note under the first rather than back at the margin.
func journalLines(notes []domain.Note) string {
	rows := make([]noteRow, 0, len(notes))
	for _, n := range notes {
		rows = append(rows, noteRow{note: n})
	}
	return noteLines(rows)
}

// feedLines are notes from several universes, each with its universe first.
func feedLines(es []app.FeedEntry) string {
	rows := make([]noteRow, 0, len(es))
	for _, e := range es {
		rows = append(rows, noteRow{universe: "u " + e.Universe, note: e.Note})
	}
	return noteLines(rows)
}

type noteRow struct {
	universe string
	note     domain.Note
}

func noteLines(rows []noteRow) string {
	uw, width, by := 0, 0, 0
	for _, r := range rows {
		uw = max(uw, visibleLen(r.universe))
		width = max(width, visibleLen(r.note.ID))
		by = max(by, visibleLen(r.note.By))
	}
	var b strings.Builder
	for _, r := range rows {
		n := r.note
		head := ""
		if uw > 0 {
			head = pad(r.universe, uw) + "  "
		}
		head += pad(n.ID, width) + "  " + n.At.Local().Format("2006-01-02 15:04") + "  "
		if by > 0 {
			head += pad(n.By, by) + "  "
		}
		lead := head
		if l := noteLabel(n); l != "" {
			lead += l + " "
		}
		for i, line := range strings.Split(n.Text, "\n") {
			if i > 0 {
				lead = strings.Repeat(" ", visibleLen(head))
			}
			b.WriteString(lead + line + "\n")
		}
	}
	return strings.TrimRight(b.String(), "\n")
}

// noteLabel is what a note is besides its words, in brackets before them:
// its kind, topics, where it came from and what it answers. (Why a note is in
// an inbox is one of those, so it needs no word of its own.)
func noteLabel(n domain.Note) string {
	var parts []string
	if n.Kind != "" {
		parts = append(parts, n.Kind)
	}
	for _, t := range n.Topics {
		parts = append(parts, "#"+t)
	}
	if n.From != "" {
		parts = append(parts, "from "+n.From)
	}
	if n.Re != "" {
		parts = append(parts, "re "+n.Re)
	}
	if len(parts) == 0 {
		return ""
	}
	return "[" + strings.Join(parts, " ") + "]"
}

// noteText is the words of a note: the rest of the command line, or standard
// input when it is `-`, so a long note need not be quoted into a shell.
func noteText(cmd *cobra.Command, args []string) (string, error) {
	if len(args) == 1 && args[0] == "-" {
		in := cmd.InOrStdin()
		if in == os.Stdin {
			if stat, err := os.Stdin.Stat(); err == nil && stat.Mode()&os.ModeCharDevice != 0 {
				return "", fmt.Errorf("`-` reads the note from standard input, and there is none: %w", app.ErrNotInteractive)
			}
		}
		text, err := io.ReadAll(in)
		if err != nil {
			return "", err
		}
		return strings.TrimSpace(string(text)), nil
	}
	return strings.Join(args, " "), nil
}

// completeNoteIDs completes the ids a universe's journal has, with what each
// says, so an id never has to be looked up first. Like every completion here
// it reads what is on this machine and nothing else: no manifest notice on the
// candidate list the shell parses, and no fetch behind a tab key.
func (r runner) completeNoteIDs(cmd *cobra.Command, args []string, toComplete string) ([]string, cobra.ShellCompDirective) {
	if len(args) == 0 {
		return r.completeUniverse(cmd, args, toComplete)
	}
	if len(args) != 1 {
		return nil, cobra.ShellCompDirectiveNoFileComp
	}
	s, err := r.f.Multiverse(*r.g, quietOut{})
	if err != nil {
		return nil, cobra.ShellCompDirectiveNoFileComp
	}
	notes, err := s.Journal(args[0])
	if err != nil {
		return nil, cobra.ShellCompDirectiveNoFileComp
	}
	out := make([]string, 0, len(notes))
	for _, n := range notes {
		out = append(out, n.ID+"\t"+firstLine(n.Text))
	}
	return out, cobra.ShellCompDirectiveNoFileComp
}

// firstLine is a note's first line, clipped the way this package clips any
// text that has to fit on one.
func firstLine(text string) string {
	line, _, _ := strings.Cut(text, "\n")
	return truncate(line, 60)
}
