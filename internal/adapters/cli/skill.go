package cli

import (
	_ "embed"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/spf13/cobra"

	"github.com/multiversectl/multiversectl/internal/app"
)

// skillText is the skill an agent reads, kept next to the commands it describes.
//
//go:embed skill/SKILL.md
var skillText string

func (r runner) skills() *app.Skills { return r.f.Skills(r.out) }

// refreshSkills keeps an installed skill in step with this binary, like the
// completions. It skips the skill commands, which are about exactly that.
func (r runner) refreshSkills(cmd *cobra.Command) {
	if r.f.Skills == nil {
		return
	}
	for c := cmd; c != nil; c = c.Parent() {
		if c.Name() == "skill" || c.Name() == afterUpdateCommand {
			return
		}
	}
	r.skills().Refresh(skillText)
}

// agentsCmd groups what multiversectl offers coding agents. The skill is the first;
// more go beside it.
func (r runner) agentsCmd() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "agents",
		Short: "Tools for coding agents",
		Long: "What multiversectl offers a coding agent, so it can work in a universe of its own.\n" +
			"For reading the tool itself, every command takes --json (and --help --json).",
		Example: "  multiversectl agents skill install\n  multiversectl agents skill status",
		Args:    cobra.NoArgs,
		RunE:    func(cmd *cobra.Command, _ []string) error { return cmd.Help() },
	}
	cmd.AddCommand(r.skillCmd(), r.bridgeCmd(), r.hookCmd(), r.bindCmd())
	return cmd
}

func (r runner) skillCmd() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "skill",
		Short: "Install the agent skill that teaches a coding agent to work in universes",
		Long: "A skill is a short document a coding agent loads when the task fits it. This one\n" +
			"says how to find its way (--json), to work in a universe of its own, to tell the\n" +
			"other universes what it is changing, and what never to do without asking.\n\n" +
			"Claude Code reads ~/.claude/skills; Codex, Devin and OpenCode read the open\n" +
			"Agent Skills folder ~/.agents/skills (OpenCode and Devin read both). `install`\n" +
			"writes it for the agents found on this machine, or those --agent names.\n\n" +
			"It records the version that wrote it, and any later run of multiversectl\n" +
			"rewrites an installed copy written by another version, so an upgrade does not\n" +
			"leave an agent reading old advice; `self-update` also writes it for an agent\n" +
			"installed since.",
		Example: "  multiversectl agents skill install                    # for the agents on this machine\n" +
			"  multiversectl agents skill install --agent codex      # ~/.agents/skills\n" +
			"  multiversectl agents skill install --agent all --here # this repository's .claude/skills and .agents/skills\n" +
			"  multiversectl agents skill status\n  multiversectl agents skill show",
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error { return cmd.Help() },
	}
	var here bool
	var dir string
	var agents []string
	where := func(all bool) ([]string, error) {
		switch {
		case dir != "":
			d, err := filepath.Abs(dir)
			return []string{d}, err
		case here:
			cwd, err := os.Getwd()
			if err != nil {
				return nil, err
			}
			if len(agents) == 0 && all {
				return r.skills().Dirs([]string{"all"}, cwd)
			}
			return r.skills().Dirs(agents, cwd)
		case len(agents) == 0 && all:
			return r.skills().Dirs([]string{"all"}, "")
		}
		return r.skills().Dirs(agents, "")
	}
	flags := func(c *cobra.Command) *cobra.Command {
		c.Flags().BoolVar(&here, "here", false, "the skill folders of the current folder, not your home")
		c.Flags().StringVar(&dir, "dir", "", "a folder of skills to use instead (its multiversectl/SKILL.md is written)")
		c.Flags().StringSliceVar(&agents, "agent", nil, "for these agents: "+strings.Join(app.SkillAgentNames(), ", ")+", or all (default: those installed here)")
		_ = c.RegisterFlagCompletionFunc("agent", cobra.FixedCompletions(append(app.SkillAgentNames(), "all"), cobra.ShellCompDirectiveNoFileComp))
		c.MarkFlagsMutuallyExclusive("dir", "agent")
		return c
	}
	cmd.AddCommand(
		flags(&cobra.Command{
			Use:   "install",
			Short: "Write the skill for your coding agents, in your home or in this repository",
			Args:  cobra.NoArgs,
			RunE: func(*cobra.Command, []string) error {
				dirs, err := where(false)
				if err != nil {
					return err
				}
				for _, d := range dirs {
					if err := r.skills().Install(d, skillText); err != nil {
						return err
					}
				}
				return nil
			},
		}),
		flags(&cobra.Command{
			Use:        "rm",
			SuggestFor: []string{"uninstall"},
			Short:      "Remove the skill this tool wrote (from every agent's folder, unless --agent)",
			Args:       cobra.NoArgs,
			RunE: func(*cobra.Command, []string) error {
				dirs, err := where(true)
				if err != nil {
					return err
				}
				for _, d := range dirs {
					if err := r.skills().Uninstall(d); err != nil {
						return err
					}
				}
				return nil
			},
		}),
		&cobra.Command{
			Use:   "status",
			Short: "Say where the skill is installed, for which agents, and whether it is current",
			Args:  cobra.NoArgs,
			RunE: func(cmd *cobra.Command, _ []string) error {
				list, missing := r.skills().Status(), r.skills().Missing()
				if wantsJSON(cmd) {
					names := []string{}
					for _, a := range missing {
						names = append(names, a.Name)
					}
					if list == nil {
						list = []app.SkillInstall{}
					}
					return writeCompactJSON(cmd.OutOrStdout(), map[string]any{"installs": list, "missing": names, "version": r.f.Version})
				}
				if len(list) == 0 {
					r.out.Info("not installed: `multiversectl agents skill install`")
					return nil
				}
				for _, i := range list {
					where := shortPath(i.File)
					if len(i.Agents) > 0 {
						where += " (" + strings.Join(i.Agents, ", ") + ")"
					}
					switch {
					case !i.Ours:
						r.out.Warn("%s: not written by multiversectl; left alone", where)
					case i.Current(r.f.Version):
						r.out.OK("%s: %s, current", where, i.Version)
					default:
						r.out.Warn("%s: %s, this is %s; any command of this version refreshes it", where, i.Version, r.f.Version)
					}
				}
				for _, a := range missing {
					r.out.Warn("%s is installed and reads no copy: `multiversectl agents skill install --agent %s`", a.Name, a.Name)
				}
				return nil
			},
		},
		&cobra.Command{
			Use:   "show",
			Short: "Print the skill",
			Args:  cobra.NoArgs,
			RunE: func(cmd *cobra.Command, _ []string) error {
				_, err := fmt.Fprint(cmd.OutOrStdout(), strings.ReplaceAll(skillText, "{{version}}", r.f.Version))
				return err
			},
		},
	)
	return cmd
}
