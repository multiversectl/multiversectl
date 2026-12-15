package server

import (
	"bufio"
	"cmp"
	"context"
	"fmt"
	"io"
	"net/http"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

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

// languageServer is how a language's files are served: the id the protocol
// names it by, and the servers tried, first found first.
type languageServer struct {
	id      string
	servers [][]string
}

var (
	typescript = [][]string{{"typescript-language-server", "--stdio"}}
	python     = [][]string{{"pyright-langserver", "--stdio"}, {"basedpyright-langserver", "--stdio"}, {"pylsp"}}
	clang      = [][]string{{"clangd"}}
)

// languageServers are the languages the editor can have a server for, by
// file extension. The page asks with the file's path, so this is the only list.
var languageServers = map[string]languageServer{
	".go": {"go", [][]string{{"gopls"}}},
	".ts": {"typescript", typescript}, ".mts": {"typescript", typescript}, ".cts": {"typescript", typescript}, ".tsx": {"typescriptreact", typescript},
	".js": {"javascript", typescript}, ".mjs": {"javascript", typescript}, ".cjs": {"javascript", typescript}, ".jsx": {"javascriptreact", typescript},
	".py": {"python", python}, ".rs": {"rust", [][]string{{"rust-analyzer"}}},
	".c": {"c", clang}, ".h": {"c", clang}, ".cc": {"cpp", clang}, ".cpp": {"cpp", clang}, ".hpp": {"cpp", clang},
	".java": {"java", [][]string{{"jdtls"}}}, ".rb": {"ruby", [][]string{{"ruby-lsp"}}}, ".php": {"php", [][]string{{"intelephense", "--stdio"}}},
	".yaml": {"yaml", [][]string{{"yaml-language-server", "--stdio"}}}, ".yml": {"yaml", [][]string{{"yaml-language-server", "--stdio"}}},
	".json": {"json", [][]string{{"vscode-json-language-server", "--stdio"}}},
	".css":  {"css", [][]string{{"vscode-css-language-server", "--stdio"}}}, ".scss": {"scss", [][]string{{"vscode-css-language-server", "--stdio"}}},
	".html": {"html", [][]string{{"vscode-html-language-server", "--stdio"}}},
	".sh":   {"shellscript", [][]string{{"bash-language-server", "start"}}}, ".bash": {"shellscript", [][]string{{"bash-language-server", "start"}}},
}

// lookPath is exec.LookPath; tests replace it.
var lookPath = exec.LookPath

// serverFor is the command for a file and its language's id, or why there is none.
func serverFor(path string) (cmd []string, id string, err error) {
	ext := strings.ToLower(filepath.Ext(path))
	ls, ok := languageServers[ext]
	if !ok {
		return nil, "", fmt.Errorf("no language server is known for %s files", cmp.Or(ext, "these"))
	}
	var names []string
	for _, c := range ls.servers {
		if p, err := lookPath(c[0]); err == nil {
			return append([]string{p}, c[1:]...), ls.id, nil
		}
		names = append(names, c[0])
	}
	return nil, "", fmt.Errorf("no language server for %s is installed: install %s", ls.id, strings.Join(names, " or "))
}

// lsp answers GET with whether a server is there for the language, and a
// websocket upgrade by running it.
func (s *Server) lsp(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	project, universe, repo, path := q.Get("multiverse"), q.Get("universe"), q.Get("repo"), q.Get("path")
	if s.o.ReadOnly {
		fail(w, http.StatusForbidden, "this server is read-only: it runs no language server")
		return
	}
	if project == "" || universe == "" || repo == "" || path == "" {
		fail(w, http.StatusBadRequest, "multiverse, universe, repo and path are required")
		return
	}
	cmdline, langID, err := serverFor(path)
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
		reply(w, map[string]any{"server": filepath.Base(cmdline[0]), "root": dir, "languageId": langID})
		return
	}
	conn, err := websocket.Accept(w, r, nil)
	if err != nil {
		return
	}
	defer conn.CloseNow()
	conn.SetReadLimit(32 << 20)
	if err := runLanguageServer(r.Context(), conn, dir, cmdline); err != nil {
		conn.Close(websocket.StatusInternalError, closeReason(err.Error()))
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

// closeReason is a reason a websocket close frame can carry: at most 123
// bytes, cut at a character.
func closeReason(s string) string {
	n := 120
	if len(s) <= n {
		return s
	}
	for n > 0 && !utf8.RuneStart(s[n]) {
		n--
	}
	return s[:n]
}
