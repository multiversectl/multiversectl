package cli

import (
	"strings"
	"testing"
)

// Claude Code's Stop hook says which session stopped, and whether a stop hook
// already kept it going: the session is whose messages to hand over.
func TestTheStopHookInputIsRead(t *testing.T) {
	in := readHookInput(strings.NewReader(`{"session_id":"s1","stop_hook_active":true,"cwd":"/m"}`))
	if in.Session != "s1" || !in.Active {
		t.Errorf("read %+v", in)
	}
	if in := readHookInput(strings.NewReader("not json")); in.Session != "" || in.Active {
		t.Errorf("garbage read as %+v", in)
	}
}
