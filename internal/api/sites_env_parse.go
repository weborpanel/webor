package api

import (
	"fmt"
	"strings"
)

const envPasteMaxBytes = 64 * 1024

var injectedEnvKeys = map[string]bool{
	"HOST":                true,
	"PORT":                true,
	"WBR_PORT":            true,
	"WEBOR_MANAGE_SOCKET": true,
}

type envPasteEntry struct {
	Key   string
	Value string
}

func parseEnvPaste(content string) ([]envPasteEntry, error) {
	if len(content) > envPasteMaxBytes {
		return nil, errEnv("paste is larger than 64 KiB")
	}
	seen := map[string]int{}
	var entries []envPasteEntry
	lines := strings.Split(content, "\n")
	for i, raw := range lines {
		lineNo := i + 1
		line := strings.TrimRight(raw, "\r")
		trim := strings.TrimSpace(line)
		if trim == "" || strings.HasPrefix(trim, "#") {
			continue
		}
		if rest, ok := strings.CutPrefix(trim, "export"); ok && rest != "" && (rest[0] == ' ' || rest[0] == '\t') {
			trim = strings.TrimSpace(rest)
			if trim == "" {
				return nil, errEnv(fmt.Sprintf("line %d: expected KEY=value", lineNo))
			}
		}
		key, rest, ok := strings.Cut(trim, "=")
		if !ok {
			return nil, errEnv(fmt.Sprintf("line %d: expected KEY=value", lineNo))
		}
		key = strings.TrimSpace(key)
		if !validEnvKey(key) {
			return nil, errEnv(fmt.Sprintf("line %d: invalid env key", lineNo))
		}
		if injectedEnvKeys[key] {
			return nil, errEnv(fmt.Sprintf("line %d: %s is injected by Webor", lineNo, key))
		}
		value, err := parseEnvPasteValue(rest)
		if err != nil {
			return nil, errEnv(fmt.Sprintf("line %d: %s", lineNo, err.Error()))
		}
		if idx, dup := seen[key]; dup {
			entries[idx].Value = value
			continue
		}
		seen[key] = len(entries)
		entries = append(entries, envPasteEntry{Key: key, Value: value})
	}
	if len(entries) == 0 {
		return nil, errEnv("paste has no variables")
	}
	return entries, nil
}

func parseEnvPasteValue(rest string) (string, error) {
	if strings.ContainsAny(rest, "\r\n") {
		return "", errEnv("value must be one line")
	}
	rest = strings.TrimSpace(rest)
	if rest == "" {
		return "", errEnv("value is required")
	}
	quote := rest[0]
	if quote == '"' || quote == '\'' {
		if len(rest) < 2 || rest[len(rest)-1] != quote {
			return "", errEnv("unclosed quote")
		}
		inner := rest[1 : len(rest)-1]
		if inner == "" {
			return "", errEnv("value is required")
		}
		if strings.ContainsAny(inner, "\r\n") {
			return "", errEnv("value must be one line")
		}
		if strings.ContainsRune(inner, rune(quote)) {
			return "", errEnv("unclosed quote")
		}
		return inner, nil
	}
	value := strings.TrimSpace(rest)
	if value == "" {
		return "", errEnv("value is required")
	}
	return value, nil
}
