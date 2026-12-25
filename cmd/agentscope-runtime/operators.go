package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"strings"
	"unicode/utf8"

	"github.com/resonaaaaa/AgentScope/internal/jsonvalue"
	d "github.com/resonaaaaa/AgentScope/runtime/domain"
)

type operatorConfigEntry struct {
	OperatorID  string   `json:"operator_id"`
	Permissions []string `json:"permissions"`
}

func parseOperatorTokens(raw string, ownerTokens, workerTokens map[string]string) (map[string]d.Operator, error) {
	if raw == "" {
		return nil, nil
	}
	if !utf8.ValidString(raw) {
		return nil, errors.New("invalid operator token map")
	}
	parsed, ok := jsonvalue.Parse([]byte(raw), false)
	if !ok {
		return nil, errors.New("invalid operator token map")
	}
	if _, isObj := parsed.(map[string]any); !isObj {
		return nil, errors.New("invalid operator token map")
	}
	var entries map[string]operatorConfigEntry
	dec := json.NewDecoder(bytes.NewReader([]byte(raw)))
	dec.DisallowUnknownFields()
	if dec.Decode(&entries) != nil || len(entries) == 0 {
		return nil, errors.New("invalid operator token map")
	}
	operators := make(map[string]d.Operator, len(entries))
	for token, entry := range entries {
		if token == "" || strings.ContainsAny(token, " \r\n\t") {
			return nil, errors.New("invalid operator credentials")
		}
		if ownerTokens[token] != "" || workerTokens[token] != "" {
			return nil, errors.New("overlapping operator credentials")
		}
		if entry.OperatorID == "" || len(entry.OperatorID) > 64 || strings.TrimSpace(entry.OperatorID) != entry.OperatorID || !utf8.ValidString(entry.OperatorID) {
			return nil, errors.New("invalid operator identity")
		}
		if len(entry.Permissions) == 0 {
			return nil, errors.New("operator permissions required")
		}
		seen := make(map[string]bool, len(entry.Permissions))
		hasRead := false
		hasDrain := false
		for _, perm := range entry.Permissions {
			if seen[perm] {
				return nil, errors.New("duplicate operator permission")
			}
			switch perm {
			case d.PermissionWorkersRead:
				hasRead = true
			case d.PermissionWorkersDrain:
				hasDrain = true
			case d.PermissionObservabilityRead:
			default:
				return nil, errors.New("unknown operator permission")
			}
			seen[perm] = true
		}
		if hasDrain && !hasRead {
			return nil, errors.New("workers:drain requires workers:read")
		}
		operators[token] = d.Operator{
			ID:          entry.OperatorID,
			Permissions: entry.Permissions,
		}
	}
	return operators, nil
}
