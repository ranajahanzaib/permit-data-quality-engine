package main

import (
	"encoding/json"
	"testing"
)

func TestSourceMappingValidation(t *testing.T) {
	base := sourceConfiguration{ID: "test-city", Municipality: "Test City", Provider: "Socrata", DatasetID: "permits",
		Endpoint: "https://example.org/rows", MetadataEndpoint: "https://example.org/meta", IdentityField: "id"}
	for _, tc := range []struct {
		mapping string
		valid   bool
	}{
		{`{"version":"1","fields":[{"source":"permit","target":"permit_number","operator":"trim"}]}`, true},
		{`{"version":"1","fields":[{"source":"permit","target":"unknown","operator":"trim"}]}`, false},
		{`{"version":"1","fields":[{"source":"permit","target":"permit_number","operator":"unknown"}]}`, false},
		{`{"version":"1","fields":[{"source":"a","target":"permit_number","operator":"copy"},{"source":"b","target":"permit_number","operator":"copy"}]}`, false},
		{`{"version":"1","fields":[]}`, false},
	} {
		source := base
		source.Mapping = json.RawMessage(tc.mapping)
		if err := validateSource(source); (err == nil) != tc.valid {
			t.Errorf("mapping %s: %v", tc.mapping, err)
		}
	}
}
