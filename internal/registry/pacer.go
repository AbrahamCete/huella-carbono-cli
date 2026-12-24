package registry

import (
	"context"
	"net/http"
	"time"
)

// crawlDelay is the delay that https://www.miteco.gob.es/robots.txt asks for.
const crawlDelay = 10 * time.Second

// upstreamPacer is shared by every client of the process that talks to MITECO.
var upstreamPacer = newPacer(crawlDelay)

// pacer spaces the start of consecutive requests by at least interval.
type pacer struct {
	interval time.Duration
	turn     chan struct{} // held while waiting; guards last
	last     time.Time
}

func newPacer(interval time.Duration) *pacer {
	return &pacer{interval: interval, turn: make(chan struct{}, 1)}
}

// wait blocks until the next request may start. It fails at once when the deadline of
// ctx comes first, and a caller that gives up does not use a slot.
func (p *pacer) wait(ctx context.Context) error {
	select {
	case p.turn <- struct{}{}:
		defer func() { <-p.turn }()
	case <-ctx.Done():
		return ctx.Err()
	}
	if delay := p.interval - time.Since(p.last); !p.last.IsZero() && delay > 0 {
		if deadline, ok := ctx.Deadline(); ok && time.Until(deadline) <= delay {
			return &nonRetryableError{err: &localDeadlineError{&UpstreamError{Message: "the timeout is too short for the crawl delay of 10 seconds between requests to MITECO"}}}
		}
		timer := time.NewTimer(delay)
		defer timer.Stop()
		select {
		case <-timer.C:
		case <-ctx.Done():
			return ctx.Err()
		}
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	p.last = time.Now()
	return nil
}

// pacedTransport applies the pacer to every HTTP request, including retries, redirects,
// and conditional requests.
type pacedTransport struct {
	base  http.RoundTripper
	pacer *pacer
}

func (t *pacedTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	if err := t.pacer.wait(req.Context()); err != nil {
		return nil, err
	}
	return t.base.RoundTrip(req)
}
