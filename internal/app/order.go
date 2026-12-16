package app

import (
	"errors"
	"fmt"
	"strings"

	"github.com/multiversectl/multiversectl/internal/domain"
)

// The most an order may hold: names are a manifest's, and a manifest with
// more apps or services than this is not one anybody orders by hand.
const (
	maxOrdered  = 500
	maxNameSize = 200
)

// AppOrderOf is the order chosen for a multiverse's apps and services, empty
// when none was.
func (s *Service) AppOrderOf(multiverse string) (AppOrder, error) {
	e, err := s.entryOf(multiverse)
	if err != nil || e.Order == nil {
		return AppOrder{}, err
	}
	return *e.Order, nil
}

// SetAppOrder keeps an order for a multiverse's apps and services; an empty
// one forgets it, so the page orders them itself again.
func (s *Service) SetAppOrder(multiverse string, o AppOrder) error {
	if err := validOrder(o); err != nil {
		return err
	}
	if _, err := s.entryOf(multiverse); err != nil {
		return err
	}
	c, err := s.Config.Load()
	if err != nil {
		return err
	}
	e := c.Multiverses[multiverse]
	for k, v := range o.Services {
		if len(v) == 0 {
			delete(o.Services, k)
		}
	}
	if len(o.Apps) == 0 && len(o.Services) == 0 {
		e.Order = nil
	} else {
		e.Order = &o
	}
	c.Multiverses[multiverse] = e
	return s.Config.Save(c)
}

func (s *Service) entryOf(multiverse string) (MultiverseEntry, error) {
	if s.Config == nil {
		return MultiverseEntry{}, errors.New("no configuration to keep the order in")
	}
	c, err := s.Config.Load()
	if err != nil {
		return MultiverseEntry{}, err
	}
	e, ok := c.Multiverses[multiverse]
	if !ok {
		return MultiverseEntry{}, fmt.Errorf("no multiverse %q is installed: %w", multiverse, domain.ErrNotFound)
	}
	return e, nil
}

func validOrder(o AppOrder) error {
	names := func(what string, list []string) error {
		if len(list) > maxOrdered {
			return domain.Invalid("an order of %d %s: at most %d", len(list), what, maxOrdered)
		}
		seen := map[string]bool{}
		for _, n := range list {
			if strings.TrimSpace(n) == "" || len(n) > maxNameSize {
				return domain.Invalid("%q is not the name of one of the %s", n, what)
			}
			if seen[n] {
				return domain.Invalid("%q is named twice in the order of the %s", n, what)
			}
			seen[n] = true
		}
		return nil
	}
	if err := names("apps", o.Apps); err != nil {
		return err
	}
	if len(o.Services) > maxOrdered {
		return domain.Invalid("an order for %d apps' services: at most %d", len(o.Services), maxOrdered)
	}
	for app, list := range o.Services {
		if err := names("apps", []string{app}); err != nil {
			return err
		}
		if err := names("services of "+app, list); err != nil {
			return err
		}
	}
	return nil
}
