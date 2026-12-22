package main

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"net/url"
	"os/exec"
	"slices"
	"strings"

	"github.com/spf13/cobra"

	"github.com/TangoEnSkai/gofer/internal/gatherers/github"
	"github.com/TangoEnSkai/gofer/internal/runs"
	"github.com/TangoEnSkai/gofer/internal/termtext"
)

// maxOpen is how many pull requests `gofer routine open` opens without asking.
const maxOpen = 5

func newRoutineOpenCmd(a *app) *cobra.Command {
	var yes bool
	cmd := &cobra.Command{
		Use:   "open <name>",
		Short: "Open the pull requests that need your action in the browser",
		Long: "Open opens the pull requests under \"Needs action\" in the routine's newest digest\n" +
			"in your browser. It does not query GitHub. When there are more than " + fmt.Sprint(maxOpen) + ", it asks\n" +
			"first.",
		Example: "  gofer routine open pr-digest",
		Args:    oneName,
		RunE: func(cmd *cobra.Command, args []string) error {
			return a.routineOpen(cmd, args[0], yes)
		},
	}
	cmd.Flags().BoolVarP(&yes, "yes", "y", false, "do not ask, however many there are")
	return cmd
}

func (a *app) routineOpen(cmd *cobra.Command, name string, yes bool) error {
	ctx, out := cmd.Context(), cmd.OutOrStdout()
	env := routineEnvFrom(ctx)
	store, err := env.store()
	if err != nil {
		return err
	}
	rec, err := store.LastDelivered(name)
	if err != nil {
		return err
	}
	if rec == nil {
		return fmt.Errorf("no digest of %s to open pull requests from; make one with: gofer routine run %s", name, name)
	}
	of := fmt.Sprintf("the %s digest of %s", name, rec.StartedAt.Local().Format("Mon 2006-01-02 15:04"))
	var urls []string
	for _, it := range rec.Items {
		if it.Category != github.NeedsAction {
			continue
		}
		if !isPRPage(it) {
			return fmt.Errorf("run %s of %s has an address that is not a pull request: %q; nothing was opened", rec.ID, name, it.URL)
		}
		urls = append(urls, it.URL)
	}
	if len(urls) == 0 {
		fmt.Fprintf(out, "nothing needs your action in %s\n", of)
		return nil
	}
	if len(urls) > maxOpen && !yes {
		if !a.term.stdinTTY || !a.term.stdoutTTY {
			return usageError(fmt.Errorf("%d pull requests need your action; to open them all without being asked, add --yes", len(urls)))
		}
		fmt.Fprintf(out, "Open %d pull requests in the browser? [y]es / [n]o\n", len(urls))
		if ok, err := askYesNo(ctx, newLineReader(a.stdin), out); !ok || err != nil {
			return err
		}
	}
	if err := env.browse(ctx, urls...); err != nil {
		return err
	}
	for _, u := range urls {
		fmt.Fprintf(out, "opened %s\n", u)
	}
	fmt.Fprintf(out, "from %s\n", of)
	return nil
}

// isPRPage reports whether it.URL is the web page of the pull request that it
// describes. The history is a file, so it is checked before it is opened.
func isPRPage(it runs.Item) bool {
	u, err := url.Parse(it.URL)
	return err == nil && u.Scheme == "https" && u.Host != "" && u.User == nil && u.RawQuery == "" && u.Fragment == "" &&
		strings.EqualFold(u.Path, fmt.Sprintf("/%s/pull/%d", it.Repo, it.Number))
}

// browse opens web pages in the user's browser.
func browse(ctx context.Context, urls ...string) error {
	if slices.ContainsFunc(urls, func(u string) bool { return !strings.HasPrefix(u, "https://") }) {
		return errors.New("only https addresses can be opened")
	}
	var stderr bytes.Buffer
	c := exec.CommandContext(ctx, "/usr/bin/open", urls...)
	c.Stderr = &stderr
	if err := c.Run(); err != nil {
		return fmt.Errorf("open the browser: %w %s", err, termtext.Clean(firstLine(stderr.String())))
	}
	return nil
}
