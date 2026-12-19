package main

import (
	"context"
	"os"
	"strings"

	"github.com/resonaaaaa/AgentScope/snapshotfile"
)

type source struct{ kind, reference string }

func parseSource(command, kind, reference string) (source, error) {
	switch kind {
	case "run":
		if validID(reference) {
			return source{kind, reference}, nil
		}
		if command == "inspect" {
			return source{}, badArgs("invalid run ID")
		}
		if command == "diff" {
			return source{}, badArgs("invalid diff run ID")
		}
	case "snapshot":
		if command == "inspect" || strings.TrimSpace(reference) != "" {
			return source{kind, reference}, nil
		}
		if command == "diff" {
			return source{}, badArgs("diff snapshot path is required")
		}
	default:
		if command == "inspect" {
			return source{}, badArgs("inspect source must be run or snapshot")
		}
		if command == "diff" {
			return source{}, badArgs("diff source must be run or snapshot")
		}
	}
	return source{}, badArgs("eval requires (run ID | snapshot PATH) --rules PATH")
}

func validID(id string) bool { return id != "" && strings.TrimSpace(id) == id && len(id) <= 255 }

func loadSnapshotFile(ctx context.Context, path string) (snapshotfile.LoadedSnapshot, error) {
	file, err := os.Open(path)
	if err != nil {
		return snapshotfile.LoadedSnapshot{}, err
	}
	defer file.Close()
	return (snapshotfile.Loader{}).Load(ctx, file)
}
