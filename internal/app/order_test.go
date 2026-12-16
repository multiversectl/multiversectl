package app

import (
	"errors"
	"strings"
	"testing"

	"github.com/multiversectl/multiversectl/internal/domain"
)

// savedConfig keeps what is saved, as the file would.
type savedConfig struct{ c Config }

func (f *savedConfig) Load() (Config, error) { return f.c, nil }
func (f *savedConfig) Save(c Config) error   { f.c = c; return nil }
func (*savedConfig) Path() string            { return "" }

func TestAnOrderIsKeptForItsMultiverseAndForgottenWhenEmpty(t *testing.T) {
	cfg := &savedConfig{c: Config{Multiverses: map[string]MultiverseEntry{"acme": {Root: "/a"}, "beta": {Root: "/b"}}}}
	s := &Service{Deps: Deps{Config: cfg}}
	o := AppOrder{Apps: []string{"ui", "api"}, Services: map[string][]string{"api": {"db", "web"}, "ui": {}}}
	if err := s.SetAppOrder("acme", o); err != nil {
		t.Fatal(err)
	}
	got, err := s.AppOrderOf("acme")
	if err != nil || strings.Join(got.Apps, ",") != "ui,api" || strings.Join(got.Services["api"], ",") != "db,web" {
		t.Fatalf("read back: %+v %v", got, err)
	}
	if _, kept := got.Services["ui"]; kept {
		t.Fatalf("an empty list is not kept: %+v", got.Services)
	}
	if cfg.c.Multiverses["acme"].Root != "/a" {
		t.Fatalf("the rest of the entry is kept: %+v", cfg.c.Multiverses["acme"])
	}
	if b, _ := s.AppOrderOf("beta"); len(b.Apps) != 0 {
		t.Fatalf("another multiverse has its own: %+v", b)
	}
	if err := s.SetAppOrder("acme", AppOrder{}); err != nil || cfg.c.Multiverses["acme"].Order != nil {
		t.Fatalf("an empty order forgets it: %v %+v", err, cfg.c.Multiverses["acme"].Order)
	}
}

func TestAnOrderIsRefusedForAMultiverseNotInstalledOrNamesThatCannotBe(t *testing.T) {
	cfg := &savedConfig{c: Config{Multiverses: map[string]MultiverseEntry{"acme": {}}}}
	s := &Service{Deps: Deps{Config: cfg}}
	if err := s.SetAppOrder("nope", AppOrder{Apps: []string{"api"}}); !errors.Is(err, domain.ErrNotFound) {
		t.Fatalf("not installed: %v", err)
	}
	if _, err := s.AppOrderOf("nope"); !errors.Is(err, domain.ErrNotFound) {
		t.Fatalf("read, not installed: %v", err)
	}
	for _, o := range []AppOrder{
		{Apps: []string{"api", "api"}},
		{Apps: []string{" "}},
		{Services: map[string][]string{"api": {"web", "web"}}},
		{Services: map[string][]string{"": {"web"}}},
		{Apps: []string{strings.Repeat("x", maxNameSize+1)}},
	} {
		if err := s.SetAppOrder("acme", o); !errors.Is(err, domain.ErrInvalid) {
			t.Errorf("%+v: %v", o, err)
		}
	}
}
