package app

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/multiversectl/multiversectl/internal/domain"
)

type fakeLocks struct {
	taken []string // the lock names, in the order they were asked for
	busy  string   // a name that is reported as held by somebody else
	held  map[string]bool
}

func (f *fakeLocks) Acquire(_ context.Context, path string, _ time.Duration) (Unlock, error) {
	name := strings.TrimSuffix(filepath.Base(path), ".lock")
	f.taken = append(f.taken, name)
	if name == f.busy {
		return nil, &Busy{Holder: "pid 42: multiversectl universe up 3"}
	}
	if f.held == nil {
		f.held = map[string]bool{}
	}
	if f.held[name] {
		return nil, errors.New("taken twice by the same process: " + name)
	}
	f.held[name] = true
	return func() { f.held[name] = false }, nil
}

func lockedService(locks *fakeLocks) *Service {
	store := &pruneStore{states: []domain.UniverseState{
		{ID: "3", Name: "3", Slug: "u3", Project: "acme-u3", Branches: map[string]string{"api": "u3"}},
	}}
	m := &domain.Manifest{Name: "acme", Repos: map[string]domain.Repo{"api": {}}}
	return New(Deps{Store: store, Runtime: removeRuntime{}, Git: &removeGit{}, Files: everywhere{},
		Out: discardOut{}, Locks: locks}, "/ws", m, "test")
}

// The command line and the web view are different programs: what keeps them
// off each other is a lock in the project, and being told who has it.
func TestWorkingOnAUniverseAnotherProcessHasIsRefused(t *testing.T) {
	s := lockedService(&fakeLocks{busy: "universe-3"})
	err := s.Stop(context.Background(), StopInput{Universe: "3"})
	var busy *Busy
	if !errors.As(err, &busy) {
		t.Fatalf("want it refused, got %v", err)
	}
	if !strings.Contains(err.Error(), "universe 3") || !strings.Contains(err.Error(), "pid 42") {
		t.Errorf("want what is busy and who has it, got %q", err)
	}
}

func TestRemovingTakesTheProjectThenTheUniverse(t *testing.T) {
	locks := &fakeLocks{}
	s := lockedService(locks)
	if err := s.Remove(context.Background(), RemoveInput{Universe: "3"}); err != nil {
		t.Fatalf("Remove: %v", err)
	}
	// Then the shared clone, for the git that writes to it: always last.
	want := []string{"multiverse", "universe-3", "clone-api", "clone-api"}
	if len(locks.taken) != len(want) {
		t.Fatalf("want %v, got %v", want, locks.taken)
	}
	for i, name := range want {
		if locks.taken[i] != name {
			// Order matters: two callers taking them the other way round would
			// each hold what the other waits for.
			t.Errorf("lock %d = %s, want %s (always multiverse first)", i, locks.taken[i], name)
		}
	}
}

// Prune removes one universe after another, and Remove takes the locks for
// each. If Prune held the project lock too, it would be this same process
// waiting for a lock it already has — a wait with no end.
func TestPruningDoesNotWaitForItself(t *testing.T) {
	locks := &fakeLocks{}
	s := lockedService(locks)
	done := make(chan error, 1)
	go func() {
		_, err := s.Prune(context.Background(), []PruneItem{{Name: "3"}})
		done <- err
	}()
	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("Prune: %v", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("Prune is waiting for a lock it holds itself")
	}
}

func TestWithoutALockPortNothingLocks(t *testing.T) {
	store := &pruneStore{states: []domain.UniverseState{{ID: "3", Name: "3", Project: "acme-u3"}}}
	m := &domain.Manifest{Name: "acme", Repos: map[string]domain.Repo{"api": {}}}
	s := New(Deps{Store: store, Runtime: removeRuntime{}, Git: &removeGit{}, Files: everywhere{},
		Out: discardOut{}}, "/ws", m, "test")
	if err := s.Remove(context.Background(), RemoveInput{Universe: "3"}); err != nil {
		t.Fatalf("want it to run unlocked, got %v", err)
	}
}

// busyOnce is a lock somebody else has the first time it is asked for, and
// that is free after.
type busyOnce struct{ asked int }

func (b *busyOnce) Acquire(context.Context, string, time.Duration) (Unlock, error) {
	b.asked++
	if b.asked == 1 {
		return nil, &Busy{Holder: "pid 42: multiversectl universe new"}
	}
	return func() {}, nil
}

type heard struct{ lines []string }

func (s *heard) Info(f string, a ...any)  { s.lines = append(s.lines, fmt.Sprintf(f, a...)) }
func (s *heard) OK(f string, a ...any)    { s.Info(f, a...) }
func (s *heard) Warn(f string, a ...any)  { s.Info(f, a...) }
func (s *heard) Plain(f string, a ...any) { s.Info(f, a...) }
func (*heard) Table([]string, [][]string) {}

// Somebody else holding a lock is waited for, and whoever waits is told who.
func TestALockThatIsBusyIsWaitedForAndSaid(t *testing.T) {
	out := &heard{}
	s := New(Deps{Locks: &busyOnce{}, Out: out}, "/ws", nil, "test")
	unlock, err := s.lockClone(context.Background(), "api")
	if err != nil {
		t.Fatalf("want it waited for, got %v", err)
	}
	unlock()
	if len(out.lines) != 1 || !strings.Contains(out.lines[0], "waiting for the shared clone of api") || !strings.Contains(out.lines[0], "pid 42") {
		t.Errorf("want who is waited for heard, got %q", out.lines)
	}
}

// Past the limit it gives up, saying who had it, for how long it waited and
// how to wait longer.
func TestALockStillBusyAtTheLimitSaysSo(t *testing.T) {
	t.Setenv(LockWaitEnv, "1m")
	s := lockedService(&fakeLocks{busy: "universe-3"})
	err := s.Stop(context.Background(), StopInput{Universe: "3"})
	if err == nil || !strings.Contains(err.Error(), "and was still after") || !strings.Contains(err.Error(), LockWaitEnv) {
		t.Errorf("want the wait and how to wait longer, got %v", err)
	}
}
