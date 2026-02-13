package cfg

import (
	"fmt"
	"os"
	"strings"
)

// expandEnv replaces ${VAR} or ${VAR:default} in the string with environment variables.
func expandEnv(s string) string {
	return os.Expand(s, func(k string) string {
		// Split by ":" for default value
		if idx := strings.Index(k, ":"); idx != -1 {
			envVar := k[:idx]
			defaultVal := k[idx+1:]
			if val, ok := os.LookupEnv(envVar); ok {
				return val
			}
			return defaultVal
		}
		return os.Getenv(k)
	})
}

// getTabCount returns the indentation level of the string.
// It adaptively detects if the indentation is based on 2 spaces, 4 spaces, or tabs.
func getTabCount(s string) (int, error) {
	if len(s) == 0 {
		return -1, fmt.Errorf("empty string")
	}

	spaces := 0
	tabs := 0
	for _, r := range s {
		if r == ' ' {
			spaces++
		} else if r == '\t' {
			tabs++
		} else {
			break
		}
	}

	if tabs > 0 {
		return tabs, nil
	}
	
	// Adaptive space detection: assume 2 or 4 spaces per level
	if spaces >= 4 {
		return spaces / 4, nil
	} else if spaces >= 2 {
		return spaces / 2, nil
	}
	
	return 0, nil
}
