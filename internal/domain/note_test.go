package domain

import (
	"strings"
	"testing"
)

func TestTopicsAreComparedAsWritten(t *testing.T) {
	if got := Topics("API, #invoices", "api", " auth "); strings.Join(got, " ") != "api invoices auth" {
		t.Errorf("topics = %v", got)
	}
	if k, err := ParseNoteKind(" Intent "); err != nil || k != NoteIntent {
		t.Errorf("kind = %q %v", k, err)
	}
}
