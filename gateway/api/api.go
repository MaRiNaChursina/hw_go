package api

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"log"
	"net/http"
	"time"

	"cashcraft/ledger/domain"
)

type CreateTransactionRequest struct {
	Amount      float64 `json:"amount"`
	Category    string  `json:"category"`
	Description string  `json:"description"`
	Date        string  `json:"date"`
}
type TransactionResponse domain.Transaction
type CreateBudgetRequest struct {
	Category string  `json:"category"`
	Limit    float64 `json:"limit"`
}
type BudgetResponse domain.Budget

func New(ledger domain.API, timeout time.Duration) http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /ping", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/plain; charset=utf-8")
		io.WriteString(w, "pong")
	})
	mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) { fail(w, 404, "route not found") })
	route := func(pattern string, handle func(http.ResponseWriter, *http.Request, string)) {
		mux.HandleFunc(pattern, func(w http.ResponseWriter, r *http.Request) {
			handle(w, r, "demo")
		})
	}
	route("POST /api/transactions", func(w http.ResponseWriter, r *http.Request, u string) {
		var body CreateTransactionRequest
		if !decode(w, r, &body) {
			return
		}
		tx := domain.Transaction{Amount: body.Amount, Category: body.Category, Description: body.Description, Date: body.Date}
		if err := tx.Validate(); err != nil {
			fail(w, 400, err.Error())
			return
		}
		created, err := ledger.AddTransaction(r.Context(), u, tx)
		respond(w, 201, TransactionResponse(created), err)
	})
	route("GET /api/transactions", func(w http.ResponseWriter, r *http.Request, u string) {
		rows, err := ledger.ListTransactions(r.Context(), u)
		out := make([]TransactionResponse, 0, len(rows))
		for _, row := range rows {
			out = append(out, TransactionResponse(row))
		}
		respond(w, 200, out, err)
	})
	route("POST /api/budgets", func(w http.ResponseWriter, r *http.Request, u string) {
		var body CreateBudgetRequest
		if !decode(w, r, &body) {
			return
		}
		budget := domain.Budget(body)
		if err := budget.Validate(); err != nil {
			fail(w, 400, err.Error())
			return
		}
		created, err := ledger.SetBudget(r.Context(), u, budget)
		respond(w, 201, BudgetResponse(created), err)
	})
	route("GET /api/budgets", func(w http.ResponseWriter, r *http.Request, u string) {
		rows, err := ledger.ListBudgets(r.Context(), u)
		out := make([]BudgetResponse, 0, len(rows))
		for _, row := range rows {
			out = append(out, BudgetResponse(row))
		}
		respond(w, 200, out, err)
	})
	route("GET /api/reports/summary", func(w http.ResponseWriter, r *http.Request, u string) {
		query := r.URL.Query()
		report, err := ledger.Summary(r.Context(), u, query.Get("from"), query.Get("to"))
		respond(w, 200, report, err)
	})
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		start := time.Now()
		defer func() { log.Printf("%s %s %s", r.Method, r.URL.Path, time.Since(start)) }()
		ctx, cancel := context.WithTimeout(r.Context(), timeout)
		defer cancel()
		mux.ServeHTTP(w, r.WithContext(ctx))
	})
}

func decode(w http.ResponseWriter, r *http.Request, target any) bool {
	decoder := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<20))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(target); err != nil {
		fail(w, 400, "invalid JSON body")
		return false
	}
	if err := decoder.Decode(new(any)); !errors.Is(err, io.EOF) {
		fail(w, 400, "expected one JSON object")
		return false
	}
	return true
}
func write(w http.ResponseWriter, status int, value any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	if err := json.NewEncoder(w).Encode(value); err != nil {
		log.Printf("encode response: %v", err)
	}
}
func fail(w http.ResponseWriter, status int, message string) {
	write(w, status, map[string]string{"error": message})
}
func respond(w http.ResponseWriter, status int, value any, err error) {
	switch {
	case err == nil:
		write(w, status, value)
	case errors.Is(err, domain.ErrInvalid):
		fail(w, 400, err.Error())
	case errors.Is(err, domain.ErrBudget):
		fail(w, 409, "budget exceeded")

	case errors.Is(err, context.DeadlineExceeded), errors.Is(err, context.Canceled):
		fail(w, 504, "request timed out")
	default:
		log.Printf("request failed: %v", err)
		fail(w, 500, "internal server error")
	}
}
