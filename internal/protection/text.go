package protection

import (
	"encoding/json"
	"regexp"
	"strings"
	"unicode"
	"unicode/utf8"
)

const DefaultMaxTextBytes = 4096
const truncatedMarker = "...[TRUNCATED]"
const replacement = "[REDACTED]"

var credentialText = regexp.MustCompile("(?i)(\\b(?:bearer|basic)[ \\t]+[a-z0-9._~+/=-]{4,}|\\b(?:sk-[a-z0-9_-]{6,}|gh[pousr]_[a-z0-9_]{8,}|github_pat_[a-z0-9_]{8,}|AKIA[A-Z0-9]{16})\\b|\\b(?:api[_ -]?key|access[_ -]?token|password|client[_ -]?secret|authorization|database[_ -]?url|mysql[_ -]?dsn)\\s*[\"']?\\s*[:=]\\s*[\"']?[^\\s\"',;}]+)")
var credentialDSN = regexp.MustCompile("[a-zA-Z0-9_.-]+:[^\\s\"'@]+@(?:tcp\\(|unix\\(|[a-zA-Z0-9])")

func credentialKey(key string) bool {
	k := strings.Map(func(r rune) rune {
		if unicode.IsLetter(r) || unicode.IsDigit(r) {
			return unicode.ToLower(r)
		}
		return -1
	}, key)
	switch k {
	case "apikey", "token", "secret", "password", "passwd", "pwd", "authorization", "proxyauthorization",
		"accesstoken", "refreshtoken", "authtoken", "credential", "credentials", "clientsecret", "privatekey",
		"cookie", "setcookie", "databaseurl", "mysqltestdsn", "mysqldsn", "dsn":
		return true
	}
	for _, suffix := range []string{"apikey", "password", "accesstoken", "refreshtoken", "authtoken", "clientsecret", "privatekey", "mysqldsn", "mysqltestdsn", "secretkey", "databaseurl"} {
		if strings.HasSuffix(k, suffix) {
			return true
		}
	}
	return false
}

func Sensitive(text string, credentials []string) bool {
	for _, secret := range credentials {
		if secret != "" && strings.Contains(text, secret) {
			return true
		}
	}
	return credentialText.MatchString(text) || credentialDSN.MatchString(text)
}

// ProtectText masks a display value when it contains a recognized credential.
func ProtectText(text string, credentials ...string) string {
	if Sensitive(text, credentials) {
		return replacement
	}
	return text
}

// Scan tokens to see every open JSON member, including duplicate keys.
func ContainsCredentials(decoder *json.Decoder, key string, credentials []string) (bool, error) {
	value, err := decoder.Token()
	if err != nil {
		return false, err
	}
	if credentialKey(key) && value != nil && value != replacement && value != "" {
		return true, nil
	}
	if text, ok := value.(string); ok {
		return Sensitive(text, credentials), nil
	}
	if value != json.Delim('{') && value != json.Delim('[') {
		return false, nil
	}
	for decoder.More() {
		name := ""
		if value == json.Delim('{') {
			token, err := decoder.Token()
			if err != nil {
				return false, err
			}
			name = token.(string)
			if Sensitive(name, credentials) {
				return true, nil
			}
		}
		found, err := ContainsCredentials(decoder, name, credentials)
		if found || err != nil {
			return found, err
		}
	}
	_, err = decoder.Token()
	return false, err
}

// DisplayText masks credentials before shortening report labels.
func DisplayText(text string, credentials ...string) string {
	text = ProtectText(text, credentials...)
	if len(text) <= DefaultMaxTextBytes {
		return text
	}
	return truncateUTF8(text, DefaultMaxTextBytes)
}

func truncateUTF8(text string, max int) string {
	end := max - len(truncatedMarker)
	for end > 0 && !utf8.RuneStart(text[end]) {
		end--
	}
	return text[:end] + truncatedMarker
}
