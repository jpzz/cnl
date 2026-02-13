package cfg

import (
	"fmt"
	"reflect"
	"strconv"
	"strings"
	"sync"
	"time"
)

var (
	structCache sync.Map // map[reflect.Type]*structMetadata
)

type structMetadata struct {
	fields []fieldMetadata
}

type fieldMetadata struct {
	name       string
	confKey    string
	index      []int
	isStruct   bool
	isDuration bool
}

// Bind binds the configuration values to a target pointer.
func (c *Config) Bind(key string, target any) bool {
	if target == nil {
		return false
	}

	switch t := target.(type) {
	case *string:
		return c.BindString(key, t)
	case *int:
		return c.BindInt(key, t)
	case *int32:
		return c.BindInt32(key, t)
	case *int64:
		return c.BindInt64(key, t)
	case *bool:
		return c.BindBool(key, t)
	case *float64:
		return c.BindFloat64(key, t)
	case *time.Duration:
		return c.BindDuration(key, t)
	case *[]string:
		return c.BindStrings(key, t)
	}

	val := reflect.ValueOf(target)
	if val.Kind() != reflect.Ptr || val.Elem().Kind() != reflect.Struct {
		return false
	}

	return c.bindStruct(key, val.Elem())
}

func (c *Config) bindStruct(key string, structVal reflect.Value) bool {
	typ := structVal.Type()
	metadata, ok := structCache.Load(typ)
	if !ok {
		metadata = c.parseStructMetadata(typ)
		structCache.Store(typ, metadata)
	}

	meta := metadata.(*structMetadata)
	for _, field := range meta.fields {
		fVal := structVal.FieldByIndex(field.index)

		if field.isStruct {
			subKey := field.confKey
			if key != "" {
				subKey = key + "." + field.confKey
			}
			c.bindStruct(subKey, fVal)
		}

		fullKey := field.confKey
		if key != "" {
			fullKey = key + "." + field.confKey
		}

		val, ok := c.get(fullKey)
		if !ok {
			continue
		}

		switch fVal.Kind() {
		case reflect.String:
			fVal.SetString(expandEnv(fmt.Sprint(val)))
		case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64:
			if field.isDuration {
				if d, ok := c.FetchDuration(fullKey); ok {
					fVal.SetInt(int64(d))
				}
				continue
			}
			var intVal int64
			switch v := val.(type) {
			case int64:
				intVal = v
			case int:
				intVal = int64(v)
			case int32:
				intVal = int64(v)
			case string:
				intVal, _ = strconv.ParseInt(expandEnv(v), 10, 64)
			}
			fVal.SetInt(intVal)
		case reflect.Bool:
			var boolVal bool
			switch v := val.(type) {
			case bool:
				boolVal = v
			case string:
				boolVal, _ = strconv.ParseBool(expandEnv(v))
			}
			fVal.SetBool(boolVal)
		case reflect.Float32, reflect.Float64:
			var floatVal float64
			switch v := val.(type) {
			case float64:
				floatVal = v
			case int:
				floatVal = float64(v)
			case string:
				floatVal, _ = strconv.ParseFloat(expandEnv(v), 64)
			}
			fVal.SetFloat(floatVal)
		case reflect.Slice:
			if fVal.Type().Elem().Kind() == reflect.String {
				if parts, ok := val.(string); ok {
					slice := strings.Split(parts, ",")
					for i, s := range slice {
						slice[i] = expandEnv(strings.TrimSpace(s))
					}
					fVal.Set(reflect.ValueOf(slice))
				} else if slice, ok := val.([]string); ok {
					for i, s := range slice {
						slice[i] = expandEnv(s)
					}
					fVal.Set(reflect.ValueOf(slice))
				}
			}
		}
	}

	return true
}

func (c *Config) parseStructMetadata(typ reflect.Type) *structMetadata {
	meta := &structMetadata{}
	for i := 0; i < typ.NumField(); i++ {
		field := typ.Field(i)
		if field.PkgPath != "" {
			continue
		}

		confKey := field.Tag.Get("cfg")
		if confKey == "" {
			confKey = strings.ToLower(field.Name)
		}

		isDuration := field.Type == reflect.TypeOf(time.Duration(0))
		isStruct := field.Type.Kind() == reflect.Struct && !isDuration

		meta.fields = append(meta.fields, fieldMetadata{
			name:       field.Name,
			confKey:    confKey,
			index:      field.Index,
			isStruct:   isStruct,
			isDuration: isDuration,
		})
	}
	return meta
}

func (c *Config) BindString(key string, target *string) bool {
	if v, ok := c.FetchString(key); ok {
		*target = expandEnv(v)
		return true
	}
	return false
}

func (c *Config) BindInt(key string, target *int) bool {
	if v, ok := c.FetchInt(key); ok {
		*target = v
		return true
	}
	return false
}

func (c *Config) BindInt32(key string, target *int32) bool {
	sec, lastKey := c.resolvePath(key)
	if sec == nil {
		return false
	}
	if v, ok := sec[lastKey]; ok {
		switch val := v.(type) {
		case int32:
			*target = val
			return true
		case int:
			*target = int32(val)
			return true
		case int64:
			*target = int32(val)
			return true
		case string:
			expanded := expandEnv(val)
			i, err := strconv.ParseInt(expanded, 10, 32)
			if err == nil {
				*target = int32(i)
				return true
			}
		}
	}
	return false
}

func (c *Config) BindInt64(key string, target *int64) bool {
	sec, lastKey := c.resolvePath(key)
	if sec == nil {
		return false
	}
	if v, ok := sec[lastKey]; ok {
		switch val := v.(type) {
		case int64:
			*target = val
			return true
		case int:
			*target = int64(val)
			return true
		case int32:
			*target = int64(val)
			return true
		case string:
			expanded := expandEnv(val)
			i, err := strconv.ParseInt(expanded, 10, 64)
			if err == nil {
				*target = i
				return true
			}
		}
	}
	return false
}

func (c *Config) BindBool(key string, target *bool) bool {
	if v, ok := c.FetchBool(key); ok {
		*target = v
		return true
	}
	return false
}

func (c *Config) BindFloat64(key string, target *float64) bool {
	if v, ok := c.FetchFloat64(key); ok {
		*target = v
		return true
	}
	return false
}

func (c *Config) BindDuration(key string, target *time.Duration) bool {
	if v, ok := c.FetchDuration(key); ok {
		*target = v
		return true
	}
	return false
}

func (c *Config) BindStrings(key string, target *[]string) bool {
	if v, ok := c.FetchStrings(key); ok {
		*target = v
		return true
	}
	return false
}
