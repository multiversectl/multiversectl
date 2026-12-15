package cli

import (
	"bytes"
	"context"
	"io"
	"strings"
	"testing"
	"time"

	"github.com/spf13/cobra"
	"github.com/spf13/pflag"

	"github.com/multiversectl/multiversectl/internal/app"
	"github.com/multiversectl/multiversectl/internal/domain"
)

func TestParseBranches(t *testing.T) {
	all, byRepo, err := parseBranches([]string{"api=feature/login", "web=main"})
	if err != nil || all != "" || byRepo["api"] != "feature/login" || byRepo["web"] != "main" {
		t.Fatalf("got %q, %v, %v", all, byRepo, err)
	}
	// A bare name is every repository; a pair alongside it overrides one.
	all, byRepo, err = parseBranches([]string{"feat/invoicing", "web=main"})
	if err != nil || all != "feat/invoicing" || byRepo["web"] != "main" {
		t.Fatalf("got %q, %v, %v", all, byRepo, err)
	}
	for _, bad := range []string{"=x", "api="} {
		if _, _, err := parseBranches([]string{bad}); err == nil {
			t.Errorf("%q: want an error", bad)
		}
	}
}

func TestExportLineEscapesQuotes(t *testing.T) {
	if got, want := exportLine("A", "it's $HOME"), `export A='it'\''s $HOME'`; got != want {
		t.Fatalf("got %s, want %s", got, want)
	}
}

func lsFixture() []app.Summary {
	return []app.Summary{
		{Name: "1", Slug: "u1", Project: "acme-u1", Domain: "example.test", Running: 2,
			Branches: map[string]string{"api": "u1", "docs": "u1"},
			Dir:      "/w/universes/1",
			Checkouts: []app.Checkout{
				{Repo: "api", Branch: "u1", Path: "/w/universes/1/api", App: "api"},
				{Repo: "docs", Branch: "u1", Path: "/w/universes/1/docs"},
			},
			Apps: []app.AppSummary{{Key: "api", Repo: "api", Branch: "u1", Running: 2,
				Path:     "/w/universes/1/api",
				Project:  "acme-u1-api",
				Expected: 3,
				Volumes:  []string{"acme-u1-api_postgres_data"},
				URLs:     []app.HostURL{{Host: "api", Service: "web", URL: "http://api-u1.example.test"}},
				Services: []app.ServiceStatus{
					{Name: "web", State: app.StateRunning, Detail: "Up 2 hours"},
					{Name: "db", State: app.StateRunning, Detail: "Up 2 hours", Published: "0.0.0.0:5432->5432/tcp"},
					{Name: "mailpit", State: app.StateNotUp},
					{Name: "celery-worker", State: app.StateOptional, Detail: "--with celery"},
				}}}},
		{Name: "fix/login", Slug: "fix-login", Project: "acme-fix-login", Domain: "example.test",
			Branches:  map[string]string{"api": "u2"},
			Dir:       "/w/universes/fix-login",
			Checkouts: []app.Checkout{{Repo: "api", Branch: "fix/login", Path: "/w/universes/fix-login/api", App: "api"}},
			Apps: []app.AppSummary{{Key: "api", Repo: "api", Branch: "fix/login",
				Path: "/w/universes/fix-login/api", Project: "acme-fix-login-api"}}},
	}
}

func TestLsTableSeparatesUniverses(t *testing.T) {
	var buf bytes.Buffer
	lsTable(NewOutput(&buf, false), lsFixture(), false)
	out := buf.String()

	if n := strings.Count(out, "─"); n == 0 {
		t.Error("want a rule under each universe's title")
	}
	if !strings.Contains(out, "\n\nuniverse fix/login") {
		t.Errorf("want a blank line between universes, and the second named as typed:\n%s", out)
	}
	if !strings.Contains(out, "stopped") {
		t.Error("want the second universe marked stopped")
	}
}

// A repository with no app is still checked out, so it must have a row of its
// own rather than being dropped from the table.
func TestLsTableRowForARepoWithoutAnApp(t *testing.T) {
	for _, wide := range []bool{false, true} {
		var buf bytes.Buffer
		lsTable(NewOutput(&buf, false), lsFixture(), wide)
		out := buf.String()
		var row string
		// Only the table itself: the wide shape names worktrees again below.
		body, _, _ := strings.Cut(out, "on disk")
		for _, line := range strings.Split(body, "\n") {
			if strings.HasPrefix(line, "docs") {
				row = line
			}
		}
		if row == "" {
			t.Fatalf("wide=%v: want a row for the docs checkout:\n%s", wide, out)
		}
		for _, want := range []string{"u1", "checkout only"} {
			if !strings.Contains(row, want) {
				t.Errorf("wide=%v: want %q in the checkout row, got %q", wide, want, row)
			}
		}
		// Where the code is belongs to the wide shape, in its own block. The
		// plain one answers which app, which branch and which address, and a
		// column of paths is what made it too wide to read.
		if got := strings.Contains(out, "/w/universes/1/docs"); got != wide {
			t.Errorf("wide=%v: the worktree is named: %v\n%s", wide, got, out)
		}
	}
}

func TestLsWideShowsEveryServiceAndItsVolumes(t *testing.T) {
	var buf bytes.Buffer
	lsTable(NewOutput(&buf, false), lsFixture(), true)
	out := buf.String()

	for _, want := range []string{
		"mailpit",                   // defined, never started
		"not started",               //   and said so
		"off  --with celery",        // off on purpose, with the flag to start it
		"none",                      // a running service publishing no host port
		"0.0.0.0:5432->5432/tcp",    // and one that does
		"on disk",                   // the block naming what the universe owns
		"/w/universes/1/api",        // the worktree the code is in
		"acme-u1-api",               // the app's own compose project
		"acme-u1-api_postgres_data", // the volume, named in full
	} {
		if !strings.Contains(out, want) {
			t.Errorf("want %q in the wide table:\n%s", want, out)
		}
	}
}

func TestParseLsFormatCombines(t *testing.T) {
	for spec, want := range map[string]lsFormat{
		"":                lsFormat{table: true},
		"table":           lsFormat{table: true},
		"wide":            lsFormat{table: true, wide: true},
		"table,wide":      lsFormat{table: true, wide: true},
		"list, wide":      lsFormat{list: true, wide: true},
		"compact":         lsFormat{list: true},
		"table,list,wide": lsFormat{table: true, list: true, wide: true},
	} {
		got, err := parseLsFormat(spec)
		if err != nil || got != want {
			t.Errorf("%q: got %+v, %v; want %+v", spec, got, err, want)
		}
	}
	if _, err := parseLsFormat("table,yaml"); err == nil {
		t.Error("want an error naming the unknown format")
	}
}

func TestShortPathUsesTilde(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	if got, want := shortPath(home+"/w/universes/3/api"), "~/w/universes/3/api"; got != want {
		t.Errorf("got %q, want %q", got, want)
	}
	// A path outside the home directory, and an empty one, are left alone.
	for _, path := range []string{"/srv/universes/3/api", ""} {
		if got := shortPath(path); got != path {
			t.Errorf("shortPath(%q) = %q", path, got)
		}
	}
}

// Every row of a group names its app, so a row is never orphaned from its
// owner and `ls | grep <app>` keeps all of them.
func TestLsRowsNameTheirApp(t *testing.T) {
	for _, wide := range []bool{false, true} {
		var buf bytes.Buffer
		lsTable(NewOutput(&buf, false), lsFixture(), wide)
		body, _, _ := strings.Cut(buf.String(), "on disk")
		var rows, named int
		for _, line := range strings.Split(body, "\n") {
			if line == "" || strings.HasPrefix(line, "APP") || strings.HasPrefix(line, "universe") ||
				strings.HasPrefix(line, "─") || strings.HasPrefix(line, "docs") ||
				strings.HasPrefix(line, "created ") {
				continue
			}
			rows++
			if strings.HasPrefix(line, "api") {
				named++
			}
		}
		if rows == 0 || named != rows {
			t.Errorf("wide=%v: %d of %d rows name their app:\n%s", wide, named, rows, body)
		}
	}
}

// The default answers the question somebody who typed `ls` has: which app, on
// which branch, at which address. Everything else is what -o wide is for.
func TestLsTableIsJustTheAddresses(t *testing.T) {
	var buf bytes.Buffer
	lsTable(NewOutput(&buf, false), lsFixture(), false)
	out := buf.String()

	header := ""
	for _, line := range strings.Split(out, "\n") {
		if strings.HasPrefix(line, "APP") {
			header = line
			break
		}
	}
	if fields := strings.Fields(header); len(fields) != 3 ||
		fields[0] != "APP" || fields[1] != "BRANCH" || fields[2] != "URL" {
		t.Errorf("want app, branch and url alone, got %q", header)
	}
	for _, gone := range []string{"SERVICE", "RUNNING", "PATH", "HOST"} {
		if strings.Contains(header, gone) {
			t.Errorf("%s belongs to -o wide now, got %q", gone, header)
		}
	}
	// What the addresses are for is still there.
	if !strings.Contains(out, "http://api-u1.example.test") {
		t.Errorf("want the addresses:\n%s", out)
	}
}

// A host that is also forwarded to a port has two addresses. They belong on
// one row, beside each other, and the column is there only when one is.
func TestAForwardedAddressSitsBesideTheOneItMirrors(t *testing.T) {
	plain := lsFixture()
	var buf bytes.Buffer
	lsTable(NewOutput(&buf, false), plain, false)
	if strings.Contains(buf.String(), "FORWARDED") {
		t.Errorf("want no column when nothing is forwarded:\n%s", buf.String())
	}

	forwarded := lsFixture()
	apps := forwarded[0].Apps
	apps[0].URLs = append(apps[0].URLs, app.HostURL{
		Host: "api:forward", Service: "web", URL: "http://192.168.1.20:33001",
	})
	buf.Reset()
	lsTable(NewOutput(&buf, false), forwarded, false)
	out := buf.String()

	if !strings.Contains(out, "FORWARDED") {
		t.Fatalf("want the column once something is forwarded:\n%s", out)
	}
	var row string
	for _, line := range strings.Split(out, "\n") {
		if strings.Contains(line, "http://api-u1.example.test") {
			row = line
		}
	}
	if !strings.Contains(row, "http://192.168.1.20:33001") {
		t.Errorf("want both addresses on one row, got %q", row)
	}
	// And not as a row of its own, pretending to be another host.
	if strings.Contains(out, "api:forward") {
		t.Errorf("the marker is plumbing, not something to read:\n%s", out)
	}
}

// start picks the universe without being told when there is no doubt: none
// yet means a new one, exactly one means that one. Several is a question.
func TestStartPicksTheUniverseWhenThereIsNoDoubt(t *testing.T) {
	for _, c := range []struct {
		name string
		have []string
		want string
		asks bool
	}{
		{name: "none yet", have: nil, want: "1"},
		{name: "only one", have: []string{"3"}, want: "3"},
		{name: "several", have: []string{"1", "fix/login"}, asks: true},
	} {
		t.Run(c.name, func(t *testing.T) {
			r := runner{g: &Globals{}, out: NewOutput(io.Discard, false), f: Factory{Prompter: func() app.Prompter { return noTerminal{} }}}
			s := startService(c.have)
			got, err := r.startUniverse(&cobra.Command{}, s, "")
			switch {
			case c.asks && err == nil:
				t.Fatalf("want it to ask, got %q", got)
			case c.asks:
				// And the way out says which flag, since the universe is one.
				if !strings.Contains(err.Error(), "start -u") {
					t.Errorf("want the flag named, got %q", err)
				}
				for _, name := range c.have {
					if !strings.Contains(err.Error(), name) {
						t.Errorf("want %q among the choices, got %q", name, err)
					}
				}
			case err != nil:
				t.Fatalf("startUniverse: %v", err)
			case got != c.want:
				t.Errorf("= %q, want %q", got, c.want)
			}
		})
	}
}

// Naming one skips every question, which is what a script does.
func TestStartTakesTheUniverseItIsGiven(t *testing.T) {
	r := runner{g: &Globals{}, out: NewOutput(io.Discard, false), f: Factory{Prompter: func() app.Prompter { return noTerminal{} }}}
	got, err := r.startUniverse(&cobra.Command{}, startService([]string{"1", "2"}), "2")
	if err != nil || got != "2" {
		t.Fatalf("= %q, %v", got, err)
	}
}

// startService is a project with the given universes and nothing else.
func startService(names []string) *app.Service {
	states := make([]domain.UniverseState, len(names))
	for i, n := range names {
		states[i] = domain.UniverseState{ID: n, Name: n, Branches: map[string]string{"api": "u" + n}}
	}
	m := &domain.Manifest{Name: "acme", Repos: map[string]domain.Repo{"api": {}}}
	return app.New(app.Deps{Store: startStore(states), Git: noBranches{}, Files: nothingOnDisk{}, Out: app.Output(discard{})}, "/w", m, "test")
}

type startStore []domain.UniverseState

func (s startStore) List() ([]domain.UniverseState, error) { return s, nil }
func (s startStore) Load(id string) (domain.UniverseState, error) {
	for _, st := range s {
		if st.ID == id {
			return st, nil
		}
	}
	return domain.UniverseState{}, domain.ErrNotFound
}
func (s startStore) Save(domain.UniverseState) error      { return nil }
func (s startStore) Delete(string) error                  { return nil }
func (s startStore) SaveConfig(string, []byte) error      { return nil }
func (s startStore) LoadConfig(string) ([]byte, error)    { return nil, domain.ErrNotFound }
func (s startStore) Notes(string) ([]domain.Note, error)  { return nil, nil }
func (s startStore) CreateNote(string, domain.Note) error { return nil }
func (s startStore) SaveNote(string, domain.Note) error   { return nil }

type discard struct{}

func (discard) Info(string, ...any)        {}
func (discard) OK(string, ...any)          {}
func (discard) Warn(string, ...any)        {}
func (discard) Plain(string, ...any)       {}
func (discard) Table([]string, [][]string) {}

// noBranches and nothingOnDisk say no universe has left anything behind, so
// the next free number is simply the next one.
type noBranches struct{ app.Git }

func (noBranches) RefExists(context.Context, string, string) (app.RefKind, error) {
	return app.RefNone, nil
}

type nothingOnDisk struct{ app.Files }

func (nothingOnDisk) Exists(string) bool { return false }

// The tree is read off the commands themselves, so the way to test it is
// against them: every command the tool has must be in it, nested where it is
// typed, and the ones that are hidden on purpose must not be.
func TestHelpTreeShowsEveryCommandWhereItIsTyped(t *testing.T) {
	root, _ := New(Factory{})
	var buf bytes.Buffer
	run := runner{g: &Globals{}, out: NewOutput(&buf, false), f: Factory{}}
	cmd := run.helpCmd(root)
	cmd.SetContext(context.Background())
	if err := cmd.Flags().Set("flat", "true"); err != nil {
		t.Fatal(err)
	}
	if err := cmd.RunE(cmd, nil); err != nil {
		t.Fatalf("help --flat: %v", err)
	}
	flat := buf.String()

	for _, want := range []string{
		"start  —", "universe rm  —", "system proxy up  —", "system prune  —", "system footprint  —",
		"system forget  —", "system reset  —", "catalog new  —", "server pair  —", "agents skill install  —",
	} {
		if !strings.Contains(flat, want) {
			t.Errorf("want %q in:\n%s", want, flat)
		}
	}
	// Cobra's own help command is not the tool's.
	if strings.Contains(flat, "\nhelp ") || strings.HasPrefix(flat, "help ") {
		t.Errorf("the help command is plumbing, not part of the tree:\n%s", flat)
	}
}

func TestHelpTreeNestsAndNamesAliases(t *testing.T) {
	root, _ := New(Factory{})
	var buf bytes.Buffer
	run := runner{g: &Globals{}, out: NewOutput(&buf, false), f: Factory{}}
	cmd := run.helpCmd(root)
	cmd.SetContext(context.Background())
	if err := cmd.Flags().Set("tree", "true"); err != nil {
		t.Fatal(err)
	}
	if err := cmd.RunE(cmd, nil); err != nil {
		t.Fatalf("help --tree: %v", err)
	}
	out := buf.String()
	// Aliases, which no help screen puts beside the name they belong to.
	if !strings.Contains(out, "universe (u)") {
		t.Errorf("want universe's alias:\n%s", out)
	}
	// Nested: proxy's commands hang under proxy, which hangs under universe.
	if !strings.Contains(out, "│   ├── proxy") && !strings.Contains(out, "│   │   ├── down") {
		t.Errorf("want proxy's children one level below it:\n%s", out)
	}
	// One column for every description, whatever level it is drawn at.
	var cols []int
	for _, d := range []string{"Print the skill", "Print version, commit", "Stop the proxy"} {
		for _, line := range strings.Split(out, "\n") {
			if i := strings.Index(line, d); i >= 0 {
				cols = append(cols, len([]rune(line[:i])))
			}
		}
	}
	if len(cols) != 3 || cols[0] != cols[1] || cols[1] != cols[2] {
		t.Errorf("descriptions are not in one column: %v\n%s", cols, out)
	}
	if !strings.Contains(out, " commands") {
		t.Errorf("want a count:\n%s", out)
	}
}

// What somebody runs first leads the help, not the housekeeping it is
// alphabetised among.
func TestInitLeadsTheHelp(t *testing.T) {
	root, _ := New(Factory{})
	groups := root.Groups()
	if len(groups) == 0 || groups[0].ID != groupStart {
		t.Fatalf("want the get-started group first, got %+v", groups)
	}
	init, _, err := root.Find([]string{"init"})
	if err != nil || init.GroupID != groupStart {
		t.Errorf("init is in group %q, want %q (%v)", init.GroupID, groupStart, err)
	}
	var help bytes.Buffer
	root.SetOut(&help)
	if err := root.Help(); err != nil {
		t.Fatal(err)
	}
	text := help.String()
	at := strings.Index(text, "init ")
	for _, after := range []string{"server ", "status ", "universe", "cleanup ", "completion ", "catalog "} {
		if i := strings.Index(text, after); i >= 0 && i < at {
			t.Errorf("%q is listed before init:\n%s", after, text)
		}
	}
}

func TestInitLeadsTheTreeAtTheTopLevelOnly(t *testing.T) {
	root, _ := New(Factory{})
	nodes := commandTree(root)
	if len(nodes) == 0 || nodes[0].Name != "init" {
		t.Fatalf("want init first, got %v", nodes)
	}
	// The rest stay alphabetical, so the tree is still easy to look things up in.
	for i := len(startHere) + 1; i < len(nodes); i++ {
		if nodes[i-1].Name > nodes[i].Name {
			t.Errorf("%s comes after %s", nodes[i-1].Name, nodes[i].Name)
		}
	}
	// `catalog new` is a different command and is not pulled to the front of
	// its own group just for sharing a name.
	for _, n := range nodes {
		if n.Name != "project" {
			continue
		}
		if n.Children[0].Name == "init" {
			t.Errorf("project init was pinned too: %v", n.Children)
		}
	}
}

// `universe` is for one project. The proxy there is one of per machine, and
// prune and the footprint walk every installed project, so they live under
// system, where the scope is in the name.
func TestMachineWideCommandsLiveUnderSystem(t *testing.T) {
	root, _ := New(Factory{})
	for _, path := range [][]string{
		{"system", "proxy", "up"}, {"system", "proxy", "down"}, {"system", "proxy", "status"},
		{"system", "prune"}, {"system", "footprint"},
	} {
		c, _, err := root.Find(path)
		if err != nil || c.Name() != path[len(path)-1] || c.Hidden {
			t.Errorf("%v: not found as a visible command (%v)", path, err)
		}
	}
}

func TestTheUpdateLineSaysHowMuchWasMissed(t *testing.T) {
	for _, c := range []struct {
		n    app.UpdateNotice
		want string
	}{
		{app.UpdateNotice{Current: "v0.0.41", Latest: "v0.0.42", Fixes: 1}, "multiversectl v0.0.42 is out (this is v0.0.41; 1 fix since): `multiversectl self-update`"},
		{app.UpdateNotice{Current: "v0.0.41", Latest: "v0.0.44", Fixes: 7}, "multiversectl v0.0.44 is out (this is v0.0.41; 7 fixes since): `multiversectl self-update`"},
		{app.UpdateNotice{Current: "v0.0.30", Latest: "v0.0.43", Fixes: 10, More: true}, "multiversectl v0.0.43 is out (this is v0.0.30; 10+ fixes since): `multiversectl self-update`"},
		{app.UpdateNotice{Current: "v0.0.41", Latest: "v0.0.42", Changes: 2}, "multiversectl v0.0.42 is out (this is v0.0.41; 2 changes since): `multiversectl self-update`"},
		{app.UpdateNotice{Current: "v0.0.41", Latest: "v0.0.42"}, "multiversectl v0.0.42 is out (this is v0.0.41): `multiversectl self-update`"},
	} {
		if got := updateLine(c.n); got != c.want {
			t.Errorf("got %q, want %q", got, c.want)
		}
	}
}

func TestOnlyAReleaseRunByAPersonIsToldToUpdate(t *testing.T) {
	root, _ := New(Factory{})
	find := func(args ...string) *cobra.Command {
		c, _, err := root.Find(args)
		if err != nil {
			t.Fatal(err)
		}
		return c
	}
	released := runner{g: &Globals{}, f: Factory{Version: "v1.0.0", Bare: func(Globals, app.Output) (*app.Service, error) { return nil, nil }}}
	for _, c := range []struct {
		cmd  []string
		want bool
	}{{[]string{"status"}, true}, {[]string{"universe", "ls"}, true}, {[]string{"self-update"}, false}, {[]string{"version"}, false}, {[]string{"update-check"}, false}} {
		if got := released.mayCheckForUpdates(find(c.cmd...)); got != c.want {
			t.Errorf("%v: %v, want %v", c.cmd, got, c.want)
		}
	}
	if (runner{g: &Globals{}, f: Factory{Version: "dev", Bare: released.f.Bare}}).mayCheckForUpdates(find("status")) {
		t.Error("a build from source was told to update")
	}
	t.Setenv(app.UpdateOptOutEnv, "1")
	if released.mayCheckForUpdates(find("status")) {
		t.Error("the opt-out was ignored")
	}
}

// What the command does with a look that is still out: with nothing known it
// waits a moment, with something known it does not wait at all, and a look that
// does not land is handed on rather than left to die with the process.
func TestALookThatIsStillOutIsWaitedForOnlyWhenThereIsNothingToSay(t *testing.T) {
	done := make(chan struct{})
	start := time.Now()
	if lookFinished(done, 0) || time.Since(start) > 50*time.Millisecond {
		t.Error("a command with something to say waited, or saw an unfinished look as done")
	}
	if lookFinished(done, 20*time.Millisecond) {
		t.Error("a look that never landed was called finished")
	}
	go func() { time.Sleep(10 * time.Millisecond); close(done) }()
	if !lookFinished(done, time.Second) {
		t.Error("a look that landed in the grace was missed")
	}
	if !lookFinished(done, 0) {
		t.Error("a finished look was not seen")
	}
}

// TestOneWordPerMeaning holds the commands to one word for each thing they do,
// the same in every group: up and down run and stop, ls lists, sync brings up to
// date, rm takes out. `start` is only the top-level command that installs and
// runs a multiverse, and the only alias is `u`.
func TestOneWordPerMeaning(t *testing.T) {
	root, _ := New(Factory{})
	instead := map[string]string{
		"start": "up", "stop": "down", "list": "ls", "update": "sync", "uninstall": "rm",
		"remove": "rm", "destroy": "rm", "delete": "rm", "create": "new",
	}
	aliases := map[string]bool{"universe u": true}
	var walk func(c *cobra.Command)
	walk = func(c *cobra.Command) {
		for _, k := range c.Commands() {
			if k.Hidden || k.Name() == "help" {
				continue
			}
			if want, ok := instead[k.Name()]; ok && k.CommandPath() != "multiversectl start" {
				t.Errorf("`%s`: the word for this is %q", k.CommandPath(), want)
			}
			for _, a := range k.Aliases {
				path := strings.TrimPrefix(k.CommandPath(), "multiversectl ") + " " + a
				if !aliases[path] {
					t.Errorf("`%s` has the alias %q; keep one name per command", k.CommandPath(), a)
				}
			}
			walk(k)
		}
	}
	walk(root)
}

// A flag of a command's own with the name of a global one hides it: -f stops
// working on that command alone.
func TestNoCommandHidesAGlobalFlag(t *testing.T) {
	root, _ := New(Factory{})
	var walk func(c *cobra.Command)
	walk = func(c *cobra.Command) {
		for _, k := range c.Commands() {
			k.LocalNonPersistentFlags().VisitAll(func(f *pflag.Flag) {
				if g := root.PersistentFlags().Lookup(f.Name); g != nil {
					t.Errorf("`%s --%s` hides the global --%s", k.CommandPath(), f.Name, g.Name)
				}
				if f.Shorthand != "" {
					if g := root.PersistentFlags().ShorthandLookup(f.Shorthand); g != nil {
						t.Errorf("`%s -%s` hides the global -%s (--%s)", k.CommandPath(), f.Shorthand, f.Shorthand, g.Name)
					}
				}
			})
			walk(k)
		}
	}
	walk(root)
}

// A name that was renamed is not run, but its error names the new one, and
// only that: "server start" is `up`, not a near spelling such as `restart`.
func TestAnOldNameSaysTheNewOne(t *testing.T) {
	for old, want := range map[string]string{
		"server start": "did you mean `up`?", "catalog update": "did you mean `sync`?", "catalog list": "did you mean `ls`?",
		"agents skill uninstall": "did you mean `rm`?", "universe checkout": "did you mean `new`?", "universe config": "did you mean `about`?",
		"universe status": "did you mean `ls`?", "universe hooks": "did you mean `about` or `run`?",
	} {
		root, _ := New(Factory{})
		root.SetOut(&bytes.Buffer{})
		root.SetErr(&bytes.Buffer{})
		root.SetArgs(append(strings.Fields(old), "x"))
		err := root.Execute()
		if err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%s: %v, want %q", old, err, want)
		}
	}
}

func (s startStore) Comments(string) ([]domain.Comment, error)  { return nil, nil }
func (s startStore) CreateComment(string, domain.Comment) error { return nil }
func (s startStore) SaveComment(string, domain.Comment) error   { return nil }
