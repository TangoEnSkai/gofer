package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"time"

	"github.com/TangoEnSkai/gofer/internal/tools/gh"
)

// A scheduled run may start before the network is up, because launchd starts a
// missed job as soon as the Mac wakes. The next run can be a day away, so it
// waits this long for GitHub, asking every networkPoll.
const (
	networkWait = 10 * time.Minute
	networkPoll = 15 * time.Second
)

// waitForGitHub returns when gh reaches GitHub, when it fails for a reason
// that waiting cannot fix, or after wait. The caller goes on in every case:
// the run itself reports what is wrong.
func waitForGitHub(ctx context.Context, c *gh.Client, wait, poll time.Duration, log io.Writer) {
	start := time.Now()
	for waited := false; ; waited = true {
		// Requests for rate_limit do not count against the rate limit.
		_, err := c.APIGet(ctx, "rate_limit")
		took := time.Since(start).Round(time.Second)
		switch {
		case err == nil:
			if waited {
				fmt.Fprintf(log, "gofer: GitHub is reachable after %s\n", took)
			}
			return
		case ctx.Err() != nil, gh.IsFatal(err), errors.Is(err, gh.ErrInvalidArgument):
			return
		case time.Since(start) >= wait:
			fmt.Fprintf(log, "gofer: warning: GitHub is still not reachable after %s\n", took)
			return
		case !waited:
			fmt.Fprintf(log, "gofer: waiting up to %s for GitHub: %v\n", wait, err)
		}
		select {
		case <-ctx.Done():
			return
		case <-time.After(poll):
		}
	}
}
