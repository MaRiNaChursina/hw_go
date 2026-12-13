package service

import (
	"context"
	"errors"
	"fmt"
	"sort"
	"sync"
	"sync/atomic"

	"cashcraft/ledger/domain"
)

// BulkImport reports completed items only when the context is canceled.
func (s *Service) BulkImport(ctx context.Context, user string, transactions []domain.Transaction, workers int) (domain.ImportSummary, error) {
	summary := domain.ImportSummary{Errors: []domain.ImportError{}}
	if workers < 1 {
		return summary, fmt.Errorf("%w: workers must be positive", domain.ErrInvalid)
	}
	if workers > len(transactions) && len(transactions) > 0 {
		workers = len(transactions)
	}
	type job struct {
		index int
		tx    domain.Transaction
	}
	type result struct {
		index int
		err   error
	}
	jobs := make(chan job)
	results := make(chan result)
	var group sync.WaitGroup
	var accepted, rejected atomic.Int64
	collectorDone := make(chan struct{})
	go func() {
		defer close(collectorDone)
		for item := range results {
			if item.err == nil {
				accepted.Add(1)
			} else if !errors.Is(item.err, context.Canceled) && !errors.Is(item.err, context.DeadlineExceeded) {
				rejected.Add(1)
				summary.Errors = append(summary.Errors, domain.ImportError{Index: item.index, Error: item.err.Error()})
			}
		}
	}()
	for i := 0; i < workers; i++ {
		group.Add(1)
		go func() {
			defer group.Done()
			for {
				select {
				case <-ctx.Done():
					return
				case item, ok := <-jobs:
					if !ok {
						return
					}
					if ctx.Err() != nil {
						return
					}
					_, err := s.AddTransaction(ctx, user, item.tx)
					results <- result{index: item.index, err: err}
				}
			}
		}()
	}
	sendDone := make(chan struct{})
	go func() {
		defer close(sendDone)
		defer close(jobs)
		for i, tx := range transactions {
			select {
			case <-ctx.Done():
				return
			case jobs <- job{index: i, tx: tx}:
			}
		}
	}()
	<-sendDone
	group.Wait()
	close(results)
	<-collectorDone
	summary.Accepted, summary.Rejected = accepted.Load(), rejected.Load()
	sort.Slice(summary.Errors, func(i, j int) bool { return summary.Errors[i].Index < summary.Errors[j].Index })
	return summary, ctx.Err()
}
