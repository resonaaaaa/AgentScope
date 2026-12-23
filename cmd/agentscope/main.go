package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/signal"

	"github.com/resonaaaaa/AgentScope/internal/protection"
)

type usageError struct{ error }

func badArgs(message string) error { return usageError{errors.New(message)} }

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	defer stop()
	os.Exit(run(ctx, os.Args[1:], os.Stdout, os.Stderr))
}

const usage = "usage: agentscope runs | inspect (run ID | snapshot PATH) | export (run ID | snapshot PATH) --format (replay | diagnostic) [--out PATH]\n" +
	"       agentscope diff (run ID | snapshot PATH) (run ID | snapshot PATH) [--json] [--show-unchanged]\n" +
	"       agentscope eval (run ID | snapshot PATH) --rules PATH [--json]\n" +
	"       agentscope test --suite PATH [--json]"

func run(ctx context.Context, args []string, out, stderr io.Writer) int {
	if len(args) == 1 && (args[0] == "--help" || args[0] == "-h") {
		fmt.Fprintln(out, usage)
		return 0
	}
	var err error
	if len(args) == 0 {
		err = badArgs(usage)
	} else {
		switch args[0] {
		case "runs":
			err = runList(ctx, args[1:], out)
		case "inspect":
			err = runInspect(ctx, args[1:], out)
		case "export":
			err = runExport(ctx, args[1:], out)
		case "diff":
			err = runDiff(ctx, args[1:], out)
		case "eval":
			var passed bool
			passed, err = runEval(ctx, args[1:], out)
			if err == nil && !passed {
				return 1
			}
		case "test":
			var code int
			code, err = runTest(ctx, args[1:], out)
			if err == nil {
				return code
			}
		default:
			err = badArgs(usage)
		}
	}
	if err == nil {
		return 0
	}
	message := protection.DisplayText(err.Error(), credentials()...)
	fmt.Fprintln(stderr, "agentscope:", message)
	var usage usageError
	if errors.As(err, &usage) {
		return 2
	}
	return 3
}
