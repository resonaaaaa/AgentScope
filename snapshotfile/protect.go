package snapshotfile

import (
	"github.com/resonaaaaa/AgentScope/internal/protection"
)

const DefaultMaxTextBytes = protection.DefaultMaxTextBytes

// ProtectText masks a display value when it contains a recognized credential.
func ProtectText(text string, credentials ...string) string {
	return protection.ProtectText(text, credentials...)
}

// DisplayText masks credentials before shortening report labels.
func DisplayText(text string, credentials ...string) string {
	return protection.DisplayText(text, credentials...)
}
