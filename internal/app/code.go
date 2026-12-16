package app

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"time"

	"github.com/multiversectl/multiversectl/internal/domain"
)

// CodeStatus is what has become of one repository inside a universe: the
// branch it is on, how it stands against the branch it follows, how much work
// that is, and the review opened for it. It is what someone looking at a
// universe wants to know before opening a terminal.
type CodeStatus struct {
	Repo   string
	App    string
	Branch string
	Path   string
	// URL is the repository on its hosting service, as the manifest names it.
	URL string
	Freshness
	// Work is the committed change against Follows, which once the branch is
	// pushed is its own counterpart: the commits not pushed yet. Change is what
	// the branch amounts to against Base, which is what a review shows.
	// Uncommitted is what is edited in the checkout and not committed yet.
	Work   DiffStat
	Change DiffStat
	Base   string
	// BaseUnknown says Base could not be measured against: its ref is not in the
	// clone (not fetched yet, or gone). An empty Change then means nothing, and
	// must not be drawn as the branch having no changes.
	BaseUnknown bool
	// Landed says Base already holds the branch's work: the service says the
	// review was merged, or nothing stands between the branch and the base.
	// Change is then the record of what landed and not a review waiting to
	// happen, so it must not be drawn as outstanding work. It is an answer,
	// where BaseUnknown is the lack of one.
	Landed      bool
	Uncommitted DiffStat
	// Fetched is when the clone last asked its remote, which is how old every
	// number here that is measured against a remote can be.
	Fetched time.Time
	// Review is the pull or merge request of the branch, nil when there is none
	// or when no hosting service was asked.
	Review *Review
	// ReviewError is why the service could not answer, which is not the same
	// as there being no review and must not be drawn as one.
	ReviewError string
}

// UniverseCode reads every repository of a universe at once. Each is a handful
// of git calls and at most one call over the network, and a multiverse with six
// repositories would otherwise cost their sum.
//
// Unless fetch is set nothing here fetches: it reports against what the last
// fetch brought in, as the rest of the listing does, so opening a page never
// reaches out to a remote on its own. Asking to reread is the decision to.
func (s *Service) UniverseCode(ctx context.Context, name string, fetch bool) ([]CodeStatus, error) {
	st, err := s.Resolve(name)
	if err != nil {
		return nil, err
	}
	if fetch {
		s.refetch(ctx, st)
	}
	ready := &readiness{}
	// checkouts comes in the repositories' own order, which is the order the
	// rows keep.
	checkouts := s.checkouts(st)
	out := make([]CodeStatus, len(checkouts))
	var wg sync.WaitGroup
	for i, c := range checkouts {
		wg.Add(1)
		go func(i int, c Checkout) {
			defer wg.Done()
			out[i] = s.codeOf(ctx, c, ready)
		}(i, c)
	}
	wg.Wait()
	return out, nil
}

// refetch brings in what the remotes have, once per clone: the universe's
// worktrees share it, and a clone that cannot be reached keeps what it had,
// which the Fetched time then says.
func (s *Service) refetch(ctx context.Context, st domain.UniverseState) {
	if s.Manifest == nil {
		return
	}
	var wg sync.WaitGroup
	seen := map[string]bool{}
	for _, c := range s.checkouts(st) {
		clone := s.Manifest.CloneDir(s.Multiverse, c.Repo)
		if seen[clone] || !s.Files.Exists(clone) {
			continue
		}
		seen[clone] = true
		wg.Add(1)
		go func() {
			defer wg.Done()
			s.tryClone(ctx, c.Repo, func() { _ = s.Git.FetchQuietly(ctx, clone) })
		}()
	}
	wg.Wait()
}

// readiness asks a hosting service whether it can be used, once per instance.
// That is a process of its own and a call over the network, and one answer
// serves every repository asked about, however many it owns. An instance is a
// service and the host it is on: gitlab.com and a company's own GitLab are
// signed in separately, and one being usable says nothing of the other.
type readiness struct {
	mu    sync.Mutex
	asked map[string]func() error
}

func (r *readiness) check(ctx context.Context, host RepoHost, instance string) error {
	key := host.Name() + "@" + instance
	r.mu.Lock()
	if r.asked == nil {
		r.asked = map[string]func() error{}
	}
	f, ok := r.asked[key]
	if !ok {
		f = sync.OnceValue(func() error { return host.Available(ctx) })
		r.asked[key] = f
	}
	r.mu.Unlock()
	return f()
}

func (s *Service) codeOf(ctx context.Context, c Checkout, ready *readiness) CodeStatus {
	cs := CodeStatus{Repo: c.Repo, App: c.App, Branch: c.Branch, Path: c.Path}
	if s.Manifest == nil {
		return cs
	}
	if r, ok := s.Manifest.Repos[c.Repo]; ok {
		cs.URL = r.URL
	}
	if !s.Files.Exists(c.Path) {
		return cs
	}
	// The hosting service is a call over the network, the slowest thing asked
	// here, and nothing below depends on it until the base is chosen: it is
	// asked while git is.
	type asked struct {
		review *Review
		err    string
	}
	reviewed := make(chan asked, 1)
	go func() {
		r, e := s.reviewOf(ctx, ready, cs.URL, c.Branch)
		reviewed <- asked{r, e}
	}()
	clone := s.Manifest.CloneDir(s.Multiverse, c.Repo)
	cs.Freshness = s.freshnessOf(ctx, c.Path, s.followed(ctx, c.Repo, clone, c.Branch))
	cs.Fetched = s.Git.LastFetch(ctx, clone)
	// Only with a branch to measure against: asked with none, DiffStat answers
	// a different question — what is edited and not committed — and the page
	// would draw that as work that had been committed. A repository whose
	// clone has no usable origin has nothing to be measured against, so it is
	// only asked whether it has been edited.
	workKnown := false
	if cs.Follows != "" {
		if d, err := s.Git.DiffStat(ctx, c.Path, cs.Follows); err == nil {
			cs.Work, workKnown = d, true
		}
	} else if clean, err := s.Git.IsClean(ctx, c.Path); err == nil {
		cs.Dirty = !clean
	}
	if cs.Dirty {
		if d, err := s.Git.DiffStat(ctx, c.Path, ""); err == nil {
			cs.Uncommitted = d
		}
	}
	r := <-reviewed
	cs.Review, cs.ReviewError = r.review, r.err
	// What the branch amounts to is measured against what it is to be merged
	// into: the review says which, and without one it is the default branch.
	cs.Base = s.baseOf(ctx, c.Repo, clone, cs.Review)
	switch {
	case cs.Base == "":
	case workKnown && cs.Base == cs.Follows:
		// The same range, already measured: a branch that follows its base.
		cs.Change = cs.Work
	default:
		if d, err := s.Git.DiffStat(ctx, c.Path, cs.Base); err == nil {
			cs.Change = d
		} else {
			cs.BaseUnknown = true
		}
	}
	cs.Landed = s.landed(ctx, c.Path, cs)
	return cs
}

// landed says whether the branch's work is in its base already. Either signal
// settles it, because each catches what the other misses.
//
// A service that merged the review has said where the work is, and says it of
// every merge shape: a merge commit leaves the base holding the branch's own
// commits, so the branch then amounts to nothing at all and there is no change
// left to read a state off.
//
// Failing that, the base and the branch differing in nothing says the same
// thing without asking anybody — which is the only way to tell after a squash
// merge, since it keeps no commit of the branch and Change, measured from where
// the two parted, goes on showing the whole change for ever. That one is only
// asked of a branch that amounts to something: a branch sitting on its base
// differs from it in nothing for the ordinary reason, which is not work that
// landed, and a base that could not be measured against is the lack of an
// answer rather than one, as BaseUnknown says.
func (s *Service) landed(ctx context.Context, path string, cs CodeStatus) bool {
	if cs.Review != nil && cs.Review.State == ReviewMerged {
		return true
	}
	if cs.Change.Empty() || cs.BaseUnknown || cs.Base == "" {
		return false
	}
	landed, err := s.Git.Landed(ctx, path, cs.Base)
	return err == nil && landed
}

// reviewOf asks the service the repository is on, and only that one: a URL no
// host owns is a repository nobody can have opened a review on.
func (s *Service) reviewOf(ctx context.Context, ready *readiness, repoURL, branch string) (*Review, string) {
	if repoURL == "" || branch == "" {
		return nil, ""
	}
	for _, h := range s.Hosts {
		if !h.Owns(repoURL) {
			continue
		}
		// A repository on a company's own GitLab or GitHub is asked there: left to
		// its tool's default, the question goes to the public service, which has
		// never heard of the project (or of the user), and there is no review to show.
		instance := domain.Locate(repoURL, "").Host
		if at, ok := h.(HostAt); ok && instance != "" {
			h = at.At(instance)
		}
		// A service that cannot be asked is said, not left looking like a branch
		// that never had a review: nobody could otherwise tell why none shows.
		if err := ready.check(ctx, h, instance); err != nil {
			return nil, unavailableText(h, instance, err)
		}
		r, err := h.FindReview(ctx, repoURL, branch)
		if err != nil {
			return nil, err.Error()
		}
		return r, ""
	}
	return nil, ""
}

func (s *Service) baseOf(ctx context.Context, repoKey, clone string, r *Review) string {
	if r != nil && r.Base != "" {
		return r.Base
	}
	if def, err := s.baseBranch(ctx, repoKey, clone); err == nil {
		return def
	}
	return ""
}

// DiffScope says which change a diff is of.
const (
	// ScopeBranch is the branch against the one it is to be merged into.
	ScopeBranch = "branch"
	// ScopeUncommitted is what is edited and not committed.
	ScopeUncommitted = "uncommitted"
)

// UniverseDiff lists the files of one repository's change, and names what it
// is measured against. For the branch scope, base is what the caller was told
// the change is measured against; asked with none, it is worked out again.
func (s *Service) UniverseDiff(ctx context.Context, name, repo, scope, base string) (string, []FileChange, error) {
	path, ref, err := s.diffTarget(ctx, name, repo, scope, base)
	if err != nil {
		return "", nil, err
	}
	files, err := s.Git.DiffFiles(ctx, path, ref)
	return ref, files, err
}

// MaxCommits is how many of a branch's commits are listed: a branch is read
// by its newest, and one hundreds of commits long is a merge of another's history.
const MaxCommits = 50

// UniverseCommits is the commits of one repository's branch that base lacks,
// newest first: the account of the work that its commit messages already give,
// so nobody has to retell it in a note.
func (s *Service) UniverseCommits(ctx context.Context, name, repo, base string) ([]Commit, error) {
	path, ref, err := s.diffTarget(ctx, name, repo, ScopeBranch, base)
	if err != nil {
		return nil, err
	}
	return s.Git.Commits(ctx, path, ref, MaxCommits)
}

// UniverseDiffFile is the diff of one file of that list. The file has to be in
// it — the git adapter refuses a path that is not — so what is read is what the
// listing showed, not any path a caller names.
func (s *Service) UniverseDiffFile(ctx context.Context, name, repo, scope, base, file string, limit int) (patch string, truncated bool, err error) {
	path, ref, err := s.diffTarget(ctx, name, repo, scope, base)
	if err != nil {
		return "", false, err
	}
	return s.Git.DiffPatch(ctx, path, ref, file, limit)
}

// refName is what a branch may be called when it comes from a request: it is
// put after "origin/" in a revision range, so nothing that makes one is allowed.
var refName = regexp.MustCompile(`^[A-Za-z0-9._@+/-]+$`)

func validBase(b string) bool {
	return refName.MatchString(b) && !strings.HasPrefix(b, "-") && !strings.HasPrefix(b, "/") && !strings.Contains(b, "..")
}

// diffTarget finds the checkout of a repository of the universe, and the ref
// its change is measured against: none for what is uncommitted.
func (s *Service) diffTarget(ctx context.Context, name, repo, scope, base string) (path, ref string, err error) {
	st, err := s.Resolve(name)
	if err != nil {
		return "", "", err
	}
	for _, c := range s.checkouts(st) {
		if c.Repo != repo {
			continue
		}
		if s.Manifest == nil || !s.Files.Exists(c.Path) {
			break
		}
		switch scope {
		case ScopeUncommitted:
			return c.Path, "", nil
		case ScopeBranch:
			// The page says what it showed the numbers against, so the files are of
			// the same change; asking the hosting service again could answer
			// otherwise, or not at all, and cost a network call per file opened.
			if base != "" {
				if !validBase(base) {
					return "", "", fmt.Errorf("base %q is not a branch name", base)
				}
				return c.Path, base, nil
			}
			clone := s.Manifest.CloneDir(s.Multiverse, c.Repo)
			var review *Review
			if r, ok := s.Manifest.Repos[c.Repo]; ok {
				review, _ = s.reviewOf(ctx, &readiness{}, r.URL, c.Branch)
			}
			if b := s.baseOf(ctx, c.Repo, clone, review); b != "" {
				return c.Path, b, nil
			}
			return "", "", fmt.Errorf("%s has no branch to measure against", repo)
		default:
			return "", "", fmt.Errorf("scope %q: want %s or %s", scope, ScopeBranch, ScopeUncommitted)
		}
	}
	return "", "", fmt.Errorf("repository %s is not checked out in universe %s: %w", repo, name, domain.ErrNotFound)
}

// MaxFileBytes is how much of a file's current content the viewer is sent: a
// file read to look at or render, not a diff, but still not a place to stream a
// multi-megabyte generated file.
const MaxFileBytes = 512 << 10

// FileContent is a file of a universe's checkout as it stands on disk now: its
// text (empty when it is binary), whether it was cut at the limit, and its
// size. It is what the viewer's "raw" and "rendered" modes read, where the diff
// shows only what changed.
type FileContent struct {
	Text      string
	Binary    bool
	Truncated bool
	Bytes     int64
	// SHA256 is of the whole file as read, so a save can say which version it
	// was made from and be refused when the file moved on meanwhile.
	SHA256 string
}

// UniverseFile reads one file of a repository's checkout as it is now. The path
// is relative to the checkout and may not climb out of it, so a caller cannot
// read anything but a file of that repository.
func (s *Service) UniverseFile(ctx context.Context, name, repo, file string, limit int) (FileContent, error) {
	st, err := s.Resolve(name)
	if err != nil {
		return FileContent{}, err
	}
	var dir string
	for _, c := range s.checkouts(st) {
		if c.Repo == repo {
			dir = c.Path
			break
		}
	}
	if dir == "" {
		return FileContent{}, fmt.Errorf("repository %s is not checked out in universe %s: %w", repo, name, domain.ErrNotFound)
	}
	full, ok := safeJoin(dir, file)
	if !ok {
		return FileContent{}, fmt.Errorf("%q is outside the repository", file)
	}
	if !s.Files.Exists(full) {
		return FileContent{}, fmt.Errorf("%s: %w", file, domain.ErrNotFound)
	}
	if n, err := s.Files.Size(full); err == nil && n > 8<<20 {
		return FileContent{Bytes: n}, fmt.Errorf("%s is too large to show here (%d bytes)", file, n)
	}
	data, err := s.Files.ReadFile(full)
	if err != nil {
		return FileContent{}, err
	}
	sum := sha256.Sum256(data)
	fc := FileContent{Bytes: int64(len(data)), SHA256: hex.EncodeToString(sum[:])}
	if isBinary(data) {
		fc.Binary = true
		return fc, nil
	}
	if limit > 0 && len(data) > limit {
		data = data[:limit]
		fc.Truncated = true
	}
	fc.Text = string(data)
	return fc, nil
}

// safeJoin joins a repository's directory and a path relative to it, refusing
// one that climbs out of the repository with "..": a caller may read a file of
// the checkout, never anything above it.
func safeJoin(dir, file string) (string, bool) {
	full := filepath.Join(dir, file)
	rel, err := filepath.Rel(dir, full)
	if err != nil || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
		return "", false
	}
	return full, true
}

// isBinary says a file is not text when a NUL byte turns up early, the same
// cheap test git uses: a text file does not carry one.
func isBinary(data []byte) bool {
	if len(data) > 8000 {
		data = data[:8000]
	}
	for _, b := range data {
		if b == 0 {
			return true
		}
	}
	return false
}

// ErrFileChanged is a save refused because the file is no longer what the
// editor opened: somebody, often the agent, wrote it meanwhile.
var ErrFileChanged = errors.New("the file changed since it was opened")

// WriteUniverseFile saves the text of a file of a repository's checkout, as the
// web view's editor does. Only a file that is there, is text, and was read
// whole can be written — the editor never had the rest of a truncated one —
// and only while it is still the version given by sha (as UniverseFile
// reported it), so an edit made in the page cannot silently undo one made by
// an agent in the meantime. A link is not followed out of the checkout.
func (s *Service) WriteUniverseFile(ctx context.Context, name, repo, file, text, sha string) (FileContent, error) {
	st, err := s.Resolve(name)
	if err != nil {
		return FileContent{}, err
	}
	dir := s.checkoutDir(st, repo)
	if dir == "" {
		return FileContent{}, fmt.Errorf("repository %s is not checked out in universe %s: %w", repo, name, domain.ErrNotFound)
	}
	full, ok := safeJoin(dir, file)
	if !ok || filepath.Clean(full) == filepath.Clean(dir) {
		return FileContent{}, domain.Invalid("%q is outside the repository", file)
	}
	mode, err := s.Files.Mode(full)
	if err != nil {
		return FileContent{}, fmt.Errorf("%s: %w", file, domain.ErrNotFound)
	}
	if !mode.IsRegular() {
		return FileContent{}, domain.Invalid("%s is not a regular file, and only one can be edited here", file)
	}
	realDir, err1 := s.Files.RealPath(dir)
	realFile, err2 := s.Files.RealPath(full)
	if err1 != nil || err2 != nil {
		return FileContent{}, fmt.Errorf("resolve %s: %w", file, errors.Join(err1, err2))
	}
	inside, err := filepath.Rel(realDir, realFile)
	if err != nil || inside == ".." || strings.HasPrefix(inside, ".."+string(filepath.Separator)) {
		return FileContent{}, domain.Invalid("%q is outside the repository", file)
	}
	if inside == ".git" || strings.HasPrefix(filepath.ToSlash(inside), ".git/") {
		return FileContent{}, domain.Invalid("%s is git's own, not the repository's", file)
	}
	if len(text) > MaxFileBytes {
		return FileContent{}, domain.Invalid("%s would be %d bytes; the editor here takes at most %d", file, len(text), MaxFileBytes)
	}
	cur, err := s.UniverseFile(ctx, name, repo, file, MaxFileBytes)
	if err != nil {
		return FileContent{}, err
	}
	if cur.Binary || cur.Truncated {
		return FileContent{}, domain.Invalid("%s cannot be edited here: it is binary or larger than %d bytes", file, MaxFileBytes)
	}
	if sha == "" || cur.SHA256 != sha {
		return cur, fmt.Errorf("%s: %w", file, ErrFileChanged)
	}
	if err := s.Files.WriteFile(full, []byte(text), mode.Perm()); err != nil {
		return FileContent{}, err
	}
	return s.UniverseFile(ctx, name, repo, file, MaxFileBytes)
}
