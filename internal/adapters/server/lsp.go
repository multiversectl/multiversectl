package server

import (
	"bufio"
	"context"
	"fmt"
	"io"
	"net/http"
	"os/exec"
	"strconv"
	"strings"
	"time"

	"github.com/coder/websocket"
)

// Language servers for the editor
//
// The page's editor can ask for a language server, when the person turned it
// on in Settings: one is started for the file's language in the repository's
// checkout, if it is installed on this machine, and its messages pass through a
// websocket as they are, one JSON message to a frame. It stops when the page
// closes the socket. A read-only server starts none: a language server runs code
// (gopls runs go list, which can run the build's tools).

// languageServers are the servers tried for each language, first found first.
var languageServers = map[string][][]string{
	"go":         {{"gopls"}},
	"typescript": {{"typescript-language-server", "--stdio"}},
	"javascript": {{"typescript-language-server", "--stdio"}},
	"python":     {{"pyright-langserver", "--stdio"}, {"basedpyright-langserver", "--stdio"}, {"pylsp"}},
	"rust":       {{"rust-analyzer"}},
	"c":          {{"clangd"}},
	"cpp":        {{"clangd"}},
	"java":       {{"jdtls"}},
	"ruby":       {{"ruby-lsp"}},
	"php":        {{"intelephense", "--stdio"}},
	"yaml":       {{"yaml-language-server", "--stdio"}},
	"json":       {{"vscode-json-language-server", "--stdio"}},
	"css":        {{"vscode-css-language-server", "--stdio"}},
	"html":       {{"vscode-html-language-server", "--stdio"}},
	"bash":       {{"bash-language-server", "start"}},
}

// lookPath is exec.LookPath; tests replace it.
var lookPath = exec.LookPath

// languageServer is the command for a language, or why there is none.
func languageServer(lang string) ([]string, error) {
	cands, ok := languageServers[lang]
	if !ok {
		return nil, fmt.Errorf("no language server is known for %s", lang)
	}
	var names []string
	for _, c := range cands {
		if p, err := lookPath(c[0]); err == nil {
			return append([]string{p}, c[1:]...), nil
		}
		names = append(names, c[0])
	}
	return nil, fmt.Errorf("no language server for %s is installed: install %s", lang, strings.Join(names, " or "))
}

// lsp answers GET with whether a server is there for the language, and a
// websocket upgrade by running it.
func (s *Server) lsp(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	project, universe, repo, lang := q.Get("multiverse"), q.Get("universe"), q.Get("repo"), q.Get("lang")
	if s.o.ReadOnly {
		fail(w, http.StatusForbidden, "this server is read-only: it runs no language server")
		return
	}
	if project == "" || universe == "" || repo == "" || lang == "" {
		fail(w, http.StatusBadRequest, "multiverse, universe, repo and lang are required")
		return
	}
	cmdline, err := languageServer(lang)
	if err != nil {
		fail(w, http.StatusNotFound, err.Error())
		return
	}
	ctx, cancel := s.ctx(r)
	dir, err := s.b.CheckoutDir(ctx, project, universe, repo)
	cancel()
	if err != nil {
		failErr(w, err)
		return
	}
	if !strings.EqualFold(r.Header.Get("Upgrade"), "websocket") {
		reply(w, map[string]any{"server": cmdline[0], "root": dir})
		return
	}
	conn, err := websocket.Accept(w, r, nil)
	if err != nil {
		return
	}
	defer conn.CloseNow()
	conn.SetReadLimit(32 << 20)
	if err := runLanguageServer(r.Context(), conn, dir, cmdline); err != nil {
		conn.Close(websocket.StatusInternalError, clip(err.Error(), 120))
		return
	}
	conn.Close(websocket.StatusNormalClosure, "")
}

// runLanguageServer starts the server in dir and passes messages both ways
// until either side stops.
func runLanguageServer(ctx context.Context, conn *websocket.Conn, dir string, cmdline []string) error {
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	cmd := exec.CommandContext(ctx, cmdline[0], cmdline[1:]...)
	cmd.Dir = dir
	cmd.WaitDelay = 2 * time.Second
	in, err := cmd.StdinPipe()
	if err != nil {
		return err
	}
	out, err := cmd.StdoutPipe()
	if err != nil {
		return err
	}
	if err := cmd.Start(); err != nil {
		return err
	}
	defer func() { cancel(); _ = cmd.Wait() }()

	// The server's messages, unframed, to the page.
	done := make(chan error, 1)
	go func() {
		br := bufio.NewReader(out)
		for {
			msg, err := readLSP(br)
			if err != nil {
				done <- err
				return
			}
			if err := conn.Write(ctx, websocket.MessageText, msg); err != nil {
				done <- err
				return
			}
		}
	}()
	// The page's, framed, to the server.
	go func() {
		for {
			_, msg, err := conn.Read(ctx)
			if err != nil {
				done <- err
				return
			}
			if _, err := fmt.Fprintf(in, "Content-Length: %d\r\n\r\n%s", len(msg), msg); err != nil {
				done <- err
				return
			}
		}
	}()
	err = <-done
	if err == io.EOF || websocket.CloseStatus(err) != -1 || ctx.Err() != nil {
		return nil
	}
	return err
}

// readLSP reads one message of the base protocol: headers, a blank line, and
// as many bytes as Content-Length says.
func readLSP(br *bufio.Reader) ([]byte, error) {
	n := -1
	for {
		line, err := br.ReadString('\n')
		if err != nil {
			return nil, err
		}
		line = strings.TrimRight(line, "\r\n")
		if line == "" {
			break
		}
		if k, v, ok := strings.Cut(line, ":"); ok && strings.EqualFold(strings.TrimSpace(k), "Content-Length") {
			if n, err = strconv.Atoi(strings.TrimSpace(v)); err != nil {
				return nil, fmt.Errorf("a language server said Content-Length %q", v)
			}
		}
	}
	if n < 0 || n > 64<<20 {
		return nil, fmt.Errorf("a language server sent a message of %d bytes", n)
	}
	msg := make([]byte, n)
	_, err := io.ReadFull(br, msg)
	return msg, err
}

func clip(s string, n int) string {
	if len(s) > n {
		return s[:n]
	}
	return s
}
