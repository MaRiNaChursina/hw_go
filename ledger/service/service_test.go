package service

import (
	"cashcraft/ledger/domain"
	"cashcraft/ledger/memory"
	"context"
	"errors"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

func TestBudgetConcurrent(t *testing.T) {
	ctx := context.Background()
	s := New(memory.New(), nil)
	if _, err := s.SetBudget(ctx, "marina", domain.Budget{Category: "food", Limit: 5000}); err != nil {
		t.Fatal(err)
	}
	var wg sync.WaitGroup
	var success atomic.Int32
	for i := 0; i < 10; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			_, err := s.AddTransaction(ctx, "marina", domain.Transaction{Amount: 1000, Category: "food", Date: "2026-11-14"})
			if err == nil {
				success.Add(1)
			} else if !errors.Is(err, domain.ErrBudget) {
				t.Error(err)
			}
		}()
	}
	wg.Wait()
	rows, err := s.ListTransactions(ctx, "marina")
	if err != nil || len(rows) != 5 || success.Load() != 5 {
		t.Fatalf("stored %d, succeeded %d, error %v", len(rows), success.Load(), err)
	}
	other, err := s.ListTransactions(ctx, "other")
	if err != nil || len(other) != 0 {
		t.Fatal("user isolation failed")
	}
	report, err := s.Summary(ctx, "marina", "2026-11-14", "2026-11-14")
	if err != nil || report.Total != 5000 || report.Categories["food"] != 5000 || report.BudgetPercent["food"] != 100 {
		t.Fatalf("report %+v, error %v", report, err)
	}
}

type slowRepo struct {
	domain.Repository
	done chan struct{}
}

func (r slowRepo) PeriodSpent(ctx context.Context, _, _, _, _ string) (int64, error) {
	defer close(r.done)
	<-ctx.Done()
	return 0, ctx.Err()
}
func TestSummaryCancellation(t *testing.T) {
	base := memory.New()
	done := make(chan struct{})
	s := New(slowRepo{base, done}, nil)
	date := "2026-11-14"
	if _, err := s.AddTransaction(context.Background(), "demo", domain.Transaction{Amount: 1, Category: "food", Date: date}); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 100*time.Millisecond)
	defer cancel()
	if _, err := s.Summary(ctx, "demo", date, date); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("expected deadline, got %v", err)
	}
	select {
	case <-done:
	default:
		t.Fatal("calculation worker still running")
	}
}

type testCache map[string]domain.Report

func (c testCache) Get(_ context.Context, k string) (domain.Report, bool) {
	r, ok := c[k]
	return r, ok
}
func (c testCache) Put(_ context.Context, k string, r domain.Report) { c[k] = r }
func TestSummaryCache(t *testing.T) {
	ctx := context.Background()
	cache := testCache{}
	s := New(memory.New(), cache)
	day := "2026-11-14"
	for i := 0; i < 2; i++ {
		if report, err := s.Summary(ctx, "demo", day, day); err != nil || report.Total != 0 {
			t.Fatalf("%+v %v", report, err)
		}
	}
	if len(cache) != 1 {
		t.Fatal("same period did not reuse cache")
	}
	if _, err := s.AddTransaction(ctx, "demo", domain.Transaction{Amount: 8, Category: "food", Date: day}); err != nil {
		t.Fatal(err)
	}
	if report, err := s.Summary(ctx, "demo", day, day); err != nil || report.Total != 8 || len(cache) != 2 {
		t.Fatalf("%+v %v", report, err)
	}
	if _, err := s.Summary(ctx, "demo", "bad", day); !errors.Is(err, domain.ErrInvalid) {
		t.Fatal(err)
	}
}
