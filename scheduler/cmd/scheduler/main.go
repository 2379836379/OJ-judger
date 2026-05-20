package main

import (
	"log"
	"net/http"

	"oj-judger-scheduler/internal/scheduler"
)

func main() {
	cfg := scheduler.LoadConfigFromEnv()
	handler := scheduler.NewServer(cfg)

	log.Printf("scheduler listening on %s", cfg.Addr)
	if err := http.ListenAndServe(cfg.Addr, handler); err != nil {
		log.Fatal(err)
	}
}
