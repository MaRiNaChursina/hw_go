package domain

import (
	"context"
	"errors"
	"math"
	"strings"
	"time"
)

var (
	ErrBudget  = errors.New("budget exceeded")
	ErrInvalid = errors.New("invalid input")
)

const DateLayout = "2006-01-02"

type Validatable interface{ Validate() error }

func CheckValid(value Validatable) error { return value.Validate() }

type Transaction struct {
	ID          int64   `json:"id"`
	Amount      float64 `json:"amount"`
	Category    string  `json:"category"`
	Description string  `json:"description"`
	Date        string  `json:"date"`
}

type Budget struct {
	Category string  `json:"category"`
	Limit    float64 `json:"limit"`
}

func validMoney(value float64) bool {
	return value >= 0.01 && value <= 999999999999.99 &&
		math.Abs(value-math.Round(value*100)/100) < 0.000001
}

func Cents(value float64) int64 { return int64(math.Round(value * 100)) }

func (tx Transaction) Validate() error {
	if !validMoney(tx.Amount) {
		return errors.New("amount must be positive with at most two decimal places")
	}
	if strings.TrimSpace(tx.Category) == "" {
		return errors.New("category is required")
	}
	if _, err := time.Parse(DateLayout, tx.Date); err != nil {
		return errors.New("date must be YYYY-MM-DD")
	}
	return nil
}

func (b Budget) Validate() error {
	if !validMoney(b.Limit) {
		return errors.New("limit must be positive with at most two decimal places")
	}
	if strings.TrimSpace(b.Category) == "" {
		return errors.New("category is required")
	}
	return nil
}

type Report struct {
	Categories    map[string]float64 `json:"categories"`
	BudgetPercent map[string]float64 `json:"budget_percent"`
	Total         float64            `json:"total"`
}

type ImportError struct {
	Index int    `json:"index"`
	Error string `json:"error"`
}

type ImportSummary struct {
	Accepted int64         `json:"accepted"`
	Rejected int64         `json:"rejected"`
	Errors   []ImportError `json:"errors"`
}

// Writes holds a category lock for the whole budget check and insert.
type Writes interface {
	Budget(context.Context, string, string) (Budget, bool, error)
	Upsert(context.Context, string, Budget) error
	Spent(context.Context, string, string) (int64, error)
	Insert(context.Context, string, Transaction) (Transaction, error)
}

type Repository interface {
	WithCategory(context.Context, string, string, func(Writes) error) error
	Transactions(context.Context, string) ([]Transaction, error)
	Budgets(context.Context, string) ([]Budget, error)
	Categories(context.Context, string, string, string) ([]string, error)
	PeriodSpent(context.Context, string, string, string, string) (int64, error)
}

type API interface {
	AddTransaction(context.Context, string, Transaction) (Transaction, error)
	BulkImport(context.Context, string, []Transaction, int) (ImportSummary, error)
	ListTransactions(context.Context, string) ([]Transaction, error)
	SetBudget(context.Context, string, Budget) (Budget, error)
	ListBudgets(context.Context, string) ([]Budget, error)
	Summary(context.Context, string, string, string) (Report, error)
}

type Cache interface {
	Get(context.Context, string) (Report, bool)
	Put(context.Context, string, Report)
}
