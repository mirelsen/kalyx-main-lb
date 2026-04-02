package main

import (
	"log"
	"net/http"

	"kalyx/internal/config"
	"kalyx/internal/sessionmanager"
)

func main() {
	cfg := config.Load()
	store := sessionmanager.NewStore(cfg.RedisAddr)
	defer store.Close()

	token := cfg.SessionManagerToken
	if token == "" {
		token = cfg.InternalAPIToken
	}
	server := sessionmanager.NewHTTPServer(store, token)
	addr := ":" + cfg.SessionManagerPort
	log.Printf("kalyx-session-manager starting on %s", addr)
	if err := http.ListenAndServe(addr, server.Handler()); err != nil {
		log.Fatalf("session-manager failed: %v", err)
	}
}
