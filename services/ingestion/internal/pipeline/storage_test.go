package pipeline

import "testing"

func TestManagedSource(t *testing.T) {
	const run = "123e4567-e89b-12d3-a456-426614174000"
	for _, key := range []string{"city/" + run + "/page-000001.json", "city/" + run + "/page-1000000.csv"} {
		if source, ok := managedSource(key); !ok || source != "city" {
			t.Errorf("rejected %q", key)
		}
	}
	for _, key := range []string{"city/page-000001.json", "city/invalid/page-000001.json", "city/" + run + "/page-000001Xjson", "city/" + run + "/page-1.json", "city/" + run + "/other.json"} {
		if _, ok := managedSource(key); ok {
			t.Errorf("accepted %q", key)
		}
	}
}
