package main

import (
	"cashcraft/deploy/storage"
	"cashcraft/gateway/api"
	"context"
	"github.com/pressly/goose/v3"
	"log"
	"net/http"
	"os"
	"time"
)

func main() {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	if len(os.Args) == 2 {
		db, err := storage.Open(ctx)
		if err != nil {
			log.Fatal(err)
		}
		defer db.Close()
		if err := goose.SetDialect("postgres"); err != nil {
			log.Fatal(err)
		}
		switch os.Args[1] {
		case "up":
			err = goose.UpContext(ctx, db, "migrations")
		case "down":
			err = goose.DownContext(ctx, db, "migrations")
		default:
			log.Fatal("expected up or down")
		}
		if err != nil {
			log.Fatal(err)
		}
		return
	}
	ledger, closeApp, err := storage.App(ctx)
	if err != nil {
		log.Fatal(err)
	}
	defer closeApp()
	timeout, err := time.ParseDuration(storage.Env("REQUEST_TIMEOUT", "2s"))
	if err != nil || timeout <= 0 {
		log.Fatal("invalid REQUEST_TIMEOUT")
	}
	server := http.Server{Addr: ":8080", Handler: api.New(ledger, timeout), ReadHeaderTimeout: 5 * time.Second}
	log.Print("Gateway listening on :8080")
	if err := server.ListenAndServe(); err != nil {
		log.Print(err)
	}
}
