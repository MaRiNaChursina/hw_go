package service

import (
	"context"
	"sync"
	"testing"

	"cashcraft/ledger/domain"
	"cashcraft/ledger/memory"
)

type budgetTestCache struct {
	mu sync.Mutex
	items map[string][]domain.Budget
	hits int
}

func (c *budgetTestCache) Get(context.Context, string) (domain.Report, bool) {
	return domain.Report{}, false
}
func (c *budgetTestCache) Put(context.Context, string, domain.Report) {}
func (c *budgetTestCache) GetBudgets(_ context.Context, key string) ([]domain.Budget, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	items, ok := c.items[key]
	if ok {
		c.hits++
	}
	return items, ok
}
func (c *budgetTestCache) PutBudgets(_ context.Context, key string, items []domain.Budget) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.items[key] = items
}

func TestBudgetsCacheInvalidation(t *testing.T) {
	ctx := context.Background()
	cache := &budgetTestCache{items: make(map[string][]domain.Budget)}
	s := New(memory.New(), cache)
	if _, err := s.SetBudget(ctx, "user", domain.Budget{Category: "food", Limit: 100}); err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 2; i++ {
		items, err := s.ListBudgets(ctx, "user")
		if err != nil || len(items) != 1 || items[0].Limit != 100 {
			t.Fatalf("read %d: %+v, %v", i, items, err)
		}
	}
	if cache.hits != 1 {
		t.Fatalf("expected cache hit, got %d", cache.hits)
	}
	if _, err := s.SetBudget(ctx, "user", domain.Budget{Category: "food", Limit: 200}); err != nil {
		t.Fatal(err)
	}
	items, err := s.ListBudgets(ctx, "user")
	if err != nil || len(items) != 1 || items[0].Limit != 200 || cache.hits != 1 {
		t.Fatalf("stale budget: %+v, hits %d, error %v", items, cache.hits, err)
	}
}
