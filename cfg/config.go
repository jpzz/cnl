package cfg

import (
	"fmt"
	"os"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

type section map[string]interface{}

func (s section) copy() section {
	newSec := make(section, len(s))
	for k, v := range s {
		if sec, ok := v.(section); ok {
			newSec[k] = sec.copy()
		} else if slice, ok := v.([]section); ok {
			newSlice := make([]section, len(slice))
			for i, item := range slice {
				newSlice[i] = item.copy()
			}
			newSec[k] = newSlice
		} else {
			newSec[k] = v
		}
	}
	return newSec
}

func (s section) getInt64(key string) int64 {
	if v, ok := s[key]; ok {
		switch val := v.(type) {
		case int64:
			return val
		case int:
			return int64(val)
		case string:
			i, _ := strconv.ParseInt(val, 10, 64)
			return i
		}
	}
	return 0
}

func (s section) getString(key string) string {
	if v, ok := s[key]; ok {
		if val, ok := v.(string); ok {
			return val
		}
		if val, ok := v.(time.Duration); ok {
			return val.String()
		}
		return fmt.Sprintf("%v", v)
	}
	return ""
}

func (s section) getInt(key string) int {
	if v, ok := s[key]; ok {
		switch val := v.(type) {
		case int:
			return val
		case int64:
			return int(val)
		case string:
			i, _ := strconv.Atoi(val)
			return i
		}
	}
	return 0
}

func (s section) getBool(key string) bool {
	if v, ok := s[key]; ok {
		switch val := v.(type) {
		case bool:
			return val
		case string:
			b, _ := strconv.ParseBool(val)
			return b
		}
	}
	return false
}

func (s section) getFloat64(key string) float64 {
	if v, ok := s[key]; ok {
		switch val := v.(type) {
		case float64:
			return val
		case string:
			f, _ := strconv.ParseFloat(val, 64)
			return f
		}
	}
	return 0.0
}

func (s section) getStrings(key string) []string {
	if v, ok := s[key]; ok {
		switch val := v.(type) {
		case []string:
			return val
		case string:
			parts := strings.Split(val, ",")
			res := make([]string, 0, len(parts))
			for _, p := range parts {
				trimmed := strings.TrimSpace(p)
				if trimmed != "" {
					res = append(res, trimmed)
				}
			}
			return res
		}
	}
	return nil
}

// Config represents the configuration data.
type Config struct {
	mu            sync.Mutex
	data          atomic.Value // stores section (map[string]any)
	CaseSensitive bool         // Whether key names are case-sensitive. Default is true.
	fileName      string       // The source file name for hot reloading
	watchStop     chan struct{}
	onReload      []func() // Callbacks to run after reload
}

// NewConfig create a instance of Config
func NewConfig() *Config {
	c := &Config{
		CaseSensitive: true,
	}
	c.data.Store(make(section))
	return c
}

// Load is a shorthand for NewConfig().ParseFile(path).
func Load(path string) (*Config, error) {
	c := NewConfig()
	if err := c.ParseFile(path); err != nil {
		return nil, err
	}
	return c, nil
}

func (c *Config) getRoot() section {
	v := c.data.Load()
	if v == nil {
		return make(section)
	}
	return v.(section)
}

func (c *Config) resolvePath(key string) (section, string) {
	dotIdx := strings.IndexByte(key, '.')
	if dotIdx == -1 {
		return c.getRoot(), c.formatKey(key)
	}

	parts := strings.Split(key, ".")
	curr := c.getRoot()
	for i := 0; i < len(parts)-1; i++ {
		k := c.formatKey(parts[i])
		v, ok := curr[k]
		if !ok {
			return nil, ""
		}
		next, ok := v.(section)
		if !ok {
			return nil, ""
		}
		curr = next
	}

	return curr, c.formatKey(parts[len(parts)-1])
}

func (c *Config) locateSection(base section, key string) (section, string) {
	parts := strings.Split(key, ".")
	if len(parts) == 1 {
		return base, c.formatKey(parts[0])
	}

	curr := base
	for i := 0; i < len(parts)-1; i++ {
		k := c.formatKey(parts[i])
		v, ok := curr[k]
		if !ok {
			next := make(section)
			curr[k] = next
			curr = next
		} else if next, ok := v.(section); ok {
			curr = next
		} else {
			next := make(section)
			curr[k] = next
			curr = next
		}
	}

	return curr, c.formatKey(parts[len(parts)-1])
}

// Set sets the value for the given key.
func (c *Config) Set(key string, value interface{}) {
	c.mu.Lock()
	defer c.mu.Unlock()

	newRoot := c.getRoot().copy()
	parts := strings.Split(key, ".")
	curr := newRoot
	for i := 0; i < len(parts)-1; i++ {
		k := c.formatKey(parts[i])
		v, ok := curr[k]
		if !ok {
			next := make(section)
			curr[k] = next
			curr = next
		} else if next, ok := v.(section); ok {
			copiedSec := next.copy()
			curr[k] = copiedSec
			curr = copiedSec
		} else {
			next := make(section)
			curr[k] = next
			curr = next
		}
	}

	lastKey := c.formatKey(parts[len(parts)-1])
	curr[lastKey] = value
	c.data.Store(newRoot)
}

// Watch enables hot reloading for the configuration file.
func (c *Config) Watch() error {
	c.mu.Lock()
	defer c.mu.Unlock()

	if c.fileName == "" {
		return fmt.Errorf("no source file associated with this config")
	}

	if c.watchStop != nil {
		return nil
	}

	c.watchStop = make(chan struct{})
	stop := c.watchStop
	go c.watchLoop(stop)
	return nil
}

// StopWatch stops the hot reloading watcher.
func (c *Config) StopWatch() {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.watchStop != nil {
		close(c.watchStop)
		c.watchStop = nil
	}
}

func (c *Config) watchLoop(stop chan struct{}) {
	ticker := time.NewTicker(500 * time.Millisecond)
	defer ticker.Stop()

	var lastMod time.Time
	c.mu.Lock()
	fname := c.fileName
	c.mu.Unlock()

	if info, err := os.Stat(fname); err == nil {
		lastMod = info.ModTime()
	}

	for {
		select {
		case <-ticker.C:
			info, err := os.Stat(fname)
			if err != nil {
				continue
			}
			if info.ModTime().UnixNano() > lastMod.UnixNano() {
				lastMod = info.ModTime()
				_ = c.Reload()
			}
		case <-stop:
			return
		}
	}
}

// Reload re-parses the configuration from its source file.
func (c *Config) Reload() error {
	c.mu.Lock()
	fname := c.fileName
	c.mu.Unlock()

	if fname == "" {
		return fmt.Errorf("no source file to reload from")
	}

	newCfg := NewConfig()
	if err := newCfg.ParseFile(fname); err != nil {
		return err
	}

	newRoot := newCfg.getRoot()
	c.data.Store(newRoot)

	c.mu.Lock()
	callbacks := make([]func(), len(c.onReload))
	copy(callbacks, c.onReload)
	c.mu.Unlock()
	for _, cb := range callbacks {
		cb()
	}

	return nil
}

// AddReloadCallback adds a function to be called when the configuration is reloaded.
func (c *Config) AddReloadCallback(cb func()) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.onReload = append(c.onReload, cb)
}

func (c *Config) formatKey(key string) string {
	if c.CaseSensitive {
		return key
	}
	return strings.ToLower(key)
}

func (c *Config) get(key string) (interface{}, bool) {
	sec, lastKey := c.resolvePath(key)
	if sec == nil {
		return nil, false
	}
	v, ok := sec[lastKey]
	return v, ok
}

// Get retrieves a value from the root section.
func (c *Config) Get(key string) (interface{}, bool) {
	v, ok := c.getRoot()[c.formatKey(key)]
	return v, ok
}

// Has returns true if the key exists.
func (c *Config) Has(key string) bool {
	sec, lastKey := c.resolvePath(key)
	if sec == nil {
		return false
	}
	_, ok := sec[lastKey]
	return ok
}

// GetAllConfigOptions returns all options in the root section.
func (c *Config) GetAllConfigOptions() section {
	return c.getRoot()
}

// GetString returns the string value of the key.
func (c *Config) GetString(key string) string {
	v, ok := c.get(key)
	if !ok {
		return ""
	}
	var res string
	switch val := v.(type) {
	case string:
		res = val
	default:
		res = fmt.Sprint(v)
	}

	if strings.IndexByte(res, '$') == -1 {
		return res
	}
	return expandEnv(res)
}

// GetInt returns the int value of the key.
func (c *Config) GetInt(key string) int {
	if v, ok := c.FetchInt(key); ok {
		return v
	}
	return 0
}

// GetInt64 returns the int64 value of the key.
func (c *Config) GetInt64(key string) int64 {
	sec, lastKey := c.resolvePath(key)
	if sec == nil {
		return 0
	}
	return sec.getInt64(lastKey)
}

// GetBool returns the bool value of the key.
func (c *Config) GetBool(key string) bool {
	if v, ok := c.FetchBool(key); ok {
		return v
	}
	return false
}

// GetFloat64 returns the float64 value of the key.
func (c *Config) GetFloat64(key string) float64 {
	if v, ok := c.FetchFloat64(key); ok {
		return v
	}
	return 0.0
}

// GetStrings returns the string slice value of the key.
func (c *Config) GetStrings(key string) []string {
	sec, lastKey := c.resolvePath(key)
	if sec == nil {
		return nil
	}
	return sec.getStrings(lastKey)
}

// GetDuration returns the time.Duration value of the key.
func (c *Config) GetDuration(key string) time.Duration {
	d, _ := c.FetchDuration(key)
	return d
}

// GetStringDefault returns the string value or defaultVal.
func (c *Config) GetStringDefault(key string, defaultVal string) string {
	if v := c.GetString(key); v != "" {
		return v
	}
	return defaultVal
}

// GetIntDefault returns the int value or defaultVal.
func (c *Config) GetIntDefault(key string, defaultVal int) int {
	if v, ok := c.FetchInt(key); ok {
		return v
	}
	return defaultVal
}

// GetBoolDefault returns the bool value or defaultVal.
func (c *Config) GetBoolDefault(key string, defaultVal bool) bool {
	if v, ok := c.FetchBool(key); ok {
		return v
	}
	return defaultVal
}

// GetDurationDefault returns the duration value or defaultVal.
func (c *Config) GetDurationDefault(key string, defaultVal time.Duration) time.Duration {
	if v, ok := c.FetchDuration(key); ok {
		return v
	}
	return defaultVal
}

// FetchString returns the string value and existence.
func (c *Config) FetchString(key string) (string, bool) {
	sec, lastKey := c.resolvePath(key)
	if sec == nil {
		return "", false
	}
	if v, ok := sec[lastKey]; ok {
		if val, ok := v.(string); ok {
			return val, true
		}
		return fmt.Sprintf("%v", v), true
	}
	return "", false
}

// FetchInt returns the int value and existence.
func (c *Config) FetchInt(key string) (int, bool) {
	sec, lastKey := c.resolvePath(key)
	if sec == nil {
		return 0, false
	}
	if v, ok := sec[lastKey]; ok {
		switch val := v.(type) {
		case int:
			return val, true
		case int64:
			return int(val), true
		case string:
			i, err := strconv.Atoi(val)
			if err == nil {
				return i, true
			}
		}
	}
	return 0, false
}

// FetchBool returns the bool value and existence.
func (c *Config) FetchBool(key string) (bool, bool) {
	sec, lastKey := c.resolvePath(key)
	if sec == nil {
		return false, false
	}
	if v, ok := sec[lastKey]; ok {
		switch val := v.(type) {
		case bool:
			return val, true
		case string:
			b, err := strconv.ParseBool(val)
			if err == nil {
				return b, true
			}
		}
	}
	return false, false
}

// FetchFloat64 returns the float64 value and existence.
func (c *Config) FetchFloat64(key string) (float64, bool) {
	sec, lastKey := c.resolvePath(key)
	if sec == nil {
		return 0.0, false
	}
	if v, ok := sec[lastKey]; ok {
		switch val := v.(type) {
		case float64:
			return val, true
		case string:
			f, err := strconv.ParseFloat(val, 64)
			if err == nil {
				return f, true
			}
		}
	}
	return 0.0, false
}

// FetchStrings returns the string slice and existence.
func (c *Config) FetchStrings(key string) ([]string, bool) {
	sec, lastKey := c.resolvePath(key)
	if sec == nil {
		return nil, false
	}
	res := sec.getStrings(lastKey)
	if res != nil {
		return res, true
	}
	return nil, false
}

// FetchDuration returns the duration value and existence.
func (c *Config) FetchDuration(key string) (time.Duration, bool) {
	sec, lastKey := c.resolvePath(key)
	if sec == nil {
		return 0, false
	}
	if v, ok := sec[lastKey]; ok {
		switch val := v.(type) {
		case time.Duration:
			return val, true
		case string:
			d, err := time.ParseDuration(val)
			if err == nil {
				return d, true
			}
		}
	}
	return 0, false
}

// GetSection returns a sub-config for the given section key.
func (c *Config) GetSection(key string) (*Config, bool) {
	v, ok := c.get(key)
	if !ok {
		return nil, false
	}
	if s, ok := v.(section); ok {
		sub := NewConfig()
		sub.data.Store(s)
		sub.CaseSensitive = c.CaseSensitive
		return sub, true
	}
	return nil, false
}

// GetSlice returns a slice of sub-configs for the given key.
func (c *Config) GetSlice(key string) ([]*Config, bool) {
	v, ok := c.get(key)
	if !ok {
		return nil, false
	}

	switch s := v.(type) {
	case []section:
		res := make([]*Config, len(s))
		for i, sec := range s {
			sub := NewConfig()
			sub.data.Store(sec)
			sub.CaseSensitive = c.CaseSensitive
			res[i] = sub
		}
		return res, true
	case []any:
		res := make([]*Config, 0, len(s))
		for _, item := range s {
			if sec, ok := item.(section); ok {
				sub := NewConfig()
				sub.data.Store(sec)
				sub.CaseSensitive = c.CaseSensitive
				res = append(res, sub)
			}
		}
		return res, true
	}
	return nil, false
}

// SaveToFile saves the configuration to a file.
func (c *Config) SaveToFile(fileName string) error {
	data, err := c.SaveToString()
	if err != nil {
		return err
	}
	return os.WriteFile(fileName, []byte(data), 0644)
}

// SaveToString returns the configuration as a string.
func (c *Config) SaveToString() (string, error) {
	var builder strings.Builder
	if err := c.writeSection(&builder, c.getRoot(), ""); err != nil {
		return "", err
	}
	return builder.String(), nil
}

func (c *Config) writeSection(w *strings.Builder, sec section, prefix string) error {
	keys := make([]string, 0, len(sec))
	for k := range sec {
		keys = append(keys, k)
	}
	
	for _, k := range keys {
		v := sec[k]
		switch val := v.(type) {
		case section:
			w.WriteByte('\n')
			w.WriteString(prefix)
			w.WriteByte('[')
			w.WriteString(k)
			w.WriteString("]\n")
			if err := c.writeSection(w, val, prefix+"    "); err != nil {
				return err
			}
		case []section:
			for _, s := range val {
				w.WriteByte('\n')
				w.WriteString(prefix)
				w.WriteString("[[")
				w.WriteString(k)
				w.WriteString("]]\n")
				if err := c.writeSection(w, s, prefix+"    "); err != nil {
					return err
				}
			}
		default:
			w.WriteString(prefix)
			w.WriteString(k)
			w.WriteString(" = ")
			w.WriteString(fmt.Sprint(val))
			w.WriteByte('\n')
		}
	}
	return nil
}
