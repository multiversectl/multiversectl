package cli

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"

	"github.com/spf13/cobra"

	"github.com/multiversectl/multiversectl/internal/adapters/userdirs"
	"github.com/multiversectl/multiversectl/internal/app"
	"github.com/multiversectl/multiversectl/internal/domain"
)

// errChecksFailed makes status exit non-zero without a second message.
var errChecksFailed = errors.New("one or more checks failed")

// installPath is where multiverses will be written, for the disk check.
func (r runner) installPath(s *app.Service, base string) string {
	path := firstNonEmpty(r.g.Root, s.Multiverse, base, userdirs.RootEnv(), userdirs.DefaultRoot())
	if path == "~" || strings.HasPrefix(path, "~/") {
		if home := s.System.Getenv("HOME"); home != "" {
			path = filepath.Join(home, strings.TrimPrefix(path, "~"))
		}
	}
	return path
}

// reportPreflight prints what a preflight found and fails when anything stops
// a start. With all, what is fine is printed too.
func (r runner) reportPreflight(checks []app.Check, all bool) error {
	for _, c := range checks {
		line := c.Name + ": " + c.Detail
		switch c.Status {
		case app.StatusOK:
			if all || r.g.Verbose > 0 {
				r.out.OK("%s", line)
			}
		case app.StatusWarn:
			r.out.Warn("%s", line)
		default:
			r.out.Fail("%s", line)
		}
	}
	if app.PreflightFailed(checks) {
		if all {
			return errChecksFailed
		}
		return errors.New("preflight: this machine is not ready to start; fix the above, or pass --skip-preflight to start anyway")
	}
	return nil
}

// IsSilent reports errors main should turn into an exit code without printing.
func IsSilent(err error) bool {
	return errors.Is(err, errChecksFailed) || errors.Is(err, errNotInMultiverse)
}

// errNotInMultiverse is `universe which` on a directory in no multiverse: it
// has said so, and exits 1 so a script can test for it.
var errNotInMultiverse = errors.New("not in a multiverse")

func (r runner) envCmd() *cobra.Command {
	return &cobra.Command{
		Use:               "env <universe>",
		ValidArgsFunction: r.completeUniverse,
		Short:             "Print a universe's environment as export lines for your shell",
		Example:           `  eval "$(multiversectl universe env 3)"`,
		Args:              cobra.MaximumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			return r.withService(func(ctx context.Context, s *app.Service) error {
				args, err := r.universeArgs(cmd, args, s)
				if err != nil {
					return err
				}
				env, err := s.Env(ctx, args[0])
				if err != nil {
					return err
				}
				keys := sortedKeys(env)
				for _, k := range keys {
					s.Out.Plain("%s", exportLine(k, env[k]))
				}
				return nil
			})(cmd, args)
		},
	}
}

// exportLine single-quotes the value so the shell takes it literally.
func exportLine(key, value string) string {
	return "export " + key + "=" + "'" + strings.ReplaceAll(value, "'", `'\''`) + "'"
}

func (r runner) proxyCmd() *cobra.Command {
	proxy := &cobra.Command{Use: "proxy", Short: "Manage the shared ingress every universe is reached through"}
	var rebind bool
	up := &cobra.Command{
		Use: "up", Short: "Start the proxy and its network", Args: cobra.NoArgs,
		RunE: r.withService(func(ctx context.Context, s *app.Service) error {
			dom, err := s.ResolveDomain(ctx)
			if err != nil {
				return err
			}
			if err := s.EnsureProxy(ctx, dom, rebind); err != nil {
				return err
			}
			s.Out.OK("proxy up for *.%s", dom)
			return nil
		}),
	}
	up.Flags().BoolVar(&rebind, "rebind-proxy", false, "publish the proxy the way this multiverse asks even though a port is published another way for universes of other multiverses that are served through it")
	proxy.AddCommand(
		up,
		&cobra.Command{
			Use: "down", Short: "Stop the proxy (universes keep their data)", Args: cobra.NoArgs,
			RunE: r.withService(func(ctx context.Context, s *app.Service) error {
				if err := s.Proxy.Down(ctx); err != nil {
					return err
				}
				s.Out.OK("proxy down")
				return nil
			}),
		},
		&cobra.Command{
			Use: "status", Short: "Show whether the proxy runs and on which ports", Args: cobra.NoArgs,
			RunE: r.withService(func(ctx context.Context, s *app.Service) error {
				st, err := s.Proxy.Status(ctx)
				if err != nil {
					return err
				}
				if !st.Running {
					s.Out.Warn("proxy is not running — start it with: `multiversectl system proxy up`")
					return nil
				}
				s.Out.OK("proxy is running")
				for _, l := range st.Listeners {
					s.Out.Plain("  %s  :%d  on %s, %s", l.Name, l.Port, l.Bind, domain.Reach(l.Bind))
				}
				// Said here as well as at `universe new` and `universe up`, so it is
				// known before an image is built.
				for _, c := range s.ProxyConflicts(ctx) {
					s.Out.Warn("%s", c)
				}
				return nil
			}),
		},
	)
	return proxy
}

func (r runner) selfUpdateCmd() *cobra.Command {
	var skipHerdr bool
	cmd := &cobra.Command{
		Use:   "self-update",
		Short: "Replace this binary with the latest release",
		Long: "Replaces multiversectl, and the web view's program beside it, with the latest\n" +
			"release, checked against the checksums the release publishes. The installed\n" +
			"skill and shell completions are rewritten for it at once, and a running web\n" +
			"view is restarted on it. Besides the binaries, which are replaced where they\n" +
			"are, everything it writes is in your home directory: installed there, it\n" +
			"needs no sudo.\n\n" +
			"The herdr integration (multiversectl-herdr) is replaced too, but only where it\n" +
			"is already installed beside it: it is never installed by this. `self-update\n" +
			"herdr off` leaves it out of every update; --skip-herdr, out of this one. If it\n" +
			"cannot be replaced, the rest of the update still stands and it is said why.",
		Example: "  multiversectl self-update\n  multiversectl self-update --skip-herdr\n  multiversectl self-update herdr off",
		Args:    cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			s, err := r.f.Bare(*r.g, r.out)
			if err != nil {
				return err
			}
			path, err := os.Executable()
			if err != nil {
				return err
			}
			if resolved, err := filepath.EvalSymlinks(path); err == nil {
				path = resolved
			}
			res, err := s.SelfUpdate(cmd.Context(), app.SelfUpdateInput{
				CurrentVersion: r.f.Version, OS: runtime.GOOS, Arch: runtime.GOARCH, BinaryPath: path,
				ServerPath: filepath.Join(filepath.Dir(path), "multiversectl-server"),
				HerdrPath:  HerdrBeside(path),
				SkipHerdr:  skipHerdr,
			})
			if err != nil {
				return err
			}
			if res.Updated {
				var parts []string
				if res.Server {
					parts = append(parts, "the web view")
				}
				if res.Herdr {
					parts = append(parts, "the herdr integration")
				}
				with := ""
				if len(parts) > 0 {
					with = ", with " + strings.Join(parts, " and ")
				}
				s.Out.OK("updated %s -> %s%s", res.From, res.To, with)
				if note := res.HerdrNote(); note != "" {
					s.Out.Warn("%s", note)
				}
				r.refreshAfterUpdate(cmd.Context(), path)
				r.restartServerAfterUpdate(cmd.Context())
			} else if res.Pending != "" {
				s.Out.Warn("version %s has no binaries attached yet: it is still being published, or its release failed; try again shortly (this is %s)", res.Pending, res.From)
			} else {
				s.Out.OK("already up to date (%s)", res.From)
			}
			return nil
		},
	}
	cmd.Flags().BoolVar(&skipHerdr, "skip-herdr", false, "leave the herdr integration as it is, this time")
	cmd.AddCommand(r.herdrUpdatesCmd())
	return cmd
}

// HerdrBeside is the herdr integration installed beside the binary at path,
// "" when there is none to replace there. A link is somebody else's copy (the
// herdr plugin's, say): replacing it would cut it off from what keeps it.
func HerdrBeside(path string) string {
	p := filepath.Join(filepath.Dir(path), "multiversectl-herdr")
	if fi, err := os.Lstat(p); err != nil || !fi.Mode().IsRegular() {
		return ""
	}
	return p
}

// herdrUpdatesCmd says, or sets, whether updates include the herdr integration.
func (r runner) herdrUpdatesCmd() *cobra.Command {
	return &cobra.Command{
		Use:       "herdr [on|off]",
		Short:     "Say, or set, whether self-update replaces the herdr integration",
		Example:   "  multiversectl self-update herdr\n  multiversectl self-update herdr off",
		Args:      cobra.MatchAll(cobra.MaximumNArgs(1), cobra.OnlyValidArgs),
		ValidArgs: []string{"on", "off"},
		RunE: func(cmd *cobra.Command, args []string) error {
			s, err := r.f.Bare(*r.g, r.out)
			if err != nil {
				return err
			}
			if len(args) == 1 {
				if err := s.SetHerdrUpdates(args[0] == "on"); err != nil {
					return err
				}
			}
			on, err := s.HerdrUpdates()
			if err != nil {
				return err
			}
			if on {
				s.Out.OK("self-update replaces the herdr integration where it is installed")
			} else {
				s.Out.OK("self-update leaves the herdr integration as it is")
			}
			return nil
		},
	}
}

// refreshAfterUpdate brings the installed skill and completions to the new
// release at once, and says what it rewrote.
func (r runner) refreshAfterUpdate(ctx context.Context, path string) {
	said, err := RefreshAfterUpdate(ctx, path)
	if err != nil {
		r.out.Warn("the skill and completions are refreshed by the next command instead (%v)", err)
		return
	}
	if said != "" {
		r.out.Plain("%s", said)
	}
}

// restartServerAfterUpdate makes a running web view take the new build: the file
// on disk is new, but the process that is running still holds the old one. A
// server that is not running is left alone; nothing here ever starts one.
func (r runner) restartServerAfterUpdate(ctx context.Context) {
	p, err := r.f.Server()
	if err != nil {
		return
	}
	if _, err := p.Status(ctx); err != nil {
		return
	}
	info, err := p.Restart(ctx)
	if err != nil {
		r.out.Warn("the web view is still on the old build (%v): `multiversectl server restart`", err)
		return
	}
	r.out.OK("restarted the web view on the new build: `%s`", info.URL)
}

func (r runner) versionCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "version",
		Short: "Print version, commit, build date and Go version",
		Args:  cobra.NoArgs,
		Run: func(cmd *cobra.Command, _ []string) {
			if wantsJSON(cmd) {
				b, _ := json.Marshal(map[string]string{"version": r.f.Version, "commit": r.f.Commit, "built": r.f.Date, "go": runtime.Version()})
				fmt.Fprintln(os.Stdout, string(b))
				return
			}
			fmt.Fprintf(os.Stdout, "multiversectl %s (commit %s, built %s, %s)\n",
				r.f.Version, r.f.Commit, r.f.Date, runtime.Version())
		},
	}
}

func (r runner) execCmd() *cobra.Command {
	return r.commandIn("exec", "Run a command in a universe's running container", true,
		"  multiversectl universe exec 3 api --service db -- psql -U postgres\n"+
			"  multiversectl universe exec 3 api -- bash")
}

func (r runner) runCmd() *cobra.Command {
	cmd := r.commandIn("run", "Run a one-off command in a fresh container, or the hooks of an event", false,
		"  multiversectl universe run 3 api -- python manage.py migrate\n"+
			"  multiversectl universe run 3 api --service db -- psql -U postgres\n"+
			"  multiversectl universe run 3 --hook postUp           # every app's postUp hooks, now\n"+
			"  multiversectl universe run 3 --hook preUp api")
	// Where `universe hooks run` went; the name does not run.
	cmd.SuggestFor = []string{"hooks"}
	var hook string
	// With --hook what follows the universe is any number of apps, not one.
	byApp, anyApps := r.completeUniverseThen(true, false), r.completeUniverseThen(true, true)
	cmd.ValidArgsFunction = func(c *cobra.Command, a []string, toComplete string) ([]string, cobra.ShellCompDirective) {
		if c.Flags().Changed("hook") {
			return anyApps(c, a, toComplete)
		}
		return byApp(c, a, toComplete)
	}
	cmd.Flags().StringVar(&hook, "hook", "", "run the hooks the manifest ties to this event instead of a command (postCreate, preUp, postUp, preDown, postDown, preRemove), for the apps named or all; a once-only hook runs again and is not marked")
	_ = cmd.RegisterFlagCompletionFunc("hook", func(*cobra.Command, []string, string) ([]string, cobra.ShellCompDirective) {
		events := make([]string, len(domain.HookEvents))
		for i, e := range domain.HookEvents {
			events[i] = string(e)
		}
		return events, cobra.ShellCompDirectiveNoFileComp
	})
	// A hook is run again to retry one that was warned about, or to try one
	// before a start depends on it; it has no command of its own to take.
	command, args := cmd.RunE, cmd.Args
	cmd.Args = func(c *cobra.Command, a []string) error {
		if hook == "" {
			return args(c, a)
		}
		return cobra.MinimumNArgs(1)(c, a)
	}
	cmd.RunE = func(c *cobra.Command, a []string) error {
		if hook == "" {
			return command(c, a)
		}
		// Said here, not by Args, whose errors are all reworded as a usage.
		if c.ArgsLenAtDash() >= 0 {
			return errors.New("--hook runs the manifest's commands for that event; it takes no command after --")
		}
		return r.withService(func(ctx context.Context, s *app.Service) error {
			return s.RunHooks(ctx, a[0], domain.HookEvent(hook), a[1:])
		})(c, a)
	}
	return cmd
}

// commandIn builds run and exec, which differ only in where they land.
func (r runner) commandIn(name, short string, inRunning bool, example string) *cobra.Command {
	var service string
	cmd := &cobra.Command{
		Use:     name + " <universe> <app> -- <command>...",
		Short:   short,
		Example: example,
		Args:    cobra.MinimumNArgs(2),
		// Past the app is the command for the container: nothing of this machine's.
		ValidArgsFunction: r.completeUniverseThen(true, false),
		RunE: func(cmd *cobra.Command, args []string) error {
			return r.withService(func(ctx context.Context, s *app.Service) error {
				return s.Run(ctx, app.RunInput{
					Universe: args[0], App: args[1], Service: service, Args: args[2:], InRunning: inRunning,
				})
			})(cmd, args)
		},
	}
	cmd.Flags().StringVar(&service, "service", "", "service to run in (default: the app's defaultService, or its only service)")
	_ = cmd.RegisterFlagCompletionFunc("service", r.completeServices)
	return cmd
}

func firstNonEmpty(values ...string) string {
	for _, v := range values {
		if v != "" {
			return v
		}
	}
	return ""
}
