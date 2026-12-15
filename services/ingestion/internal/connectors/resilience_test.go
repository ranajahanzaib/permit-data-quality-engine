package connectors

import (
	"context"
	"errors"
	"io"
	"net/http"
	"strings"
	"testing"
	"time"
)

type roundTripFunc func(*http.Request) (*http.Response, error)

func (f roundTripFunc) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func TestTransportRetriesAndCircuit(t *testing.T) {
	calls := 0
	g := &sourceGuard{interval: time.Nanosecond}
	tr := &resilientTransport{guard: g, base: roundTripFunc(func(r *http.Request) (*http.Response, error) {
		calls++
		status := http.StatusServiceUnavailable
		if calls == 3 {
			status = http.StatusOK
		}
		return &http.Response{StatusCode: status, Header: make(http.Header), Body: io.NopCloser(strings.NewReader("body"))}, nil
	})}
	req, _ := http.NewRequest(http.MethodGet, "https://example.org", nil)
	resp, err := tr.RoundTrip(req)
	if err != nil || resp.StatusCode != 200 || calls != 3 {
		t.Fatalf("retry calls=%d response=%v error=%v", calls, resp, err)
	}
	resp.Body.Close()
	for i := 0; i < breakerThreshold; i++ {
		g.finish(false, true, false)
	}
	_, err = tr.RoundTrip(req)
	var pe *ProviderError
	if !errors.As(err, &pe) || pe.Kind != CircuitOpen {
		t.Fatalf("expected open circuit: %v", err)
	}
	g.mu.Lock()
	g.opened = time.Now().Add(-breakerCooldown - time.Second)
	g.mu.Unlock()
	probe, err := g.begin()
	if err != nil || !probe {
		t.Fatal("expected half-open probe")
	}
	if _, err = g.begin(); err == nil {
		t.Fatal("accepted concurrent probe")
	}
	g.finish(true, false, false)
	if _, err = g.begin(); err != nil {
		t.Fatal("successful probe did not close circuit")
	}
}

func TestRateWaitHonorsCancellation(t *testing.T) {
	g := &sourceGuard{interval: time.Hour}
	if err := g.pace(context.Background()); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if err := g.pace(ctx); !errors.Is(err, context.Canceled) {
		t.Fatalf("got %v", err)
	}
	if retryDelay(0, "100") > 2*time.Second {
		t.Fatal("unbounded retry delay")
	}
}
