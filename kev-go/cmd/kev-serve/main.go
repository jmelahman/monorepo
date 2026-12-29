package main

import (
	"flag"
	"log"
	"net/http"
	"time"

	kev "github.com/jmelahman/kev-go"
)

func main() {
	dir := flag.String("model", "", "checkpoint directory (required)")
	base := flag.String("base", "", "base model directory (required for adapters)")
	addr := flag.String("addr", "127.0.0.1:8085", "HTTP listen address")
	workers := flag.Int("workers", 0, "model worker threads (0 uses the default)")
	idle := flag.Duration("idle-timeout", 15*time.Minute, "unload the model after this much idle time (0 disables unloading)")
	flag.Parse()
	if *dir == "" {
		log.Fatal("-model is required")
	}
	if *idle < 0 {
		log.Fatal("-idle-timeout must not be negative")
	}

	s := newServer(*idle, func() (model, error) {
		return kev.Open(*dir, kev.Options{Base: *base, Workers: *workers})
	})
	log.Printf("listening on %s (idle timeout %s)", *addr, *idle)
	log.Fatal(http.ListenAndServe(*addr, s))
}
