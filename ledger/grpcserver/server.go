package grpcserver

import (
	"context"
	"encoding/json"
	"errors"

	"cashcraft/ledger/domain"
	pb "cashcraft/ledger/ledger/v1"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/metadata"
	"google.golang.org/grpc/status"
)

type Server struct {
	pb.UnimplementedLedgerServiceServer
	Service domain.API
}

func mapError(err error) error {
	switch {
	case err == nil:
		return nil
	case errors.Is(err, domain.ErrInvalid):
		return status.Error(codes.InvalidArgument, err.Error())
	case errors.Is(err, domain.ErrBudget):
		return status.Error(codes.FailedPrecondition, "budget exceeded")
	case errors.Is(err, context.DeadlineExceeded):
		return status.Error(codes.DeadlineExceeded, err.Error())
	case errors.Is(err, context.Canceled):
		return status.Error(codes.Canceled, err.Error())
	default:
		return status.Error(codes.Internal, "internal server error")
	}
}

func transaction(t domain.Transaction) *pb.Transaction {
	return &pb.Transaction{Id: t.ID, Amount: t.Amount, Category: t.Category, Description: t.Description, Date: t.Date}
}
func toDomain(t *pb.Transaction) domain.Transaction {
	if t == nil {
		return domain.Transaction{}
	}
	return domain.Transaction{ID: t.Id, Amount: t.Amount, Category: t.Category, Description: t.Description, Date: t.Date}
}
func (s *Server) AddTransaction(ctx context.Context, r *pb.CreateTransactionRequest) (*pb.Transaction, error) {
	t, err := s.Service.AddTransaction(ctx, r.User, toDomain(r.Transaction))
	if err != nil {
		return nil, mapError(err)
	}
	return transaction(t), nil
}
func (s *Server) ListTransactions(ctx context.Context, r *pb.ListTransactionsRequest) (*pb.ListTransactionsResponse, error) {
	rows, err := s.Service.ListTransactions(ctx, r.User)
	if err != nil {
		return nil, mapError(err)
	}
	out := &pb.ListTransactionsResponse{}
	for _, row := range rows {
		out.Transactions = append(out.Transactions, transaction(row))
	}
	return out, nil
}
func (s *Server) SetBudget(ctx context.Context, r *pb.CreateBudgetRequest) (*pb.Budget, error) {
	if r.Budget == nil {
		return nil, status.Error(codes.InvalidArgument, "budget is required")
	}
	b, err := s.Service.SetBudget(ctx, r.User, domain.Budget{Category: r.Budget.Category, Limit: r.Budget.Limit})
	if err != nil {
		return nil, mapError(err)
	}
	return &pb.Budget{Category: b.Category, Limit: b.Limit}, nil
}
func (s *Server) ListBudgets(ctx context.Context, r *pb.ListBudgetsRequest) (*pb.ListBudgetsResponse, error) {
	rows, err := s.Service.ListBudgets(ctx, r.User)
	if err != nil {
		return nil, mapError(err)
	}
	out := &pb.ListBudgetsResponse{}
	for _, row := range rows {
		out.Budgets = append(out.Budgets, &pb.Budget{Category: row.Category, Limit: row.Limit})
	}
	return out, nil
}
func (s *Server) GetReportSummary(ctx context.Context, r *pb.ReportSummaryRequest) (*pb.ReportSummaryResponse, error) {
	report, err := s.Service.Summary(ctx, r.User, r.From, r.To)
	if err != nil {
		return nil, mapError(err)
	}
	return &pb.ReportSummaryResponse{Categories: report.Categories, BudgetPercent: report.BudgetPercent, Total: report.Total}, nil
}
func (s *Server) BulkImport(ctx context.Context, r *pb.BulkImportRequest) (*pb.BulkImportResponse, error) {
	items := make([]domain.Transaction, len(r.Transactions))
	for i, item := range r.Transactions {
		items[i] = toDomain(item)
	}
	summary, err := s.Service.BulkImport(ctx, r.User, items, int(r.Workers))
	if err != nil {
		if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
			if encoded, marshalErr := json.Marshal(summary); marshalErr == nil {
				_ = grpc.SetTrailer(ctx, metadata.Pairs("import-summary", string(encoded)))
			}
		}
		return nil, mapError(err)
	}
	out := &pb.BulkImportResponse{Accepted: summary.Accepted, Rejected: summary.Rejected}
	for _, item := range summary.Errors {
		out.Errors = append(out.Errors, &pb.ImportError{Index: int32(item.Index), Error: item.Error})
	}
	return out, nil
}
