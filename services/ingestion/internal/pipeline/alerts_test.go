package pipeline

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

func TestAlertDestinationsAndWebhook(t *testing.T) {
	t.Setenv("ALERT_WEBHOOKS", `{"ops":"http://example.org"}`)
	t.Setenv("ALERT_EMAILS", "")
	if _, err := loadAlertDestinations(); err == nil {
		t.Fatal("accepted insecure webhook")
	}
	t.Setenv("ALERT_WEBHOOKS", `{"ops":"https://example.org/hook"}`)
	t.Setenv("ALERT_EMAILS", `{"ops":["invalid"]}`)
	if _, err := loadAlertDestinations(); err == nil {
		t.Fatal("accepted invalid recipient")
	}
	t.Setenv("ALERT_EMAILS", `{"ops":["ops@example.org"]}`)
	if _, err := loadAlertDestinations(); err != nil {
		t.Fatal(err)
	}
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		if r.Method != "POST" || string(body) != `{"incidentId":1}` {
			t.Errorf("unexpected request %s %s", r.Method, body)
		}
		w.WriteHeader(204)
	}))
	defer server.Close()
	previous := http.DefaultTransport
	http.DefaultTransport = server.Client().Transport
	defer func() { http.DefaultTransport = previous }()
	d := alertDestinations{Webhooks: map[string]string{"ops": server.URL}}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if err := sendAlert(ctx, d, "webhook:ops", []byte(`{"incidentId":1}`)); err != nil {
		t.Fatal(err)
	}
	if err := sendAlert(ctx, d, "email:missing", nil); err == nil {
		t.Fatal("accepted unknown destination")
	}
}

func TestIncidentPolicyIntegration(t *testing.T) {
	dsn := os.Getenv("TEST_ALERTS_DATABASE_URL")
	if dsn == "" {
		t.Skip("set TEST_ALERTS_DATABASE_URL to an isolated PostgreSQL database")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	conn, err := pgx.Connect(ctx, dsn)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close(context.Background())
	schema := pgx.Identifier{"alerts_test_" + uuid.NewString()}.Sanitize()
	if _, err = conn.Exec(ctx, "CREATE SCHEMA "+schema); err != nil {
		t.Fatal(err)
	}
	defer func() {
		cleanup, e := pgx.Connect(context.Background(), dsn)
		if e == nil {
			defer cleanup.Close(context.Background())
			_, _ = cleanup.Exec(context.Background(), "DROP SCHEMA "+schema+" CASCADE")
		}
	}()
	if _, err = conn.Exec(ctx, "SET search_path TO "+schema); err != nil {
		t.Fatal(err)
	}
	for _, path := range []string{"testdata/alert_fixture.sql", "../../../../database/migrations/0011_incident_alerting.sql", "testdata/alert_scenarios.sql"} {
		data, readErr := os.ReadFile(filepath.Clean(path))
		if readErr != nil {
			t.Fatal(readErr)
		}
		if _, err = conn.Exec(ctx, string(data)); err != nil {
			t.Fatalf("%s: %v", path, err)
		}
	}
	if err = conn.Close(ctx); err != nil {
		t.Fatal(err)
	}
	cfg, err := pgxpool.ParseConfig(dsn)
	if err != nil {
		t.Fatal(err)
	}
	cfg.MaxConns = 1
	cfg.ConnConfig.RuntimeParams["search_path"] = schema
	pool, err := pgxpool.NewWithConfig(ctx, cfg)
	if err != nil {
		t.Fatal(err)
	}
	defer pool.Close()
	for n := 0; n < 10; n++ {
		if err = pool.Ping(ctx); err == nil {
			break
		}
		time.Sleep(100 * time.Millisecond)
	}
	if err != nil {
		t.Fatal(err)
	}
	for n := 0; n < 5; n++ {
		if found, e := deliverAlert(ctx, pool, alertDestinations{}); !found || e != nil {
			t.Fatalf("delivery attempt %d: %v %v", n, found, e)
		}
		if _, err = pool.Exec(ctx, `UPDATE incident_notifications SET available_at=now() WHERE state='pending'`); err != nil {
			t.Fatal(err)
		}
		// Prioritize the same notification for retry.
		if _, err = pool.Exec(ctx, `UPDATE incident_notifications SET available_at=now()+interval '1 day' WHERE id<>(SELECT min(id) FROM incident_notifications WHERE state='pending') AND state='pending'`); err != nil {
			t.Fatal(err)
		}
	}
	var failed int
	if err = pool.QueryRow(ctx, `SELECT count(*) FROM incident_notifications WHERE state='failed' AND attempts=5`).Scan(&failed); err != nil || failed != 1 {
		t.Fatalf("failed delivery count %d: %v", failed, err)
	}
}
