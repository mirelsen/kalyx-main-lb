package main

import (
	"log"
	"time"

	"kalyx/internal/config"
)

func main() {
	cfg := config.Load()
	log.Printf("kalyx-main-agent started env=%s", cfg.Env)

	ticker := time.NewTicker(15 * time.Second)
	defer ticker.Stop()

	for range ticker.C {
		log.Printf("main-agent heartbeat")
	}
}
