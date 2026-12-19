package main

import (
	"bytes"
	"errors"
	"testing"

	"github.com/resonaaaaa/AgentScope/recording"
	"github.com/resonaaaaa/AgentScope/runquery"
	"github.com/resonaaaaa/AgentScope/snapshotfile"
)

func TestPageProtectionIsIsolated(t *testing.T) {
	const secret = "synthetic-marker"
	page := runquery.RunPage{Runs: []recording.RunSummary{{ID: secret}}}
	var buf bytes.Buffer
	if err := printRunPage(&buf, page, true, []string{secret}); err != nil || bytes.Contains(buf.Bytes(), []byte(secret)) {
		t.Fatal("unprotected page", err)
	}
	if page.Runs[0].ID != secret {
		t.Error("presentation changed original run")
	}
	page.NextCursor = &runquery.RunCursor{ID: secret}
	buf.Reset()
	if err := printRunPage(&buf, page, true, []string{secret}); !errors.Is(err, snapshotfile.ErrCredentials) || buf.Len() != 0 {
		t.Fatal("credential cursor disclosed", err)
	}
}
