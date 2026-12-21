package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"log"
	"net/http"
	"os"
	"os/signal"
	"strings"
	"syscall"
	"time"

	"github.com/resonaaaaa/AgentScope/runtime/application"
	"github.com/resonaaaaa/AgentScope/runtime/infrastructure/mysql"
	httpapi "github.com/resonaaaaa/AgentScope/runtime/transport/http"
)

func main() {
	addr := flag.String("listen", "127.0.0.1:8080", "HTTP listen address")
	migrate := flag.Bool("migrate", false, "apply Runtime migrations and exit")
	flag.Parse()
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	if err := run(ctx, *addr, *migrate); err != nil {
		log.Fatal(err)
	}
}

func run(ctx context.Context, addr string, migrate bool) error {
	dsn := os.Getenv("AGENTSCOPE_RUNTIME_DSN")
	if dsn == "" {
		return errors.New("AGENTSCOPE_RUNTIME_DSN required")
	}
	if migrate {
		if mysql.MigrateUp(ctx, dsn) != nil {
			return errors.New("runtime migration failed")
		}
		return nil
	}
	var tokens map[string]string
	if json.Unmarshal([]byte(os.Getenv("AGENTSCOPE_RUNTIME_TOKENS")), &tokens) != nil || len(tokens) == 0 {
		return errors.New("AGENTSCOPE_RUNTIME_TOKENS requires a JSON token-to-owner map")
	}
	for key, owner := range tokens {
		if key == "" || strings.ContainsAny(key, " \r\n\t") || owner == "" || len(owner) > 64 || strings.TrimSpace(owner) != owner {
			return errors.New("invalid runtime identity")
		}
	}
	var workers map[string]string
	if raw := os.Getenv("AGENTSCOPE_WORKER_TOKENS"); raw != "" {
		if json.Unmarshal([]byte(raw), &workers) != nil || len(workers) == 0 {
			return errors.New("invalid worker token map")
		}
		for token, id := range workers {
			if tokens[token] != "" || token == "" || strings.ContainsAny(token, " \r\n\t") || id == "" || len(id) > 64 || strings.TrimSpace(id) != id {
				return errors.New("invalid or overlapping worker credentials")
			}
		}
	}
	db, err := mysql.Open(ctx, dsn)
	if err != nil {
		return errors.New("runtime database unavailable")
	}
	defer db.Close()
	scheduler := application.NewScheduler(db)
	scans, cancelScans := context.WithCancel(ctx)
	stopped := make(chan struct{})
	go func() { defer close(stopped); scheduler.Run(scans) }()
	defer func() { cancelScans(); <-stopped }()
	handler := httpapi.WithWorkers(httpapi.New(application.New(db), tokens), scheduler, workers)
	srv := &http.Server{Addr: addr, Handler: handler, ReadHeaderTimeout: 5 * time.Second, ReadTimeout: 15 * time.Second, WriteTimeout: 30 * time.Second, IdleTimeout: time.Minute}
	done := make(chan error, 1)
	go func() { done <- srv.ListenAndServe() }()
	select {
	case err := <-done:
		return err
	case <-ctx.Done():
		shutdown, cancel := context.WithTimeout(context.Background(), 15*time.Second)
		defer cancel()
		if err := srv.Shutdown(shutdown); err != nil {
			srv.Close()
			return err
		}
		return nil
	}
}
