package registry

import (
	"os"
	"path/filepath"
	"testing"
)

func TestLoadRejectsDuplicateAndInvalidEntries(t *testing.T) {
	for _, body := range []string{`{"sources":[{"id":"x","provider":"Socrata","metadataEndpoint":"https://example.test"},{"id":"x","provider":"Socrata","metadataEndpoint":"https://example.test"}]}`, `{"sources":[{"id":"x"}]}`} {
		p := filepath.Join(t.TempDir(), "registry.json")
		if err := os.WriteFile(p, []byte(body), 0600); err != nil {
			t.Fatal(err)
		}
		if _, err := Load(p); err == nil {
			t.Fatalf("expected invalid registry rejection: %s", body)
		}
	}
}
func TestFindSource(t *testing.T) {
	r := Registry{Sources: []Entry{{ID: "a", Municipality: "A"}}}
	got, ok := r.Find("a")
	if !ok || got.Municipality != "A" {
		t.Fatalf("unexpected result: %#v %v", got, ok)
	}
	if _, ok = r.Find("missing"); ok {
		t.Fatal("found unknown source")
	}
}
