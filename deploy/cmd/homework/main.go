package main

import (
	"cashcraft/deploy/storage"
	"cashcraft/gateway/api"
	"cashcraft/gateway/auth"
	"cashcraft/gateway/grpcclient"
	pb "cashcraft/gateway/ledger/v1"
	"context"
	"errors"
	"fmt"
	"github.com/pressly/goose/v3"
	"google.golang.org/grpc"
	"google.golang.org/grpc/credentials/insecure"
	"log"
	"net/http"
	"os"
	"os/signal"
	"syscall"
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
	address := storage.Env("LEDGER_ADDR", "localhost:50051")
	secret := os.Getenv("JWT_SECRET")
	if len(secret) < 32 {
		log.Fatal("JWT_SECRET must contain at least 32 characters")
	}
	authDB, err := storage.Open(ctx)
	if err != nil {
		log.Fatal(err)
	}
	defer authDB.Close()
	conn, err := grpc.NewClient(address, grpc.WithTransportCredentials(insecure.NewCredentials()))
	if err != nil {
		log.Fatal(err)
	}
	defer conn.Close()
	ledger := grpcclient.Client{Remote: pb.NewLedgerServiceClient(conn)}
	timeout, err := time.ParseDuration(storage.Env("REQUEST_TIMEOUT", "2s"))
	if err != nil || timeout <= 0 {
		log.Fatal("invalid REQUEST_TIMEOUT")
	}
	port := storage.Env("GATEWAY_PORT", "8080")
	server := http.Server{Addr: fmt.Sprintf(":%s", port), Handler: api.NewWithAuth(ledger, timeout, auth.Store{DB: authDB, Secret: []byte(secret)}), ReadHeaderTimeout: 5 * time.Second}
	runCtx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	go func() {
		<-runCtx.Done()
		shutdownCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		if err := server.Shutdown(shutdownCtx); err != nil {
			log.Printf("shutdown: %v", err)
		}
	}()
	log.Printf("Gateway listening on :%s, Ledger at %s", port, address)
	if err := server.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
		log.Fatal(err)
	}
}
