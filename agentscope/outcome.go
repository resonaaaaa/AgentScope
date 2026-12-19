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
	Status RunStatus
	Error  *RunError
}

type RunError struct {
	Code    string
	Message string
}

func (o RunOutcome) valid() bool {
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
