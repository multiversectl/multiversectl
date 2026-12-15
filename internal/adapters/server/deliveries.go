package server

import (
	"context"
	"sync"
	"time"

	"github.com/multiversectl/multiversectl/internal/app"
)

// deliveries hands what is queued for an agent to it once it stops working,
// from the server, so a message sent from a page closed since still arrives.
// One loop for all of them, running only while something waits: each round
// reads each universe's agents once and flushes the idle ones. An agent only
// its stop hook reaches is let go; the hook delivers to it.
type deliveries struct {
	mu      sync.Mutex
	waiting map[deliveryKey]bool
	running bool
	service func(multiverse string) (*app.Service, error)
}

type deliveryKey struct{ multiverse, universe, agent string }

// every is how often the loop looks; lasting is how long an agent is waited on.
var (
	deliveryEvery   = 5 * time.Second
	deliveryLasting = 12 * time.Hour
)

func (d *deliveries) wait(multiverse, universe, agent string) {
	if d == nil {
		return
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	d.waiting[deliveryKey{multiverse, universe, agent}] = true
	if !d.running {
		d.running = true
		go d.loop()
	}
}

func (d *deliveries) loop() {
	ctx, cancel := context.WithTimeout(context.Background(), deliveryLasting)
	defer cancel()
	t := time.NewTicker(deliveryEvery)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
		case <-t.C:
		}
		d.mu.Lock()
		if ctx.Err() != nil || len(d.waiting) == 0 {
			clear(d.waiting)
			d.running = false
			d.mu.Unlock()
			return
		}
		byUniverse := map[deliveryKey][]string{}
		for k := range d.waiting {
			u := deliveryKey{k.multiverse, k.universe, ""}
			byUniverse[u] = append(byUniverse[u], k.agent)
		}
		clear(d.waiting)
		d.mu.Unlock()

		for u, ids := range byUniverse {
			svc, err := d.service(u.multiverse)
			if err != nil {
				continue
			}
			still, _ := svc.FlushIdle(ctx, u.universe, ids)
			d.mu.Lock()
			for _, id := range still {
				d.waiting[deliveryKey{u.multiverse, u.universe, id}] = true
			}
			d.mu.Unlock()
		}
	}
}
