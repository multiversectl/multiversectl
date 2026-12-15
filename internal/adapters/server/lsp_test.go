package server

import (
	"bufio"
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/coder/websocket"
)

func TestALanguageServersMessagesAreReadByTheirLength(t *testing.T) {
	br := bufio.NewReader(strings.NewReader("Content-Length: 7\r\nContent-Type: x\r\n\r\n{\"a\":1}Content-Length: 2\r\n\r\n{}"))
	for _, want := range []string{`{"a":1}`, `{}`} {
		if got, err := readLSP(br); err != nil || string(got) != want {
			t.Fatalf("read %q %v, want %q", got, err, want)
		}
	}
	if _, err := readLSP(bufio.NewReader(strings.NewReader("Content-Length: x\r\n\r\n"))); err == nil {
		t.Error("a bad length was taken")
	}
}

// The page's messages reach the server framed, and its answers come back
// unframed: cat, which says back what it is told, stands in for one.
func TestTheEditorTalksToALanguageServerThroughTheSocket(t *testing.T) {
	languageServers[".echo"] = languageServer{"echo", [][]string{{"cat"}}}
	defer delete(languageServers, ".echo")
	s, _ := serve(t, &fake{}, Options{})
	ts := httptest.NewServer(s.Handler())
	defer ts.Close()
	base := ts.URL + "/api/universe/lsp?multiverse=acme&universe=3&repo=api&path=x"

	req, _ := http.NewRequest(http.MethodGet, base+".cobol", nil)
	req.Header = signedIn()
	if res, err := http.DefaultClient.Do(req); err != nil || res.StatusCode != http.StatusNotFound {
		t.Errorf("an unknown language: %v %v", res.StatusCode, err)
	}

	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	c, _, err := websocket.Dial(ctx, "ws"+strings.TrimPrefix(base, "http")+".echo", &websocket.DialOptions{HTTPHeader: signedIn()})
	if err != nil {
		t.Fatal(err)
	}
	defer c.CloseNow()
	if err := c.Write(ctx, websocket.MessageText, []byte(`{"jsonrpc":"2.0","id":1,"method":"initialize"}`)); err != nil {
		t.Fatal(err)
	}
	if _, msg, err := c.Read(ctx); err != nil || string(msg) != `{"jsonrpc":"2.0","id":1,"method":"initialize"}` {
		t.Errorf("answer %q %v", msg, err)
	}
}

func TestAReadOnlyServerRunsNoLanguageServer(t *testing.T) {
	s, _ := serve(t, &fake{}, Options{ReadOnly: true})
	ts := httptest.NewServer(s.Handler())
	defer ts.Close()
	req, _ := http.NewRequest(http.MethodGet, ts.URL+"/api/universe/lsp?multiverse=acme&universe=3&repo=api&path=main.go", nil)
	req.Header = signedIn()
	if res, err := http.DefaultClient.Do(req); err != nil || res.StatusCode != http.StatusForbidden {
		t.Errorf("read-only: %v %v", res.StatusCode, err)
	}
}
