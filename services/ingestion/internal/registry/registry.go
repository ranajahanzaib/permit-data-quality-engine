package registry

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"

	"github.com/ranajahanzaib/permit-data-quality-engine/services/ingestion/internal/connectors"
)

type Registry struct {
	Sources []Entry `json:"sources"`
}
type Entry struct {
	ID                string          `json:"id"`
	Municipality      string          `json:"municipality"`
	Provider          string          `json:"provider"`
	DatasetID         string          `json:"datasetId"`
	Endpoint          string          `json:"endpoint"`
	MetadataEndpoint  string          `json:"metadataEndpoint"`
	IdentityField     string          `json:"identityField"`
	CSVResourceURL    string          `json:"csvResourceUrl"`
	CSVIdentityField  string          `json:"csvIdentityField"`
	Mapping           json.RawMessage `json:"mapping,omitempty"`
	RequestsPerSecond float64         `json:"requestsPerSecond"`
}

func (e Entry) ConnectorSource() connectors.Source {
	return connectors.Source{ID: e.ID, Municipality: e.Municipality, Provider: e.Provider, DatasetID: e.DatasetID, Endpoint: e.Endpoint, MetadataEndpoint: e.MetadataEndpoint, IdentityField: e.IdentityField, CSVResourceURL: e.CSVResourceURL, CSVIdentityField: e.CSVIdentityField, RequestsPerSecond: e.RequestsPerSecond}
}

func Load(path string) (Registry, error) {
	b, err := os.ReadFile(path)
	if err != nil {
		return Registry{}, err
	}
	var r Registry
	if err = json.Unmarshal(b, &r); err != nil {
		return Registry{}, err
	}
	seen := map[string]bool{}
	for _, s := range r.Sources {
		if s.ID == "" || seen[s.ID] || s.Provider == "" || s.MetadataEndpoint == "" {
			return Registry{}, errors.New("source registry contains an invalid or duplicate entry")
		}
		if s.RequestsPerSecond < 0 || s.RequestsPerSecond > 100 || (s.RequestsPerSecond > 0 && s.RequestsPerSecond < 0.01) {
			return Registry{}, errors.New("requestsPerSecond must be zero or between 0.01 and 100")
		}
		if (s.CSVResourceURL == "") != (s.CSVIdentityField == "") || (s.CSVResourceURL != "" && s.Provider != "CKAN") {
			return Registry{}, errors.New("CSV fallback requires a CKAN source, resource URL and identity field")
		}
		seen[s.ID] = true
	}
	return r, nil
}
func (r Registry) Find(id string) (Entry, bool) {
	for _, s := range r.Sources {
		if s.ID == id {
			return s, true
		}
	}
	return Entry{}, false
}

func FindPath() (string, error) {
	if root := os.Getenv("PERMITSIGNAL_ROOT"); root != "" {
		return filepath.Join(root, "configs/sources/registry.json"), nil
	}
	dir, err := os.Getwd()
	if err != nil {
		return "", err
	}
	for i := 0; i < 8; i++ {
		candidate := filepath.Join(dir, "configs/sources/registry.json")
		if _, e := os.Stat(candidate); e == nil {
			return candidate, nil
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			break
		}
		dir = parent
	}
	return "", errors.New("cannot find configs/sources/registry.json; set PERMITSIGNAL_ROOT")
}
func ValidID(id string) bool { return id != "" && !strings.ContainsAny(id, "/\\") }
