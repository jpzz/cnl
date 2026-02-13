package cfg

import (
	"fmt"
	"strconv"
)

// SchemaRule defines validation constraints for a configuration key.
type SchemaRule struct {
	Type     string // Supported types: "string", "int", "bool", "float64", "section", "slice"
	Required bool
}

// Schema is a map of dotted paths to their validation rules.
type Schema map[string]SchemaRule

// Validate checks the configuration against the provided schema.
func (c *Config) Validate(schema Schema) error {
	for path, rule := range schema {
		sec, lastKey := c.resolvePath(path)

		val, exists := sec[lastKey]
		if !exists || sec == nil {
			if rule.Required {
				return fmt.Errorf("validation error: required key '%s' is missing", path)
			}
			continue
		}

		if rule.Type == "" {
			continue
		}

		switch rule.Type {
		case "string":
			if _, ok := val.(string); !ok {
				return fmt.Errorf("validation error: key '%s' expected type 'string'", path)
			}
		case "int":
			switch v := val.(type) {
			case int, int64:
			case string:
				if _, err := strconv.Atoi(v); err != nil {
					return fmt.Errorf("validation error: key '%s' value '%s' is not a valid int", path, v)
				}
			default:
				return fmt.Errorf("validation error: key '%s' expected type 'int', got %T", path, val)
			}
		case "bool":
			switch v := val.(type) {
			case bool:
			case string:
				if _, err := strconv.ParseBool(v); err != nil {
					return fmt.Errorf("validation error: key '%s' value '%s' is not a valid bool", path, v)
				}
			default:
				return fmt.Errorf("validation error: key '%s' expected type 'bool', got %T", path, val)
			}
		case "float64":
			switch v := val.(type) {
			case float64:
			case string:
				if _, err := strconv.ParseFloat(v, 64); err != nil {
					return fmt.Errorf("validation error: key '%s' value '%s' is not a valid float64", path, v)
				}
			default:
				return fmt.Errorf("validation error: key '%s' expected type 'float64', got %T", path, val)
			}
		case "section":
			if _, ok := val.(section); !ok {
				return fmt.Errorf("validation error: key '%s' expected to be a section", path)
			}
		case "slice":
			if _, ok := val.([]section); !ok {
				return fmt.Errorf("validation error: key '%s' expected to be a slice of sections", path)
			}
		default:
			return fmt.Errorf("validation error: unknown type '%s' in schema for key '%s'", rule.Type, path)
		}
	}
	return nil
}
