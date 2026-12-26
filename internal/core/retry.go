package core

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"time"

	"github.com/Anastylosis/MoanSubs/client"
)

const (
	maxRetry429Attempts = 4
	// A wait longer than this is the server saying "come back later", not "slow down":
	// give up and let ExplainError report it rather than hang a window.
	maxRetryWait      = 30 * time.Second
	maxRetryTotalWait = 90 * time.Second
)

// Vars so tests can run without real sleeps.
var (
	retryBackoffBase = 2 * time.Second
	sleepCtx         = func(ctx context.Context, d time.Duration) error {
		t := time.NewTimer(d)
		defer t.Stop()
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-t.C:
			return nil
		}
	}
)

// ServerBusyMessage is the status shown while a rate-limited call waits.
func ServerBusyMessage(wait time.Duration) string {
	return fmt.Sprintf("server busy, retrying in %s...", wait.Round(time.Second))
}

// WithRetry429 reruns fn after a 429, honoring Retry-After and otherwise
// doubling from a short base. Other errors return at once; onWait (may be
// nil) is told each wait before it starts.
func WithRetry429(ctx context.Context, onWait func(time.Duration), fn func() error) error {
	delay := retryBackoffBase
	var total time.Duration
	for attempt := 0; ; attempt++ {
		err := fn()
		if err == nil || !isRateLimited(err) || attempt >= maxRetry429Attempts {
			return err
		}
		wait := delay
		if ra, ok := client.RetryAfter(err); ok {
			wait = ra
		}
		if wait > maxRetryWait || total+wait > maxRetryTotalWait {
			return err
		}
		if onWait != nil {
			onWait(wait)
		}
		if serr := sleepCtx(ctx, wait); serr != nil {
			return serr
		}
		total += wait
		delay *= 2
	}
}

// How long a folder run waits on one request: for the server's rate limit, and
// for an outage such as a restart.
const (
	batchMaxLimitWait  = 2 * time.Hour
	batchMaxOutageWait = 10 * time.Minute
	batchMaxRetryDelay = 5 * time.Minute
)

// errServerGone ends a folder run: every video left would fail the same way.
var errServerGone = errors.New("the server did not take the request")

// batchRetry is the patient counterpart of WithRetry429, for a run nobody is
// sitting in front of. Not safe for concurrent use.
type batchRetry struct {
	onWait func(time.Duration)
	// reached is set once the server has answered anything at all; before
	// that, a failed connection is more likely a wrong address than an outage.
	reached bool
}

func (r *batchRetry) do(ctx context.Context, fn func() error) error {
	delay := retryBackoffBase
	var waited time.Duration
	for {
		err := fn()
		if err == nil {
			r.reached = true
			return nil
		}
		if ctx.Err() != nil {
			return ctx.Err()
		}
		_, answered := client.StatusCode(err)
		r.reached = r.reached || answered
		limit := batchMaxOutageWait
		switch {
		case isRateLimited(err):
			limit = batchMaxLimitWait
		case !isOutage(err):
			return err
		case !r.reached:
			return fmt.Errorf("%w: %w", errServerGone, err)
		}
		wait := delay
		if ra, ok := client.RetryAfter(err); ok {
			wait = ra
		}
		if waited+wait > limit {
			return fmt.Errorf("%w for %s: %w", errServerGone, waited.Round(time.Second), err)
		}
		if r.onWait != nil {
			r.onWait(wait)
		}
		if serr := sleepCtx(ctx, wait); serr != nil {
			return serr
		}
		waited += wait
		delay = min(delay*2, batchMaxRetryDelay)
	}
}

func isOutage(err error) bool {
	if status, ok := client.StatusCode(err); ok {
		return status == http.StatusBadGateway || status == http.StatusServiceUnavailable || status == http.StatusGatewayTimeout
	}
	var netErr *url.Error
	return errors.As(err, &netErr)
}
