package config

import (
	"fmt"
	"strings"

	"github.com/Zynoo71/loom/internal/provider"
)

// ParseDotenv parses .env: one KEY=VALUE per line, optionally prefixed with export; lines starting with # are
// comments. Values may be single- or double-quoted; unquoted values end at " #". No interpolation or escapes.
func ParseDotenv(data []byte) (map[string]string, error) {
	valueByName := map[string]string{}
	for lineIndex, line := range strings.Split(string(data), "\n") {
		lineNumber := lineIndex + 1
		line = strings.TrimSpace(strings.TrimSuffix(line, "\r"))
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		line = strings.TrimPrefix(line, "export ")
		name, value, isAssignment := strings.Cut(line, "=")
		name = strings.TrimSpace(name)
		if !isAssignment || !provider.IsEnvVarName(name) {
			return nil, fmt.Errorf(".env line %d should be KEY=VALUE", lineNumber)
		}
		value = strings.TrimSpace(value)
		startsWithQuote := len(value) > 0 && (value[0] == '"' || value[0] == '\'')
		switch {
		case startsWithQuote && len(value) >= 2 && value[len(value)-1] == value[0]:
			value = value[1 : len(value)-1]
		case startsWithQuote:
			return nil, fmt.Errorf(".env line %d (%s) has an unclosed quote", lineNumber, name)
		default:
			if commentStart := strings.Index(value, " #"); commentStart >= 0 {
				value = strings.TrimSpace(value[:commentStart])
			}
		}
		valueByName[name] = value
	}
	return valueByName, nil
}
