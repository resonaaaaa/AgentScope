package main

import (
	"context"
	"github.com/resonaaaaa/AgentScope/snapshotfile"
	"io"
	"os"
	"path/filepath"
)

func runExport(ctx context.Context, args []string, out io.Writer) error {
	fs := flagSet("export")
	format := fs.String("format", "", "diagnostic or replay")
	target := fs.String("out", "", "destination file")
	compact := fs.Bool("json", false, "receipt")
	p, err := parseFlags(fs, args)
	if err != nil || len(p) != 2 || *format != "diagnostic" && *format != "replay" || *compact && *target == "" {
		return badArgs(usage)
	}
	src, err := parseSource("export", p[0], p[1])
	if err != nil {
		return err
	}
	v, err := resolve(ctx, src)
	if err != nil {
		return err
	}
	write := func(w io.Writer) error {
		if *format == "diagnostic" {
			return snapshotfile.WriteDiagnostic(w, v.Events)
		}
		return snapshotfile.WriteSDKSnapshot(w, v.Events, credentials()...)
	}
	if *target == "" {
		return write(out)
	}
	if err := atomicWrite(*target, write); err != nil {
		return err
	}
	return display(out, map[string]any{"events": len(v.Events), "format": *format}, *compact)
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
