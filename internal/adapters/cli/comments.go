package cli

import (
	"context"
	"fmt"
	"strings"

	"github.com/spf13/cobra"

	"github.com/multiversectl/multiversectl/internal/app"
	"github.com/multiversectl/multiversectl/internal/domain"
)

// commentsCmd is the comments left on a universe's code, mostly from the web
// view: what the user asks of whoever works in the universe, about a place in a
// file. An agent reads the open ones, does the work, replies and resolves them.
func (r runner) commentsCmd() *cobra.Command {
	var repo, path string
	var all bool
	cmd := &cobra.Command{
		Use:               "comments <universe>",
		ValidArgsFunction: r.completeUniverse,
		Short:             "Comments on a universe's code: read them, reply, resolve",
		Long: "The comments left on the code of a universe, most often by the user reading the\n" +
			"change in the web view: each is about a file, or some lines of one, and asks for\n" +
			"something; a general one is about no file, a task for the universe. Only the open ones are listed unless --all. Do what a comment asks,\n" +
			"then answer it with `reply` (--resolve to settle it at the same time); resolve\n" +
			"without a reply only when there is nothing to say. Lines are counted in the file\n" +
			"as it was when the comment was made, and the quoted text says which they were\n" +
			"(or the part of them the comment is about). A ```suggestion block in a comment\n" +
			"is new text proposed for the lines, as on GitHub.",
		Example: "  multiversectl universe comments 3\n" +
			"  multiversectl universe comments 3 --repo api --json\n" +
			"  multiversectl universe comments add 3 api internal/auth.go:40-52 \"check the expiry here\"\n" +
			"  multiversectl universe comments add 3 \"add a CHANGELOG entry for this\"\n" +
			"  multiversectl universe comments reply 3 c2 --by claude --resolve \"done: expiry checked in Verify\"\n" +
			"  multiversectl universe comments resolve 3 c2\n" +
			"  multiversectl universe comments resolve 3 c2 --reopen",
		Args: cobra.ExactArgs(1),
	}
	cmd.Flags().StringVar(&repo, "repo", "", "only the comments on this repository")
	cmd.Flags().StringVar(&path, "path", "", "only the comments on this file")
	cmd.Flags().BoolVar(&all, "all", false, "the resolved comments too")
	cmd.RunE = func(cmd *cobra.Command, args []string) error {
		return r.withService(func(_ context.Context, s *app.Service) error {
			list, err := s.Comments(args[0], app.CommentFilter{Repo: repo, Path: path, Open: !all})
			if err != nil {
				return err
			}
			if wantsJSON(cmd) {
				return writeCompactJSON(cmd.OutOrStdout(), map[string]any{"comments": list})
			}
			if len(list) == 0 {
				r.out.Info("no open comments on universe %s", args[0])
				return nil
			}
			r.out.Plain("%s", commentLines(list))
			return nil
		})(cmd, args)
	}
	cmd.AddCommand(r.commentsAddCmd(), r.commentsReplyCmd(), r.commentsResolveCmd(), r.commentsRmCmd(), r.commentsWaitingCmd())
	return cmd
}

func (r runner) commentsAddCmd() *cobra.Command {
	var by string
	cmd := &cobra.Command{
		Use:               "add <universe> [<repo> <path[:line[-line]]>] <text>",
		ValidArgsFunction: r.completeUniverse,
		Short:             "Comment on a file of a universe, some of its lines, or the universe as a whole",
		Example: "  multiversectl universe comments add 3 api README.md \"say how to run it\"\n" +
			"  multiversectl universe comments add 3 api internal/auth.go:40-52 --by claude \"is this still used?\"\n" +
			"  multiversectl universe comments add 3 \"bump the version and write the release notes\"",
		Args: func(_ *cobra.Command, args []string) error {
			if len(args) == 2 || len(args) >= 4 {
				return nil
			}
			return fmt.Errorf("give a universe and a text, or a universe, a repository, a path and a text")
		},
	}
	cmd.Flags().StringVar(&by, "by", "", "who is saying it")
	cmd.RunE = func(cmd *cobra.Command, args []string) error {
		return r.withService(func(ctx context.Context, s *app.Service) error {
			in := app.NewComment{By: by}
			rest := args[1:]
			if len(args) >= 4 {
				p, start, end, err := domain.ParseWhere(args[2])
				if err != nil {
					return err
				}
				in.Repo, in.Path, in.Start, in.End, rest = args[1], p, start, end, args[3:]
			}
			text, err := noteText(cmd, rest)
			if err != nil {
				return err
			}
			in.Text = text
			c, err := s.AddComment(ctx, args[0], in)
			if err != nil {
				return err
			}
			r.out.OK("universe %s: %s on %s", args[0], c.ID, c.Place())
			return nil
		})(cmd, args)
	}
	return cmd
}

func (r runner) commentsReplyCmd() *cobra.Command {
	var by string
	var resolve bool
	cmd := &cobra.Command{
		Use:               "reply <universe> <id> <text>",
		ValidArgsFunction: r.completeUniverse,
		Short:             "Answer a comment: what was done about it, or a question back",
		Example: "  multiversectl universe comments reply 3 c2 --by claude --resolve \"renamed, and the callers updated\"\n" +
			"  multiversectl universe comments reply 3 c4 --by claude \"which of the two handlers do you mean?\"",
		Args: cobra.MinimumNArgs(3),
	}
	cmd.Flags().StringVar(&by, "by", "", "who is saying it")
	cmd.Flags().BoolVar(&resolve, "resolve", false, "resolve the comment with this reply")
	cmd.RunE = func(cmd *cobra.Command, args []string) error {
		return r.withService(func(ctx context.Context, s *app.Service) error {
			text, err := noteText(cmd, args[2:])
			if err != nil {
				return err
			}
			var settle *bool
			if resolve {
				settle = &resolve
			}
			c, err := s.ReplyComment(ctx, args[0], args[1], text, by, settle)
			if err != nil {
				return err
			}
			r.out.OK("universe %s: replied to %s%s", args[0], c.ID, map[bool]string{true: ", resolved"}[c.Resolved])
			return nil
		})(cmd, args)
	}
	return cmd
}

func (r runner) commentsResolveCmd() *cobra.Command {
	var by string
	var reopen bool
	cmd := &cobra.Command{
		Use:               "resolve <universe> <id>",
		ValidArgsFunction: r.completeUniverse,
		Short:             "Mark a comment dealt with, or --reopen it",
		Args:              cobra.ExactArgs(2),
	}
	cmd.Flags().StringVar(&by, "by", "", "who resolves it")
	cmd.Flags().BoolVar(&reopen, "reopen", false, "open a resolved comment again")
	cmd.RunE = func(cmd *cobra.Command, args []string) error {
		return r.withService(func(ctx context.Context, s *app.Service) error {
			c, err := s.ResolveComment(ctx, args[0], args[1], by, !reopen)
			if err != nil {
				return err
			}
			r.out.OK("universe %s: %s %s", args[0], c.ID, map[bool]string{true: "resolved", false: "open again"}[c.Resolved])
			return nil
		})(cmd, args)
	}
	return cmd
}

func (r runner) commentsRmCmd() *cobra.Command {
	cmd := &cobra.Command{
		Use:               "rm <universe> <id>",
		ValidArgsFunction: r.completeUniverse,
		Short:             "Take a comment out",
		Args:              cobra.ExactArgs(2),
	}
	cmd.RunE = func(cmd *cobra.Command, args []string) error {
		return r.withService(func(ctx context.Context, s *app.Service) error {
			c, err := s.RemoveComment(ctx, args[0], args[1])
			if err != nil {
				return err
			}
			r.out.OK("universe %s: %s removed", args[0], c.ID)
			return nil
		})(cmd, args)
	}
	return cmd
}

// commentLines is the comments as a person reads them: the place, who asked,
// the quoted lines, the comment and its replies indented under it.
func commentLines(list []domain.Comment) string {
	var b strings.Builder
	for i, c := range list {
		if i > 0 {
			b.WriteString("\n")
		}
		state := "open"
		if c.Resolved {
			state = "resolved"
		}
		head := c.ID + "  " + c.Place() + "  " + state + "  " + c.At.Local().Format("2006-01-02 15:04")
		if c.By != "" {
			head += "  " + c.By
		}
		b.WriteString(head + "\n")
		if c.Quote != "" {
			for _, l := range strings.Split(c.Quote, "\n") {
				b.WriteString("    | " + l + "\n")
			}
		}
		for _, l := range strings.Split(c.Text, "\n") {
			b.WriteString("    " + l + "\n")
		}
		for _, rp := range c.Replies {
			who := rp.By
			if who == "" {
				who = "reply"
			}
			for j, l := range strings.Split(rp.Text, "\n") {
				if j == 0 {
					b.WriteString("    ↳ " + who + ": " + l + "\n")
				} else {
					b.WriteString("      " + l + "\n")
				}
			}
		}
	}
	return strings.TrimRight(b.String(), "\n")
}
