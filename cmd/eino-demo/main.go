package main

import (
	"context"
	"database/sql"
	"errors"
	"flag"
	"fmt"
	"os"
	"os/signal"
	"time"

	"github.com/cloudwego/eino/components/model"
	_ "github.com/go-sql-driver/mysql"
	"github.com/joho/godotenv"
	as "github.com/resonaaaaa/AgentScope/agentscope"
	"github.com/resonaaaaa/AgentScope/integrations/eino/examples/research"
	"github.com/resonaaaaa/AgentScope/internal/storage/mysql"
	"github.com/resonaaaaa/AgentScope/recording"
	"github.com/resonaaaaa/AgentScope/snapshotfile"
)

func main() {
	mode := flag.String("mode", "live", "live, record or replay")
	name := flag.String("model", "mock", "mock or a DeepSeek model name (same in replay)")
	file := flag.String("file", "research.json", "new record file or existing replay file")
	source := flag.String("source", "", "recorded run ID for replay")
	store := flag.String("store", "memory", "record to memory or mysql")
	question := flag.String("question", research.Question, "research question")
	flag.Parse()
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	defer stop()
	ctx, cancel := context.WithTimeout(ctx, 2*time.Minute)
	defer cancel()
	if err := run(ctx, as.Mode(*mode), *name, *file, *source, *store, *question); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

func run(ctx context.Context, mode as.Mode, name, file, source, store, question string) error {
	if mode == as.ModeRecord {
		// Avoid spending provider quota when the destination is already occupied.
		if _, err := os.Lstat(file); err == nil {
			return fmt.Errorf("%s: %w", file, os.ErrExist)
		} else if !errors.Is(err, os.ErrNotExist) {
			return err
		}
	}
	cfg := as.ScopeConfig{Mode: mode}
	var provider model.BaseChatModel
	var apiKey string
	if mode == as.ModeReplay {
		if source == "" {
			return errors.New("replay requires -source <recorded RunID>")
		}
		f, err := os.Open(file)
		if err != nil {
			return err
		}
		defer f.Close()
		cfg.SnapshotReader, err = snapshotfile.LoadSDKSnapshot(ctx, f)
		if err != nil {
			return err
		}
	} else {
		if mode != as.ModeLive && mode != as.ModeRecord {
			return as.ErrInvalidConfig
		}
		if name != "mock" || store == "mysql" {
			_ = godotenv.Load()
		}
		provider = research.Mock{}
		if name != "mock" {
			apiKey = os.Getenv("DEEPSEEK_API_KEY")
			remote, err := newRemote(apiKey, os.Getenv("DEEPSEEK_BASE_URL"))
			if err != nil {
				return err
			}
			provider = remote
		}
	}
	var reader as.SnapshotReader
	if mode == as.ModeRecord {
		switch store {
		case "memory":
			mem := new(recording.InMemoryRecorder).SDK()
			cfg.Recorder, reader = mem, mem
		case "mysql":
			dsn := os.Getenv("AGENTSCOPE_MYSQL_DSN")
			if dsn == "" {
				return errors.New("missing AGENTSCOPE_MYSQL_DSN")
			}
			db, err := sql.Open("mysql", dsn)
			if err != nil {
				return err
			}
			defer db.Close()
			rec, err := mysql.NewRecorder(db)
			if err != nil {
				return err
			}
			sdk := rec.SDK()
			cfg.Recorder, reader = sdk, sdk
		default:
			return errors.New("unknown record store")
		}
	}
	tools, err := research.Tools()
	if err != nil {
		return err
	}
	agent, err := research.New(ctx, provider, name, tools)
	if err != nil {
		return err
	}
	result, err := agent.Run(ctx, cfg, source, question, os.Stdout)
	if err != nil || mode != as.ModeRecord {
		return err
	}
	events, err := reader.Snapshot(ctx, result.RunID)
	if err != nil {
		return err
	}
	f, err := os.OpenFile(file, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
	if err != nil {
		return err
	}
	if err = errors.Join(snapshotfile.WriteSDKSnapshot(f, events, apiKey), f.Close()); err != nil {
		os.Remove(file)
		return err
	}
	fmt.Printf("Snapshot %s (%d events), replay with -mode replay -model %s -source %s -file \"%s\"\n", file, len(events), name, result.RunID, file)
	return nil
}
