package snapshotfile

import (
	"encoding/json"
	"errors"

	"github.com/resonaaaaa/AgentScope/internal/protection"
	"github.com/resonaaaaa/AgentScope/recording"
)

const DefaultMaxTextBytes = protection.DefaultMaxTextBytes

type RedactionRule struct {
	Target string `json:"target"`
	Path   string `json:"path"`
}

type RedactionPolicy struct {
	Rules []RedactionRule `json:"rules"`
}

type DiagnosticOptions struct {
	Redaction    RedactionPolicy
	Truncate     []RedactionRule
	MaxTextBytes *int
	Credentials  []string
}

// ProtectText masks a display value when it contains a recognized credential.
func ProtectText(text string, credentials ...string) string {
	return protection.ProtectText(text, credentials...)
}

// DisplayText masks credentials before shortening report labels.
func DisplayText(text string, credentials ...string) string {
	return protection.DisplayText(text, credentials...)
}

func rules(src []RedactionRule) []protection.Rule {
	dst := make([]protection.Rule, len(src))
	for i, r := range src {
		dst[i] = protection.Rule(r)
	}
	return dst
}

func compile(options DiagnosticOptions) (protection.Policy, error) {
	return protection.Compile(options.MaxTextBytes, rules(options.Redaction.Rules), rules(options.Truncate))
}

func ValidateOptions(options DiagnosticOptions) error {
	_, err := compile(options)
	return err
}

func publicPaths(src []protection.ProcessedPath) []ProcessedPath {
	dst := make([]ProcessedPath, len(src))
	for i, p := range src {
		dst[i] = ProcessedPath(p)
	}
	return dst
}

func internalPaths(src []ProcessedPath) []protection.ProcessedPath {
	dst := make([]protection.ProcessedPath, len(src))
	for i, p := range src {
		dst[i] = protection.ProcessedPath(p)
	}
	return dst
}

func protect(snapshot recording.Snapshot, options DiagnosticOptions) ([]byte, error) {
	policy, err := compile(options)
	if err != nil {
		return nil, err
	}
	data, err := encodePayload(snapshot)
	if err != nil {
		return nil, err
	}
	result, err := policy.Apply(data, options.Credentials)
	if errors.Is(err, protection.ErrCredentials) {
		return nil, ErrCredentials
	}
	if err != nil {
		return nil, err
	}
	result.Tree["diagnostic"] = DiagnosticMetadata{
		PolicyVersion: "1", MaxTextBytes: policy.Max, RedactedPaths: publicPaths(result.Redacted), TruncatedPaths: publicPaths(result.Truncated),
	}
	return json.Marshal(result.Tree)
}

func validateMetadata(meta DiagnosticMetadata, data []byte) error {
	if meta.PolicyVersion != "1" || !protection.ValidLimit(meta.MaxTextBytes) {
		return errors.New("unsupported diagnostic policy or limit")
	}
	return protection.ValidatePaths(data, internalPaths(meta.RedactedPaths), internalPaths(meta.TruncatedPaths))
}
