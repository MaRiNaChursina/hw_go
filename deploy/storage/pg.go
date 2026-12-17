package storage

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"expvar"
	"fmt"
	"log"
	"math"
	"net"
	"net/http"
	"net/url"
	"os"
	"time"

	"cashcraft/ledger/domain"
	"cashcraft/ledger/service"
	_ "github.com/jackc/pgx/v5/stdlib"
	"github.com/redis/go-redis/v9"
)

var (
	reportCacheHit = expvar.NewInt("report_cache_hit_total")
	reportCacheMiss = expvar.NewInt("report_cache_miss_total")
	budgetCacheHit = expvar.NewInt("budget_cache_hit_total")
	budgetCacheMiss = expvar.NewInt("budget_cache_miss_total")
	cacheReadError = expvar.NewInt("cache_read_error_total")
	cacheWriteError = expvar.NewInt("cache_write_error_total")
)

const redisTimeout = 250 * time.Millisecond

func cacheContext(ctx context.Context) (context.Context, context.CancelFunc) {
	return context.WithTimeout(ctx, redisTimeout)
}

func Env(key, fallback string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return fallback
}

func Open(ctx context.Context) (*sql.DB, error) {
	dsn := os.Getenv("DATABASE_URL")
	if dsn == "" {
		u := url.URL{Scheme: "postgres", User: url.UserPassword(Env("DB_USER", "postgres"), Env("DB_PASS", "postgres")), Host: net.JoinHostPort(Env("DB_HOST", "localhost"), Env("DB_PORT", "5432")), Path: Env("DB_NAME", "cashapp"), RawQuery: "sslmode=disable"}
		dsn = u.String()
	}
	db, err := sql.Open("pgx", dsn)
	if err != nil {
		return nil, err
	}
	db.SetMaxOpenConns(10)
	db.SetMaxIdleConns(5)
	db.SetConnMaxLifetime(30 * time.Minute)
	if err = db.PingContext(ctx); err != nil {
		db.Close()
		return nil, fmt.Errorf("connect to PostgreSQL: %w", err)
	}
	log.Print("PostgreSQL connected")
	return db, nil
}

func App(ctx context.Context) (domain.API, func(), error) {
	db, err := Open(ctx)
	if err != nil {
		return nil, nil, err
	}
	var redisDB int
	if _, err := fmt.Sscan(Env("REDIS_DB", "0"), &redisDB); err != nil || redisDB < 0 {
		db.Close()
		return nil, nil, errors.New("invalid REDIS_DB")
	}
	client := redis.NewClient(&redis.Options{
		Addr: Env("REDIS_ADDR", "localhost:6379"), Password: os.Getenv("REDIS_PASSWORD"), DB: redisDB,
		DialTimeout: redisTimeout, ReadTimeout: redisTimeout, WriteTimeout: redisTimeout,
		PoolTimeout: redisTimeout, MaxRetries: -1, ContextTimeoutEnabled: true,
	})
	pingCtx, pingCancel := cacheContext(ctx)
	pingErr := client.Ping(pingCtx).Err()
	pingCancel()
	if pingErr != nil {
		cacheReadError.Add(1)
		log.Printf("Redis unavailable at startup; continuing with PostgreSQL: %v", pingErr)
	} else {
		log.Print("Redis connected")
	}
	metricsServer := &http.Server{Handler: expvar.Handler(), ReadHeaderTimeout: 5 * time.Second}
	metricsListener, metricsErr := net.Listen("tcp", net.JoinHostPort("0.0.0.0", Env("METRICS_PORT", "9090")))
	if metricsErr != nil {
		log.Printf("cache metrics listener unavailable: %v", metricsErr)
	} else {
		go func() {
			if err := metricsServer.Serve(metricsListener); err != nil && !errors.Is(err, http.ErrServerClosed) {
				log.Printf("cache metrics server: %v", err)
			}
		}()
		log.Printf("cache metrics listening on :%s", Env("METRICS_PORT", "9090"))
	}
	return service.New(Store{db}, Cache{client}), func() {
		if metricsListener != nil {
			shutdownCtx, cancel := context.WithTimeout(context.Background(), time.Second)
			_ = metricsServer.Shutdown(shutdownCtx)
			cancel()
		}
		client.Close()
		db.Close()
	}, nil
}

type Cache struct{ Client *redis.Client }

func (c Cache) GetBudgets(ctx context.Context, key string) ([]domain.Budget, bool) {
	opCtx, cancel := cacheContext(ctx)
	defer cancel()
	data, err := c.Client.Get(opCtx, key).Bytes()
	if err != nil {
		if !errors.Is(err, redis.Nil) {
			cacheReadError.Add(1)
			log.Printf("Redis GET budgets: %v", err)
		} else {
			budgetCacheMiss.Add(1)
		}
		return nil, false
	}
	var budgets []domain.Budget
	if err := json.Unmarshal(data, &budgets); err != nil {
		cacheReadError.Add(1)
		log.Printf("Redis decode budgets: %v", err)
		return nil, false
	}
	budgetCacheHit.Add(1)
	return budgets, true
}

func (c Cache) PutBudgets(ctx context.Context, key string, budgets []domain.Budget) {
	opCtx, cancel := cacheContext(ctx)
	defer cancel()
	data, err := json.Marshal(budgets)
	if err == nil {
		err = c.Client.Set(opCtx, key, data, 20*time.Second).Err()
	}
	if err != nil {
		cacheWriteError.Add(1)
		log.Printf("Redis SET budgets: %v", err)
	}
}

func (c Cache) Get(ctx context.Context, key string) (domain.Report, bool) {
	var report domain.Report
	opCtx, cancel := cacheContext(ctx)
	defer cancel()
	data, err := c.Client.Get(opCtx, key).Bytes()
	if err != nil {
		if !errors.Is(err, redis.Nil) {
			cacheReadError.Add(1)
			log.Printf("Redis GET: %v", err)
		} else {
			reportCacheMiss.Add(1)
		}
		return report, false
	}
	if err := json.Unmarshal(data, &report); err != nil {
		cacheReadError.Add(1)
		log.Printf("Redis decode report: %v", err)
		return domain.Report{}, false
	}
	reportCacheHit.Add(1)
	return report, true
}
func (c Cache) Put(ctx context.Context, key string, report domain.Report) {
	opCtx, cancel := cacheContext(ctx)
	defer cancel()
	data, err := json.Marshal(report)
	if err == nil {
		err = c.Client.Set(opCtx, key, data, 30*time.Second).Err()
	}
	if err != nil {
		cacheWriteError.Add(1)
		log.Printf("Redis SET: %v", err)
	}
}

type Store struct{ DB *sql.DB }

// SnapshotReport reads expenses and budgets from one PostgreSQL snapshot.
// A read-only REPEATABLE READ transaction keeps the two queries consistent
// when another request changes either table during report generation.
func (s Store) SnapshotReport(ctx context.Context, user, from, to string) (domain.Report, error) {
	report := domain.Report{Categories: map[string]float64{}, BudgetPercent: map[string]float64{}}
	tx, err := s.DB.BeginTx(ctx, &sql.TxOptions{Isolation: sql.LevelRepeatableRead, ReadOnly: true})
	if err != nil {
		return report, err
	}
	defer tx.Rollback()

	rows, err := tx.QueryContext(ctx, `SELECT category, (SUM(amount)*100)::bigint
		FROM expenses WHERE username=$1 AND date BETWEEN $2::text::date AND $3::text::date
		GROUP BY category`, user, from, to)
	if err != nil {
		return report, err
	}
	var total int64
	for rows.Next() {
		var category string
		var cents int64
		if err := rows.Scan(&category, &cents); err != nil {
			rows.Close()
			return report, err
		}
		report.Categories[category] = float64(cents) / 100
		total += cents
	}
	err = rows.Err()
	rows.Close()
	if err != nil {
		return report, err
	}

	rows, err = tx.QueryContext(ctx, "SELECT category,limit_amount FROM budgets WHERE username=$1", user)
	if err != nil {
		return report, err
	}
	for rows.Next() {
		var budget domain.Budget
		if err := rows.Scan(&budget.Category, &budget.Limit); err != nil {
			rows.Close()
			return report, err
		}
		report.BudgetPercent[budget.Category] = math.Round(report.Categories[budget.Category]/budget.Limit*10000) / 100
	}
	err = rows.Err()
	rows.Close()
	if err != nil {
		return report, err
	}
	report.Total = float64(total) / 100
	if err := tx.Commit(); err != nil {
		return domain.Report{}, err
	}
	return report, nil
}

// CacheVersion reads a shared PostgreSQL generation. The trigger increments it
// in the same transaction as the underlying budget or expense mutation.
func (s Store) CacheVersion(ctx context.Context, user, scope string) (uint64, error) {
	var version uint64
	err := s.DB.QueryRowContext(ctx,
		"SELECT version FROM cache_versions WHERE username=$1 AND scope=$2", user, scope).Scan(&version)
	if errors.Is(err, sql.ErrNoRows) {
		return 0, nil
	}
	return version, err
}

func (s Store) WithCategory(ctx context.Context, user, category string, fn func(domain.Writes) error) error {
	tx, err := s.DB.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if _, err := tx.ExecContext(ctx, "SELECT pg_advisory_xact_lock(hashtext($1),hashtext($2))", user, category); err != nil {
		return err
	}
	if err := fn(writer{tx}); err != nil {
		return err
	}
	return tx.Commit()
}

type writer struct{ tx *sql.Tx }

func (w writer) Budget(ctx context.Context, user, c string) (domain.Budget, bool, error) {
	b := domain.Budget{Category: c}
	err := w.tx.QueryRowContext(ctx, "SELECT limit_amount FROM budgets WHERE username=$1 AND category=$2", user, c).Scan(&b.Limit)
	if errors.Is(err, sql.ErrNoRows) {
		return b, false, nil
	}
	return b, err == nil, err
}
func (w writer) Upsert(ctx context.Context, user string, b domain.Budget) error {
	_, err := w.tx.ExecContext(ctx, "INSERT INTO budgets(username,category,limit_amount) VALUES($1,$2,$3) ON CONFLICT(username,category) DO UPDATE SET limit_amount=EXCLUDED.limit_amount", user, b.Category, b.Limit)
	return err
}
func (w writer) Spent(ctx context.Context, user, c string) (total int64, err error) {
	err = w.tx.QueryRowContext(ctx, "SELECT (COALESCE(SUM(amount),0)*100)::bigint FROM expenses WHERE username=$1 AND category=$2", user, c).Scan(&total)
	return
}
func (w writer) Insert(ctx context.Context, user string, t domain.Transaction) (domain.Transaction, error) {
	err := w.tx.QueryRowContext(ctx, "INSERT INTO expenses(username,amount,category,description,date) VALUES($1,$2,$3,$4,$5::text::date) RETURNING id", user, t.Amount, t.Category, t.Description, t.Date).Scan(&t.ID)
	return t, err
}
func (s Store) Transactions(ctx context.Context, user string) ([]domain.Transaction, error) {
	rows, err := s.DB.QueryContext(ctx, "SELECT id,amount,category,description,to_char(date,'YYYY-MM-DD') FROM expenses WHERE username=$1 ORDER BY date DESC,id DESC", user)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []domain.Transaction{}
	for rows.Next() {
		var t domain.Transaction
		if err := rows.Scan(&t.ID, &t.Amount, &t.Category, &t.Description, &t.Date); err != nil {
			return nil, err
		}
		out = append(out, t)
	}
	return out, rows.Err()
}
func (s Store) Budgets(ctx context.Context, user string) ([]domain.Budget, error) {
	rows, err := s.DB.QueryContext(ctx, "SELECT category,limit_amount FROM budgets WHERE username=$1 ORDER BY category", user)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []domain.Budget{}
	for rows.Next() {
		var b domain.Budget
		if err := rows.Scan(&b.Category, &b.Limit); err != nil {
			return nil, err
		}
		out = append(out, b)
	}
	return out, rows.Err()
}
func (s Store) Categories(ctx context.Context, user, from, to string) ([]string, error) {
	rows, err := s.DB.QueryContext(ctx, "SELECT DISTINCT category FROM expenses WHERE username=$1 AND date BETWEEN $2::text::date AND $3::text::date", user, from, to)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []string{}
	for rows.Next() {
		var c string
		if err := rows.Scan(&c); err != nil {
			return nil, err
		}
		out = append(out, c)
	}
	return out, rows.Err()
}
func (s Store) PeriodSpent(ctx context.Context, user, c, from, to string) (total int64, err error) {
	err = s.DB.QueryRowContext(ctx, "SELECT (COALESCE(SUM(amount),0)*100)::bigint FROM expenses WHERE username=$1 AND category=$2 AND date BETWEEN $3::text::date AND $4::text::date", user, c, from, to).Scan(&total)
	return
}
