package pipeline

import (
	"context"
	"encoding/json"
	"errors"
	"testing"

	"github.com/ranajahanzaib/permit-data-quality-engine/services/ingestion/internal/connectors"
)

func TestSourceRecordIdentity(t *testing.T) {
	for _, value := range []any{nil, "", "  ", true, []any{1}, map[string]any{"id": 1}} {
		if _, ok := sourceRecordIdentity(map[string]any{"id": value}, "id"); ok {
			t.Errorf("accepted %v", value)
		}
	}
	for _, value := range []any{"P-1", json.Number("1234567890123456789"), float64(4)} {
		if _, ok := sourceRecordIdentity(map[string]any{"id": value}, "id"); !ok {
			t.Errorf("rejected %v", value)
		}
	}
}
func TestRetryableProviderErrors(t *testing.T) {
	for _, tt := range []struct {
		err  error
		want bool
	}{
		{&connectors.ProviderError{Kind: connectors.Unavailable}, true},
		{&connectors.ProviderError{Kind: connectors.CircuitOpen}, true},
		{&connectors.ProviderError{Kind: connectors.UpstreamHTTP, Status: 429}, true},
		{&connectors.ProviderError{Kind: connectors.UpstreamHTTP, Status: 503}, true},
		{&connectors.ProviderError{Kind: connectors.UpstreamHTTP, Status: 404}, false},
		{&connectors.ProviderError{Kind: connectors.Malformed}, false},
		{errQualityUnavailable, true}, {context.Canceled, false}, {errors.New("database"), false},
	} {
		if got := retryableJobError(tt.err); got != tt.want {
			t.Errorf("%v: %v", tt.err, got)
		}
	}
}
