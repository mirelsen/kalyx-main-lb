package main

import (
	"log"
	"time"

	"kalyx/internal/config"
)

func main() {
	cfg := config.Load()
	log.Printf("kalyx-worker started env=%s", cfg.Env)

	ticker := time.NewTicker(30 * time.Second)
	defer ticker.Stop()

	for range ticker.C {
		log.Printf("worker heartbeat")
	}
}
