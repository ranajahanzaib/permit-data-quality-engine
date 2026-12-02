package pipeline

import "testing"

func TestReplayIdentityFieldUsesStoredProviderSchema(t *testing.T) {
	tests := []struct {
		provider, metadata, configured, want string
	}{
		{"Socrata", `{"columns":[]}`, "permit_id", "permit_id"},
		{"ArcGIS REST", `{"objectIdField":"OBJECTID"}`, "", "OBJECTID"},
		{"CARTO", `{"fields":{}}`, "", "cartodb_id"},
		{"CKAN", `{"success":true}`, "", "_id"},
	}
	for _, tt := range tests {
		t.Run(tt.provider, func(t *testing.T) {
			got, err := replayIdentityField(tt.provider, []byte(tt.metadata), tt.configured)
			if err != nil || got != tt.want {
				t.Fatalf("got %q, %v; want %q", got, err, tt.want)
			}
		})
	}
	for _, tt := range []struct{ provider, metadata, configured string }{
		{"Socrata", `{}`, "verify-later"},
		{"ArcGIS REST", `{}`, ""},
		{"Other", `{}`, ""},
	} {
		if _, err := replayIdentityField(tt.provider, []byte(tt.metadata), tt.configured); err == nil {
			t.Errorf("accepted unusable identity for %s", tt.provider)
		}
	}
}
