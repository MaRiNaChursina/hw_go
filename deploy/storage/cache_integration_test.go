//go:build integration

package storage

import (
	"context"
	"database/sql"
	"strconv"
	"testing"
	"time"

	"cashcraft/ledger/domain"
	"cashcraft/ledger/service"
	"github.com/pressly/goose/v3"
	"github.com/redis/go-redis/v9"
	tcpostgres "github.com/testcontainers/testcontainers-go/modules/postgres"
	tcredis "github.com/testcontainers/testcontainers-go/modules/redis"
	_ "github.com/jackc/pgx/v5/stdlib"
)

func metricValue(t *testing.T, name string) int64 {
	t.Helper()
	var counter = map[string]interface{ String() string }{
		"budget_hit": budgetCacheHit,
		"read_error": cacheReadError,
		"write_error": cacheWriteError,
	}[name]
	value, err := strconv.ParseInt(counter.String(), 10, 64)
	if err != nil {
		t.Fatal(err)
	}
	return value
}

func TestRedisCacheAcrossReplicasAndFailures(t *testing.T) {
	ctx := context.Background()
	postgresContainer, err := tcpostgres.Run(ctx, "postgres:16-alpine",
		tcpostgres.WithDatabase("cashapp"), tcpostgres.WithUsername("test"), tcpostgres.WithPassword("test"),
		tcpostgres.BasicWaitStrategies())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = postgresContainer.Terminate(context.Background()) })
	postgresURL, err := postgresContainer.ConnectionString(ctx, "sslmode=disable")
	if err != nil {
		t.Fatal(err)
	}
	db, err := sql.Open("pgx", postgresURL)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	if err := goose.SetDialect("postgres"); err != nil {
		t.Fatal(err)
	}
	if err := goose.UpContext(ctx, db, "../migrations"); err != nil {
		t.Fatal(err)
	}

	container, err := tcredis.Run(ctx, "redis:7-alpine")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = container.Terminate(context.Background()) })
	uri, err := container.ConnectionString(ctx)
	if err != nil {
		t.Fatal(err)
	}
	opts, err := redis.ParseURL(uri)
	if err != nil {
		t.Fatal(err)
	}
	opts.ReadTimeout, opts.WriteTimeout, opts.DialTimeout = redisTimeout, redisTimeout, redisTimeout
	opts.PoolTimeout, opts.MaxRetries, opts.ContextTimeoutEnabled = redisTimeout, -1, true
	client := redis.NewClient(opts)
	t.Cleanup(func() { _ = client.Close() })
	otherClient := redis.NewClient(opts)
	t.Cleanup(func() { _ = otherClient.Close() })

	first := service.New(Store{db}, Cache{client})
	second := service.New(Store{db}, Cache{otherClient})
	if _, err := first.SetBudget(ctx, "alice", domain.Budget{Category: "food", Limit: 100}); err != nil {
		t.Fatal(err)
	}
	if _, err := first.ListBudgets(ctx, "alice"); err != nil {
		t.Fatal(err)
	}
	hits := metricValue(t, "budget_hit")
	if rows, err := second.ListBudgets(ctx, "alice"); err != nil || len(rows) != 1 || rows[0].Limit != 100 || metricValue(t, "budget_hit") <= hits {
		t.Fatalf("second replica cache read: %+v, %v", rows, err)
	}
	if _, err := first.SetBudget(ctx, "alice", domain.Budget{Category: "food", Limit: 200}); err != nil {
		t.Fatal(err)
	}
	if rows, err := second.ListBudgets(ctx, "alice"); err != nil || len(rows) != 1 || rows[0].Limit != 200 {
		t.Fatalf("stale budget on second replica: %+v, %v", rows, err)
	}
	if _, err := first.AddTransaction(ctx, "alice", domain.Transaction{Amount: 20, Category: "food", Date: "2026-12-01"}); err != nil {
		t.Fatal(err)
	}
	for i, svc := range []*service.Service{first, second} {
		report, err := svc.Summary(ctx, "alice", "2026-12-01", "2026-12-31")
		if err != nil || report.Total != 20 {
			t.Fatalf("replica %d report: %+v, %v", i, report, err)
		}
	}
	if _, err := second.AddTransaction(ctx, "alice", domain.Transaction{Amount: 10, Category: "food", Date: "2026-12-01"}); err != nil {
		t.Fatal(err)
	}
	if report, err := first.Summary(ctx, "alice", "2026-12-01", "2026-12-31"); err != nil || report.Total != 30 {
		t.Fatalf("stale report on first replica: %+v, %v", report, err)
	}

	// CLIENT PAUSE ALL blocks reads and writes; cache failures must be bounded.
	if _, err := first.SetBudget(ctx, "alice", domain.Budget{Category: "food", Limit: 300}); err != nil {
		t.Fatal(err)
	}
	if err := client.Do(ctx, "CLIENT", "PAUSE", 1500, "ALL").Err(); err != nil {
		t.Fatal(err)
	}
	readErrors, writeErrors := metricValue(t, "read_error"), metricValue(t, "write_error")
	start := time.Now()
	rows, err := second.ListBudgets(ctx, "alice")
	if err != nil || len(rows) != 1 || rows[0].Limit != 300 || time.Since(start) > time.Second {
		t.Fatalf("stalled Redis blocked PostgreSQL fallback: %+v, %v, %v", rows, err, time.Since(start))
	}
	if metricValue(t, "read_error") <= readErrors || metricValue(t, "write_error") <= writeErrors {
		t.Fatal("expected read and write error counters after CLIENT PAUSE")
	}

	if err := container.Stop(ctx, nil); err != nil {
		t.Fatal(err)
	}
	if _, err := first.SetBudget(ctx, "alice", domain.Budget{Category: "food", Limit: 400}); err != nil {
		t.Fatal(err)
	}
	rows, err = second.ListBudgets(ctx, "alice")
	if err != nil || len(rows) != 1 || rows[0].Limit != 400 {
		t.Fatalf("unavailable Redis blocked PostgreSQL fallback: %+v, %v", rows, err)
	}
	// A new Ledger process must also start with PostgreSQL when Redis is down.
	t.Setenv("DATABASE_URL", postgresURL)
	t.Setenv("REDIS_ADDR", "127.0.0.1:1")
	t.Setenv("METRICS_PORT", "0")
	newService, closeApp, err := App(ctx)
	if err != nil {
		t.Fatalf("Ledger startup requires Redis: %v", err)
	}
	defer closeApp()
	rows, err = newService.ListBudgets(ctx, "alice")
	if err != nil || len(rows) != 1 || rows[0].Limit != 400 {
		t.Fatalf("new Ledger with unavailable Redis: %+v, %v", rows, err)
	}
}
