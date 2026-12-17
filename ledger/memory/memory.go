package memory

import (
	"context"
	"sort"
	"sync"

	"cashcraft/ledger/domain"
)

type Store struct {
	mu           sync.Mutex
	nextID       int64
	transactions map[string][]domain.Transaction
	budgets      map[string]map[string]domain.Budget
	versions     map[string]uint64
}

func New() *Store {
	return &Store{transactions: map[string][]domain.Transaction{}, budgets: map[string]map[string]domain.Budget{}, versions: map[string]uint64{}}
}

func (s *Store) CacheVersion(ctx context.Context, user, scope string) (uint64, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := ctx.Err(); err != nil {
		return 0, err
	}
	return s.versions[user+":"+scope], nil
}

func (s *Store) WithCategory(ctx context.Context, user, category string, f func(domain.Writes) error) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := ctx.Err(); err != nil {
		return err
	}
	if err := f(writer{s}); err != nil {
		return err
	}
	s.versions[user+":report"]++
	s.versions[user+":budgets"]++
	return nil
}

type writer struct{ store *Store }

func (w writer) Budget(ctx context.Context, user, category string) (domain.Budget, bool, error) {
	b, ok := w.store.budgets[user][category]
	return b, ok, ctx.Err()
}
func (w writer) Upsert(ctx context.Context, user string, b domain.Budget) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if w.store.budgets[user] == nil {
		w.store.budgets[user] = map[string]domain.Budget{}
	}
	w.store.budgets[user][b.Category] = b
	return nil
}
func (w writer) Spent(ctx context.Context, user, category string) (int64, error) {
	return sum(ctx, w.store.transactions[user], category, "", "9999-12-31")
}
func (w writer) Insert(ctx context.Context, user string, t domain.Transaction) (domain.Transaction, error) {
	if err := ctx.Err(); err != nil {
		return t, err
	}
	w.store.nextID++
	t.ID = w.store.nextID
	w.store.transactions[user] = append(w.store.transactions[user], t)
	return t, nil
}
func (s *Store) Transactions(ctx context.Context, user string) ([]domain.Transaction, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	data := append([]domain.Transaction{}, s.transactions[user]...)
	sort.Slice(data, func(i, j int) bool {
		if data[i].Date == data[j].Date {
			return data[i].ID > data[j].ID
		}
		return data[i].Date > data[j].Date
	})
	return data, ctx.Err()
}
func (s *Store) Budgets(ctx context.Context, user string) ([]domain.Budget, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	data := make([]domain.Budget, 0, len(s.budgets[user]))
	for _, b := range s.budgets[user] {
		data = append(data, b)
	}
	sort.Slice(data, func(i, j int) bool { return data[i].Category < data[j].Category })
	return data, ctx.Err()
}
func (s *Store) Categories(ctx context.Context, user, from, to string) ([]string, error) {
	data, err := s.Transactions(ctx, user)
	if err != nil {
		return nil, err
	}
	unique := map[string]bool{}
	for _, t := range data {
		if t.Date >= from && t.Date <= to {
			unique[t.Category] = true
		}
	}
	out := make([]string, 0, len(unique))
	for c := range unique {
		out = append(out, c)
	}
	return out, ctx.Err()
}
func (s *Store) PeriodSpent(ctx context.Context, user, category, from, to string) (int64, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return sum(ctx, s.transactions[user], category, from, to)
}
func sum(ctx context.Context, data []domain.Transaction, category, from, to string) (int64, error) {
	var total int64
	for _, t := range data {
		if err := ctx.Err(); err != nil {
			return 0, err
		}
		if t.Category == category && t.Date >= from && t.Date <= to {
			total += domain.Cents(t.Amount)
		}
	}
	return total, ctx.Err()
}
