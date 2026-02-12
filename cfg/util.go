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

/*
* get the count of tab
 */
func getTabCount(s string) (int, error) {
	if len(s) == 0 {
		return -1, fmt.Errorf("empty string")
	}

	count := 0
	for _, r := range s {
		if r == ' ' {
			count++
		} else if r == '\t' {
			count += 4 // Assume 1 tab = 4 spaces for consistency
		} else {
			break
		}
	}

	return count / 4, nil
}
