package main

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log"
	"os"

	"cashcraft/ledger/domain"
	"cashcraft/ledger/memory"
	"cashcraft/ledger/service"
)

func loadBudgets(r io.Reader, s *service.Service) error {
	var budgets []domain.Budget
	decoder := json.NewDecoder(r)
	if err := decoder.Decode(&budgets); err != nil {
		return fmt.Errorf("read budgets JSON: %w", err)
	}
	if budgets == nil {
		return fmt.Errorf("expected budget JSON array")
	}
	if err := decoder.Decode(new(any)); err != io.EOF {
		return fmt.Errorf("expected a single budget JSON array")
	}
	for _, b := range budgets {
		if err := b.Validate(); err != nil {
			return fmt.Errorf("invalid budget: %w", err)
		}
	}
	for _, b := range budgets {
		if _, err := s.SetBudget(context.Background(), "demo", b); err != nil {
			return err
		}
	}
	return nil
}
func main() {
	fmt.Println("Ledger service started")
	ctx := context.Background()
	s := service.New(memory.New(), nil)
	file, err := os.Open("budgets.json")
	if err != nil {
		log.Fatal(err)
	}
	defer file.Close()
	if err := loadBudgets(bufio.NewReader(file), s); err != nil {
		log.Fatal(err)
	}
	for _, v := range []domain.Validatable{
		domain.Budget{Category: "food", Limit: 5000},
		domain.Transaction{Amount: 450, Category: "food", Date: "2026-11-14"},
	} {
		fmt.Printf("%T validation: %v\n", v, domain.CheckValid(v))
	}
	for _, tx := range []domain.Transaction{
		{Amount: 450, Category: "food", Date: "2026-11-14", Description: "Lunch"},
		{Amount: 120, Category: "transport", Date: "2026-11-14", Description: "Bus"},
		{Amount: 5000, Category: "food", Date: "2026-11-14", Description: "Over budget"},
	} {
		if _, err := s.AddTransaction(ctx, "demo", tx); err != nil {
			fmt.Printf("Rejected: %v\n", err)
		}
	}
	rows, err := s.ListTransactions(ctx, "demo")
	if err != nil {
		log.Fatal(err)
	}
	fmt.Printf("Saved: %+v\n", rows)
}
