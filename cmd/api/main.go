package main

import (
	"context"
	"log"
	"net/http"
	"os"
	"time"

	"kalyx/internal/api"
	"kalyx/internal/config"
	"kalyx/internal/storage"
)

func main() {
	if len(os.Args) > 1 && (os.Args[1] == "telegram-bootstrap" || os.Args[1] == "telegram-rebind" || os.Args[1] == "telegram-recover") {
		if err := runTelegramCLI(os.Args[1]); err != nil {
			log.Fatal(err)
		}
		return
	}
	cfg := config.Load()
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	db, err := storage.OpenPostgres(ctx, cfg.DatabaseURL)
	if err != nil {
		log.Fatalf("failed to connect postgres: %v", err)
	}
	defer db.Close()

	if err := storage.RunMigrations(context.Background(), db, "db/migrations"); err != nil {
		log.Fatalf("failed to run migrations: %v", err)
	}

	repo := storage.NewRepository(db)
	if err := repo.EnsureAdmin(context.Background(), cfg.AdminUser, cfg.AdminPass); err != nil {
		log.Fatalf("failed to ensure admin user: %v", err)
	}
	srv := api.NewServer(cfg, repo)
	if err := srv.EnsureMainDeliveryNode(context.Background()); err != nil {
		log.Printf("warning: failed to ensure main delivery node: %v", err)
	}

	addr := ":" + cfg.Port
	log.Printf("kalyx-api starting on %s", addr)
	if err := http.ListenAndServe(addr, srv.Handler()); err != nil {
		log.Fatalf("api server failed: %v", err)
	}
}
