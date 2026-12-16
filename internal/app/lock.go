package app

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"sync"
	"time"

	"github.com/multiversectl/multiversectl/internal/domain"
)

// Two processes, one multiverse
//
// The command line and the web view are separate programs, and an agent is a
// third. Nothing in one can see that another is halfway through creating the
// universe it is about to create, or is starting the containers it is about
// to remove. The server keeps its own operations apart, but only from each
// other.
//
// So the use cases that change something take a lock first, in the multiverse's
// own directory, and nothing that changes a universe runs twice at once:
//
//   - the multiverse lock, for the set of universes itself — creating one takes
//     the next free number and new branches, removing one gives them back;
//   - a universe's own lock, for working inside it, so different universes
//     still run side by side, which is the whole point of them.
//
// Both are taken in that order, never the other way, so two callers cannot
// each hold what the other is waiting for.
//
// The shared clones have a lock each too, taken last and only around the git
// that writes to one (a fetch, a fast-forward, adding a worktree): starting one
// universe and creating another both fetch the same clones, and two fetches of
// one repository at once fail on git's own ref locks.
//
// Waiting is never silent. After a moment whoever waits is told what it waits
// for and who has it, and then it waits up to a limit (LockWaitEnv, two minutes
// by default): an operation can take minutes — `up` builds images — and an
// agent told "busy" at once only has to try again, while one that waits gets
// on with it. Past the limit the answer is who has it and for how long.
const lockWait = 2 * time.Second

// LockWaitEnv names the variable that sets how long a lock is waited for
// (a Go duration such as 30s or 10m); 0 gives up after the first moment.
const LockWaitEnv = "MULTIVERSECTL_LOCK_WAIT"

const defaultLockTimeout = 2 * time.Minute

// lockTimeout is how long, in all, a lock is waited for, and what is wrong
// with LockWaitEnv when it does not read as a duration.
func lockTimeout() (time.Duration, string) {
	v := os.Getenv(LockWaitEnv)
	if v == "" {
		return defaultLockTimeout, ""
	}
	d, err := time.ParseDuration(v)
	if err != nil || d < 0 {
		return defaultLockTimeout, fmt.Sprintf("%s=%q is not a duration such as 30s or 10m; waiting the default %s", LockWaitEnv, v, defaultLockTimeout)
	}
	return d, ""
}

var badLockWait sync.Once

// lockProject guards the set of universes: their names, numbers and branches.
func (s *Service) lockProject(ctx context.Context) (Unlock, error) {
	return s.lock(ctx, "multiverse", "this multiverse")
}

// lockUniverse guards one universe, so another may be worked on at the same time.
func (s *Service) lockUniverse(ctx context.Context, id, name string) (Unlock, error) {
	return s.lock(ctx, "universe-"+id, "universe "+name)
}

// withUniverse is how every use case that changes one universe begins: resolve
// it, take its lock, and resolve it again — what it was before the wait is not
// what whoever held the lock left behind, and a universe can be removed while
// another command queues for it.
func (s *Service) withUniverse(ctx context.Context, name string, fn func(domain.UniverseState) error) error {
	st, err := s.Resolve(name)
	if err != nil {
		return err
	}
	unlock, err := s.lockUniverse(ctx, st.ID, st.Name)
	if err != nil {
		return err
	}
	defer unlock()
	if st, err = s.Resolve(name); err != nil {
		return err
	}
	return fn(st)
}

// lock takes one, and does nothing when no Locks port is wired — which is how
// the tests run, and is why the wiring in internal/wire always sets one.
func (s *Service) lock(ctx context.Context, name, what string) (Unlock, error) {
	if s.Locks == nil {
		return func() {}, nil
	}
	path := filepath.Join(s.Multiverse, ".multiverse", "locks", name+".lock")
	began := time.Now()
	unlock, err := s.Locks.Acquire(ctx, path, lockWait)
	busy, ok := err.(*Busy)
	if !ok {
		return unlock, err
	}
	timeout, bad := lockTimeout()
	if bad != "" {
		badLockWait.Do(func() { s.Out.Warn("%s", bad) })
	}
	if rest := timeout - lockWait; rest > 0 {
		s.Out.Info("waiting for %s: %s (up to %s)", what, holderOr(busy.Holder), rest.Round(time.Second))
		started := time.Now()
		unlock, err = s.Locks.Acquire(ctx, path, rest)
		if err == nil {
			s.say(1, "%s is free after %s", what, time.Since(started).Round(time.Second))
			return unlock, nil
		}
		if again, ok := err.(*Busy); ok {
			busy = again
		} else {
			return nil, err
		}
	}
	busy.What, busy.Waited = what, max(time.Since(began), time.Second)
	return nil, busy
}

// lockClone guards one shared clone while git writes to it.
func (s *Service) lockClone(ctx context.Context, key string) (Unlock, error) {
	return s.lock(ctx, "clone-"+key, "the shared clone of "+key)
}

// onClone runs fn holding a shared clone's lock.
func (s *Service) onClone(ctx context.Context, key string, fn func() error) error {
	unlock, err := s.lockClone(ctx, key)
	if err != nil {
		return err
	}
	defer unlock()
	return fn()
}

// tryClone runs fn holding a shared clone's lock if it is free within a
// moment, and otherwise not at all: for work nobody asked for, such as a page
// fetching again on its own, which is not worth waiting behind somebody.
func (s *Service) tryClone(ctx context.Context, key string, fn func()) {
	if s.Locks == nil {
		fn()
		return
	}
	unlock, err := s.Locks.Acquire(ctx, filepath.Join(s.Multiverse, ".multiverse", "locks", "clone-"+key+".lock"), lockWait)
	if err != nil {
		return
	}
	defer unlock()
	fn()
}

// rollbackOnClone runs fn holding the clone's lock if it is free within a
// moment, and without it if not: taking back a half-made universe cannot wait
// minutes behind a fetch, and a worktree's removal hardly touches what a fetch
// does.
func (s *Service) rollbackOnClone(ctx context.Context, key string, fn func() error) error {
	if s.Locks != nil {
		if unlock, err := s.Locks.Acquire(ctx, filepath.Join(s.Multiverse, ".multiverse", "locks", "clone-"+key+".lock"), lockWait); err == nil {
			defer unlock()
		}
	}
	return fn()
}

func holderOr(h string) string {
	if h == "" {
		return "another multiversectl is working on it"
	}
	return h + " has it"
}
