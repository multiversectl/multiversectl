// Package wire is the composition root both binaries share: it is the one
// place that names adapters, so the CLI and the server read the same machine
// the same way.
package wire

import (
	"context"
	"fmt"
	"github.com/multiversectl/multiversectl/internal/adapters/agentbridge"
	"github.com/multiversectl/multiversectl/internal/adapters/agentlocal"
	"io"
	"os"
	"path/filepath"
	"time"

	"github.com/multiversectl/multiversectl/internal/adapters/catalog"
	"github.com/multiversectl/multiversectl/internal/adapters/compose"
	"github.com/multiversectl/multiversectl/internal/adapters/config"
	"github.com/multiversectl/multiversectl/internal/adapters/fsx"
	"github.com/multiversectl/multiversectl/internal/adapters/gitcli"
	"github.com/multiversectl/multiversectl/internal/adapters/githost"
	"github.com/multiversectl/multiversectl/internal/adapters/gitlabhost"
	"github.com/multiversectl/multiversectl/internal/adapters/lockfile"
	"github.com/multiversectl/multiversectl/internal/adapters/manifest"
	"github.com/multiversectl/multiversectl/internal/adapters/prompt"
	"github.com/multiversectl/multiversectl/internal/adapters/release"
	"github.com/multiversectl/multiversectl/internal/adapters/serverproc"
	"github.com/multiversectl/multiversectl/internal/adapters/statestore"
	"github.com/multiversectl/multiversectl/internal/adapters/system"
	"github.com/multiversectl/multiversectl/internal/adapters/trace"
	"github.com/multiversectl/multiversectl/internal/adapters/traefik"
	"github.com/multiversectl/multiversectl/internal/adapters/updatecache"
	"github.com/multiversectl/multiversectl/internal/app"
	"github.com/multiversectl/multiversectl/internal/domain"
)

// Machine wires services for one binary and one version.
type Machine struct {
	Version string
	// Verbose is how much to say of what is being done: 0 the result alone, 1 the
	// steps and what the commands print, 2 the commands too, 3 how each ended.
	Verbose int
	// Ctx ends a question waiting on the terminal; nil means never.
	Ctx context.Context
	// Stdout and Stderr receive what the commands being run print, instead of
	// this process's own; a server uses them to carry that to a page. Stdout is
	// dropped unless Verbose or set.
	Stdout, Stderr io.Writer
}

func (m Machine) ctx() context.Context {
	if m.Ctx == nil {
		return context.Background()
	}
	return m.Ctx
}

// LoadConfig opens the per-machine config and reads it.
func LoadConfig() (app.ConfigStore, app.Config, error) {
	store, err := config.New()
	if err != nil {
		return nil, app.Config{}, err
	}
	cfg, err := store.Load()
	return store, cfg, err
}

// Deps wires every adapter. Child-process stdout is shown from Verbose 1;
// stderr, where the runtime reports progress and failures, always is.
func (m Machine) Deps(out app.Output, root string, cfg app.ConfigStore) app.Deps {
	var childOut io.Writer = io.Discard
	if m.Verbose >= 1 {
		childOut = os.Stdout
	}
	if m.Stdout != nil {
		childOut = m.Stdout
	}
	var childErr io.Writer = os.Stderr
	if m.Stderr != nil {
		childErr = m.Stderr
	}
	tracer := trace.New(m.Verbose, os.Stderr)
	proxy := traefik.New(childOut, childErr, tracer)
	// Without a cache directory there is nothing to share, not a reason to fail.
	var updates app.UpdateStore
	if u, err := updatecache.New(); err == nil {
		updates = u
	}
	return app.Deps{
		Git:       gitcli.New(tracer),
		Runtime:   compose.New(childOut, childErr, tracer),
		Proxy:     proxy,
		Router:    proxy,
		Files:     fsx.New(),
		System:    system.New(),
		Commands:  system.New(),
		Store:     statestore.New(root),
		Config:    cfg,
		Manifests: ManifestLoader{},
		Releases:  release.New(),
		Updates:   updates,
		Hosts:     []app.RepoHost{githost.New(), gitlabhost.New()},
		Locks:     lockfile.New(),
		Sessions:  agentlocal.New(),
		Agents: agentbridge.New(func() string {
			if cfg == nil {
				return ""
			}
			c, err := cfg.Load()
			if err != nil {
				return ""
			}
			return c.AgentBridge
		}),
		Out:       out,
		Progress:  m.Progress(),
		Verbosity: m.Verbose,
	}
}

// Service builds a service for the manifest at path.
func (m Machine) Service(out app.Output, store app.ConfigStore, root, path string) (*app.Service, error) {
	mf, err := manifest.Load(path)
	if err != nil {
		return nil, err
	}
	if err := manifest.MergeParts(mf, root); err != nil {
		return nil, fmt.Errorf("%s: %w", path, err)
	}
	return app.New(m.Deps(out, root, store), root, mf, m.Version), nil
}

// At builds a service for an explicit root and manifest file.
func (m Machine) At(out app.Output, root, path string) (*app.Service, error) {
	store, _, err := LoadConfig()
	if err != nil {
		return nil, err
	}
	return m.Service(out, store, root, path)
}

// Bare builds a service that needs no manifest: it knows the machine, not a
// project.
func (m Machine) Bare(out app.Output, root string) (*app.Service, error) {
	store, _, err := LoadConfig()
	if err != nil {
		return nil, err
	}
	return app.New(m.Deps(out, root, store), root, nil, m.Version), nil
}

// Catalogs builds the catalog service, which never needs a project.
func (m Machine) Catalogs(out app.Output) (*app.Catalogs, error) {
	store, _, err := LoadConfig()
	if err != nil {
		return nil, err
	}
	d := m.Deps(out, "", store)
	console := prompt.New(m.ctx())
	return app.NewCatalogs(app.CatalogDeps{
		Git:       d.Git,
		Files:     d.Files,
		Decoder:   catalog.Decoder{},
		Editor:    catalog.Editor{},
		Prompt:    console,
		Progress:  console,
		Host:      githost.New(),
		Hosts:     []app.RepoHost{githost.New(), gitlabhost.New()},
		Writer:    manifest.Writer{},
		Config:    store,
		Manifests: ManifestLoader{},
		Out:       out,
		CacheDir:  filepath.Join(filepath.Dir(store.Path()), "catalogs"),
		Timeout:   catalogTimeout(),
	}), nil
}

// Prompter asks questions on the terminal.
func (m Machine) Prompter() app.Prompter { return prompt.New(m.ctx()) }

// Progress shows spinners on the terminal.
func (m Machine) Progress() app.Progress { return prompt.New(m.ctx()) }

// Server builds the port that runs multiversectl-server in the background.
func Server() (app.ServerProcess, error) { return serverproc.New() }

// Completions builds the use case that installs shell completions.
func (m Machine) Completions(out app.Output) *app.Completions {
	return app.NewCompletions(app.CompletionDeps{
		Files: fsx.New(), System: system.New(), Prompt: prompt.New(m.ctx()), Out: out, Version: m.Version,
	})
}

// Skills builds the use case that installs the agent skill.
func (m Machine) Skills(out app.Output) *app.Skills {
	return app.NewSkills(app.SkillDeps{Files: fsx.New(), System: system.New(), Out: out, Version: m.Version})
}

// ManifestLoader adapts manifest.Load to the app.ManifestLoader port.
type ManifestLoader struct{}

func (ManifestLoader) Load(path string) (*domain.Manifest, error) { return manifest.Load(path) }

// LoadMerged reads a multiverse with what its repositories say about
// themselves, looking for each in the directories given.
func (ManifestLoader) LoadMerged(path string, dirs func(repoKey string) []string) (*domain.Manifest, error) {
	return manifest.LoadMerged(path, dirs)
}

func (ManifestLoader) Decode(data []byte, dir string) (*domain.Manifest, error) {
	return manifest.Decode(data, dir)
}

// Locate finds the manifest at or above dir.
func Locate(dir string) (string, error) { return manifest.Locate(dir) }

// First returns the first non-empty value.
func First(values ...string) string {
	for _, v := range values {
		if v != "" {
			return v
		}
	}
	return ""
}

// catalogTimeout is MULTIVERSECTL_CATALOG_TIMEOUT (a duration such as 5s) for a
// connection that is known to be slow or to be down; zero keeps the default.
func catalogTimeout() time.Duration {
	d, err := time.ParseDuration(os.Getenv("MULTIVERSECTL_CATALOG_TIMEOUT"))
	if err != nil || d <= 0 {
		return 0
	}
	return d
}
