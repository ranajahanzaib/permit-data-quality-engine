package main

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"os"
	"os/signal"
	"syscall"
	"time"

	telemetry "github.com/ranajahanzaib/permit-data-quality-engine/packages/telemetry-go"
	"github.com/ranajahanzaib/permit-data-quality-engine/services/ingestion/internal/connectors"
	"github.com/ranajahanzaib/permit-data-quality-engine/services/ingestion/internal/pipeline"
	"github.com/ranajahanzaib/permit-data-quality-engine/services/ingestion/internal/registry"
)

type discovery struct {
	SourceID       string            `json:"sourceId"`
	Municipality   string            `json:"municipality"`
	Provider       string            `json:"provider"`
	ObservedAt     string            `json:"observedAt"`
	MetadataSHA256 string            `json:"metadataSha256"`
	Schema         connectors.Schema `json:"schema"`
}

func main() {
	if len(os.Args) < 2 {
		fmt.Fprintln(os.Stderr, "usage: ingestion discover|ingest|worker|seed|rescore|storage|privacy|alerts [options] [source-id|all]")
		os.Exit(2)
	}
	command := os.Args[1]
	shutdown, err := telemetry.Init(context.Background(), "permitsignal-"+command)
	if err != nil {
		fatal(err)
	}
	shutdownTelemetry = shutdown
	defer closeTelemetry()
	if bind := os.Getenv("METRICS_BIND"); bind != "" {
		stop, listenErr := telemetry.ServeMetrics(bind)
		if listenErr != nil {
			fatal(listenErr)
		}
		defer func() {
			ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			defer cancel()
			_ = stop(ctx)
		}()
	}
	if command == "alerts" {
		if len(os.Args) != 2 {
			fatal(fmt.Errorf("alerts accepts no arguments"))
		}
		ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
		defer stop()
		if err := pipeline.RunAlerts(ctx, os.Getenv("DATABASE_URL")); err != nil && !errors.Is(err, context.Canceled) {
			fatal(err)
		}
		return
	}
	fs := flag.NewFlagSet("discover", flag.ExitOnError)
	registryPath := fs.String("registry", "", "source registry path")
	maxPages := fs.Int("max-pages", 1, "bounded ingestion page limit")
	pageSize := fs.Int("page-size", 100, "records per page (max 1000)")
	syncMode := fs.String("mode", "snapshot", "snapshot, full_refresh, or backfill")
	startCursor := fs.String("start-cursor", "", "provider cursor for a cursor-based backfill")
	backfillKey := fs.String("backfill-key", "", "stable key used to resume a backfill stream")
	workerID := fs.String("worker-id", "", "stable identifier for this worker process")
	profilePath := fs.String("profile", "", "confidence profile JSON file for a new rescore job")
	rescoreJobID := fs.String("job-id", "", "resume an existing confidence rescore job")
	storageAction := fs.String("action", "report", "storage action: report, reconcile, retain, or policy")
	storageSource := fs.String("source", "", "restrict storage maintenance to a source")
	storageAfter := fs.String("after", "", "continue after this object key")
	storageDays := fs.Int("days", 0, "raw retention days for policy, zero disables retention")
	storageGrace := fs.Int("grace-hours", 24, "minimum age of orphan objects")
	storageMax := fs.Int("max-objects", 10000, "maximum objects to scan per invocation")
	storageApply := fs.Bool("apply", false, "apply storage changes")
	_ = fs.Parse(os.Args[2:])
	if command == "privacy" {
		if len(fs.Args()) != 0 {
			fatal(fmt.Errorf("privacy accepts flags only"))
		}
		daysSet := false
		fs.Visit(func(f *flag.Flag) {
			if f.Name == "days" {
				daysSet = true
			}
		})
		cfg := pipeline.Config{DatabaseURL: os.Getenv("DATABASE_URL"), S3Endpoint: os.Getenv("S3_ENDPOINT"), S3AccessKey: os.Getenv("S3_ACCESS_KEY"), S3SecretKey: os.Getenv("S3_SECRET_KEY"), S3Bucket: os.Getenv("S3_BUCKET"), S3UseSSL: os.Getenv("S3_USE_SSL") == "true"}
		if cfg.DatabaseURL == "" {
			fatal(fmt.Errorf("privacy requires DATABASE_URL"))
		}
		ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
		defer stop()
		result, err := pipeline.PrivacyMaintenance(ctx, cfg, pipeline.PrivacyOptions{Action: *storageAction, Source: *storageSource, Days: *storageDays, DaysSet: daysSet, Apply: *storageApply})
		if encodeErr := json.NewEncoder(os.Stdout).Encode(result); encodeErr != nil {
			fatal(encodeErr)
		}
		if err != nil {
			fatal(err)
		}
		return
	}
	if command == "storage" {
		if len(fs.Args()) != 0 {
			fatal(fmt.Errorf("storage accepts flags only"))
		}
		if *storageAction == "policy" {
			daysSet := false
			fs.Visit(func(f *flag.Flag) {
				if f.Name == "days" {
					daysSet = true
				}
			})
			if !daysSet {
				fatal(fmt.Errorf("policy requires an explicit --days value"))
			}
		}
		cfg := pipeline.Config{DatabaseURL: os.Getenv("DATABASE_URL"), S3Endpoint: os.Getenv("S3_ENDPOINT"), S3AccessKey: os.Getenv("S3_ACCESS_KEY"), S3SecretKey: os.Getenv("S3_SECRET_KEY"), S3Bucket: os.Getenv("S3_BUCKET"), S3UseSSL: os.Getenv("S3_USE_SSL") == "true"}
		if cfg.DatabaseURL == "" || (*storageAction != "policy" && (cfg.S3Endpoint == "" || cfg.S3Bucket == "")) {
			fatal(fmt.Errorf("storage requires DATABASE_URL and, except for policy, S3_ENDPOINT and S3_BUCKET"))
		}
		ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
		defer stop()
		result, err := pipeline.StorageMaintenance(ctx, cfg, pipeline.StorageOptions{Action: *storageAction, Source: *storageSource, After: *storageAfter, Days: *storageDays, GraceHours: *storageGrace, MaxObjects: *storageMax, Apply: *storageApply})
		if encodeErr := json.NewEncoder(os.Stdout).Encode(result); encodeErr != nil {
			fatal(encodeErr)
		}
		if err != nil {
			fatal(err)
		}
		return
	}
	path := *registryPath
	// The registry may be supplied explicitly or discovered from the project root.
	if path == "" {
		path, err = registry.FindPath()
		if err != nil {
			fatal(err)
		}
	}
	r, err := registry.Load(path)
	if err != nil {
		fatal(err)
	}
	if command == "rescore" {
		var profile pipeline.ConfidenceProfile
		if *rescoreJobID == "" {
			if *profilePath == "" || len(fs.Args()) != 1 {
				fatal(fmt.Errorf("rescore requires --profile FILE SOURCE_ID or --job-id UUID"))
			}
			profile, err = pipeline.ReadConfidenceProfile(*profilePath)
			if err != nil {
				fatal(err)
			}
		} else if *profilePath != "" || len(fs.Args()) != 0 {
			fatal(fmt.Errorf("resuming a rescore job accepts only --job-id"))
		}
		sourceID := ""
		if len(fs.Args()) == 1 {
			sourceID = fs.Args()[0]
			if _, ok := r.Find(sourceID); !ok {
				fatal(fmt.Errorf("unknown source id: %s", sourceID))
			}
		}
		id, runErr := pipeline.Rescore(context.Background(), os.Getenv("DATABASE_URL"), os.Getenv("QUALITY_ENGINE_URL"), sourceID, *rescoreJobID, profile)
		if id != "" {
			fmt.Fprintf(os.Stdout, "rescore job: %s\n", id)
		}
		if runErr != nil {
			fatal(runErr)
		}
		return
	}
	if command == "seed" {
		databaseURL := os.Getenv("DATABASE_URL")
		if databaseURL == "" {
			fatal(fmt.Errorf("seed requires DATABASE_URL"))
		}
		if err = pipeline.SeedSources(context.Background(), databaseURL, r.Sources); err != nil {
			fatal(err)
		}
		fmt.Fprintf(os.Stdout, "seeded %d source definitions\n", len(r.Sources))
		return
	}
	ids := fs.Args()
	if command != "discover" && command != "ingest" && command != "seed" && command != "worker" {
		fatal(fmt.Errorf("unknown command: %s", command))
	}
	if command == "worker" {
		cfg := pipeline.Config{DatabaseURL: os.Getenv("DATABASE_URL"), S3Endpoint: os.Getenv("S3_ENDPOINT"), S3AccessKey: os.Getenv("S3_ACCESS_KEY"), S3SecretKey: os.Getenv("S3_SECRET_KEY"), S3Bucket: os.Getenv("S3_BUCKET"), QualityURL: os.Getenv("QUALITY_ENGINE_URL"), S3UseSSL: os.Getenv("S3_USE_SSL") == "true"}
		if cfg.DatabaseURL == "" || cfg.S3Endpoint == "" || cfg.S3Bucket == "" || cfg.QualityURL == "" {
			fatal(fmt.Errorf("worker requires DATABASE_URL, S3_ENDPOINT, S3_BUCKET, and QUALITY_ENGINE_URL"))
		}
		ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
		defer stop()
		if err = pipeline.RunWorker(ctx, cfg, r, *workerID); err != nil && !errors.Is(err, context.Canceled) {
			fatal(err)
		}
		return
	}
	if len(ids) == 0 || ids[0] == "all" {
		ids = nil
		for _, s := range r.Sources {
			ids = append(ids, s.ID)
		}
	}
	ctx := context.Background()
	results := make([]any, 0, len(ids))
	for _, id := range ids {
		if !registry.ValidID(id) {
			fatal(fmt.Errorf("invalid source id"))
		}
		s, ok := r.Find(id)
		if !ok {
			fatal(fmt.Errorf("unknown source id: %s", id))
		}
		if command == "ingest" {
			cfg := pipeline.Config{DatabaseURL: os.Getenv("DATABASE_URL"), S3Endpoint: os.Getenv("S3_ENDPOINT"), S3AccessKey: os.Getenv("S3_ACCESS_KEY"), S3SecretKey: os.Getenv("S3_SECRET_KEY"), S3Bucket: os.Getenv("S3_BUCKET"), QualityURL: os.Getenv("QUALITY_ENGINE_URL"), MaxPages: *maxPages, PageSize: *pageSize, SyncMode: *syncMode, StartCursor: *startCursor, BackfillKey: *backfillKey, S3UseSSL: os.Getenv("S3_USE_SSL") == "true"}
			if cfg.DatabaseURL == "" || cfg.S3Endpoint == "" || cfg.S3Bucket == "" || cfg.QualityURL == "" {
				fatal(fmt.Errorf("ingest requires DATABASE_URL, S3_ENDPOINT, S3_BUCKET, and QUALITY_ENGINE_URL"))
			}
			result, runErr := pipeline.Ingest(ctx, s, cfg)
			if runErr != nil {
				fatal(fmt.Errorf("%s: %w", id, runErr))
			}
			results = append(results, result)
			continue
		}
		c, e := connectors.New(s.ConnectorSource())
		if e != nil {
			fatal(e)
		}
		schema, raw, e := c.Discover(ctx)
		connectors.Close(c)
		if e != nil {
			fatal(fmt.Errorf("%s: %w", id, e))
		}
		sum := sha256.Sum256(raw)
		results = append(results, discovery{SourceID: id, Municipality: s.Municipality, Provider: s.Provider, ObservedAt: time.Now().UTC().Format(time.RFC3339), MetadataSHA256: hex.EncodeToString(sum[:]), Schema: schema})
	}
	out := json.NewEncoder(os.Stdout)
	out.SetIndent("", "  ")
	if err = out.Encode(results); err != nil {
		fatal(err)
	}
}

var shutdownTelemetry func(context.Context) error

func closeTelemetry() {
	if shutdownTelemetry == nil {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	_ = shutdownTelemetry(ctx)
}
func fatal(err error) {
	// Upstream and storage errors can contain URLs, cursors or record values.
	// Emit only known configuration messages to the process log.
	message := "operation failed; check configuration and service availability"
	switch err.Error() {
	case "privacy requires DATABASE_URL",
		"privacy requires a source and action policy, prune, or erase",
		"policy requires explicit days between 0 and 36500",
		"record retention policy unavailable",
		"erase requires object storage configuration",
		"source not found",
		"source is active; retry after ingestion finishes",
		"source is subject to a deletion request",
		"privacy accepts flags only":
		message = err.Error()
	}
	fmt.Fprintln(os.Stderr, message)
	closeTelemetry()
	os.Exit(1)
}
