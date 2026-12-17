package service

import (
	"context"
	"encoding/json"
	"fmt"
	"log"
	"math"
	"strings"
	"sync"
	"time"

	"cashcraft/ledger/domain"
)

type Service struct {
	repo      domain.Repository
	cache     domain.Cache
}

func New(repo domain.Repository, cache domain.Cache) *Service {
	return &Service{repo: repo, cache: cache}
}

type versionedRepository interface {
	CacheVersion(context.Context, string, string) (uint64, error)
}

func (s *Service) cacheVersion(ctx context.Context, user, scope string) (uint64, bool, error) {
	repo, ok := s.repo.(versionedRepository)
	if !ok {
		return 0, false, nil
	}
	version, err := repo.CacheVersion(ctx, user, scope)
	return version, true, err
}

func (s *Service) AddTransaction(ctx context.Context, user string, tx domain.Transaction) (created domain.Transaction, err error) {
	tx.Category = strings.TrimSpace(tx.Category)
	if err := tx.Validate(); err != nil {
		return created, fmt.Errorf("%w: %s", domain.ErrInvalid, err)
	}
	err = s.repo.WithCategory(ctx, user, tx.Category, func(store domain.Writes) error {
		budget, found, err := store.Budget(ctx, user, tx.Category)
		if err != nil {
			return err
		}
		if found {
			spent, err := store.Spent(ctx, user, tx.Category)
			if err != nil {
				return err
			}
			if spent > domain.Cents(budget.Limit)-domain.Cents(tx.Amount) {
				return domain.ErrBudget
			}
		}
		created, err = store.Insert(ctx, user, tx)
		return err
	})
	return
}

func (s *Service) SetBudget(ctx context.Context, user string, b domain.Budget) (domain.Budget, error) {
	b.Category = strings.TrimSpace(b.Category)
	if err := b.Validate(); err != nil {
		return b, fmt.Errorf("%w: %s", domain.ErrInvalid, err)
	}
	err := s.repo.WithCategory(ctx, user, b.Category, func(store domain.Writes) error { return store.Upsert(ctx, user, b) })
	return b, err
}

type budgetCache interface {
	GetBudgets(context.Context, string) ([]domain.Budget, bool)
	PutBudgets(context.Context, string, []domain.Budget)
}

func (s *Service) ListBudgets(ctx context.Context, user string) ([]domain.Budget, error) {
	cache, ok := s.cache.(budgetCache)
	if !ok {
		return s.repo.Budgets(ctx, user)
	}
	version, supported, err := s.cacheVersion(ctx, user, "budgets")
	if err != nil {
		return nil, err
	}
	if !supported {
		return s.repo.Budgets(ctx, user)
	}
	keyParts, _ := json.Marshal([]any{user, version})
	key := "budgets:all:" + string(keyParts)
	if budgets, found := cache.GetBudgets(ctx, key); found && ctx.Err() == nil {
		log.Print("budgets cache hit")
		return budgets, nil
	}
	log.Print("budgets cache miss")
	budgets, err := s.repo.Budgets(ctx, user)
	if err != nil {
		return nil, err
	}
	current, _, err := s.cacheVersion(ctx, user, "budgets")
	if err != nil {
		return nil, err
	}
	// Cache only a snapshot whose budget version did not change during the DB read.
	if version == current && ctx.Err() == nil {
		cache.PutBudgets(ctx, key, budgets)
	}
	return budgets, nil
}
func (s *Service) ListTransactions(ctx context.Context, user string) ([]domain.Transaction, error) {
	return s.repo.Transactions(ctx, user)
}

func (s *Service) Summary(ctx context.Context, user, from, to string) (domain.Report, error) {
	fromDate, fromErr := time.Parse(domain.DateLayout, from)
	toDate, toErr := time.Parse(domain.DateLayout, to)
	if fromErr != nil || toErr != nil || fromDate.After(toDate) {
		return domain.Report{}, fmt.Errorf("%w: expected YYYY-MM-DD dates with from <= to", domain.ErrInvalid)
	}
	version, supported, err := s.cacheVersion(ctx, user, "report")
	if err != nil {
		return domain.Report{}, err
	}
	keyParts, _ := json.Marshal([]any{user, from, to, version})
	key := "report:summary:" + string(keyParts)
	if s.cache != nil && supported {
		if report, ok := s.cache.Get(ctx, key); ok && ctx.Err() == nil {
			log.Print("report cache hit")
			return report, nil
		}
		log.Print("report cache miss")
	}
	report, err := s.calculate(ctx, user, from, to)
	if err == nil && s.cache != nil && supported {
		current, _, versionErr := s.cacheVersion(ctx, user, "report")
		if versionErr != nil {
			return domain.Report{}, versionErr
		}
		if version == current && ctx.Err() == nil {
			s.cache.Put(ctx, key, report)
		}
	}
	return report, err
}

func (s *Service) calculate(ctx context.Context, user, from, to string) (domain.Report, error) {
	if repo, ok := s.repo.(interface {
		SnapshotReport(context.Context, string, string, string) (domain.Report, error)
	}); ok {
		return repo.SnapshotReport(ctx, user, from, to)
	}
	ctx, cancel := context.WithCancel(ctx)
	stopped := make(chan struct{})
	go func() {
		defer close(stopped)
		ticker := time.NewTicker(400 * time.Millisecond)
		defer ticker.Stop()
		for {
			select {
			case <-ticker.C:
				log.Print("report calculation running")
			case <-ctx.Done():
				return
			}
		}
	}()
	defer func() { cancel(); <-stopped; log.Printf("report heartbeat stopped: %v", ctx.Err()) }()
	report := domain.Report{Categories: map[string]float64{}, BudgetPercent: map[string]float64{}}
	categories, err := s.repo.Categories(ctx, user, from, to)
	if err != nil {
		return report, err
	}
	budgets, err := s.repo.Budgets(ctx, user)
	if err != nil {
		return report, err
	}
	sums := make([]int64, len(categories))
	var group sync.WaitGroup
	var firstError error
	var once sync.Once
	for i, category := range categories {
		group.Add(1)
		go func(index int, name string) {
			defer group.Done()
			sum, err := s.repo.PeriodSpent(ctx, user, name, from, to)
			if err != nil {
				once.Do(func() { firstError = err; cancel() })
				return
			}
			sums[index] = sum
		}(i, category)
	}
	group.Wait()
	if firstError != nil {
		return report, firstError
	}
	if err := ctx.Err(); err != nil {
		return report, err
	}
	var total int64
	for i, category := range categories {
		report.Categories[category] = float64(sums[i]) / 100
		total += sums[i]
	}
	for _, budget := range budgets {
		report.BudgetPercent[budget.Category] = math.Round(report.Categories[budget.Category]/budget.Limit*10000) / 100
	}
	report.Total = float64(total) / 100
	return report, nil
}
