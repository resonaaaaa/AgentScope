package main

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"flag"
	"fmt"
	"github.com/resonaaaaa/AgentScope/internal/protection"
	"io"
	"os"
	"path/filepath"
	"strings"

	"github.com/resonaaaaa/AgentScope/snapshotfile"
)

func runExport(ctx context.Context, args []string, out io.Writer) error {
	fs := flagSet("export")
	formatArg := fs.String("format", "", "replay or diagnostic")
	target := fs.String("out", "", "destination path")
	asJSON := fs.Bool("json", false, "output JSON receipt")
	var diagnostic diagnosticFlags
	diagnostic.register(fs)
	positionals, err := parseFlags(fs, args)
	if err != nil {
		return err
	}
	if len(positionals) != 2 || positionals[0] != "run" || !validID(positionals[1]) {
		return badArgs("export requires run ID")
	}
	var format snapshotfile.Format
	var options snapshotfile.DiagnosticOptions
	switch *formatArg {
	case "replay":
		format = snapshotfile.ReplaySnapshot
		rejected := false
		fs.Visit(func(f *flag.Flag) {
			if f.Name == "policy" || f.Name == "truncate-policy" || f.Name == "max-text-bytes" {
				rejected = true
			}
		})
		if rejected {
			return badArgs("protection options require diagnostic format")
		}
	case "diagnostic":
		format = snapshotfile.DiagnosticExport
		options, err = diagnostic.options()
		if err != nil {
			return err
		}
	default:
		return badArgs("export requires --format replay or --format diagnostic")
	}
	store, closeDB, err := connect(ctx)
	if err != nil {
		return err
	}
	defer closeDB()
	snapshot, err := store.Snapshot(ctx, positionals[1])
	if err != nil {
		return err
	}
	secrets := credentials()
	path := *target
	if path == "" {
		root := filepath.Join(".agentscope", "snapshots")
		if err := os.MkdirAll(root, 0700); err != nil {
			return err
		}
		id := snapshot.Run.ID
		if strings.Trim(id, "abcdefghijklmnopqrstuvwxyzABCDEFGHIJKLMNOPQRSTUVWXYZ0123456789-_") != "" || len(id) > 100 ||
			protection.ProtectText(id, secrets...) != id {
			sum := sha256.Sum256([]byte(id))
			id = hex.EncodeToString(sum[:])
		}
		path = filepath.Join(root, "run-"+id+"."+*formatArg+".json")
	}
	if err := atomicWrite(path, func(w io.Writer) error {
		if format == snapshotfile.ReplaySnapshot {
			return snapshotfile.WriteReplaySnapshot(w, snapshot, secrets...)
		}
		return snapshotfile.WriteDiagnosticExport(w, snapshot, options)
	}); err != nil {
		return err
	}
	safePath := protection.ProtectText(path, secrets...)
	if *asJSON {
		return json.NewEncoder(out).Encode(struct {
			Format snapshotfile.Format `json:"format"`
			Path   string              `json:"path"`
		}{format, safePath})
	}
	_, err = fmt.Fprintf(out, "Exported %s to %q\n", format, safePath)
	return err
}

func atomicWrite(path string, write func(io.Writer) error) error {
	file, err := os.CreateTemp(filepath.Dir(path), ".agentscope-export-*")
	if err != nil {
		return err
	}
	temp := file.Name()
	defer os.Remove(temp)
	defer file.Close()
	if err := write(file); err != nil {
		return err
	}
	if err := file.Sync(); err != nil {
		return err
	}
	if err := file.Close(); err != nil {
		return err
	}
	return os.Rename(temp, path)
}
