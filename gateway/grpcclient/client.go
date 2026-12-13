package grpcclient

import (
	"context"
	"encoding/json"
	"errors"

	pb "cashcraft/gateway/ledger/v1"
	"cashcraft/ledger/domain"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/metadata"
	"google.golang.org/grpc/status"
)

type Client struct{ Remote pb.LedgerServiceClient }

func mapError(err error) error {
	if err == nil {
		return nil
	}
	switch status.Code(err) {
	case codes.InvalidArgument:
		return errors.Join(domain.ErrInvalid, errors.New(status.Convert(err).Message()))
	case codes.FailedPrecondition, codes.Aborted:
		return domain.ErrBudget
	case codes.DeadlineExceeded:
		return context.DeadlineExceeded
	case codes.Canceled:
		return context.Canceled
	default:
		return err
	}
}
func transaction(t domain.Transaction) *pb.Transaction {
	return &pb.Transaction{Id: t.ID, Amount: t.Amount, Category: t.Category, Description: t.Description, Date: t.Date}
}
func toDomain(t *pb.Transaction) domain.Transaction {
	return domain.Transaction{ID: t.Id, Amount: t.Amount, Category: t.Category, Description: t.Description, Date: t.Date}
}
func (c Client) AddTransaction(ctx context.Context, user string, t domain.Transaction) (domain.Transaction, error) {
	out, err := c.Remote.AddTransaction(ctx, &pb.CreateTransactionRequest{User: user, Transaction: transaction(t)})
	if err != nil {
		return domain.Transaction{}, mapError(err)
	}
	return toDomain(out), nil
}
func (c Client) ListTransactions(ctx context.Context, user string) ([]domain.Transaction, error) {
	out, err := c.Remote.ListTransactions(ctx, &pb.ListTransactionsRequest{User: user})
	if err != nil {
		return nil, mapError(err)
	}
	rows := make([]domain.Transaction, 0, len(out.Transactions))
	for _, row := range out.Transactions {
		rows = append(rows, toDomain(row))
	}
	return rows, nil
}
func (c Client) SetBudget(ctx context.Context, user string, b domain.Budget) (domain.Budget, error) {
	out, err := c.Remote.SetBudget(ctx, &pb.CreateBudgetRequest{User: user, Budget: &pb.Budget{Category: b.Category, Limit: b.Limit}})
	if err != nil {
		return domain.Budget{}, mapError(err)
	}
	return domain.Budget{Category: out.Category, Limit: out.Limit}, nil
}
func (c Client) ListBudgets(ctx context.Context, user string) ([]domain.Budget, error) {
	out, err := c.Remote.ListBudgets(ctx, &pb.ListBudgetsRequest{User: user})
	if err != nil {
		return nil, mapError(err)
	}
	rows := make([]domain.Budget, 0, len(out.Budgets))
	for _, row := range out.Budgets {
		rows = append(rows, domain.Budget{Category: row.Category, Limit: row.Limit})
	}
	return rows, nil
}
func (c Client) Summary(ctx context.Context, user, from, to string) (domain.Report, error) {
	out, err := c.Remote.GetReportSummary(ctx, &pb.ReportSummaryRequest{User: user, From: from, To: to})
	if err != nil {
		return domain.Report{}, mapError(err)
	}
	return domain.Report{Categories: out.Categories, BudgetPercent: out.BudgetPercent, Total: out.Total}, nil
}
func (c Client) BulkImport(ctx context.Context, user string, items []domain.Transaction, workers int) (domain.ImportSummary, error) {
	req := &pb.BulkImportRequest{User: user, Workers: int32(workers)}
	for _, item := range items {
		req.Transactions = append(req.Transactions, transaction(item))
	}
	var trailers metadata.MD
	out, err := c.Remote.BulkImport(ctx, req, grpc.Trailer(&trailers))
	if err != nil {
		partial := domain.ImportSummary{Errors: []domain.ImportError{}}
		if values := trailers.Get("import-summary"); len(values) > 0 {
			_ = json.Unmarshal([]byte(values[0]), &partial)
		}
		return partial, mapError(err)
	}
	summary := domain.ImportSummary{Accepted: out.Accepted, Rejected: out.Rejected, Errors: []domain.ImportError{}}
	for _, item := range out.Errors {
		summary.Errors = append(summary.Errors, domain.ImportError{Index: int(item.Index), Error: item.Error})
	}
	return summary, nil
}
