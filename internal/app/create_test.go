package app_test

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/multiversectl/multiversectl/internal/adapters/fsx"
	"github.com/multiversectl/multiversectl/internal/adapters/gitcli"
	"github.com/multiversectl/multiversectl/internal/adapters/lockfile"
	"github.com/multiversectl/multiversectl/internal/adapters/statestore"
	"github.com/multiversectl/multiversectl/internal/app"
	"github.com/multiversectl/multiversectl/internal/domain"
)

// These tests run against real git: whether a branch really exists, and
// whether it really is checked out somewhere, is exactly what is being decided.

func sh(t *testing.T, dir string, args ...string) string {
	t.Helper()
	cmd := exec.Command("git", append([]string{"-C", dir, "-c", "user.name=T", "-c", "user.email=t@example.test", "-c", "commit.gpgsign=false"}, args...)...)
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("git %v: %v\n%s", args, err, out)
	}
	return strings.TrimSpace(string(out))
}

func commitIn(t *testing.T, dir, file string) {
	t.Helper()
	if err := os.WriteFile(filepath.Join(dir, file), []byte(file), 0o644); err != nil {
		t.Fatal(err)
	}
	sh(t, dir, "add", file)
	sh(t, dir, "commit", "-qm", file)
}

type lines struct{ all []string }

func (l *lines) add(f string, a ...any)   { l.all = append(l.all, fmt.Sprintf(f, a...)) }
func (l *lines) Info(f string, a ...any)  { l.add(f, a...) }
func (l *lines) OK(f string, a ...any)    { l.add(f, a...) }
func (l *lines) Warn(f string, a ...any)  { l.add(f, a...) }
func (l *lines) Plain(f string, a ...any) { l.add(f, a...) }
func (*lines) Table([]string, [][]string) {}
func (l *lines) said(sub string) bool     { return strings.Contains(strings.Join(l.all, "\n"), sub) }

type noRuntime struct{ app.Runtime }

func (noRuntime) Inspect(context.Context, app.RuntimeRequest) (app.ProjectConfig, error) {
	return app.ProjectConfig{}, errors.New("no runtime in a test")
}

// Universe 1 has two containers, one of them up, and a volume.
func (noRuntime) Containers(_ context.Context, prefix string) ([]app.Container, error) {
	if prefix != "acme-u1" {
		return nil, nil
	}
	return []app.Container{{Name: "acme-u1-api-web-1", Status: "Up 2 hours"}, {Name: "acme-u1-api-db-1", Status: "Exited (0) 1 hour ago"}}, nil
}

func (noRuntime) Volumes(_ context.Context, prefix string) ([]app.Volume, error) {
	if prefix != "acme-u1-" {
		return nil, nil
	}
	return []app.Volume{{Name: "acme-u1-api_pgdata"}}, nil
}

// bench is a project of two repositories (api and web), each a clone of its
// own origin, with a Service over them.
type bench struct {
	t       *testing.T
	ws      string
	origins map[string]string
	out     *lines
	svc     *app.Service
}

func newBench(t *testing.T) *bench {
	t.Helper()
	ws := t.TempDir()
	b := &bench{t: t, ws: ws, origins: map[string]string{}, out: &lines{}}
	m := &domain.Manifest{Name: "acme", Domain: "example.test", Repos: map[string]domain.Repo{}}
	for _, key := range []string{"api", "web"} {
		origin := filepath.Join(ws, "_origins", key+".git")
		seed := filepath.Join(ws, "_seeds", key)
		for _, args := range [][]string{{"init", "-q", "--bare", "-b", "main", origin}, {"init", "-q", "-b", "main", seed}} {
			if out, err := exec.Command("git", args...).CombinedOutput(); err != nil {
				t.Fatalf("%v: %s", err, out)
			}
		}
		commitIn(t, seed, "a")
		sh(t, seed, "remote", "add", "origin", origin)
		sh(t, seed, "push", "-q", "origin", "main")
		if out, err := exec.Command("git", "clone", "-q", origin, filepath.Join(ws, key)).CombinedOutput(); err != nil {
			t.Fatalf("%v: %s", err, out)
		}
		b.origins[key] = origin
		m.Repos[key] = domain.Repo{URL: origin}
	}
	b.svc = app.New(app.Deps{
		Git: gitcli.New(nil), Files: fsx.New(), Store: statestore.New(ws), Runtime: noRuntime{}, Out: b.out,
	}, ws, m, "test")
	return b
}

func (b *bench) clone(key string) string { return filepath.Join(b.ws, key) }

func (b *bench) create(in app.CreateInput) (domain.UniverseState, error) {
	b.t.Helper()
	return b.svc.Create(context.Background(), in)
}

// branchesOf lists a clone's branches, local and on origin.
func (b *bench) branchesOf(key string) string {
	b.t.Helper()
	names, err := gitcli.New(nil).Branches(context.Background(), b.clone(key))
	if err != nil {
		b.t.Fatal(err)
	}
	return strings.Join(names, ",")
}

func TestANewUniverseWithNoNameTakesTheNextFreeNumber(t *testing.T) {
	b := newBench(t)
	st, err := b.create(app.CreateInput{})
	if err != nil || st.Name != "1" {
		t.Fatalf("%+v, %v", st, err)
	}
	if st.Branches["api"] != "u1" || st.Branches["web"] != "u1" {
		t.Errorf("branches = %v", st.Branches)
	}
	if len(st.CreatedBranches) != 2 {
		t.Errorf("the universe should remember it started both branches: %v", st.CreatedBranches)
	}
	if st2, err := b.create(app.CreateInput{}); err != nil || st2.Name != "2" {
		t.Fatalf("the second: %+v, %v", st2, err)
	}
}

func TestAutomaticNumbersStepOverLeftoverBranches(t *testing.T) {
	b := newBench(t)
	sh(t, b.clone("api"), "branch", "u1") // left by a universe that was removed
	sh(t, b.clone("web"), "branch", "u2")
	n, skipped, err := b.svc.NextFree(context.Background())
	if err != nil || n != 3 {
		t.Fatalf("next = %d, %v", n, err)
	}
	joined := strings.Join(skipped, "|")
	if !strings.Contains(joined, "1 (branch u1 exists in api)") || !strings.Contains(joined, "2 (branch u2 exists in web)") {
		t.Errorf("it should say why it skipped: %v", skipped)
	}
	st, err := b.create(app.CreateInput{})
	if err != nil || st.Name != "3" {
		t.Fatalf("%+v, %v", st, err)
	}
	if !b.out.said("skipped 1") {
		t.Errorf("the skip should be reported: %v", b.out.all)
	}
}

// A universe named after a branch that exists checks that branch out, as it
// is, wherever it is: `new <branch>` is how a branch is reviewed or carried on.
func TestANamedUniverseChecksOutABranchThatExists(t *testing.T) {
	b := newBench(t)
	sh(t, b.clone("api"), "branch", "u7") // in the clone only

	// And one that only exists on origin, pushed by someone else.
	other := filepath.Join(t.TempDir(), "other")
	if out, err := exec.Command("git", "clone", "-q", b.origins["web"], other).CombinedOutput(); err != nil {
		t.Fatalf("%v %s", err, out)
	}
	sh(t, other, "switch", "-q", "-c", "u7")
	commitIn(t, other, "theirs")
	sh(t, other, "push", "-q", "origin", "u7")

	st, err := b.create(app.CreateInput{Name: "7"})
	if err != nil {
		t.Fatal(err)
	}
	web := filepath.Join(b.ws, "universes", "7", "web")
	if got := sh(t, web, "log", "-1", "--format=%s"); got != "theirs" {
		t.Errorf("web should be on their u7, at %q", got)
	}
	if got := sh(t, filepath.Join(b.ws, "universes", "7", "api"), "branch", "--show-current"); got != "u7" {
		t.Errorf("api should be on u7, is on %q", got)
	}
	if len(st.CreatedBranches) != 0 {
		t.Errorf("it started no branch, so removing it must delete none: %v", st.CreatedBranches)
	}
	if !b.out.said("web: existing branch u7, checked out") {
		t.Errorf("it should say it checked out a branch that was there: %v", b.out.all)
	}
}

// A branch already checked out elsewhere is refused, and nothing is left behind.
func TestABranchCheckedOutElsewhereIsRefused(t *testing.T) {
	b := newBench(t)
	if _, err := b.create(app.CreateInput{Name: "fix/login"}); err != nil {
		t.Fatal(err)
	}
	_, err := b.create(app.CreateInput{Name: "8", Branch: "fix/login"})
	var clash *app.ClashError
	if !errors.As(err, &clash) {
		t.Fatalf("err = %v, want a clash", err)
	}
	for _, want := range []string{`branch "fix/login" is already checked out at`, "nothing was created", "one worktree only"} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("the refusal lacks %q:\n%s", want, err)
		}
	}
	if _, statErr := os.Stat(filepath.Join(b.ws, "universes", "8")); statErr == nil {
		t.Error("a refused universe must leave nothing behind")
	}
}

func TestANewUniverseStartsFromTheBaseYouNameAndFromOriginNotAStaleCopy(t *testing.T) {
	b := newBench(t)
	// origin moves ahead of the clone's own main.
	other := filepath.Join(t.TempDir(), "other")
	if out, err := exec.Command("git", "clone", "-q", b.origins["api"], other).CombinedOutput(); err != nil {
		t.Fatalf("%v %s", err, out)
	}
	sh(t, other, "switch", "-q", "-c", "release")
	commitIn(t, other, "rel")
	sh(t, other, "push", "-q", "origin", "release")
	commitIn(t, other, "rel2")
	sh(t, other, "push", "-q", "origin", "release")

	st, err := b.create(app.CreateInput{Name: "4", Bases: map[string]string{"api": "release"}})
	if err != nil {
		t.Fatal(err)
	}
	dest := filepath.Join(b.ws, "universes", "4", "api")
	if sh(t, dest, "rev-parse", "HEAD") != sh(t, b.clone("api"), "rev-parse", "origin/release") {
		t.Error("the branch should start at origin/release as fetched, not at a stale copy")
	}
	if st.Branches["api"] != "u4" {
		t.Errorf("branches = %v", st.Branches)
	}
	if _, err := b.create(app.CreateInput{Name: "5", Base: "nope"}); err == nil || !strings.Contains(err.Error(), `the base "nope" does not exist`) {
		t.Errorf("a base that is not there: %v", err)
	}
}

func TestACheckoutUniverseWorksOnAnExistingBranch(t *testing.T) {
	b := newBench(t)
	other := filepath.Join(t.TempDir(), "other")
	if out, err := exec.Command("git", "clone", "-q", b.origins["api"], other).CombinedOutput(); err != nil {
		t.Fatalf("%v %s", err, out)
	}
	sh(t, other, "switch", "-q", "-c", "fix/login")
	commitIn(t, other, "fix")
	sh(t, other, "push", "-q", "origin", "fix/login")

	st, err := b.create(app.CreateInput{Checkout: true, Branch: "fix/login"})
	if err != nil {
		t.Fatal(err)
	}
	if st.Name != "fix/login" {
		t.Errorf("a checkout universe is named after its branch: %q", st.Name)
	}
	apiDest := filepath.Join(b.ws, "universes", "fix-login", "api")
	if _, err := os.Stat(filepath.Join(apiDest, "fix")); err != nil {
		t.Error("the api worktree should hold the branch's own commit")
	}
	if sh(t, apiDest, "rev-parse", "--abbrev-ref", "HEAD") != "fix/login" {
		t.Error("api is not on fix/login")
	}
	if len(st.CreatedBranches) != 1 || st.CreatedBranches[0] != "web" {
		t.Errorf("only web's branch was started here; api's was someone's: %v", st.CreatedBranches)
	}
	if sh(t, filepath.Join(b.ws, "universes", "fix-login", "web"), "rev-parse", "--abbrev-ref", "HEAD") != "fix/login" {
		t.Error("web, which lacks the branch, should get one of that name")
	}
}

func TestACheckoutCanLeaveTheReposWithoutTheBranchOnTheirBase(t *testing.T) {
	b := newBench(t)
	sh(t, b.clone("api"), "branch", "feat/only-api")
	st, err := b.create(app.CreateInput{Checkout: true, Branch: "feat/only-api", OnlyExisting: true})
	if err != nil {
		t.Fatal(err)
	}
	web := filepath.Join(b.ws, "universes", st.ID, "web")
	if sh(t, web, "rev-parse", "--abbrev-ref", "HEAD") != "HEAD" {
		t.Error("web should be detached")
	}
	if len(st.CreatedBranches) != 0 {
		t.Errorf("nothing was started: %v", st.CreatedBranches)
	}
	if got := b.branchesOf("web"); got != "main" {
		t.Errorf("web gained branches: %s", got)
	}
}

func TestACheckoutRefusesABranchThatIsInUseOrThatDoesNotExist(t *testing.T) {
	b := newBench(t)
	if _, err := b.create(app.CreateInput{Name: "1"}); err != nil {
		t.Fatal(err)
	}
	_, err := b.create(app.CreateInput{Checkout: true, Branch: "u1", Name: "again"})
	if err == nil || !strings.Contains(err.Error(), `branch "u1" is already checked out at`) || !strings.Contains(err.Error(), "one worktree only") {
		t.Errorf("a branch in another universe: %v", err)
	}
	_, err = b.create(app.CreateInput{Checkout: true, Branch: "tpyo"})
	if err == nil || !strings.Contains(err.Error(), `"tpyo" exists in no repository`) {
		t.Errorf("a typo must not quietly create a branch: %v", err)
	}
	if got := b.branchesOf("api"); strings.Contains(got, "tpyo") {
		t.Errorf("the typo became a branch: %s", got)
	}
}

func TestAFailedCreateTakesBackWhatItAdded(t *testing.T) {
	b := newBench(t)
	// api succeeds, web's branch name is not a valid ref, so git refuses it.
	_, err := b.create(app.CreateInput{Name: "6", Branches: map[string]string{"web": "bad..name"}})
	if err == nil {
		t.Fatal("expected a failure")
	}
	if _, statErr := os.Stat(filepath.Join(b.ws, "universes", "6")); statErr == nil {
		t.Error("the universe directory should be gone")
	}
	if got := b.branchesOf("api"); strings.Contains(got, "u6") {
		t.Errorf("api kept the branch the failed universe made: %s", got)
	}
	if at, _ := gitcli.New(nil).CheckedOutAt(context.Background(), b.clone("api"), "u6"); at != "" {
		t.Errorf("a worktree was left at %s", at)
	}
	// And the number is free again.
	if st, err := b.create(app.CreateInput{Name: "6"}); err != nil || st.Name != "6" {
		t.Errorf("retry: %+v, %v", st, err)
	}
}

func TestRemovingDeletesTheBranchesItStartedWhenNothingIsLost(t *testing.T) {
	b := newBench(t)
	st, err := b.create(app.CreateInput{Name: "3"})
	if err != nil {
		t.Fatal(err)
	}
	// api has a commit that is on no remote; web has nothing of its own.
	apiWt := filepath.Join(b.ws, "universes", "3", "api")
	commitIn(t, apiWt, "wip")
	sh(t, apiWt, "add", "-A")

	if err := b.svc.Remove(context.Background(), app.RemoveInput{Universe: st.Name}); err != nil {
		t.Fatal(err)
	}
	if got := b.branchesOf("web"); got != "main" {
		t.Errorf("web's untouched branch should be gone: %s", got)
	}
	if got := b.branchesOf("api"); !strings.Contains(got, "u3") {
		t.Errorf("api's branch holds unpushed work and must stay: %s", got)
	}
	if !b.out.said("kept branch u3") || !b.out.said("1 commits that are on no remote") {
		t.Errorf("it should say why it kept it: %v", b.out.all)
	}
	// The next free number steps over 3 while that branch is there, but asking
	// for 3 by name picks the kept branch up again, work and all.
	if n, _, _ := b.svc.NextFree(context.Background()); n == 3 {
		t.Error("the next free number must step over 3")
	}
	if _, err := b.create(app.CreateInput{Name: "3"}); err != nil {
		t.Fatal(err)
	}
	if got := sh(t, apiWt, "log", "-1", "--format=%s"); got != "wip" {
		t.Errorf("recreating 3 should carry on the kept branch, at %q", got)
	}
}

func TestRemovingNeverDeletesABranchItOnlyChecksOut(t *testing.T) {
	b := newBench(t)
	sh(t, b.clone("api"), "branch", "mine")
	st, err := b.create(app.CreateInput{Checkout: true, Branch: "mine", OnlyExisting: true})
	if err != nil {
		t.Fatal(err)
	}
	if err := b.svc.Remove(context.Background(), app.RemoveInput{Universe: st.Name}); err != nil {
		t.Fatal(err)
	}
	if got := b.branchesOf("api"); !strings.Contains(got, "mine") {
		t.Errorf("a branch the universe did not start was deleted: %s", got)
	}
}

func TestBranchesAreListedAcrossTheRepositories(t *testing.T) {
	b := newBench(t)
	sh(t, b.clone("api"), "branch", "feat/x")
	sh(t, b.clone("web"), "branch", "feat/x")
	sh(t, b.clone("web"), "branch", "only-web")
	list, err := b.svc.Branches(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	got := map[string]string{}
	for _, bi := range list {
		got[bi.Name] = strings.Join(bi.Repos, "+")
	}
	if got["feat/x"] != "api+web" || got["only-web"] != "web" || got["main"] != "api+web" {
		t.Errorf("branches = %v", got)
	}
}

func TestRunningACheckoutUniverseAgainKeepsWhatIsThere(t *testing.T) {
	b := newBench(t)
	sh(t, b.clone("api"), "branch", "fix-login") // api has it; web gets one of its own

	first, err := b.create(app.CreateInput{Checkout: true, Branch: "fix-login"})
	if err != nil {
		t.Fatalf("first run: %v", err)
	}
	again, err := b.create(app.CreateInput{Checkout: true, Branch: "fix-login"})
	if err != nil {
		t.Fatalf("a second run keeps the checkouts it finds, it does not refuse: %v", err)
	}
	if again.Name != first.Name || again.Branches["api"] != "fix-login" || again.Branches["web"] != "fix-login" {
		t.Errorf("again = %+v, first = %+v", again, first)
	}
}

func TestANewUniverseCanStartFromABaseOnlyTheCloneHas(t *testing.T) {
	b := newBench(t)
	// origin's main moves ahead, so the clone's own copy is a distinct commit.
	other := filepath.Join(t.TempDir(), "other")
	if out, err := exec.Command("git", "clone", "-q", b.origins["api"], other).CombinedOutput(); err != nil {
		t.Fatalf("%v %s", err, out)
	}
	commitIn(t, other, "theirs")
	sh(t, other, "push", "-q", "origin", "main")

	was := map[string]string{}
	for _, key := range []string{"api", "web"} {
		was[key] = sh(t, b.clone(key), "rev-parse", "HEAD")
		sh(t, b.clone(key), "branch", "release/1.2") // in the clone only, never pushed
	}

	st, err := b.create(app.CreateInput{Name: "4", Base: "release/1.2"})
	if err != nil {
		t.Fatalf("a base the plan accepted must not then fail in git: %v", err)
	}
	for _, key := range []string{"api", "web"} {
		if at := sh(t, b.clone(key), "rev-parse", st.Branches[key]); at != was[key] {
			t.Errorf("%s: %s starts at %s, want the base in the clone at %s", key, st.Branches[key], at, was[key])
		}
	}
}

// pushFromElsewhere commits on branch in another clone of key's origin and
// pushes it, so origin moves ahead of what the bench's clone has.
func (b *bench) pushFromElsewhere(key, branch, file string) {
	b.t.Helper()
	other := filepath.Join(b.t.TempDir(), "other")
	if out, err := exec.Command("git", "clone", "-q", b.origins[key], other).CombinedOutput(); err != nil {
		b.t.Fatalf("%v %s", err, out)
	}
	if branch != "main" {
		sh(b.t, other, "switch", "-q", branch)
	}
	commitIn(b.t, other, file)
	sh(b.t, other, "push", "-q", "origin", branch)
}

// The clone's own main is where the clone was made, and origin's moves on: a
// universe with no base named starts from origin's main as just fetched.
func TestANewUniverseStartsFromOriginsMainNotTheClonesOwnCopy(t *testing.T) {
	b := newBench(t)
	stale := sh(t, b.clone("api"), "rev-parse", "main")
	b.pushFromElsewhere("api", "main", "merged")

	if _, err := b.create(app.CreateInput{Name: "4"}); err != nil {
		t.Fatal(err)
	}
	dest := filepath.Join(b.ws, "universes", "4", "api")
	head, fresh := sh(t, dest, "rev-parse", "HEAD"), sh(t, b.clone("api"), "rev-parse", "origin/main")
	if head != fresh || head == stale {
		t.Errorf("the universe starts at %s, want origin's main %s (the clone's own is %s)", head, fresh, stale)
	}
}

// A stacked change starts from the branch below it. Where that branch has
// commits here that are not pushed yet, they are what the new one stacks on;
// where it is only behind origin, origin's is used; where both moved, origin's
// is used and that is said.
func TestAStackedUniverseStartsFromTheFreshestCopyOfItsBase(t *testing.T) {
	b := newBench(t)
	clone := b.clone("api")
	sh(t, clone, "branch", "feature-a")
	sh(t, clone, "push", "-q", "origin", "feature-a")
	sh(t, clone, "fetch", "-q")

	// Work on feature-a here, not pushed: the stack goes on top of it.
	wt := filepath.Join(t.TempDir(), "wt")
	sh(t, clone, "worktree", "add", "-q", wt, "feature-a")
	commitIn(t, wt, "unpushed")
	sh(t, clone, "worktree", "remove", wt)
	if _, err := b.create(app.CreateInput{Name: "4", Bases: map[string]string{"api": "feature-a"}}); err != nil {
		t.Fatal(err)
	}
	if head, want := sh(t, filepath.Join(b.ws, "universes", "4", "api"), "rev-parse", "HEAD"), sh(t, clone, "rev-parse", "feature-a"); head != want {
		t.Errorf("stacked on %s, want the unpushed feature-a %s", head, want)
	}
	if !b.out.said("not pushed yet") {
		t.Errorf("starting on unpushed work should be said: %v", b.out.all)
	}

	// Somebody else pushes to feature-a too: each has moved.
	b.pushFromElsewhere("api", "feature-a", "theirs")
	if _, err := b.create(app.CreateInput{Name: "5", Bases: map[string]string{"api": "feature-a"}}); err != nil {
		t.Fatal(err)
	}
	if head, want := sh(t, filepath.Join(b.ws, "universes", "5", "api"), "rev-parse", "HEAD"), sh(t, clone, "rev-parse", "origin/feature-a"); head != want {
		t.Errorf("diverged: started at %s, want origin's %s", head, want)
	}
	if !b.out.said("have each moved") {
		t.Errorf("a base that diverged should be said: %v", b.out.all)
	}
}

// An existing branch whose copy here is only behind origin's is brought up to
// date before it is checked out; one with work of its own here is left as it is.
func TestAnExistingBranchOpensAsItWasLastPushed(t *testing.T) {
	b := newBench(t)
	clone := b.clone("api")
	sh(t, clone, "branch", "fix/login")
	sh(t, clone, "push", "-q", "origin", "fix/login")
	b.pushFromElsewhere("api", "fix/login", "review")

	if _, err := b.create(app.CreateInput{Name: "fix/login", Branch: "fix/login", Checkout: true, OnlyExisting: true}); err != nil {
		t.Fatal(err)
	}
	dest := filepath.Join(b.ws, "universes", "fix-login", "api")
	if _, err := os.Stat(dest); err != nil {
		dest = filepath.Join(b.ws, "universes", "fix/login", "api")
	}
	if head, want := sh(t, dest, "rev-parse", "HEAD"), sh(t, clone, "rev-parse", "origin/fix/login"); head != want {
		t.Errorf("checked out at %s, want origin's %s", head, want)
	}
	if !b.out.said("up to date with origin") {
		t.Errorf("catching up should be said: %v", b.out.all)
	}
}

// The change a universe is stacked on was merged: that is said, since what is
// built on it now sits on top of work main already has. Main moving on since,
// and a squash merge, which keeps none of the branch's commits, count too.
func TestAStackOnABaseThatLandedIsSaid(t *testing.T) {
	for _, squash := range []bool{false, true} {
		b := newBench(t)
		clone := b.clone("api")
		sh(t, clone, "switch", "-q", "-c", "feature-a")
		commitIn(t, clone, "a-work")
		commitIn(t, clone, "a-more")
		sh(t, clone, "push", "-q", "origin", "feature-a")
		sh(t, clone, "switch", "-q", "main")
		if squash {
			sh(t, clone, "merge", "-q", "--squash", "feature-a")
			sh(t, clone, "-c", "user.name=T", "-c", "user.email=t@example.test", "commit", "-qm", "feature-a (squashed)")
		} else {
			sh(t, clone, "merge", "-q", "--no-ff", "-m", "merge feature-a", "feature-a")
		}
		commitIn(t, clone, "later")
		sh(t, clone, "push", "-q", "origin", "main")

		if _, err := b.create(app.CreateInput{Name: "4", Bases: map[string]string{"api": "feature-a"}}); err != nil {
			t.Fatal(err)
		}
		if !b.out.said("holds nothing main does not have already") {
			t.Errorf("squash=%v: a base that landed should be said: %v", squash, b.out.all)
		}
	}
}

// A new branch does not follow its base: a push from the universe goes to its
// own name on origin, and a pull does not bring main in.
func TestANewBranchDoesNotTrackItsBase(t *testing.T) {
	b := newBench(t)
	b.pushFromElsewhere("api", "main", "merged")
	if _, err := b.create(app.CreateInput{Name: "4"}); err != nil {
		t.Fatal(err)
	}
	dest := filepath.Join(b.ws, "universes", "4", "api")
	if out, err := exec.Command("git", "-C", dest, "rev-parse", "--abbrev-ref", "@{upstream}").CombinedOutput(); err == nil {
		t.Errorf("u4 tracks %s, want no upstream until it is pushed", strings.TrimSpace(string(out)))
	}
}

// Checking out an existing branch says nothing about the base, which it does
// not use.
func TestACheckoutSaysNothingOfABaseItDoesNotUse(t *testing.T) {
	b := newBench(t)
	clone := b.clone("api")
	sh(t, clone, "branch", "fix/login")
	sh(t, clone, "push", "-q", "origin", "fix/login")
	commitIn(t, clone, "local-main-work") // main here ahead of origin's
	if _, err := b.create(app.CreateInput{Name: "fix/login", Branch: "fix/login", Checkout: true, OnlyExisting: true}); err != nil {
		t.Fatal(err)
	}
	if b.out.said("the base main") {
		t.Errorf("a base it did not use was spoken of: %v", b.out.all)
	}
}

// `up` moves a universe's checkouts forward to origin where that loses nothing,
// and says what it left behind and why. (The bench has no containers to start:
// what is looked at here happens before them.)
func TestStartingAUniverseBringsItsCodeUpToDate(t *testing.T) {
	b := newBench(t)
	if _, err := b.create(app.CreateInput{Name: "4"}); err != nil {
		t.Fatal(err)
	}
	for _, key := range []string{"api", "web"} {
		b.pushFromElsewhere(key, "main", "merged")
	}
	// web has work in progress: it is not touched.
	web := filepath.Join(b.ws, "universes", "4", "web")
	if err := os.WriteFile(filepath.Join(web, "a"), []byte("editing"), 0o644); err != nil {
		t.Fatal(err)
	}
	webWas := sh(t, web, "rev-parse", "HEAD")

	// An app that does not exist stops it right after the checkouts are seen to.
	_ = b.svc.Start(context.Background(), app.StartInput{Universe: "4", Apps: []string{"none"}})

	api := filepath.Join(b.ws, "universes", "4", "api")
	if head, want := sh(t, api, "rev-parse", "HEAD"), sh(t, b.clone("api"), "rev-parse", "origin/main"); head != want {
		t.Errorf("api is at %s, want origin's main %s", head, want)
	}
	if !b.out.said("api: brought up to date") {
		t.Errorf("moving api forward should be said: %v", b.out.all)
	}
	if sh(t, web, "rev-parse", "HEAD") != webWas {
		t.Error("web had uncommitted changes and was moved")
	}
	if !b.out.said("web: starts on older code") || !b.out.said("uncommitted changes") {
		t.Errorf("what was left behind, and why, should be said: %v", b.out.all)
	}

	// --no-sync starts on the code there is.
	b.pushFromElsewhere("api", "main", "more")
	was := sh(t, api, "rev-parse", "HEAD")
	_ = b.svc.Start(context.Background(), app.StartInput{Universe: "4", Apps: []string{"none"}, NoSync: true})
	if sh(t, api, "rev-parse", "HEAD") != was {
		t.Error("--no-sync moved the checkout")
	}
}

// A shared clone another process is working on is waited for, and named; past
// the limit the fetch is left out and that is said, not failed. Once it is
// free, the fetch happens.
func TestAFetchWaitsForAnotherProcessOnTheCloneAndSaysSo(t *testing.T) {
	t.Setenv(app.LockWaitEnv, "3s")
	b := newBench(t)
	b.pushFromElsewhere("api", "main", "merged")
	out := &lines{}
	svc := app.New(app.Deps{Git: gitcli.New(nil), Files: fsx.New(), Store: statestore.New(b.ws), Runtime: noRuntime{},
		Out: out, Locks: lockfile.New()}, b.ws, b.svc.Manifest, "test")

	held, err := lockfile.New().Acquire(context.Background(), filepath.Join(b.ws, ".multiverse", "locks", "clone-api.lock"), time.Second)
	if err != nil {
		t.Fatal(err)
	}
	before := sh(t, b.clone("api"), "rev-parse", "origin/main")
	started := time.Now()
	svc.UpdateClones(context.Background()) //nolint:errcheck
	if waited := time.Since(started); waited < 2*time.Second {
		t.Errorf("gave up after %s, want it to wait", waited)
	}
	if !out.said("waiting for the shared clone of api") || !out.said("api: not fetched") || !out.said("pid ") {
		t.Errorf("waiting, who for, and what was left out should be said: %v", out.all)
	}
	if sh(t, b.clone("api"), "rev-parse", "origin/main") != before {
		t.Error("fetched while another process had the clone")
	}

	held()
	out.all = nil
	svc.UpdateClones(context.Background()) //nolint:errcheck
	if sh(t, b.clone("api"), "rev-parse", "origin/main") == before || out.said("not fetched") {
		t.Errorf("once free, it should fetch: %v", out.all)
	}
}

// Removing a universe while another process has a shared clone leaves that
// worktree for git to take later, instead of deleting it behind git's back.
func TestRemovingWhileACloneIsBusyLeavesItsWorktreeForGit(t *testing.T) {
	t.Setenv(app.LockWaitEnv, "1s")
	b := newBench(t)
	if _, err := b.create(app.CreateInput{Name: "4"}); err != nil {
		t.Fatal(err)
	}
	svc := app.New(app.Deps{Git: gitcli.New(nil), Files: fsx.New(), Store: statestore.New(b.ws), Runtime: noRuntime{},
		Out: b.out, Locks: lockfile.New()}, b.ws, b.svc.Manifest, "test")
	held, err := lockfile.New().Acquire(context.Background(), filepath.Join(b.ws, ".multiverse", "locks", "clone-api.lock"), time.Second)
	if err != nil {
		t.Fatal(err)
	}
	defer held()
	_ = svc.Remove(context.Background(), app.RemoveInput{Universe: "4", Force: true})
	api := filepath.Join(b.ws, "universes", "4", "api")
	if _, err := os.Stat(api); err != nil {
		t.Errorf("the api worktree was deleted while git could not be asked: %v", err)
	}
	if out := sh(t, b.clone("api"), "worktree", "list"); !strings.Contains(out, api) {
		t.Errorf("git should still know the worktree, to remove it later: %s", out)
	}
}
