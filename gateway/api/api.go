package api

import (
	"context"
	"encoding/csv"
	"encoding/json"
	"errors"
	"io"
	"log"
	"net/http"
	"strconv"
	"strings"
	"time"

	autherrors "cashcraft/gateway/auth"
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
	return NewWithAuth(ledger, timeout, nil)
}

type Auth interface {
	Register(context.Context, string, string) error
	Login(context.Context, string, string) (string, error)
	Verify(string) (string, error)
}

func NewWithAuth(ledger domain.API, timeout time.Duration, auth Auth) http.Handler {
	mux := http.NewServeMux()
	if auth != nil {
		for _, action := range []string{"register", "login"} {
			action := action
			mux.HandleFunc("POST /api/auth/"+action, func(w http.ResponseWriter, r *http.Request) {
				var body struct {
					Username string `json:"username"`
					Password string `json:"password"`
				}
				if !decode(w, r, &body) {
					return
				}
				if action == "register" {
					if err := auth.Register(r.Context(), body.Username, body.Password); err != nil {
						if errors.Is(err, autherrors.ErrCredentials) || errors.Is(err, autherrors.ErrExists) {
							fail(w, 400, err.Error())
						} else {
							log.Printf("register failed: %v", err)
							fail(w, 500, "internal server error")
						}
						return
					}
					write(w, 201, map[string]string{"status": "registered"})
					return
				}
				token, err := auth.Login(r.Context(), body.Username, body.Password)
				if err != nil {
					if errors.Is(err, autherrors.ErrCredentials) {
						fail(w, 401, "invalid credentials")
					} else {
						log.Printf("login failed: %v", err)
						fail(w, 500, "internal server error")
					}
					return
				}
				write(w, 200, map[string]string{"token": token})
			})
		}
	}
	mux.HandleFunc("GET /ping", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/plain; charset=utf-8")
		io.WriteString(w, "pong")
	})
	mux.HandleFunc("GET /ready", func(w http.ResponseWriter, r *http.Request) {
		if _, err := ledger.ListBudgets(r.Context(), "demo"); err != nil {
				log.Printf("readiness: Ledger ListBudgets failed: %v", err)
			fail(w, http.StatusServiceUnavailable, "ledger unavailable")
			return
		}
		write(w, http.StatusOK, map[string]string{"status": "ready"})
	})
	mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) { fail(w, 404, "route not found") })
	route := func(pattern string, handle func(http.ResponseWriter, *http.Request, string)) {
		mux.HandleFunc(pattern, func(w http.ResponseWriter, r *http.Request) {
			user := "demo"
			if auth != nil {
				value := strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer ")
				if value == r.Header.Get("Authorization") || value == "" {
					fail(w, 401, "authorization required")
					return
				}
				var err error
				user, err = auth.Verify(value)
				if err != nil {
					fail(w, 401, "invalid token")
					return
				}
			}
			handle(w, r, user)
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
	route("POST /api/transactions/bulk", func(w http.ResponseWriter, r *http.Request, u string) {
		workers := 4
		if raw := r.URL.Query().Get("workers"); raw != "" {
			var err error
			workers, err = strconv.Atoi(raw)
			if err != nil || workers < 1 || workers > 64 {
				fail(w, 400, "workers must be between 1 and 64")
				return
			}
		}
		var body []CreateTransactionRequest
		if !decode(w, r, &body) {
			return
		}
		if body == nil {
			fail(w, 400, "expected a JSON array")
			return
		}
		txs := make([]domain.Transaction, len(body))
		for i, item := range body {
			txs[i] = domain.Transaction{Amount: item.Amount, Category: item.Category, Description: item.Description, Date: item.Date}
		}
		summary, err := ledger.BulkImport(r.Context(), u, txs, workers)
		if errors.Is(err, context.DeadlineExceeded) || errors.Is(err, context.Canceled) {
			write(w, 504, struct {
				Error string `json:"error"`
				domain.ImportSummary
			}{"request timed out", summary})
			return
		}
		respond(w, 200, summary, err)
	})
	route("GET /api/transactions", func(w http.ResponseWriter, r *http.Request, u string) {
		rows, err := ledger.ListTransactions(r.Context(), u)
		out := make([]TransactionResponse, 0, len(rows))
		for _, row := range rows {
			out = append(out, TransactionResponse(row))
		}
		respond(w, 200, out, err)
	})
	route("GET /api/transactions/export.csv", func(w http.ResponseWriter, r *http.Request, u string) {
		rows, err := ledger.ListTransactions(r.Context(), u)
		if err != nil {
			respond(w, 200, nil, err)
			return
		}
		w.Header().Set("Content-Type", "text/csv; charset=utf-8")
		w.Header().Set("Content-Disposition", `attachment; filename="transactions.csv"`)
		writer := csv.NewWriter(w)
		_ = writer.Write([]string{"id", "amount", "category", "description", "date"})
		for _, row := range rows {
			_ = writer.Write([]string{strconv.FormatInt(row.ID, 10), strconv.FormatFloat(row.Amount, 'f', 2, 64), row.Category, row.Description, row.Date})
		}
		writer.Flush()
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
