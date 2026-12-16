package app

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/multiversectl/multiversectl/internal/domain"
)

// CreateInput asks for a universe, in one of two ways that never mix.
//
// A universe is on one branch in every repository: checked out where it already
// exists, and started from the base where it does not, so `new fix/login` is
// both how a branch is begun and how one is reviewed. Name is a number or a
// branch-like name, and empty means the next free number; Branch names the
// branch in every repository and Branches overrides it per repository key. Base
// is where a branch that does not exist starts, the repository's default branch
// when empty, and Bases overrides it per key.
//
// A checkout universe (Checkout, which the web view asks for) works on branches
// that already exist, and is refused when none does: Branch
// is the one to check out, Branches overrides it per key, and Name defaults to
// the branch. A repository that lacks the branch gets a new one of that name
// from its base, or with OnlyExisting is left at its base, detached.
type CreateInput struct {
	Name     string
	Branch   string
	Branches map[string]string
	Base     string
	Bases    map[string]string
	Note     string

	Checkout     bool
	OnlyExisting bool
}

// How one repository's worktree comes about.
type how int

const (
	keep     how = iota // the universe already has this checkout
	fresh               // a new branch from the base
	existing            // an existing branch, as it is
	detached            // the base itself, with no branch
)

// rollbackGrace is how long taking back a half-made universe may take. It is
// generous: the work is a handful of local git commands, and the only reason
// to stop is a git that has wedged.
const rollbackGrace = 30 * time.Second

type repoPlan struct {
	key, clone, dest string
	branch, base     string
	how              how
	// kind is what the branch is now: only meaningful for checkouts.
	kind RefKind
	// baseKind is where the base was found, which decides the ref a new
	// branch starts from.
	baseKind RefKind
	// catchUp moves the clone's own copy of an existing branch to origin's
	// before it is checked out: it is only behind, so nothing is lost.
	catchUp bool
	// notes are what was decided about which copy to use, said when it is;
	// warns are the same that may leave work out. baseNotes and baseWarns are
	// about the base, and said only where the base is used.
	notes, baseNotes, baseWarns []string
	// baseOnOrigin says origin has a copy of the base.
	baseOnOrigin bool
}

// created says the plan starts a branch of its own.
func (p repoPlan) created() bool { return p.how == fresh }

func (s *Service) repoKeys() []string {
	keys := make([]string, 0, len(s.Manifest.Repos))
	for key := range s.Manifest.Repos {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	return keys
}

// refresh brings a clone up to date with origin, once, so a branch someone
// pushed an hour ago counts as existing and the base is not stale.
func (s *Service) refresh(ctx context.Context, key, clone string, done map[string]bool) {
	if done[clone] {
		return
	}
	done[clone] = true
	if err := s.onClone(ctx, key, func() error { return s.Git.Fetch(ctx, clone) }); err != nil {
		s.Out.Warn("%s: not fetched (%v); continuing with what was fetched before, which may be behind origin", key, err)
	}
}

// hasBranch says whether a clone knows a branch, its own or origin's copy.
// No name is no branch, and so not found.
func (s *Service) hasBranch(ctx context.Context, clone, branch string) (bool, error) {
	if branch == "" {
		return false, nil
	}
	kind, err := s.Git.RefExists(ctx, clone, branch)
	if err != nil {
		return false, err
	}
	return kind != RefNone, nil
}

// NextFree is the number a new universe would get: the smallest that no universe
// has and whose branch exists in no repository, with the numbers it passed over
// and why. A leftover branch from a universe that was removed is the usual reason.
func (s *Service) NextFree(ctx context.Context) (int, []string, error) {
	states, err := s.Store.List()
	if err != nil {
		return 0, nil, err
	}
	taken := map[int]bool{}
	for _, st := range states {
		taken[st.Number] = true
	}
	fetched := map[string]bool{}
	var clones []struct{ key, dir string }
	for _, key := range s.repoKeys() {
		if dir := s.Manifest.CloneDir(s.Multiverse, key); s.Files.Exists(dir) {
			s.refresh(ctx, key, dir, fetched)
			clones = append(clones, struct{ key, dir string }{key, dir})
		}
	}
	var skipped []string
	for n := 1; n < 100000; n++ {
		if taken[n] || s.Files.Exists(s.Universe(strconv.Itoa(n)).Dir()) {
			continue
		}
		branch := s.Manifest.DefaultBranchFor(n)
		var where []string
		for _, c := range clones {
			if kind, err := s.Git.RefExists(ctx, c.dir, branch); err != nil {
				return 0, nil, err
			} else if kind != RefNone {
				where = append(where, c.key)
			}
		}
		if len(where) > 0 {
			skipped = append(skipped, fmt.Sprintf("%d (branch %s exists in %s)", n, branch, strings.Join(where, ", ")))
			continue
		}
		return n, skipped, nil
	}
	return 0, skipped, errors.New("no free universe number")
}

// BranchInfo is a branch name and the repositories that have it.
type BranchInfo struct {
	Name  string
	Repos []string
}

// Branches lists the branches across the multiverse's clones, as last fetched,
// for choosing one to check out.
func (s *Service) Branches(ctx context.Context) ([]BranchInfo, error) {
	where := map[string][]string{}
	for _, key := range s.repoKeys() {
		dir := s.Manifest.CloneDir(s.Multiverse, key)
		if !s.Files.Exists(dir) {
			continue
		}
		names, err := s.Git.Branches(ctx, dir)
		if err != nil {
			return nil, fmt.Errorf("%s: %w", key, err)
		}
		for _, n := range names {
			where[n] = append(where[n], key)
		}
	}
	out := make([]BranchInfo, 0, len(where))
	for n, repos := range where {
		out = append(out, BranchInfo{Name: n, Repos: repos})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	return out, nil
}

// plan decides what each repository gets and finds every clash before anything
// is created, so a refusal leaves nothing behind and says everything at once.
func (s *Service) plan(ctx context.Context, u domain.Universe, in CreateInput) ([]repoPlan, error) {
	var plans []repoPlan
	var problems []string
	fetched := map[string]bool{}
	anyHas := false

	for _, key := range s.repoKeys() {
		clone := s.Manifest.CloneDir(s.Multiverse, key)
		if !s.Files.Exists(clone) {
			return nil, fmt.Errorf("clone `%s`: %w — run `multiversectl catalog sync` to clone it", clone, domain.ErrNotFound)
		}
		p := repoPlan{key: key, clone: clone, dest: u.RepoDir(key)}
		if s.Files.Exists(p.dest) {
			p.how = keep
			// The worktree is kept as it is, but it still answers the question
			// the guard below asks: a checkout whose worktrees are all here
			// already is a re-run, and asking none of them left it reporting
			// that the branch existed in no repository.
			if in.Checkout {
				has, err := s.hasBranch(ctx, clone, firstNonEmpty(in.Branches[key], in.Branch))
				if err != nil {
					return nil, err
				}
				anyHas = anyHas || has
			}
			plans = append(plans, p)
			continue
		}
		s.refresh(ctx, key, clone, fetched)

		base := firstNonEmpty(in.Bases[key], in.Base)
		if base == "" {
			def, err := s.baseBranch(ctx, key, clone)
			if err != nil {
				return nil, fmt.Errorf("%s: %w", key, err)
			}
			base = def
		}
		baseKind, err := s.Git.RefExists(ctx, clone, base)
		if err != nil {
			return nil, err
		}
		if baseKind == RefNone {
			problems = append(problems, fmt.Sprintf("%s: the base %q does not exist", key, base))
			continue
		}
		if baseKind, err = s.freshest(ctx, clone, base, baseKind, &p); err != nil {
			return nil, err
		}
		p.base, p.baseKind = base, baseKind

		if in.Checkout {
			p.branch = firstNonEmpty(in.Branches[key], in.Branch)
			if p.branch == "" {
				// Named for another repository only: this one stays on its base.
				p.how = detached
				plans = append(plans, p)
				continue
			}
			kind, err := s.Git.RefExists(ctx, clone, p.branch)
			if err != nil {
				return nil, err
			}
			p.kind = kind
			switch {
			case kind == RefNone && in.OnlyExisting:
				p.how = detached
			case kind == RefNone:
				p.how = fresh
			default:
				anyHas = true
				p.how = existing
				if err := s.existingCopy(ctx, clone, &p); err != nil {
					return nil, err
				}
				if at, err := s.Git.CheckedOutAt(ctx, clone, p.branch); err != nil {
					return nil, err
				} else if at != "" {
					problems = append(problems, fmt.Sprintf("%s: branch %q is already checked out at %s", key, p.branch, at))
				}
			}
		} else {
			p.how = fresh
			p.branch = firstNonEmpty(in.Branches[key], in.Branch, u.DefaultBranch())
			kind, err := s.Git.RefExists(ctx, clone, p.branch)
			if err != nil {
				return nil, err
			}
			if kind != RefNone {
				// The branch is someone's work, or this universe's own from before:
				// it is checked out as it is, and removing the universe later
				// leaves it, since this universe did not start it.
				p.how, p.kind = existing, kind
				if err := s.existingCopy(ctx, clone, &p); err != nil {
					return nil, err
				}
				if at, err := s.Git.CheckedOutAt(ctx, clone, p.branch); err != nil {
					return nil, err
				} else if at != "" {
					problems = append(problems, fmt.Sprintf("%s: branch %q is already checked out at %s", key, p.branch, at))
				}
			}
		}
		plans = append(plans, p)
	}

	if in.Checkout && !anyHas && len(problems) == 0 {
		problems = append(problems, fmt.Sprintf("the branch %q exists in no repository", firstNonEmpty(in.Branch)))
	}
	if len(problems) == 0 {
		return plans, nil
	}
	return nil, &ClashError{Checkout: in.Checkout, Problems: problems}
}

// freshest decides which copy of a branch a universe starts from when the
// clone has its own copy as well as origin's. The clone's copy is usually just
// where it was left — behind, and a universe started there starts on old code —
// so origin's is used, unless the clone's has commits origin lacks: that is a
// branch being worked on here and not pushed yet, the base of a stacked change,
// and starting from origin's would leave that work out. When each has commits
// the other lacks, origin's is used (it is what a pull or merge request is
// reviewed against) and that is said.
func (s *Service) freshest(ctx context.Context, clone, branch string, kind RefKind, p *repoPlan) (RefKind, error) {
	if kind != RefLocal {
		p.baseOnOrigin = kind == RefRemote
		return kind, nil
	}
	ahead, behind, onOrigin, err := s.Git.Diverged(ctx, clone, branch)
	p.baseOnOrigin = onOrigin
	if err != nil || !onOrigin {
		// Only here: never pushed, so the clone's copy is all there is.
		return kind, err
	}
	switch {
	case ahead == 0:
		return RefRemote, nil
	case behind == 0:
		p.baseNotes = append(p.baseNotes, fmt.Sprintf("the base %s has %s here not pushed yet; starting on top of them", branch, plural(ahead, "commit")))
		return RefLocal, nil
	default:
		p.baseWarns = append(p.baseWarns, fmt.Sprintf("the base %s here and on origin have each moved: starting from origin's, without the %s only here; "+
			"to build on them, push or rebase %s and create the universe again", branch, plural(ahead, "commit"), branch))
		return RefRemote, nil
	}
}

// existingCopy decides how an existing branch is checked out: where the clone's
// own copy is only behind origin's, it is brought up to date first, so the
// universe opens on the branch as it was last pushed; one with work of its own
// is checked out as it is.
func (s *Service) existingCopy(ctx context.Context, clone string, p *repoPlan) error {
	if p.kind != RefLocal {
		return nil
	}
	ahead, behind, onOrigin, err := s.Git.Diverged(ctx, clone, p.branch)
	if err != nil || !onOrigin {
		return err
	}
	switch {
	case behind == 0:
	case ahead == 0:
		p.catchUp = true
		p.notes = append(p.notes, fmt.Sprintf("brought %s up to date with origin (%s)", p.branch, plural(behind, "commit")))
	default:
		p.notes = append(p.notes, fmt.Sprintf("%s here has %s origin lacks, and origin %d it lacks: checked out as it is here; pull to bring them together",
			p.branch, plural(ahead, "commit"), behind))
	}
	// A catch-up is not taken back if the universe is: it only moved the
	// branch forward to what origin already had.
	return nil
}

// warnLandedBase says when a stacked universe's base has already landed in the
// repository's own base branch: the change below it was merged, and what is
// built here sits on top of work that is in main already. It is said, not
// changed, since the base was named; it is not said when nothing can be asked.
func (s *Service) warnLandedBase(ctx context.Context, p repoPlan) {
	def, err := s.baseBranch(ctx, p.key, p.clone)
	if err != nil || def == "" || def == p.base {
		return
	}
	if held, err := s.Git.Holds(ctx, p.clone, "origin/"+def, baseRef(p.base, p.baseKind)); err == nil && held {
		s.Out.Warn("%s: the base %s holds nothing %s does not have already (it landed, or has no work yet); to start from %s, use --base %s", p.key, p.base, def, def, def)
	}
}

// ClashError is a universe that cannot be created without landing on work that
// is not its own, with every place that happens and what to do about it.
type ClashError struct {
	Checkout bool
	Problems []string
}

func (e *ClashError) Error() string {
	var b strings.Builder
	b.WriteString("nothing was created:")
	for _, p := range e.Problems {
		b.WriteString("\n  - " + p)
	}
	b.WriteString("\n  git allows a branch in one worktree only: remove the universe that has it, or use another branch")
	if e.Checkout {
		b.WriteString("\n  to start a branch that does not exist yet, use `multiversectl universe new`")
	}
	return b.String()
}

// Create scaffolds a universe: one worktree per repository, its secrets and
// its state. It is safe to run again: existing checkouts are kept.
func (s *Service) Create(ctx context.Context, in CreateInput) (domain.UniverseState, error) {
	// Held before the number is picked: two processes asking for the next free
	// one at the same time would otherwise both be told the same number, and
	// the second would fail on branches the first had just made.
	unlock, err := s.lockProject(ctx)
	if err != nil {
		return domain.UniverseState{}, err
	}
	defer unlock()

	if in.Checkout && in.Branch == "" && len(in.Branches) == 0 {
		return domain.UniverseState{}, errors.New("a checkout universe needs the branch to check out")
	}
	if strings.TrimSpace(in.Name) == "" {
		if in.Checkout {
			if in.Branch == "" {
				return domain.UniverseState{}, errors.New("a checkout universe named only by per-repository branches needs a name of its own (--name)")
			}
			in.Name = in.Branch
		} else {
			n, skipped, err := s.NextFree(ctx)
			if err != nil {
				return domain.UniverseState{}, err
			}
			for _, sk := range skipped {
				s.Out.Info("skipped %s", sk)
			}
			in.Name = strconv.Itoa(n)
		}
	}
	if err := domain.ValidateUniverseName(in.Name); err != nil {
		return domain.UniverseState{}, err
	}
	u := s.Universe(strings.TrimSpace(in.Name))
	s.say(1, "universe `%s`: project %s, in %s", u.Name, u.Project(), u.Dir())

	dom, err := s.ResolveDomain(ctx)
	if err != nil {
		return domain.UniverseState{}, err
	}
	s.say(1, "domain: %s", dom)
	// Before a worktree is made or an image built: it is the earliest moment
	// anyone can be told that this universe will not start next to the ones running.
	for _, c := range s.proxyConflictsFor(ctx, fmt.Sprintf("universe %s of %s", u.Name, s.Manifest.Name)) {
		s.Out.Warn("%s", c)
	}
	plans, err := s.plan(ctx, u, in)
	if err != nil {
		return domain.UniverseState{}, err
	}

	dirExisted := s.Files.Exists(u.Dir())
	if err := s.Files.MkdirAll(u.Dir()); err != nil {
		return domain.UniverseState{}, err
	}
	branches := map[string]string{}
	var made []repoPlan // worktrees this call added, to take back if a later one fails
	var createdKeys []string
	for _, p := range plans {
		if p.how == keep {
			current, err := s.Git.CurrentBranch(ctx, p.dest)
			if err != nil {
				return domain.UniverseState{}, s.rollback(ctx, made, u, dirExisted, err)
			}
			branches[p.key] = current
			s.Out.OK("%s: checkout exists on %s", p.key, current)
			continue
		}
		from := baseRef(p.base, p.baseKind)
		if p.how == detached && p.baseOnOrigin {
			// Detached on origin's copy, which is what the state records.
			from = "origin/" + p.base
		}
		s.say(1, "%s: adding the worktree %s on %s", p.key, p.dest, cmp.Or(p.branch, from))
		if err := s.addWorktree(ctx, p); err != nil {
			return domain.UniverseState{}, s.rollback(ctx, made, u, dirExisted, fmt.Errorf("%s: %w", p.key, err))
		}
		made = append(made, p)
		notes, warns := p.notes, []string(nil)
		if p.how == fresh || p.how == detached {
			notes, warns = append(notes, p.baseNotes...), p.baseWarns
		}
		for _, n := range notes {
			s.Out.Info("%s: %s", p.key, n)
		}
		for _, w := range warns {
			s.Out.Warn("%s: %s", p.key, w)
		}
		switch p.how {
		case detached:
			// Recorded as origin's, which is how a detached base is told from a branch.
			branches[p.key] = "origin/" + p.base
			s.Out.OK("%s: has no %s; checked out %s, detached", p.key, p.branch, from)
		case fresh:
			branches[p.key] = p.branch
			createdKeys = append(createdKeys, p.key)
			s.Out.OK("%s: new branch %s from %s", p.key, p.branch, from)
			s.warnLandedBase(ctx, p)
		default:
			branches[p.key] = p.branch
			s.Out.OK("%s: existing branch %s, checked out", p.key, p.branch)
		}
	}

	s.say(1, "copying the secret files the apps list")
	if err := s.copySecrets(u); err != nil {
		return domain.UniverseState{}, s.rollback(ctx, made, u, dirExisted, err)
	}

	st := domain.UniverseState{
		Name:            u.Name,
		ID:              u.ID(),
		Slug:            u.Slug(),
		Number:          u.Number(),
		Domain:          dom,
		Project:         u.Project(),
		Branches:        branches,
		CreatedBranches: createdKeys,
		Created:         time.Now().UTC(),
		Note:            in.Note,
		Manifest:        s.Manifest.Path,
		Version:         s.Version,
	}
	// Running it again must not forget which branches the universe started:
	// removing it later depends on knowing.
	if old, err := s.Store.Load(u.ID()); err == nil {
		st.CreatedBranches = mergeKeys(old.CreatedBranches, createdKeys)
	}
	// The checkouts exist now, so their compose files can be read for the
	// labels that say which addresses this universe answers on.
	s.say(1, "reading the addresses from the compose files")
	rules, err := s.resolveRules(ctx, u, dom)
	if err != nil {
		s.Out.Warn("addresses: %v (they will be resolved on the first start)", err)
	}
	st.Rules, st.Hosts = rules, hostnames(rules)
	s.sayRules(rules)
	if err := s.Store.Save(st); err != nil {
		return domain.UniverseState{}, s.rollback(ctx, made, u, dirExisted, err)
	}
	// The universe exists from here: a hook that stops this does not take it back.
	for _, appKey := range append(s.Manifest.RunnableApps(), multiverseHooks) {
		var err error
		if st, err = s.fire(ctx, domain.PostCreate, st, appKey, nil, nil); err != nil {
			return st, fmt.Errorf("universe %s was created, but %w", st.Name, err)
		}
	}
	return st, nil
}

func mergeKeys(a, b []string) []string {
	seen := map[string]bool{}
	var out []string
	for _, k := range append(append([]string{}, a...), b...) {
		if !seen[k] {
			seen[k] = true
			out = append(out, k)
		}
	}
	sort.Strings(out)
	return out
}

// rollback takes back the worktrees and branches a failed Create added, so a
// universe that could not be made does not leave half of one behind.
//
// It runs on a context of its own. The usual reason Create fails is that the
// caller pressed Ctrl-C, and a cleanup on that same cancelled context does
// nothing at all: every command it runs returns at once, silently, and the
// half-made universe stays on disk. Its own deadline keeps that from becoming
// a hang instead.
//
// What it cannot take back it says, in the error it returns: a worktree left
// behind is a directory somebody has to deal with, and a branch left behind
// takes its number out of the sequence. Silence there sends them looking for a
// universe the tool has already said it did not make.
func (s *Service) rollback(ctx context.Context, made []repoPlan, u domain.Universe, dirExisted bool, cause error) error {
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), rollbackGrace)
	defer cancel()
	var left []string
	for i := len(made) - 1; i >= 0; i-- {
		p := made[i]
		// Discarding: these worktrees were made moments ago by this call, and
		// anything in them was put there by what failed.
		if err := s.rollbackOnClone(ctx, p.key, func() error { return s.Git.RemoveWorktree(ctx, p.clone, p.dest, true) }); err != nil {
			left = append(left, fmt.Sprintf("%s: worktree %s (%v)", p.key, p.dest, err))
			continue // the branch is still checked out in it, so it cannot go either
		}
		if p.created() {
			if _, _, err := s.Git.DeleteBranchIfSafe(ctx, p.clone, p.branch, p.base); err != nil {
				left = append(left, fmt.Sprintf("%s: branch %s (%v)", p.key, p.branch, err))
			}
		}
	}
	if !dirExisted {
		if err := s.Files.RemoveAll(u.Dir()); err != nil {
			left = append(left, fmt.Sprintf("the universe's folder %s (%v)", u.Dir(), err))
		}
	}
	if len(left) == 0 {
		return cause
	}
	return fmt.Errorf("%w\n  what was made could not all be taken back, and is still there:\n    %s",
		cause, strings.Join(left, "\n    "))
}

func firstNonEmpty(values ...string) string {
	for _, v := range values {
		if v != "" {
			return v
		}
	}
	return ""
}

// addWorktree makes one repository's checkout as planned. Starting a branch
// from the remote-tracking ref that the plan's fetch has just updated, not from
// the clone's own copy of the base, is deliberate: that copy is left wherever it
// last was and is routinely behind, which would start the universe on stale code
// without saying so.
func (s *Service) addWorktree(ctx context.Context, p repoPlan) error {
	return s.onClone(ctx, p.key, func() error { return s.addWorktreeLocked(ctx, p) })
}

func (s *Service) addWorktreeLocked(ctx context.Context, p repoPlan) error {
	switch p.how {
	case detached:
		ref := baseRef(p.base, p.baseKind)
		if p.baseOnOrigin {
			ref = "origin/" + p.base
		}
		return s.Git.AddWorktreeDetached(ctx, p.clone, p.dest, ref)
	case existing:
		if p.catchUp {
			if err := s.Git.CatchUp(ctx, p.clone, p.branch); err != nil {
				return fmt.Errorf("bringing %s up to date with origin: %w", p.branch, err)
			}
		}
		if p.kind == RefRemote {
			return s.Git.AddWorktree(ctx, p.clone, p.dest, p.branch, "origin/"+p.branch)
		}
		return s.Git.AddWorktree(ctx, p.clone, p.dest, p.branch, "")
	default:
		return s.Git.AddWorktree(ctx, p.clone, p.dest, p.branch, baseRef(p.base, p.baseKind))
	}
}

// baseRef is the ref a new branch starts from: origin's copy of the base when
// origin has it, and the clone's own branch when that is where the plan found
// it. Preferring origin's copy is deliberate — see addWorktree — but a base
// that exists in the clone alone has no copy there, and asking for one made
// git fail on a base the plan had just accepted. Only the two kinds RefExists
// resolves can get this far: a tag or a commit is refused as a base before it.
func baseRef(base string, kind RefKind) string {
	if kind == RefLocal {
		return base
	}
	return "origin/" + base
}

// copySecrets brings the files that are deliberately not in git — credentials
// and service accounts — into the universe's checkouts.
func (s *Service) copySecrets(u domain.Universe) error {
	for appKey := range s.Manifest.Apps {
		for _, pair := range s.SecretPaths(u, appKey) {
			if _, err := s.provideSecret(appKey, pair); err != nil {
				return err
			}
		}
	}
	return nil
}

// provideSecret puts one secret file in the universe, taking it from the
// shared clone. When the clone has none, it does what the repositories
// themselves do on first run, `cp .env.example .env`: the template (by default
// the secret's name with .example added, or what the manifest names) is copied
// into the clone, once, so the credentials are filled in one place and every
// universe copies them from there. found is false only when there is neither
// the file nor a template, which the caller reports.
func (s *Service) provideSecret(appKey string, p SecretPath) (found bool, err error) {
	if s.Files.Exists(p.Dst) {
		return true, nil
	}
	if !s.Files.Exists(p.Src) {
		if p.Template == "" || !s.Files.Exists(p.Template) {
			return false, nil
		}
		s.say(1, "%s: no %s in the clone; making it from %s", appKey, p.Name, filepath.Base(p.Template))
		if err := s.Files.CopyFile(p.Template, p.Src); err != nil {
			return false, err
		}
		// A note, not a warning: a repository that ships a template meant for a
		// local run has nothing wrong with it, and a "!" says somebody must go and
		// edit it before it works.
		s.Out.Info("%s: there was no `%s`, so it was made from %s, which is what a local universe runs on; put real credentials in it where something needs them, and every universe copies it from there", appKey, p.Src, filepath.Base(p.Template))
	}
	if err := s.Files.CopyFile(p.Src, p.Dst); err != nil {
		return false, err
	}
	s.Out.OK("%s: copied %s", appKey, filepath.Base(p.Dst))
	return true, nil
}

// templateHint says what a missing secret could have been made from, so a
// person is told the manifest's choice and not only that there is none.
func (s *Service) templateHint(p SecretPath) string {
	if p.Template == "" {
		return " (the manifest says it is never made from a template)"
	}
	return fmt.Sprintf(" (or add `%s` to the repository, which it is made from)", filepath.Base(p.Template))
}

// PrepareSecrets makes sure the secret files of the apps about to start are in
// the universe, so one put in the clone after the universe was created is
// picked up. A file that exists nowhere, and has no example to start from,
// stops the start and names each one and where it belongs. Without this the
// compose files are the first to notice (an env_file that does not exist makes
// them unreadable) and say nothing of where the file should come from.
func (s *Service) PrepareSecrets(u domain.Universe, apps []string) error {
	var missing []string
	for _, appKey := range apps {
		for _, pair := range s.SecretPaths(u, appKey) {
			found, err := s.provideSecret(appKey, pair)
			if err != nil {
				return err
			}
			if !found {
				missing = append(missing, fmt.Sprintf("  %s needs %s\n      put your copy at `%s`%s", appKey, filepath.Base(pair.Dst), pair.Src, s.templateHint(pair)))
			}
		}
	}
	if len(missing) > 0 {
		return fmt.Errorf("a secret file is missing, and it is not in any repository because git ignores it:\n%s\nthen run this again: it copies the file into the universe", strings.Join(missing, "\n"))
	}
	return nil
}
