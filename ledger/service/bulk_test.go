package service

import (
	"context"
	"errors"
	"testing"
	"time"

	"cashcraft/ledger/domain"
	"cashcraft/ledger/memory"
)

func TestBulkImport(t *testing.T) {
	s := New(memory.New(), nil)
	ctx := context.Background()
	if _, err := s.SetBudget(ctx, "demo", domain.Budget{Category: "food", Limit: 5}); err != nil {
		t.Fatal(err)
	}
	txs := make([]domain.Transaction, 12)
	for i := range txs {
		txs[i] = domain.Transaction{Amount: 1, Category: "food", Date: "2026-11-14"}
	}
	txs[11].Amount = -1
	result, err := s.BulkImport(ctx, "demo", txs, 8)
	if err != nil || result.Accepted != 5 || result.Rejected != 7 || len(result.Errors) != 7 {
		t.Fatalf("result %+v, error %v", result, err)
	}
	rows, err := s.ListTransactions(ctx, "demo")
	if err != nil || len(rows) != 5 {
		t.Fatalf("stored %d: %v", len(rows), err)
	}
	if result.Errors[len(result.Errors)-1].Index != 11 {
		t.Fatalf("errors not ordered: %+v", result.Errors)
	}
}

func TestBulkCancellation(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	result, err := New(memory.New(), nil).BulkImport(ctx, "demo", []domain.Transaction{{Amount: 1, Category: "food", Date: "2026-11-14"}}, 2)
	if !errors.Is(err, context.Canceled) || result.Accepted != 0 {
		t.Fatalf("%+v %v", result, err)
	}
	ctx, cancel = context.WithDeadline(context.Background(), time.Now().Add(-time.Second))
	defer cancel()
	_, err = New(memory.New(), nil).BulkImport(ctx, "demo", nil, 1)
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Fatal(err)
	}
}
