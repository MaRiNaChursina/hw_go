package api

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"cashcraft/ledger/domain"
	"cashcraft/ledger/memory"
	"cashcraft/ledger/service"
)

func request(t *testing.T, h http.Handler, method, path, body string, want int) *httptest.ResponseRecorder {
	t.Helper()
	r := httptest.NewRecorder()
	h.ServeHTTP(r, httptest.NewRequest(method, path, strings.NewReader(body)))
	if r.Code != want {
		t.Fatalf("%s %s: %d, want %d, %s", method, path, r.Code, want, r.Body)
	}
	return r
}
func TestAPI(t *testing.T) {
	h := New(service.New(memory.New(), nil), time.Second)
	for _, tc := range []struct {
		name, method, path, body, contains string
		status                             int
	}{
		{"ping", "GET", "/ping", "", "pong", 200},
		{"empty", "GET", "/api/transactions", "", "[]", 200},
		{"bad_budget", "POST", "/api/budgets", `{"category":"food","limit":0}`, `"error"`, 400},
		{"set_budget", "POST", "/api/budgets", `{"category":"food","limit":5000}`, `"limit":5000`, 201},
		{"list_budgets", "GET", "/api/budgets", "", `"category":"food"`, 200},
		{"ok", "POST", "/api/transactions", `{"amount":450,"category":"food","date":"2026-11-14"}`, `"id":1`, 201},
		{"exceeded", "POST", "/api/transactions", `{"amount":5000,"category":"food","date":"2026-11-14"}`, `"error":"budget exceeded"`, 409},
		{"bad_json", "POST", "/api/transactions", "{", `"error":"invalid JSON body"`, 400},
		{"list", "GET", "/api/transactions", "", `"amount":450`, 200},
		{"invalid_dates", "GET", "/api/reports/summary?from=invalid", "", `"error"`, 400},
		{"report", "GET", "/api/reports/summary?from=2026-11-14&to=2026-11-14", "", `"total":450`, 200},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r := request(t, h, tc.method, tc.path, tc.body, tc.status)
			if !strings.Contains(r.Body.String(), tc.contains) {
				t.Fatalf("response %s lacks %s", r.Body, tc.contains)
			}
			if tc.name != "ping" {
				if r.Header().Get("Content-Type") != "application/json; charset=utf-8" || !json.Valid(r.Body.Bytes()) {
					t.Fatal("invalid JSON response")
				}
			}
		})
	}
}

type slowSummary struct{ domain.API }

func (s slowSummary) Summary(ctx context.Context, _, _, _ string) (domain.Report, error) {
	<-ctx.Done()
	return domain.Report{}, ctx.Err()
}
func TestTimeout(t *testing.T) {
	h := New(slowSummary{}, time.Millisecond)
	request(t, h, "GET", "/api/reports/summary?from=2026-11-14&to=2026-11-14", "", 504)
}

func TestBulk(t *testing.T) {
	h := New(service.New(memory.New(), nil), time.Second)
	request(t, h, "POST", "/api/budgets", `{"category":"food","limit":2}`, 201)
	r := request(t, h, "POST", "/api/transactions/bulk?workers=3", `[{"amount":1,"category":"food","date":"2026-11-14"},{"amount":1,"category":"food","date":"2026-11-14"},{"amount":1,"category":"food","date":"2026-11-14"},{"amount":0,"category":"food","date":"2026-11-14"}]`, 200)
	var result domain.ImportSummary
	if err := json.Unmarshal(r.Body.Bytes(), &result); err != nil || result.Accepted != 2 || result.Rejected != 2 || len(result.Errors) != 2 {
		t.Fatalf("%+v %v", result, err)
	}
	request(t, h, "POST", "/api/transactions/bulk?workers=0", `[]`, 400)
	request(t, h, "POST", "/api/transactions/bulk", `{}`, 400)
}

type slowBulk struct{ domain.API }

func (s slowBulk) BulkImport(ctx context.Context, _ string, _ []domain.Transaction, _ int) (domain.ImportSummary, error) {
	<-ctx.Done()
	return domain.ImportSummary{Accepted: 1, Errors: []domain.ImportError{}}, ctx.Err()
}
func TestBulkTimeout(t *testing.T) {
	r := request(t, New(slowBulk{}, time.Millisecond), "POST", "/api/transactions/bulk", `[]`, 504)
	if !strings.Contains(r.Body.String(), `"accepted":1`) {
		t.Fatal(r.Body.String())
	}
}
