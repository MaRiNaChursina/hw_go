package domain

import "testing"

func TestValidation(t *testing.T) {
	for _, tc := range []struct {
		name  string
		input Validatable
		ok    bool
	}{
		{"transaction_valid", Transaction{Amount: 1.23, Category: "food", Date: "2026-11-14"}, true},
		{"transaction_zero", Transaction{Category: "food", Date: "2026-11-14"}, false},
		{"transaction_negative", Transaction{Amount: -1, Category: "food", Date: "2026-11-14"}, false},
		{"transaction_blank_category", Transaction{Amount: 1, Category: " ", Date: "2026-11-14"}, false},
		{"transaction_invalid_date", Transaction{Amount: 1, Category: "food", Date: "2026-02-30"}, false},
		{"transaction_fractional_cent", Transaction{Amount: 1.005, Category: "food", Date: "2026-11-14"}, false},
		{"budget_valid", Budget{"food", 5000}, true},
		{"budget_zero", Budget{"food", 0}, false},
		{"budget_negative", Budget{"food", -1}, false},
		{"budget_blank_category", Budget{"", 1}, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			if err := CheckValid(tc.input); (err == nil) != tc.ok {
				t.Fatalf("Validate() = %v, want success %v", err, tc.ok)
			}
		})
	}
}
