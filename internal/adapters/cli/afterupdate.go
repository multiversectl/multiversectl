package cli

import (
	"context"
	"os/exec"
	"strings"

	"github.com/spf13/cobra"

	"github.com/multiversectl/multiversectl/internal/app"
)

// afterUpdateCommand is what an update runs on the binary it has just put in
// place. The process that did the update is still the old release, and what it
// would write is the old skill and the old completions; the new binary writes
// its own, now, rather than at whatever command is run next.
const afterUpdateCommand = app.AfterUpdateCommand

func (r runner) afterUpdateCmd(root *cobra.Command) *cobra.Command {
	return &cobra.Command{
		Use:    afterUpdateCommand,
		Hidden: true,
		Args:   cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			var done []string
			if r.f.Skills != nil {
				done = append(done, r.skills().Refresh(skillText)...)
				for _, f := range r.skills().Spread(skillText) {
					r.out.OK("wrote %s, for an agent installed since the skill was", shortPath(f))
				}
			}
			if r.f.Completions != nil {
				done = append(done, r.completions().Refresh(scripts(root))...)
			}
			for _, f := range done {
				r.out.OK("refreshed %s", shortPath(f))
			}
			return nil
		},
	}
}

// RefreshAfterUpdate has the binary at path rewrite the skill and the
// completions installed for another version, and returns what it said. Only
// what was installed before is touched, and nothing needs more than the
// user's own files. A failure is not the update's: the next command of the
// new release does the same.
func RefreshAfterUpdate(ctx context.Context, path string) (string, error) {
	ctx, cancel := context.WithTimeout(ctx, app.AfterUpdateLimit)
	defer cancel()
	out, err := exec.CommandContext(ctx, path, afterUpdateCommand, "--no-color").CombinedOutput()
	return strings.TrimSpace(string(out)), err
}
