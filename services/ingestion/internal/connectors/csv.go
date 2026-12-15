package connectors

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/csv"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"strings"
	"time"
	"unicode/utf8"
)

const (
	maxCSVRecords       = 1000000
	maxCSVResourceBytes = 128 << 20
)

// CSVResourceURL must match the reviewed resource URL in package metadata.
// CSVIdentityField identifies a stable publisher key in the CSV header.
func (c *ckan) loadCSV(ctx context.Context, resourceURL string) (Schema, error) {
	if c.source.CSVResourceURL == "" || c.source.CSVIdentityField == "" || resourceURL != c.source.CSVResourceURL {
		return Schema{}, &ProviderError{Kind: Unsupported, Message: "CKAN CSV resource and stable identity must be explicitly configured"}
	}
	u, err := url.Parse(resourceURL)
	if err != nil || u.Scheme != "https" || u.Host == "" || u.User != nil || u.Fragment != "" {
		return Schema{}, &ProviderError{Kind: Unsupported, Message: "CKAN CSV URL must be a reviewed HTTPS URL"}
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, resourceURL, nil)
	if err != nil {
		return Schema{}, err
	}
	req.Header.Set("Accept", "text/csv")
	client := *c.client
	client.Timeout += 2 * time.Minute
	resp, err := client.Do(req)
	if err != nil {
		var pe *ProviderError
		if errors.As(err, &pe) {
			return Schema{}, pe
		}
		return Schema{}, &ProviderError{Kind: Unavailable, Message: "CSV request failed", Cause: err}
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return Schema{}, &ProviderError{Kind: UpstreamHTTP, Status: resp.StatusCode, Message: "CSV request rejected"}
	}
	file, err := os.CreateTemp("", "permitsignal-ckan-*.csv")
	if err != nil {
		return Schema{}, err
	}
	ok := false
	defer func() {
		if !ok {
			name := file.Name()
			file.Close()
			os.Remove(name)
		}
	}()
	hash := sha256.New()
	size, err := io.Copy(io.MultiWriter(file, hash), io.LimitReader(resp.Body, maxCSVResourceBytes+1))
	if err != nil {
		return Schema{}, &ProviderError{Kind: Unavailable, Message: "CSV download interrupted", Cause: err}
	}
	if size > maxCSVResourceBytes {
		return Schema{}, &ProviderError{Kind: Malformed, Message: "CSV resource exceeded 128 MiB limit"}
	}
	snapshot, fields, err := indexCSVFile(file, size, c.source.CSVIdentityField, hex.EncodeToString(hash.Sum(nil)))
	if err != nil {
		return Schema{}, err
	}
	c.csv = snapshot
	ok = true
	return Schema{Provider: "CKAN", Fields: fields, IdentityField: c.source.CSVIdentityField,
		Capabilities: []string{"package discovery", "CSV snapshot pagination"}}, nil
}

type csvFileSnapshot struct {
	file   *os.File
	header []byte
	ends   []int64
	digest string
}

func (s *csvFileSnapshot) close() {
	if s == nil || s.file == nil {
		return
	}
	name := s.file.Name()
	s.file.Close()
	os.Remove(name)
}

func (c *ckan) Close() {
	if c.csv != nil {
		c.csv.close()
		c.csv = nil
	}
}

// Index the downloaded snapshot by byte offsets so pages retain the exact
// source bytes and memory use stays bounded by the index and one page.
func indexCSVFile(file *os.File, size int64, identity, digest string) (*csvFileSnapshot, []Field, error) {
	if size == 0 {
		return nil, nil, fmt.Errorf("empty CSV resource")
	}
	prefix := int64(0)
	first := make([]byte, 3)
	if _, err := file.ReadAt(first, 0); err == nil && bytes.Equal(first, []byte{0xef, 0xbb, 0xbf}) {
		prefix = 3
	}
	reader := csv.NewReader(io.NewSectionReader(file, prefix, size-prefix))
	header, err := reader.Read()
	if err != nil || len(header) == 0 || len(header) > 256 {
		return nil, nil, fmt.Errorf("invalid CSV header")
	}
	fields := make([]Field, 0, len(header))
	seen := map[string]bool{}
	for _, name := range header {
		if name == "" || seen[name] || !utf8.ValidString(name) {
			return nil, nil, fmt.Errorf("invalid CSV header field")
		}
		seen[name] = true
		fields = append(fields, Field{Name: name, Type: "text"})
	}
	index := indexOf(header, identity)
	if index < 0 {
		return nil, nil, fmt.Errorf("CSV identity field is absent")
	}
	headerEnd := prefix + reader.InputOffset()
	if headerEnd > maxResponseBytes/2 {
		return nil, nil, fmt.Errorf("CSV header is too large")
	}
	rawHeader := make([]byte, headerEnd)
	if _, err = file.ReadAt(rawHeader, 0); err != nil {
		return nil, nil, err
	}
	snapshot := &csvFileSnapshot{file: file, header: rawHeader, digest: digest}
	ids := map[string]bool{}
	previous := headerEnd
	for {
		values, readErr := reader.Read()
		if readErr == io.EOF {
			break
		}
		if readErr != nil {
			return nil, nil, fmt.Errorf("invalid CSV record: %w", readErr)
		}
		if len(snapshot.ends) >= maxCSVRecords {
			return nil, nil, fmt.Errorf("CSV exceeded record limit")
		}
		end := prefix + reader.InputOffset()
		if end-previous+headerEnd > maxResponseBytes {
			return nil, nil, fmt.Errorf("CSV record exceeds page size limit")
		}
		for _, value := range values {
			if !utf8.ValidString(value) {
				return nil, nil, fmt.Errorf("invalid UTF-8 CSV")
			}
		}
		id := strings.TrimSpace(values[index])
		if id != "" && ids[id] {
			return nil, nil, fmt.Errorf("CSV contains duplicate source identities")
		}
		if id != "" {
			ids[id] = true
		}
		snapshot.ends = append(snapshot.ends, end)
		previous = end
	}
	return snapshot, fields, nil
}

func (s *csvFileSnapshot) page(cursor string, limit int) (Page, error) {
	if cursor != "" && !strings.HasPrefix(cursor, "csv:") {
		return Page{}, fmt.Errorf("CSV checkpoint does not match this resource; start a new backfill")
	}
	if cursor != "" {
		parts := strings.Split(cursor, ":")
		if len(parts) != 3 || parts[1] != s.digest {
			return Page{}, fmt.Errorf("CSV resource changed since checkpoint; start a new backfill")
		}
		cursor = parts[2]
	}
	start, err := parseOffset(cursor)
	if err != nil || start > len(s.ends) {
		return Page{}, fmt.Errorf("invalid CSV cursor")
	}
	if start == len(s.ends) {
		return Page{Complete: true, NextCursor: fmt.Sprintf("csv:%s:%d", s.digest, start)}, nil
	}
	begin := int64(len(s.header))
	if start > 0 {
		begin = s.ends[start-1]
	}
	end := start
	for end < len(s.ends) && end-start < pageSize(limit) && int64(len(s.header))+s.ends[end]-begin <= maxResponseBytes {
		end++
	}
	if end == start {
		return Page{}, fmt.Errorf("CSV record exceeds page size limit")
	}
	raw := make([]byte, len(s.header)+int(s.ends[end-1]-begin))
	copy(raw, s.header)
	if _, err = s.file.ReadAt(raw[len(s.header):], begin); err != nil {
		return Page{}, err
	}
	records, err := DecodeCSVPage(raw)
	if err != nil {
		return Page{}, err
	}
	return Page{Records: records, Raw: raw, MediaType: "text/csv", NextCursor: fmt.Sprintf("csv:%s:%d", s.digest, end), Complete: end == len(s.ends)}, nil
}

func Close(c Connector) {
	if closer, ok := c.(interface{ Close() }); ok {
		closer.Close()
	}
}

func indexOf(fields []string, key string) int {
	for i, f := range fields {
		if f == key {
			return i
		}
	}
	return -1
}

// DecodeCSVPage reconstructs records from a captured CSV header and row range.
func DecodeCSVPage(raw []byte) ([]Record, error) {
	if len(raw) == 0 || len(raw) > maxResponseBytes || !utf8.Valid(raw) {
		return nil, fmt.Errorf("invalid or oversized UTF-8 CSV page")
	}
	input := bytes.TrimPrefix(raw, []byte{0xef, 0xbb, 0xbf})
	reader := csv.NewReader(bytes.NewReader(input))
	header, err := reader.Read()
	if err != nil || len(header) == 0 || len(header) > 256 {
		return nil, fmt.Errorf("invalid CSV header")
	}
	seen := map[string]bool{}
	for _, name := range header {
		if name == "" || seen[name] {
			return nil, fmt.Errorf("invalid CSV header field")
		}
		seen[name] = true
	}
	records := []Record{}
	for {
		values, err := reader.Read()
		if err == io.EOF {
			break
		}
		if err != nil {
			return nil, fmt.Errorf("invalid CSV record: %w", err)
		}
		if len(records) >= maxCSVRecords {
			return nil, fmt.Errorf("CSV exceeded record limit")
		}
		record := Record{}
		for i, key := range header {
			record[key] = values[i]
		}
		records = append(records, record)
	}
	return records, nil
}
