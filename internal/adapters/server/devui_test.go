package server

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io"
	"math"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/multiversectl/multiversectl/internal/app"
)

// TestDevUI serves the web view over an invented project, for looking at it
// and for the screenshots in the documentation. It is skipped unless MVCTL_DEV_UI
// is set, and the data is the example one the docs use — acme on example.test —
// never anything from the machine it runs on.
//
//	MVCTL_DEV_UI=1 go test ./internal/adapters/server -run TestDevUI -timeout 0
type demo struct{ *fake }

// The file the demo shows as it is now, and edits in place.
var demoFile = "from decimal import Decimal\n\nfrom django.db import models\n\nfrom .customers import Customer\n\n\n" +
	"class Invoice(models.Model):\n    \"\"\"An invoice as it was issued: what it is for, and to whom.\"\"\"\n\n" +
	"    number = models.CharField(max_length=20, unique=True)\n    customer = models.ForeignKey(Customer, on_delete=models.PROTECT)\n" +
	"    issued = models.DateField()\n" + strings.Repeat("    # …\n", 5) +
	"    net = models.DecimalField(max_digits=10, decimal_places=2)\n    tax = models.DecimalField(max_digits=10, decimal_places=2, default=0)\n\n" +
	"    @property\n    def total(self) -> Decimal:\n        return self.net + self.tax\n"

func (d demo) File(_ context.Context, _, _, _, file string) (fileContentView, error) {
	sum := sha256.Sum256([]byte(demoFile))
	return fileContentView{Path: file, Text: demoFile, Bytes: int64(len(demoFile)), SHA256: hex.EncodeToString(sum[:])}, nil
}

func (d demo) SaveFile(ctx context.Context, r saveRequest) (fileContentView, error) {
	cur, _ := d.File(ctx, "", "", "", r.File)
	if cur.SHA256 != r.SHA256 {
		return cur, app.ErrFileChanged
	}
	demoFile = r.Text
	return d.File(ctx, "", "", "", r.File)
}

// Agents are two pretend agents in universe 3, so the page's agent menu can
// be tried; a message to them is only logged.
func (d demo) Agents(_ context.Context, _, universe string) (agentsView, error) {
	if universe != "3" {
		return agentsView{Agents: []agentView{}}, nil
	}
	demoMu.Lock()
	defer demoMu.Unlock()
	list := []agentView{
		{ID: "claude:8f3c2a1e", Tool: "claude", Name: "tax column", State: "idle", Dir: "/demo/universes/3/api", Bound: true, As: "keeping the tax column", BoundAt: time.Now().Add(-40 * time.Minute).UTC().Format(time.RFC3339), Via: []string{"direct"}, Delivery: "stop"},
		{ID: "codex:01a2b3c4", Tool: "codex", State: "working", Dir: "/demo/universes/3/ui", Focused: true, Via: []string{"direct", "bridge"}, Delivery: "now"},
		{ID: "w2:p3", Tool: "opencode", State: "idle", Dir: "/demo/universes/3/billing", Via: []string{"bridge"}, Delivery: "now"},
	}
	for i := range list {
		list[i].Queued = demoQueue[list[i].ID]
	}
	return agentsView{Agents: list}, nil
}

// The demo's queue: what a message to a busy agent, or to Claude Code, waits in.
var (
	demoMu    sync.Mutex
	demoQueue = map[string][]queuedView{"claude:8f3c2a1e": {
		{ID: "1", Text: "Also round the tax to the cent, half up.", At: time.Now().Add(-3 * time.Minute).UTC().Format(time.RFC3339)},
		{ID: "2", Text: "And add the column to the CSV export.", At: time.Now().Add(-time.Minute).UTC().Format(time.RFC3339)},
	}}
)

// CheckoutDir is this repository, so a language server has real code to read.
func (d demo) CheckoutDir(context.Context, string, string, string) (string, error) {
	return filepath.Abs("../../..")
}

func (d demo) AgentScreen(_ context.Context, _, _, id string, _ int) (app.Screen, error) {
	if id == "codex:01a2b3c4" {
		return app.Screen{From: "terminal", Text: "› Make the invoice list show the tax column\n\n• Reading ui/src/invoices/list.tsx\n• Editing ui/src/invoices/list.tsx (+18 -4)\n\n  Working (1m 12s • esc to interrupt)\n"}, nil
	}
	t0 := time.Now().Add(-55 * time.Minute)
	at := func(m int) time.Time { return t0.Add(time.Duration(m) * time.Minute) }
	return app.Screen{From: "conversation", Turns: []app.Turn{
		{Role: "user", Text: "Add a tax column to invoices, kept apart from the net amount.", At: at(0)},
		{Role: "agent", Text: "I'll split `total` into **net** and **tax** on the `Invoice` model, and keep `total` as their sum so nothing reading it breaks.", At: at(1)},
		{Role: "tool", Tool: "Read", Text: "api/invoices/models.py", At: at(1)},
		{Role: "tool", Tool: "Edit", Text: "api/invoices/models.py", At: at(2)},
		{Role: "tool", Tool: "Bash", Text: "python manage.py makemigrations invoices", At: at(3)},
		{Role: "tool", Tool: "Bash", Text: "pytest api/invoices -q", Failed: true, At: at(4)},
		{Role: "tool", Tool: "Edit", Text: "api/invoices/tests/test_tax.py", At: at(5)},
		{Role: "tool", Tool: "Bash", Text: "pytest api/invoices -q", At: at(6)},
		{Role: "agent", Text: "Done. The model now keeps both amounts:\n\n```python\nnet = models.DecimalField(max_digits=10, decimal_places=2)\ntax = models.DecimalField(max_digits=10, decimal_places=2, default=0)\n\n@property\ndef total(self):\n    return self.net + self.tax\n```\n\n- Migration `0007_invoice_net_tax` fills `tax` with 0 for invoices already issued.\n- One test failed at first: the fixture still set `total`. Fixed.", At: at(7)},
		{Role: "user", Web: true, Text: "The user left a comment on the code of universe 3, waiting for you:\n\nc1 on api/invoices/models.py:20-21:\n  Should tax be nullable for the invoices imported before this?", At: at(20)},
		{Role: "agent", Text: "No — the migration fills it with `0`, so the total reads the same for old invoices. I added a test for that and answered on the comment.", At: at(21)},
		{Role: "tool", Tool: "Bash", Text: "multiversectl universe comments reply 3 c1 --by claude --resolve \"…\"", At: at(22)},
	}}, nil
}

func (d demo) PromptAgent(_ context.Context, r promptRequest) (bool, error) {
	fmt.Printf("prompt %s %s %s: waiting=%v %q\n", r.Universe, r.ID, r.Action, r.Waiting, r.Text)
	demoMu.Lock()
	defer demoMu.Unlock()
	q := demoQueue[r.ID]
	switch r.Action {
	case "unqueue":
		demoQueue[r.ID] = slices.DeleteFunc(q, func(m queuedView) bool { return m.ID == r.Message })
		return false, nil
	case "flush":
		delete(demoQueue, r.ID)
		return false, nil
	}
	if r.ID == "w2:p3" && len(q) == 0 {
		return false, nil
	}
	text := r.Text
	if r.Waiting {
		text = strings.TrimSpace(text + "\n\n(the comments waiting)")
	}
	demoQueue[r.ID] = append(q, queuedView{ID: strconv.FormatInt(time.Now().UnixNano(), 10), Text: text, At: time.Now().UTC().Format(time.RFC3339)})
	return true, nil
}

func (d demo) FleetStats(_ context.Context, _ string) (fleetStatsView, error) {
	t := float64(time.Now().UnixMilli()) / 1000
	row := func(u, app, service string, base, swing, mem float64, seed float64) fleetStatRow {
		cpu := base + swing*math.Sin(t/9+seed) + swing/3*math.Sin(t/2.3+seed*2)
		if cpu < 0.2 {
			cpu = 0.2
		}
		return fleetStatRow{Multiverse: "acme", Universe: u, App: app, Service: service,
			statView: statView{Name: "acme-u" + u + "-" + app + "-" + service + "-1", CPU: cpu,
				Mem: mem * (1 + 0.04*math.Sin(t/17+seed)), MemLimit: 8 << 30, Memory: mem / float64(uint64(8)<<30) * 100,
				MemUsage: fmt.Sprintf("%.0fMiB / 8GiB", mem/(1<<20)), NetIO: "12.4MB / 3.1MB", PIDs: 24}}
	}
	return fleetStatsView{At: time.Now().UTC().Format(time.RFC3339), Rows: []fleetStatRow{
		row("3", "api", "web", 24, 14, 512<<20, 0),
		row("3", "api", "worker", 9, 7, 268<<20, 1.4),
		row("3", "api", "db", 3, 2, 190<<20, 2.6),
		row("3", "ui", "app", 17, 11, 740<<20, 3.3),
		row("4", "api", "web", 12, 9, 430<<20, 4.1),
		row("4", "api", "db", 2, 1.5, 186<<20, 5),
		row("4", "ui", "app", 7, 5, 612<<20, 5.8),
		row("7", "api", "web", 31, 18, 560<<20, 6.5),
		row("7", "ui", "app", 11, 9, 690<<20, 7.2),
	}}, nil
}

func (d demo) Stats(_ context.Context, _, universe string) ([]statView, error) {
	all, _ := d.FleetStats(context.Background(), "")
	var out []statView
	for _, r := range all.Rows {
		if r.Universe == universe {
			out = append(out, r.statView)
		}
	}
	return out, nil
}

// PulseSample animates a per-universe reading: universe 3 and 7 are capped (so
// the tile shows used / cap), universe 4 has no memory limit (so it shows the
// figure alone), and 7 runs near its cap, to show the warning colour.
func (d demo) PulseSample(context.Context) ([]pulseSample, error) {
	t := float64(time.Now().UnixMilli()) / 1000
	wob := func(base, swing, seed float64) float64 {
		if v := base + swing*math.Sin(t/9+seed); v > 0 {
			return v
		}
		return 0
	}
	const gib = 1 << 30
	return []pulseSample{
		{Multiverse: "acme", Universe: "3", CPU: wob(1.2, 0.5, 0), CPUCap: 4, Mem: wob(1.7, 0.2, 1) * gib, MemCap: 8 * gib, Rx: 124 << 20, Tx: 31 << 20},
		{Multiverse: "acme", Universe: "4", CPU: wob(0.4, 0.3, 2), CPUCap: 16, Mem: wob(1.2, 0.15, 3) * gib, Rx: 42 << 20, Tx: 9 << 20},
		{Multiverse: "acme", Universe: "7", CPU: wob(1.1, 0.4, 4), CPUCap: 2, Mem: wob(3.6, 0.15, 5) * gib, MemCap: 4 * gib, Rx: 210 << 20, Tx: 56 << 20},
	}, nil
}

func (d demo) PulseDisk(context.Context) (map[string]pulseDisk, error) {
	gib := float64(1 << 30)
	return map[string]pulseDisk{
		"acme/3": {Data: int64(3.4 * gib), Src: int64(0.82 * gib)},
		"acme/4": {Data: int64(2.1 * gib), Src: int64(1.4 * gib)},
		"acme/7": {Data: int64(5.2 * gib), Src: int64(0.64 * gib)},
	}, nil
}

// Logs writes the kind of thing a dev server writes: colour, a table, and a
// spinner that rewrites its own line.
func (d demo) Logs(ctx context.Context, _, _, appKey, service string, tail int, follow bool, w io.Writer) error {
	at := time.Now().Add(-9 * time.Minute)
	say := func(f string, a ...any) {
		at = at.Add(7 * time.Second)
		fmt.Fprintf(w, "%s %s\n", at.UTC().Format(time.RFC3339Nano), fmt.Sprintf(f, a...))
	}
	say("\x1b[2m[acme/%s]\x1b[22m \x1b[32mstarting\x1b[39m %s", appKey, service)
	say("\x1b[1mBuilt files\x1b[22m          \x1b[2m|\x1b[22m \x1b[1mNames\x1b[22m             \x1b[2m|\x1b[22m \x1b[1mRaw size\x1b[22m")
	for _, f := range [][2]string{{"main-7KQ2F4.js", "main"}, {"polyfills-3B1A.js", "polyfills"}, {"styles-9CDE.css", "styles"}} {
		say("\x1b[36m%-22s\x1b[39m \x1b[2m|\x1b[22m %-17s \x1b[2m|\x1b[22m \x1b[33m%8s\x1b[39m", f[0], f[1], "214.70 kB")
	}
	say("-\x1b[1G\\\x1b[1G|\x1b[1G/\x1b[1Gbundle generation complete \x1b[2m[2.918 seconds]\x1b[22m")
	say("\x1b[32m✓\x1b[39m listening on \x1b[4mhttps://%s-3.example.test\x1b[24m", appKey)
	say("\x1b[2m12:04:11\x1b[22m \x1b[36mGET\x1b[39m  /api/invoices            \x1b[32m200\x1b[39m  \x1b[2m31ms\x1b[22m")
	say("\x1b[2m12:04:12\x1b[22m \x1b[36mGET\x1b[39m  /api/invoices/8821       \x1b[32m200\x1b[39m  \x1b[2m12ms\x1b[22m")
	say("\x1b[2m12:04:14\x1b[22m \x1b[35mPOST\x1b[39m /api/invoices/8821/send  \x1b[32m201\x1b[39m  \x1b[2m244ms\x1b[22m")
	say("\x1b[33mwarning\x1b[39m deprecated: the tax column moves to its own table in 4.0")
	say("\x1b[2m12:04:31\x1b[22m \x1b[36mGET\x1b[39m  /api/reports/monthly     \x1b[31m500\x1b[39m  \x1b[2m1.9s\x1b[22m")
	say("\x1b[31mERROR\x1b[39m report.monthly: division by zero at totals.py:118")
	say("\x1b[2m12:04:49\x1b[22m \x1b[36mGET\x1b[39m  /healthz                 \x1b[32m200\x1b[39m  \x1b[2m2ms\x1b[22m")
	paths := []string{"/api/invoices", "/api/invoices/8821", "/api/customers?page=2", "/api/reports/monthly",
		"/api/invoices/8821/lines", "/healthz", "/api/customers/412", "/api/invoices?open=1"}
	for i, p := range paths {
		say("\x1b[2m12:0%d:%02d\x1b[22m \x1b[36mGET\x1b[39m  %-24s \x1b[32m200\x1b[39m  \x1b[2m%dms\x1b[22m", 5+i/6, (i*7)%60, p, 9+i*13%180)
	}
	say("\x1b[2m12:06:02\x1b[22m \x1b[35mPOST\x1b[39m /api/invoices            \x1b[32m201\x1b[39m  \x1b[2m188ms\x1b[22m")
	say("\x1b[33mwarning\x1b[39m worker queue is 1,204 deep")
	for i, p := range paths {
		say("\x1b[2m12:0%d:%02d\x1b[22m \x1b[36mGET\x1b[39m  %-24s \x1b[32m200\x1b[39m  \x1b[2m%dms\x1b[22m", 6+i/6, (i*11)%60, p, 11+i*7%140)
	}
	if follow {
		for n := 1; ; n++ {
			select {
			case <-ctx.Done():
				return nil
			case <-time.After(3 * time.Second):
				say("\x1b[2m12:05:%02d\x1b[22m \x1b[36mGET\x1b[39m  /api/invoices            \x1b[32m200\x1b[39m  \x1b[2m%dms\x1b[22m", n%60, 20+n%40)
			}
		}
	}
	return nil
}

func TestDevUI(t *testing.T) {
	if os.Getenv("MVCTL_DEV_UI") == "" {
		t.Skip("set MVCTL_DEV_UI=1 to serve the example fleet")
	}
	b := demo{fake: demoFleet()}
	opts := Options{Addr: "127.0.0.1:7791", Version: "1.4.0", Token: "devtoken"}
	// MVCTL_DEV_UI_ADDR serves it elsewhere, so two can run side by side.
	if addr := os.Getenv("MVCTL_DEV_UI_ADDR"); addr != "" {
		opts.Addr = addr
	}
	// MVCTL_DEV_UI_DIR serves a build of the web app from a folder (ng build's
	// browser/ folder) instead of the one embedded: no rebuild of this test.
	if dir := os.Getenv("MVCTL_DEV_UI_DIR"); dir != "" {
		opts.App = os.DirFS(dir)
	}
	err := Serve(context.Background(), b, opts,
		func(u string) { fmt.Println("example fleet on", u) })
	if err != nil {
		t.Fatal(err)
	}
}

func demoFleet() *fake {
	svc := func(name, state, detail string) serviceView {
		return serviceView{Name: name, State: state, Detail: detail}
	}
	app := func(key, branch string, running, expected int, hosts []urlView, services ...serviceView) appView {
		return appView{Key: key, Repo: key, Branch: branch, Path: "/home/me/acme/universes/" + branch[1:] + "/" + key,
			Running: running, Expected: expected, URLs: hosts, Services: services}
	}
	url := func(host, service, u string) urlView { return urlView{Host: host, Service: service, URL: u} }
	fwd := func(host, service, u string) urlView {
		return urlView{Host: host, Service: service, URL: u, Forwarded: true}
	}
	now := time.Now().UTC()
	stamped := func(ago time.Duration, by, text string, n int) noteView {
		return noteView{ID: fmt.Sprintf("n%d", n), At: now.Add(-ago).Format(time.RFC3339), By: by, Text: text}
	}
	manifest := `# The invoice stack: the api, its ui, and billing.
apiVersion: multiverse/v1alpha1
kind: Multiverse
metadata:
  name: acme
spec:
  expose: local
  domain: example.test
  branch: u{{universe}}

  repos:
    - name: api
      url: git@example.test:acme/api.git
    - name: ui
      url: git@example.test:acme/ui.git
    - name: billing
      url: git@example.test:acme/billing.git

  apps:
    - name: api
      repo: api
      build: true
      secrets: [.env]
      hosts:
        - name: api
          service: web
          port: 8000
    - name: ui
      repo: ui
      hosts:
        - name: ui
          service: app
          port: 4200
`
	started := `# The invoice stack: the api, its ui, and billing.
apiVersion: multiverse/v1alpha1
kind: Multiverse
metadata:
  name: acme
spec:
  expose: local
  domain: example.test
  branch: u{{universe}}

  repos:
    - name: api
      url: git@example.test:acme/api.git
    - name: ui
      url: git@example.test:acme/ui.git
    - name: billing
      url: git@example.test:acme/billing.git

  apps:
    - name: api
      repo: api
      build: true
      hosts:
        - name: api
          service: web
          port: 8000
    - name: ui
      repo: ui
      hosts:
        - name: ui
          service: app
          port: 4000
`
	sum := func(s string) string { h := sha256.Sum256([]byte(s)); return hex.EncodeToString(h[:]) }
	return &fake{
		// The configuration tab reads a manifest edited since the universe
		// was started, so it has changes to show.
		config: configView{Path: "/home/me/acme/multiverse.yaml", Source: "git@example.test:acme/stack.git", SHA256: sum(manifest),
			Bytes: len(manifest), YAML: manifest, Problems: []string{}, Changed: true, Snapshot: started,
			StartedWith: &configRecordView{SHA256: sum(started), At: now.Add(-3 * time.Hour).Format(time.RFC3339), Version: "0.0.112"}},
		// The invented fleet has notes too, or the Notes section is a permanent
		// empty state in the one place the documentation looks. They read as
		// notes should: what the next reader needs, not what the commits say.
		notes: []noteView{
			stamped(50*time.Hour, "", "for the invoice tax column; robin reviews", 1),
			stamped(27*time.Hour, "claude", "blocked: the ui needs the rounding rule — half up or banker's?", 2),
			stamped(3*time.Hour, "robin", "half up. api is ready for review; ui waits on #148", 3),
		},
		fleet: fleetView{Multiverses: []fleetMultiverse{{Name: "acme", Root: "/home/me/acme", Universes: []universeView{
			{Name: "3", Slug: "u3", Project: "acme-u3", Domain: "example.test", Dir: "/home/me/acme/universes/3",
				Running: 4, Created: now.Add(-52 * time.Hour).Format(time.RFC3339), LastStarted: now.Add(-3 * time.Hour).Format(time.RFC3339),
				Note: "invoice tax column", Branches: map[string]string{"api": "u3", "ui": "u3"},
				Apps: []appView{
					app("api", "u3", 3, 3, []urlView{url("api", "web", "https://api-3.example.test")},
						svc("web", "running", "Up 3 hours"), svc("worker", "running", "Up 3 hours"), svc("db", "running", "Up 3 hours (healthy)")),
					app("ui", "u3", 1, 1, []urlView{url("ui", "app", "https://ui-3.example.test")}, svc("app", "running", "Up 3 hours")),
					app("jobs", "u3", 2, 2, []urlView{url("jobs", "dashboard", "https://jobs-3.example.test")},
						svc("dashboard", "running", "Up 3 hours"), svc("runner", "running", "Up 3 hours")),
					// billing is checked out for its code only: nothing of it runs.
					app("billing", "u3", 0, 0, nil),
				},
				Checkouts: []checkoutView{{Repo: "api", Branch: "u3", Path: "/home/me/acme/universes/3/api", App: "api"},
					{Repo: "ui", Branch: "u3", Path: "/home/me/acme/universes/3/ui", App: "ui"},
					{Repo: "billing", Branch: "u3", Path: "/home/me/acme/universes/3/billing"}}},
			{Name: "4", Slug: "u4", Project: "acme-u4", Domain: "example.test", Dir: "/home/me/acme/universes/4",
				Running: 3, Created: now.Add(-26 * time.Hour).Format(time.RFC3339), LastStarted: now.Add(-40 * time.Minute).Format(time.RFC3339),
				Branches: map[string]string{"api": "u4", "ui": "u4"}, Behind: 6,
				Apps: []appView{
					app("api", "u4", 2, 3, []urlView{url("api", "web", "https://api-4.example.test")},
						svc("web", "running", "Up 40 minutes"), svc("worker", "stopped", "Exited (0)"), svc("db", "running", "Up 40 minutes"), svc("mailer", "stopped", "Exited (1) 2 minutes ago")),
					app("ui", "u4", 1, 1, []urlView{url("ui", "app", "https://ui-4.example.test")}, svc("app", "running", "Up 40 minutes")),
				},
				Checkouts: []checkoutView{{Repo: "api", Branch: "u4", Path: "/home/me/acme/universes/4/api", App: "api", Follows: "main", Behind: 6},
					{Repo: "ui", Branch: "u4", Path: "/home/me/acme/universes/4/ui", App: "ui", Follows: "main", Behind: 6}}},
			{Name: "7", Slug: "u7", Project: "acme-u7", Domain: "example.test", Dir: "/home/me/acme/universes/7",
				Running: 2, Created: now.Add(-3 * time.Hour).Format(time.RFC3339), LastStarted: now.Add(-15 * time.Minute).Format(time.RFC3339),
				Note: "reviewing #148", Branches: map[string]string{"api": "u7", "ui": "u7"},
				Apps: []appView{
					app("api", "u7", 1, 3, []urlView{url("api", "web", "https://api-7.example.test"), fwd("api:forward", "web", "http://127.0.0.1:18007"), fwd("db:forward", "db", "http://127.0.0.1:15437")},
						svc("web", "running", "Up 15 minutes"), svc("worker", "not started", ""), svc("db", "running", "Up 15 minutes")),
					app("ui", "u7", 1, 1, []urlView{url("ui", "app", "https://ui-7.example.test")}, svc("app", "running", "Up 15 minutes")),
				},
				Checkouts: []checkoutView{{Repo: "api", Branch: "u7", Path: "/home/me/acme/universes/7/api", App: "api"},
					{Repo: "ui", Branch: "u7", Path: "/home/me/acme/universes/7/ui", App: "ui"}}},
		}}}},
		// billing is the repository whose work has landed: its branch was merged
		// and squashed away, so the change still measures whole from where the
		// two parted and only `landed` keeps the page from calling it a review
		// waiting to happen.
		code: codeView{Rows: []codeRow{
			{Repo: "api", Branch: "u3", Path: "/home/me/acme/universes/3/api", Follows: "u3", Base: "main",
				Change: &diffView{Files: 12, Added: 248, Removed: 96},
				Review: &reviewView{Number: 142, Mark: "#", State: "open", Title: "Invoices keep the tax column", URL: "https://example.test/acme/api/pull/142", Author: "robin", Updated: now.Add(-2 * time.Hour).Format(time.RFC3339)}},
			{Repo: "ui", Branch: "u3", Path: "/home/me/acme/universes/3/ui", Follows: "u3", Base: "main", Ahead: 2,
				Work: &diffView{Files: 1, Added: 6, Removed: 1}, Dirty: true,
				Change:      &diffView{Files: 3, Added: 31, Removed: 4},
				Uncommitted: &diffView{Files: 1, Added: 14, Removed: 2},
				Review:      &reviewView{Number: 148, Mark: "#", State: "draft", Title: "Show the tax column in the invoice table", URL: "https://example.test/acme/ui/pull/148", Author: "robin", Updated: now.Add(-25 * time.Minute).Format(time.RFC3339)}},
			{Repo: "billing", Branch: "u3", Path: "/home/me/acme/universes/3/billing", Follows: "u3", Base: "main", Landed: true,
				Change: &diffView{Files: 4, Added: 52, Removed: 18},
				Review: &reviewView{Number: 139, Mark: "#", State: "merged", Title: "Invoice numbers are given out in order", URL: "https://example.test/acme/billing/pull/139", Author: "robin", Updated: now.Add(-28 * time.Hour).Format(time.RFC3339)}},
		}},
		containers: []containerView{
			{App: "api", Service: "web", Name: "acme-u3-api-web-1", Status: "Up 3 hours", Running: true, Ports: "8000/tcp"},
			{App: "api", Service: "worker", Name: "acme-u3-api-worker-1", Status: "Up 3 hours", Running: true},
			{App: "api", Service: "db", Name: "acme-u3-api-db-1", Status: "Up 3 hours (healthy)", Running: true, Ports: "5432/tcp"},
			{App: "ui", Service: "app", Name: "acme-u3-ui-app-1", Status: "Up 3 hours", Running: true, Ports: "4200/tcp"},
		},
		files: diffFilesView{Base: "main", Files: []fileView{
			{Path: "api/invoices/models.py", Status: "modified", Added: 41, Removed: 12},
			{Path: "api/invoices/tax.py", Status: "added", Added: 96},
			{Path: "api/invoices/old_tax.py", Status: "deleted", Removed: 58},
			{Path: "api/tests/test_tax.py", OldPath: "api/tests/test_vat.py", Status: "renamed", Added: 11, Removed: 9},
			{Path: "api/static/logo.png", Status: "modified", Binary: true},
		}, Commits: []commitView{
			{SHA: "9b7d0e4c1a2f3e4d5c6b7a8998877665544332211", Author: "robin", At: now.Add(-40 * time.Minute).Format(time.RFC3339),
				Subject: "fix: invoices keep net and tax apart", Body: "total is now net + tax, computed, so an old invoice\nreads the same and a new one can say its tax."},
			{SHA: "3f1c2a1b0e9d8c7b6a5f4e3d2c1b0a9f8e7d6c5b", Author: "robin", At: now.Add(-3 * time.Hour).Format(time.RFC3339),
				Subject: "chore: rename the VAT tests to tax"},
		}},
		patch: patchView{Path: "api/invoices/models.py", Patch: "diff --git a/api/invoices/models.py b/api/invoices/models.py\nindex 3f1c2a1..9b7d0e4 100644\n--- a/api/invoices/models.py\n+++ b/api/invoices/models.py\n@@ -18,7 +18,9 @@ class Invoice(models.Model):\n     customer = models.ForeignKey(Customer, on_delete=models.PROTECT)\n     issued = models.DateField()\n-    total = models.DecimalField(max_digits=10, decimal_places=2)\n+    net = models.DecimalField(max_digits=10, decimal_places=2)\n+    tax = models.DecimalField(max_digits=10, decimal_places=2, default=0)\n \n+    @property\n+    def total(self):\n+        return self.net + self.tax\n"},
		comments: []commentView{
			{ID: "c1", At: now.Add(-50 * time.Minute).Format(time.RFC3339), By: "user", Repo: "api", Path: "api/invoices/models.py", Start: 20, End: 21,
				Quote:   "    net = models.DecimalField(max_digits=10, decimal_places=2)\n    tax = models.DecimalField(max_digits=10, decimal_places=2, default=0)",
				Text:    "Should tax be nullable for the invoices imported before this?",
				Replies: []replyView{{At: now.Add(-30 * time.Minute).Format(time.RFC3339), By: "claude", Text: "No: the migration fills it with 0 for those, so the total reads the same. Added a test for it in test_tax.py."}}},
			{ID: "c2", At: now.Add(-20 * time.Minute).Format(time.RFC3339), By: "user", Repo: "api", Path: "api/invoices/tax.py",
				Text: "Split the rounding into its own function, it is used by the export too.", Replies: []replyView{}},
		},
		logHold: true,
		system: systemView{Server: versionInfo{Version: "1.4.0", Commit: "9f21c0a", Date: "2026-10-20"},
			Format: "multiverse.dev/v1alpha1", Listen: "127.0.0.1:7777", Started: now.Add(-3 * time.Hour).Format(time.RFC3339),
			Latest: latestView{Version: "1.4.0"},
			Tools: []toolVersion{
				{Name: "multiversectl", Version: "1.4.0", Path: "/usr/local/bin/multiversectl", OK: true},
				{Name: "git", Version: "2.47.1", Path: "/usr/bin/git", OK: true, Note: "worktrees"},
				{Name: "docker", Version: "27.3.1", Path: "/usr/bin/docker", OK: true, Note: "containers"},
				{Name: "docker compose", Version: "2.30.3", Path: "/usr/libexec/docker/cli-plugins", OK: true, Note: "apps"},
				{Name: "gh", Version: "2.63.2", Path: "/usr/bin/gh", OK: true, Note: "pull requests"},
				{Name: "glab", OK: false, Note: "not installed"},
			}},
		next: nextView{Number: 8},
	}
}
