package agentscope

import (
	"strings"
)

type RunStatus string

const (
	RunStatusSucceeded RunStatus = "succeeded"
	RunStatusFailed    RunStatus = "failed"
	RunStatusCancelled RunStatus = "cancelled"
)

type RunOutcome struct {
	Output *Evidence `json:",omitempty"`
	Status RunStatus
	Error  *RunError
}

type RunError struct {
	Kind    string `json:",omitempty"`
	Code    string
	Message string
}

func (o RunOutcome) valid() bool {
	if !o.Output.valid() {
		return false
	}
	if o.Error != nil && (strings.TrimSpace(o.Error.Code) == "" || strings.TrimSpace(o.Error.Message) == "") {
		return false
	}
	switch o.Status {
	case RunStatusSucceeded:
		return o.Error == nil
	case RunStatusFailed:
		return o.Error != nil
	case RunStatusCancelled:
		return true
	}
	return false
}
