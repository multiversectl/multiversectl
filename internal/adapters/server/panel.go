package server

import (
	"cmp"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strconv"
	"strings"

	"github.com/multiversectl/multiversectl/internal/app"
	"github.com/multiversectl/multiversectl/internal/domain"
)

// The side panel of a universe asks for these when it opens and stops when it
// closes: nothing here runs for a universe nobody is looking at. All three are
// reads, so they work in --read-only too; they name containers by the app and
// service they belong to and the backend looks the container up among the
// universe's own, so a page cannot ask for any other.

// maxLogStreams bounds the log streams held open at once, each of which is a
// docker process and a connection.
const maxLogStreams = 12

func (s *Server) containers(w http.ResponseWriter, r *http.Request) {
	project, universe := r.URL.Query().Get("multiverse"), r.URL.Query().Get("universe")
	if project == "" || universe == "" {
		fail(w, http.StatusBadRequest, "multiverse and universe are required")
		return
	}
	ctx, cancel := s.ctx(r)
	defer cancel()
	rows, err := s.b.Containers(ctx, project, universe)
	if err != nil {
		failErr(w, err)
		return
	}
	reply(w, map[string]any{"containers": rows})
}

func (s *Server) stats(w http.ResponseWriter, r *http.Request) {
	project, universe := r.URL.Query().Get("multiverse"), r.URL.Query().Get("universe")
	if project == "" || universe == "" {
		fail(w, http.StatusBadRequest, "multiverse and universe are required")
		return
	}
	ctx, cancel := s.ctx(r)
	defer cancel()
	rows, err := s.b.Stats(ctx, project, universe)
	if err != nil {
		failErr(w, err)
		return
	}
	reply(w, map[string]any{"stats": rows})
}

// notes is a universe's journal: a GET reads it, and a POST adds, changes or
// removes one line. The write is the only one in the panel, and it goes
// through the same guards as every other POST — refused on a read-only server,
// and only with the CSRF header.
func (s *Server) notes(w http.ResponseWriter, r *http.Request) {
	project, universe := r.URL.Query().Get("multiverse"), r.URL.Query().Get("universe")
	var req noteRequest
	write := r.Method == http.MethodPost
	if write {
		// A note is prose, so this one request may be longer than the rest;
		// what a journal takes is domain.NoteLimit, and the slack is the
		// envelope around it.
		if !decodeBody(w, r, &req, domain.NoteLimit, "a note to add, change or remove is required",
			fmt.Sprintf("that note is too long: a note is at most %d characters", domain.NoteLimit)) {
			return
		}
		project, universe = cmp.Or(req.Multiverse, project), cmp.Or(req.Universe, universe)
		req.Multiverse, req.Universe = project, universe
	}
	if project == "" || universe == "" {
		fail(w, http.StatusBadRequest, "multiverse and universe are required")
		return
	}
	ctx, cancel := s.ctx(r)
	defer cancel()
	// A write answers with the journal as it stands after it, so the page that
	// wrote need not ask again; the fleet it reads is unchanged either way.
	var notes []noteView
	var err error
	if write {
		notes, err = s.b.Note(ctx, req)
	} else {
		notes, err = s.b.Notes(ctx, project, universe)
	}
	if err != nil {
		failErr(w, err)
		return
	}
	reply(w, map[string]any{"notes": notes})
}

// code is one universe's repositories. It is its own request because it costs
// a handful of git calls and a call to a hosting service per repository, which
// the fleet listing is polled far too often to carry.
func (s *Server) code(w http.ResponseWriter, r *http.Request) {
	project, universe := r.URL.Query().Get("multiverse"), r.URL.Query().Get("universe")
	if project == "" || universe == "" {
		fail(w, http.StatusBadRequest, "multiverse and universe are required")
		return
	}
	ctx, cancel := s.ctx(r)
	defer cancel()
	v, err := s.b.Code(ctx, project, universe, r.URL.Query().Get("fetch") == "1")
	if err != nil {
		failErr(w, err)
		return
	}
	reply(w, v)
}

// config is the manifest a universe uses, with the one it was last started with
// beside it: a read, like the rest of the panel.
func (s *Server) config(w http.ResponseWriter, r *http.Request) {
	project, universe := r.URL.Query().Get("multiverse"), r.URL.Query().Get("universe")
	if project == "" || universe == "" {
		fail(w, http.StatusBadRequest, "multiverse and universe are required")
		return
	}
	ctx, cancel := s.ctx(r)
	defer cancel()
	v, err := s.b.Config(ctx, project, universe)
	if err != nil {
		failErr(w, err)
		return
	}
	reply(w, v)
}

// diff is the files of one repository's change, or with a file, that file's
// diff. A read, like the rest of the panel, and it names no path of its own:
// the backend only answers for files that are in the change.
func (s *Server) file(w http.ResponseWriter, r *http.Request) {
	if r.Method == http.MethodPost {
		s.saveFile(w, r)
		return
	}
	q := r.URL.Query()
	project, universe, repo, file := q.Get("multiverse"), q.Get("universe"), q.Get("repo"), q.Get("file")
	if project == "" || universe == "" || repo == "" || file == "" {
		fail(w, http.StatusBadRequest, "multiverse, universe, repo and file are required")
		return
	}
	ctx, cancel := s.ctx(r)
	defer cancel()
	v, err := s.b.File(ctx, project, universe, repo, file)
	if err != nil {
		failErr(w, err)
		return
	}
	reply(w, v)
}

func (s *Server) diff(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	project, universe, repo, scope := q.Get("multiverse"), q.Get("universe"), q.Get("repo"), q.Get("scope")
	if project == "" || universe == "" || repo == "" {
		fail(w, http.StatusBadRequest, "multiverse, universe and repo are required")
		return
	}
	if scope == "" {
		scope = app.ScopeBranch
	}
	if scope != app.ScopeBranch && scope != app.ScopeUncommitted {
		fail(w, http.StatusBadRequest, "scope is branch or uncommitted")
		return
	}
	base := q.Get("base")
	ctx, cancel := s.ctx(r)
	defer cancel()
	if file := q.Get("file"); file != "" {
		v, err := s.b.Patch(ctx, project, universe, repo, scope, base, file)
		if err != nil {
			failErr(w, err)
			return
		}
		reply(w, v)
		return
	}
	v, err := s.b.Diff(ctx, project, universe, repo, scope, base)
	if err != nil {
		failErr(w, err)
		return
	}
	reply(w, v)
}

// fleetStats is every running container of every installed multiverse, or of one
// when the page asks for one: the stats view plots the whole machine.
func (s *Server) fleetStats(w http.ResponseWriter, r *http.Request) {
	ctx, cancel := s.ctx(r)
	defer cancel()
	v, err := s.b.FleetStats(ctx, r.URL.Query().Get("multiverse"))
	if err != nil {
		failErr(w, err)
		return
	}
	reply(w, v)
}

// failErr says 404 for something that is not there and 500 for everything
// else, so a page can tell a typo from a runtime that is down.
func failErr(w http.ResponseWriter, err error) {
	if errors.Is(err, domain.ErrNotFound) {
		fail(w, http.StatusNotFound, err.Error())
		return
	}
	// What the caller asked for cannot be done however often it is asked: an
	// empty note, one too long. That is the request's fault, not the server's.
	if errors.Is(err, domain.ErrInvalid) {
		fail(w, http.StatusBadRequest, err.Error())
		return
	}
	fail(w, http.StatusInternalServerError, err.Error())
}

// logs streams a service's log as plain text, one flush per write so a followed
// log shows as it happens. The request's own context ends it: closing the panel
// aborts the fetch, which kills the docker process behind it.
func (s *Server) logs(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	project, universe, appKey, service := q.Get("multiverse"), q.Get("universe"), q.Get("app"), q.Get("service")
	if project == "" || universe == "" || appKey == "" || service == "" {
		fail(w, http.StatusBadRequest, "multiverse, universe, app and service are required")
		return
	}
	tail, _ := strconv.Atoi(q.Get("tail"))
	follow := q.Get("follow") == "1"

	select {
	case s.logSlots <- struct{}{}:
		defer func() { <-s.logSlots }()
	default:
		fail(w, http.StatusTooManyRequests, "too many logs are open; close one")
		return
	}

	ctx := r.Context()
	if !follow {
		var cancel func()
		ctx, cancel = s.ctx(r)
		defer cancel()
	}
	h := w.Header()
	h.Set("Content-Type", "text/plain; charset=utf-8")
	h.Set("X-Accel-Buffering", "no")
	fw := &flushWriter{w: w, rc: http.NewResponseController(w)}
	if err := s.b.Logs(ctx, project, universe, appKey, service, tail, follow, fw); err != nil {
		if !fw.wrote {
			failErr(w, err)
			return
		}
		_, _ = fw.Write([]byte("\n[logs stopped: " + err.Error() + "]\n"))
	}
}

// flushWriter sends each write on at once.
type flushWriter struct {
	w     http.ResponseWriter
	rc    *http.ResponseController
	wrote bool
}

func (f *flushWriter) Write(p []byte) (int, error) {
	f.wrote = true
	n, err := f.w.Write(p)
	_ = f.rc.Flush()
	return n, err
}

// decodeBody reads a POST's JSON into v, for at most text bytes of text in it:
// JSON can take six bytes for one (a control character is written \u0000),
// and the envelope its own. The limits on the text itself are kept where it is
// used, after decoding. A body too large is a 413 saying tooLarge, one that
// is not JSON a 400 saying required; false means the answer is written.
func decodeBody(w http.ResponseWriter, r *http.Request, v any, text int, required, tooLarge string) bool {
	err := json.NewDecoder(http.MaxBytesReader(w, r.Body, int64(6*text+maxReqBody))).Decode(v)
	if err == nil {
		return true
	}
	var big *http.MaxBytesError
	if errors.As(err, &big) {
		fail(w, http.StatusRequestEntityTooLarge, tooLarge)
	} else {
		fail(w, http.StatusBadRequest, required)
	}
	return false
}

// saveFile is the editor's write: a POST, so the guard has refused it already
// on a read-only server and without the CSRF header. A file that moved on
// since the editor read it is a conflict, answered with what it is now.
func (s *Server) saveFile(w http.ResponseWriter, r *http.Request) {
	var req saveRequest
	if !decodeBody(w, r, &req, app.MaxFileBytes, "a file and its new text are required",
		"that file is too large to save here: at most "+strconv.Itoa(app.MaxFileBytes)+" bytes") {
		return
	}
	if req.Multiverse == "" || req.Universe == "" || req.Repo == "" || req.File == "" {
		fail(w, http.StatusBadRequest, "multiverse, universe, repo and file are required")
		return
	}
	ctx, cancel := s.ctx(r)
	defer cancel()
	v, err := s.b.SaveFile(ctx, req)
	if errors.Is(err, app.ErrFileChanged) {
		failWith(w, http.StatusConflict, map[string]any{"error": err.Error(), "current": v})
		return
	}
	if err != nil {
		failErr(w, err)
		return
	}
	reply(w, v)
}

// comments are the remarks on a universe's code: a GET reads them all, a POST
// adds, answers, settles or removes one, and answers with them all after it.
func (s *Server) comments(w http.ResponseWriter, r *http.Request) {
	project, universe := r.URL.Query().Get("multiverse"), r.URL.Query().Get("universe")
	var req commentRequest
	write := r.Method == http.MethodPost
	if write {
		if !decodeBody(w, r, &req, domain.NoteLimit+domain.CommentQuoteLimit, "a comment to add or change is required",
			"that comment is too long: at most "+strconv.Itoa(domain.NoteLimit)+" characters") {
			return
		}
		project, universe = cmp.Or(req.Multiverse, project), cmp.Or(req.Universe, universe)
		req.Multiverse, req.Universe = project, universe
	}
	if project == "" || universe == "" {
		fail(w, http.StatusBadRequest, "multiverse and universe are required")
		return
	}
	ctx, cancel := s.ctx(r)
	defer cancel()
	var list []commentView
	var err error
	if write {
		list, err = s.b.Comment(ctx, req)
	} else {
		list, err = s.b.Comments(ctx, project, universe)
	}
	if err != nil {
		failErr(w, err)
		return
	}
	reply(w, map[string]any{"comments": list})
}

// agents lists a universe's coding agents (GET), or sends one a message (POST):
// some text, or the comments waiting in the universe.
func (s *Server) agents(w http.ResponseWriter, r *http.Request) {
	ctx, cancel := s.ctx(r)
	defer cancel()
	if r.Method != http.MethodPost {
		q := r.URL.Query()
		if q.Get("multiverse") == "" || q.Get("universe") == "" {
			fail(w, http.StatusBadRequest, "multiverse and universe are required")
			return
		}
		v, err := s.b.Agents(ctx, q.Get("multiverse"), q.Get("universe"))
		if err != nil {
			failErr(w, err)
			return
		}
		reply(w, v)
		return
	}
	var req promptRequest
	if !decodeBody(w, r, &req, domain.NoteLimit, "a message for an agent is required",
		"that message is too long: at most "+strconv.Itoa(domain.NoteLimit)+" characters") {
		return
	}
	if req.Multiverse == "" || req.Universe == "" || req.ID == "" {
		fail(w, http.StatusBadRequest, "multiverse, universe and the agent's id are required")
		return
	}
	if req.Action == "" && strings.TrimSpace(req.Text) == "" && !req.Waiting {
		fail(w, http.StatusBadRequest, "a message for an agent is required")
		return
	}
	queued, err := s.b.PromptAgent(ctx, req)
	if err != nil {
		failErr(w, err)
		return
	}
	reply(w, map[string]any{"sent": true, "queued": queued})
}

// agentScreen is what one of a universe's agents shows in its terminal lately:
// the conversation, read where it happens. Only a universe's own agents, and
// not on a read-only server, which may be shown to others: a terminal holds
// whatever passed through it.
func (s *Server) agentScreen(w http.ResponseWriter, r *http.Request) {
	if s.o.ReadOnly {
		fail(w, http.StatusForbidden, "this server is read-only: it does not show the agents' terminals")
		return
	}
	ctx, cancel := s.ctx(r)
	defer cancel()
	q := r.URL.Query()
	if q.Get("multiverse") == "" || q.Get("universe") == "" || q.Get("id") == "" {
		fail(w, http.StatusBadRequest, "multiverse, universe and the agent's id are required")
		return
	}
	lines, _ := strconv.Atoi(q.Get("lines"))
	v, err := s.b.AgentScreen(ctx, q.Get("multiverse"), q.Get("universe"), q.Get("id"), lines)
	if err != nil {
		failErr(w, err)
		return
	}
	reply(w, v)
}

// appOrder reads, or keeps, the order chosen for a multiverse's apps and the
// services inside each: kept on this machine, so every universe of the
// multiverse, in any browser, is shown in it.
func (s *Server) appOrder(w http.ResponseWriter, r *http.Request) {
	mv := r.URL.Query().Get("multiverse")
	if mv == "" {
		fail(w, http.StatusBadRequest, "multiverse is required")
		return
	}
	if r.Method != http.MethodPost {
		o, err := s.b.AppOrder(mv)
		if err != nil {
			failErr(w, err)
			return
		}
		reply(w, orderView(o))
		return
	}
	var o app.AppOrder
	// As many names as an order may hold, each a name's most and its quotes:
	// decodeBody allows six times the text given, for escapes.
	if !decodeBody(w, r, &o, app.MaxOrderedNames*20, "an order is required", "the order is too large") {
		return
	}
	if err := s.b.SetAppOrder(mv, o); err != nil {
		failErr(w, err)
		return
	}
	reply(w, orderView(o))
}

// orderView answers lists, never null, so the page reads one shape.
func orderView(o app.AppOrder) app.AppOrder {
	if o.Apps == nil {
		o.Apps = []string{}
	}
	if o.Services == nil {
		o.Services = map[string][]string{}
	}
	return o
}

// settings reads (GET) or changes (POST) the machine's settings.
func (s *Server) settings(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		reply(w, s.b.Settings())
		return
	}
	var v settingsView
	if !decodeBody(w, r, &v, 0, "settings are required", "settings are required") {
		return
	}
	got, err := s.b.SetSettings(v)
	if err != nil {
		failErr(w, err)
		return
	}
	reply(w, got)
}
