package app_test

import (
	"context"
	"reflect"
	"testing"

	"github.com/multiversectl/multiversectl/internal/app"
	"github.com/multiversectl/multiversectl/internal/domain"
)

// A question from one universe, its answer, and a note about a watched topic
// each reach the universe they concern, and only that one; the writer's own
// universe is never told of its own words.
func TestNotesReachTheUniversesTheyConcern(t *testing.T) {
	b := newBench(t)
	for _, n := range []string{"1", "2", "3"} {
		if _, err := b.create(app.CreateInput{Name: n}); err != nil {
			t.Fatal(err)
		}
	}
	ctx := context.Background()
	if got, err := b.svc.Watch("2", []string{"Invoices, api"}, true); err != nil || !reflect.DeepEqual(got, []string{"invoices", "api"}) {
		t.Fatalf("watch = %v %v", got, err)
	}

	// Universe 1 says what it is about to change: universe 2 watches it.
	intent, reach, err := b.svc.PostNote(ctx, "1", app.NewNote{Text: "make invoices.tax nullable", Kind: "intent", Topics: []string{"invoices"}, From: "1"})
	if err != nil {
		t.Fatal(err)
	}
	if intent.From != "" || intent.Kind != domain.NoteIntent {
		t.Errorf("a note in its own journal is no letter: %+v", intent)
	}
	if want := []app.NoteReach{{Universe: "2", Why: "about invoices"}}; !reflect.DeepEqual(reach, want) {
		t.Errorf("reach = %+v, want %+v", reach, want)
	}

	// Universe 3 asks universe 1 about it, in universe 1's journal.
	ask, reach, err := b.svc.PostNote(ctx, "1", app.NewNote{Text: "does tax stay a number otherwise?", Kind: "ask", From: "3"})
	if err != nil {
		t.Fatal(err)
	}
	if ask.From != "3" || len(reach) != 1 || reach[0].Universe != "1" || reach[0].Why != "to it" {
		t.Errorf("ask = %+v, reach = %+v", ask, reach)
	}

	// Universe 1 answers: the answer goes back to universe 3.
	answer, reach, err := b.svc.PostNote(ctx, "1", app.NewNote{Text: "yes", Re: ask.ID, From: "1"})
	if err != nil {
		t.Fatal(err)
	}
	if answer.Kind != domain.NoteAnswer || answer.Re != ask.ID {
		t.Errorf("answer = %+v", answer)
	}
	if len(reach) != 1 || reach[0].Universe != "3" || reach[0].Why != "answers "+ask.ID {
		t.Errorf("answer reach = %+v", reach)
	}

	inbox := func(name string) []string {
		es, err := b.svc.Inbox(name, app.FeedFilter{})
		if err != nil {
			t.Fatal(err)
		}
		var out []string
		for _, e := range es {
			out = append(out, e.Universe+"/"+e.Note.ID+" "+e.Why)
		}
		return out
	}
	if got, want := inbox("1"), []string{"1/" + ask.ID + " from 3"}; !reflect.DeepEqual(got, want) {
		t.Errorf("inbox 1 = %v, want %v", got, want)
	}
	if got, want := inbox("2"), []string{"1/" + intent.ID + " about invoices"}; !reflect.DeepEqual(got, want) {
		t.Errorf("inbox 2 = %v, want %v", got, want)
	}
	if got, want := inbox("3"), []string{"1/" + answer.ID + " answers " + ask.ID}; !reflect.DeepEqual(got, want) {
		t.Errorf("inbox 3 = %v, want %v", got, want)
	}

	feed, err := b.svc.Feed(app.FeedFilter{Kinds: []string{"intent", "ask"}})
	if err != nil || len(feed) != 2 || feed[0].Note.ID != intent.ID || feed[1].Note.ID != ask.ID {
		t.Errorf("feed = %+v %v", feed, err)
	}

	if _, _, err := b.svc.PostNote(ctx, "1", app.NewNote{Text: "x", Kind: "rant"}); err == nil {
		t.Error("a kind nobody knows was taken")
	}
	if _, _, err := b.svc.PostNote(ctx, "1", app.NewNote{Text: "x", Re: "n99"}); err == nil {
		t.Error("an answer to no note was taken")
	}
	if got, _ := b.svc.Watch("2", []string{"api"}, false); !reflect.DeepEqual(got, []string{"invoices"}) {
		t.Errorf("unwatch = %v", got)
	}
}
