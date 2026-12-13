package storage

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"net"
	"net/url"
	"os"
	"time"

	"cashcraft/ledger/domain"
	"cashcraft/ledger/service"
	_ "github.com/jackc/pgx/v5/stdlib"
	"github.com/redis/go-redis/v9"
)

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
	client := redis.NewClient(&redis.Options{Addr: Env("REDIS_ADDR", "localhost:6379"), Password: os.Getenv("REDIS_PASSWORD"), DB: redisDB, ContextTimeoutEnabled: true})
	if err := client.Ping(ctx).Err(); err != nil {
		client.Close()
		db.Close()
		return nil, nil, fmt.Errorf("connect to Redis: %w", err)
	}
	log.Print("Redis connected")
	return service.New(Store{db}, Cache{client}), func() { client.Close(); db.Close() }, nil
}

type Cache struct{ Client *redis.Client }

func (c Cache) GetBudgets(ctx context.Context, key string) ([]domain.Budget, bool) {
	data, err := c.Client.Get(ctx, key).Bytes()
	if err != nil {
		if !errors.Is(err, redis.Nil) {
			log.Printf("Redis GET budgets: %v", err)
		}
		return nil, false
	}
	var budgets []domain.Budget
	if err := json.Unmarshal(data, &budgets); err != nil {
		log.Printf("Redis decode budgets: %v", err)
		return nil, false
	}
	return budgets, true
}

func (c Cache) PutBudgets(ctx context.Context, key string, budgets []domain.Budget) {
	data, err := json.Marshal(budgets)
	if err == nil {
		err = c.Client.Set(ctx, key, data, 20*time.Second).Err()
	}
	if err != nil {
		log.Printf("Redis SET budgets: %v", err)
	}
}

func (c Cache) Get(ctx context.Context, key string) (domain.Report, bool) {
	var report domain.Report
	data, err := c.Client.Get(ctx, key).Bytes()
	if err != nil {
		if !errors.Is(err, redis.Nil) {
			log.Printf("Redis GET: %v", err)
		}
		return report, false
	}
	return report, json.Unmarshal(data, &report) == nil
}
func (c Cache) Put(ctx context.Context, key string, report domain.Report) {
	data, err := json.Marshal(report)
	if err == nil {
		err = c.Client.Set(ctx, key, data, 30*time.Second).Err()
	}
	if err != nil {
		log.Printf("Redis SET: %v", err)
	}
}

type Store struct{ DB *sql.DB }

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
