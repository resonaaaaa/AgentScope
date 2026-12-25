package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"log"
	"net"
	"net/http"
	"os"
	"os/signal"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/joho/godotenv"
	"github.com/resonaaaaa/AgentScope/internal/telemetry"
	"github.com/resonaaaaa/AgentScope/runtime/application"
	"github.com/resonaaaaa/AgentScope/runtime/infrastructure/mysql"
	"github.com/resonaaaaa/AgentScope/runtime/infrastructure/prometheus"
	"github.com/resonaaaaa/AgentScope/runtime/infrastructure/recording"
	"github.com/resonaaaaa/AgentScope/runtime/ports"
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
	if err := godotenv.Load(); err != nil {
		log.Println("No .env file found")
	}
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
	operators, err := parseOperatorTokens(os.Getenv("AGENTSCOPE_OPERATOR_TOKENS"), tokens, workers)
	if err != nil {
		return err
	}
	db, err := mysql.Open(ctx, dsn)
	if err != nil {
		return errors.New("runtime database unavailable")
	}
	defer db.Close()
	defer telemetry.Configure(ctx, "agentscope-runtime")()
	telemetry.InitRuntimeCounters(ctx)
	if registration, err := db.ObserveBacklog(); err == nil {
		defer registration.Unregister()
	}
	scheduler := application.NewScheduler(db)
	scans, cancelScans := context.WithCancel(ctx)
	hub := new(application.Hub)
	dispatcher := application.Dispatcher{Store: db, Publisher: hub, Progress: application.NewDispatcherTracker()}
	var bg sync.WaitGroup
	bg.Go(func() { scheduler.Run(scans) })
	bg.Go(func() { dispatcher.Run(scans) })
	bg.Go(func() { db.RunHeartbeatCleanup(scans, application.DefaultHeartbeatRetention) })
	defer func() { cancelScans(); bg.Wait() }()
	var recReader ports.RecordingReader
	if recDSN := os.Getenv("AGENTSCOPE_RECORDING_READ_DSN"); recDSN != "" {
		r, err := recording.Open(ctx, recDSN, recording.BudgetOptions{})
		if err != nil {
			log.Printf("recording read store unavailable at startup; continuing with recording reads disabled")
		} else {
			defer r.Close()
			recReader = r
		}
	}
	previewEnabled := strings.EqualFold(os.Getenv("AGENTSCOPE_EXECUTION_PREVIEW_ENABLED"), "true")
	execSvc := application.NewExecutionService(db, recReader, application.DefaultPreviewPolicy(previewEnabled), time.Now().UTC())
	var metricsReader ports.MetricsQueryReader
	if promURL := os.Getenv("AGENTSCOPE_PROMETHEUS_URL"); promURL != "" {
		pc, err := prometheus.NewClient(promURL, telemetry.DeploymentEnv(), nil)
		if err != nil {
			return errors.New("invalid AGENTSCOPE_PROMETHEUS_URL")
		}
		metricsReader = pc
	}
	readyFn := func(check context.Context) error {
		if scans.Err() != nil {
			return scans.Err()
		}
		return db.Ping(check)
	}
	var (
		adminSvc *application.WorkerAdminService
		obsSvc   *application.ObservabilityService
	)
	if len(operators) > 0 {
		adminSvc = application.NewWorkerAdmin(db, application.DefaultHeartbeatRetention, time.Now().UTC())
		obsSvc = application.NewObservabilityService(db, metricsReader, &dispatcher, readyFn)
	}
	handler := httpapi.WithWorkers(httpapi.NewWithExecution(application.New(db), execSvc, tokens, hub), scheduler, workers)
	handler = httpapi.WithAdmin(handler, adminSvc, obsSvc, operators)
	handler = httpapi.WithHealth(handler, readyFn)
	srv := &http.Server{Addr: addr, Handler: handler, BaseContext: func(net.Listener) context.Context { return scans }, ReadHeaderTimeout: 5 * time.Second, ReadTimeout: 15 * time.Second, WriteTimeout: 30 * time.Second, IdleTimeout: time.Minute}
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
