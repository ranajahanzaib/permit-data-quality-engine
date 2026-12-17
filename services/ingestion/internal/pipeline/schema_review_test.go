package pipeline

import "testing"

func TestSchemaChangesRequireReviewForRemovalTypeAndIdentity(t *testing.T) {
	old := map[string]any{"id": []any{"text", true}, "permit": []any{"text", nil}}
	next := map[string]any{"id": []any{"number", true}, "extra": []any{"text", true}}
	changes, breaking := schemaChanges(old, next, "id")
	if !breaking || len(changes) != 3 {
		t.Fatalf("changes=%v breaking=%v", changes, breaking)
	}
	_, breaking = schemaChanges(old, map[string]any{"id": []any{"text", true}, "permit": []any{"text", nil}, "extra": []any{"text", true}}, "id")
	if breaking {
		t.Fatal("optional addition should remain compatible")
	}
	_, breaking = schemaChanges(nil, next, "id")
	if !breaking {
		t.Fatal("unknown schema requires review")
	}
}
