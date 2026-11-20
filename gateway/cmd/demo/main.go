package main

import (
	"cashcraft/gateway/api"
	"cashcraft/ledger/memory"
	"cashcraft/ledger/service"
	"log"
	"net/http"
	"os"
	"time"
)

func main() {
	timeout := 2 * time.Second
	if raw := os.Getenv("REQUEST_TIMEOUT"); raw != "" {
		parsed, err := time.ParseDuration(raw)
		if err != nil || parsed <= 0 {
			log.Fatal("invalid REQUEST_TIMEOUT")
		}
		timeout = parsed
	}
	server := http.Server{Addr: ":8080", Handler: api.New(service.New(memory.New(), nil), timeout), ReadHeaderTimeout: 5 * time.Second}
	log.Fatal(server.ListenAndServe())
}
