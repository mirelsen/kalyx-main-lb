package main

import (
	"context"
	"errors"
	"fmt"
	"os"
	"strings"
	"time"

	"kalyx/internal/api"
	"kalyx/internal/config"
	"kalyx/internal/storage"

	"github.com/redis/go-redis/v9"
)

func runTelegramCLI(command string) error {
	// KALYX_SHELL_CONFIRM only stops an accidental command. It is not an authentication factor.
	if strings.TrimSpace(os.Getenv("KALYX_SHELL_CONFIRM")) != "1" {
		return errors.New("shell confirmation missing")
	}
	if len(os.Args) < 3 || strings.TrimSpace(os.Args[2]) == "" {
		return errors.New("admin username required")
	}
	cfg := config.Load()
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	db, err := storage.OpenPostgres(ctx, cfg.DatabaseURL)
	if err != nil {
		return err
	}
	defer db.Close()
	repo := storage.NewRepository(db)
	rdb := redis.NewClient(&redis.Options{Addr: cfg.RedisAddr})
	defer rdb.Close()
	if command == "telegram-recover" {
		if err := api.RecoverAdminTelegram(ctx, repo, strings.TrimSpace(os.Args[2])); err != nil {
			return err
		}
		fmt.Fprintln(os.Stdout, "recovered")
		return nil
	}
	code, err := api.IssueTelegramShell(ctx, command, repo, rdb, strings.TrimSpace(os.Args[2]))
	if err != nil {
		return err
	}
	fmt.Fprintln(os.Stdout, code)
	return nil
}
