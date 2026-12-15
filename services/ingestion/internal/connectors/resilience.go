package connectors

import (
	"context"
	"errors"
	"io"
	"math/rand/v2"
	"net/http"
	"strconv"
	"sync"
	"time"

	telemetry "github.com/ranajahanzaib/permit-data-quality-engine/packages/telemetry-go"
)

const (
	requestAttempts  = 3
	breakerThreshold = 5
	breakerCooldown  = 30 * time.Second
)

type sourceGuard struct {
	mu       sync.Mutex
	next     time.Time
	failures int
	opened   time.Time
	probing  bool
	interval time.Duration
}

var guards = struct {
	sync.Mutex
	bySource map[string]*sourceGuard
}{bySource: make(map[string]*sourceGuard)}

func guardFor(source Source) *sourceGuard {
	rate := source.RequestsPerSecond
	if rate <= 0 || rate > 100 {
		rate = 5
	}
	newGuard := func() *sourceGuard { return &sourceGuard{interval: time.Duration(float64(time.Second) / rate)} }
	if source.ID == "" {
		return newGuard()
	}
	guards.Lock()
	defer guards.Unlock()
	if g := guards.bySource[source.ID]; g != nil {
		return g
	}
	g := newGuard()
	guards.bySource[source.ID] = g
	return g
}

func waitContext(ctx context.Context, delay time.Duration) error {
	if delay <= 0 {
		return ctx.Err()
	}
	timer := time.NewTimer(delay)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-timer.C:
		return nil
	}
}

func (g *sourceGuard) begin() (bool, error) {
	g.mu.Lock()
	defer g.mu.Unlock()
	if g.opened.IsZero() {
		return false, nil
	}
	if time.Since(g.opened) < breakerCooldown || g.probing {
		return false, &ProviderError{Kind: CircuitOpen, Message: "source circuit is open"}
	}
	g.probing = true
	return true, nil
}

func (g *sourceGuard) finish(probe, failed, cancelled bool) {
	g.mu.Lock()
	defer g.mu.Unlock()
	if probe {
		g.probing = false
	}
	if cancelled {
		return
	}
	// Ignore earlier requests that finish after another request opened the circuit.
	if !probe && !g.opened.IsZero() {
		return
	}
	if !failed {
		g.failures = 0
		g.opened = time.Time{}
		return
	}
	g.failures++
	if probe || g.failures >= breakerThreshold {
		g.opened = time.Now()
	}
}

func (g *sourceGuard) pace(ctx context.Context) error {
	g.mu.Lock()
	now := time.Now()
	at := g.next
	if at.Before(now) {
		at = now
	}
	g.next = at.Add(g.interval)
	g.mu.Unlock()
	return waitContext(ctx, time.Until(at))
}

type resilientTransport struct {
	base   http.RoundTripper
	guard  *sourceGuard
	source string
}

func retryDelay(attempt int, header string) time.Duration {
	base := time.Duration(100*(1<<attempt)) * time.Millisecond
	delay := base + time.Duration(rand.Int64N(int64(base)+1))
	if seconds, err := strconv.Atoi(header); err == nil && seconds > 0 {
		if seconds >= 2 {
			return 2 * time.Second
		}
		if time.Duration(seconds)*time.Second > delay {
			delay = time.Duration(seconds) * time.Second
		}
	}
	return min(delay, 2*time.Second)
}

func (t *resilientTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	probe, err := t.guard.begin()
	if err != nil {
		return nil, err
	}
	failed := false
	defer func() { t.guard.finish(probe, failed, req.Context().Err() != nil) }()
	for attempt := 0; attempt < requestAttempts; attempt++ {
		if err = t.guard.pace(req.Context()); err != nil {
			return nil, err
		}
		resp, requestErr := t.base.RoundTrip(req.Clone(req.Context()))
		if req.Context().Err() == nil {
			if requestErr != nil {
				telemetry.UpstreamError(t.source, "network")
			}
			if resp != nil && resp.StatusCode >= 400 {
				telemetry.UpstreamError(t.source, strconv.Itoa(resp.StatusCode/100)+"xx")
			}
		}
		if req.Context().Err() != nil {
			if resp != nil {
				resp.Body.Close()
			}
			return nil, req.Context().Err()
		}
		failed = requestErr != nil || (resp != nil && (resp.StatusCode == 429 || resp.StatusCode >= 500))
		if !failed || attempt == requestAttempts-1 {
			return resp, requestErr
		}
		header := ""
		if resp != nil {
			header = resp.Header.Get("Retry-After")
			_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 4096))
			resp.Body.Close()
		}
		if err = waitContext(req.Context(), retryDelay(attempt, header)); err != nil {
			return nil, err
		}
	}
	return nil, errors.New("request attempts exhausted")
}
