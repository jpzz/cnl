package cfg

import (
	"bufio"
	"bytes"
	"fmt"
	"io"
	"os"
	"path/filepath"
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

// getInt64 returns the int64 value of the key in the section.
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

// getString returns the string value of the key in the section.
func (s section) getString(key string) string {
	if v, ok := s[key]; ok {
		if val, ok := v.(string); ok {
			return val
		}
		// If it's already converted to other type, convert back to string if needed
		if val, ok := v.(time.Duration); ok {
			return val.String()
		}
		return fmt.Sprintf("%v", v)
	}
	return ""
}

// getInt returns the int value of the key in the section.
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

// getBool returns the bool value of the key in the section.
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

// getFloat64 returns the float64 value of the key in the section.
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

// getStrings returns the string slice value of the key in the section.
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

type Config struct {
	mu            sync.Mutex
	data          atomic.Value // stores section (map[string]any)
	CaseSensitive bool         // Whether key names are case-sensitive. Default is true.
	fileName      string       // The source file name for hot reloading
	watchStop     chan struct{}
}

// root returns the current root section.
func (c *Config) root() section {
	return c.data.Load().(section)
}

// resolvePath resolves the dotted key path and returns the target section and the last key part.
func (c *Config) resolvePath(key string) (section, string) {
	parts := strings.Split(key, ".")
	if len(parts) == 1 {
		return c.root(), c.formatKey(parts[0])
	}

	curr := c.root()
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

// locateSection resolves the dotted key path relative to base section and returns the target section and the last key part.
// If intermediate sections do not exist, it creates them.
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
			// Path is blocked by a non-section value, overwrite it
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

	// Deep copy the root for COW
	newRoot := c.root().copy()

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
			// We need to copy this section too since we're modifying it
			copiedSec := next.copy()
			curr[k] = copiedSec
			curr = copiedSec
		} else {
			// Path is blocked by a non-section value, overwrite it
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
		return nil // Already watching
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
	ticker := time.NewTicker(2 * time.Second)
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
			if info.ModTime().After(lastMod) {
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

	// Create a new config to parse into, then swap the data
	newCfg := NewConfig()
	if err := newCfg.ParseFile(fname); err != nil {
		return err
	}

	c.data.Store(newCfg.root())
	return nil
}

// GetStringDefault returns the string value of the key, or a default value if not found.
func (c *Config) GetStringDefault(key string, defaultVal string) string {
	if v, ok := c.FetchString(key); ok {
		return v
	}
	return defaultVal
}

// GetIntDefault returns the int value of the key, or a default value if not found or invalid.
func (c *Config) GetIntDefault(key string, defaultVal int) int {
	if v, ok := c.FetchInt(key); ok {
		return v
	}
	return defaultVal
}

// GetBoolDefault returns the bool value of the key, or a default value if not found or invalid.
func (c *Config) GetBoolDefault(key string, defaultVal bool) bool {
	if v, ok := c.FetchBool(key); ok {
		return v
	}
	return defaultVal
}

// Has returns true if the key exists in the configuration.
func (c *Config) Has(key string) bool {
	sec, lastKey := c.resolvePath(key)
	if sec == nil {
		return false
	}
	_, ok := sec[lastKey]
	return ok
}

// Get returns the value of the key in the top level section.
func (c *Config) Get(key string) (interface{}, bool) {
	v, ok := c.root()[c.formatKey(key)]
	return v, ok
}

func (c *Config) formatKey(key string) string {
	if c.CaseSensitive {
		return key
	}
	return strings.ToLower(key)
}

// get retrieves a value from the configuration.
func (c *Config) get(key string) (interface{}, bool) {
	sec, lastKey := c.resolvePath(key)
	if sec == nil {
		return nil, false
	}
	v, ok := sec[lastKey]
	return v, ok
}

// GetString returns the string value of the key.
func (c *Config) GetString(key string) string {
	v, ok := c.get(key)
	if !ok {
		return ""
	}
	if s, ok := v.(string); ok {
		return s
	}
	return fmt.Sprint(v)
}

// GetInt returns the int value of the key.
func (c *Config) GetInt(key string) int {
	v, ok := c.get(key)
	if !ok {
		return 0
	}

	switch val := v.(type) {
	case int:
		return val
	case string:
		i, err := strconv.Atoi(val)
		if err == nil {
			return i
		}
	case float64:
		return int(val)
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
	v, ok := c.get(key)
	if !ok {
		return false
	}

	switch val := v.(type) {
	case bool:
		return val
	case string:
		b, err := strconv.ParseBool(val)
		if err == nil {
			return b
		}
	}
	return false
}

// GetFloat64 returns the float64 value of the key.
func (c *Config) GetFloat64(key string) float64 {
	v, ok := c.get(key)
	if !ok {
		return 0
	}

	switch val := v.(type) {
	case float64:
		return val
	case string:
		f, err := strconv.ParseFloat(val, 64)
		if err == nil {
			return f
		}
	case int:
		return float64(val)
	}
	return 0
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

// GetStringWithDefault returns the string value of the key, or defaultVal if not found or empty.
func (c *Config) GetStringWithDefault(key string, defaultVal string) string {
	if v := c.GetString(key); v != "" {
		return v
	}
	return defaultVal
}

// GetIntWithDefault returns the int value of the key, or defaultVal if not found.
func (c *Config) GetIntWithDefault(key string, defaultVal int) int {
	if v, ok := c.FetchInt(key); ok {
		return v
	}
	return defaultVal
}

// GetBoolWithDefault returns the bool value of the key, or defaultVal if not found.
func (c *Config) GetBoolWithDefault(key string, defaultVal bool) bool {
	if v, ok := c.FetchBool(key); ok {
		return v
	}
	return defaultVal
}

// GetDurationWithDefault returns the duration value of the key, or defaultVal if not found.
func (c *Config) GetDurationWithDefault(key string, defaultVal time.Duration) time.Duration {
	if v, ok := c.FetchDuration(key); ok {
		return v
	}
	return defaultVal
}

// FetchDuration returns the duration value and a boolean indicating if the key exists and is a valid duration.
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

// GetSection returns the section value of the key.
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

// GetSlice returns the slice of sections for the key.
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
	case *bool:
		return c.BindBool(key, t)
	case *float64:
		return c.BindFloat64(key, t)
	case *time.Duration:
		return c.BindDuration(key, t)
	case *[]string:
		return c.BindStrings(key, t)
	}

	return false
}

// BindString binds the key value to the target string.
func (c *Config) BindString(key string, target *string) bool {
	sec, lastKey := c.resolvePath(key)
	if sec == nil {
		return false
	}
	if v, ok := sec[lastKey]; ok {
		switch val := v.(type) {
		case string:
			*target = val
			return true
		default:
			*target = fmt.Sprintf("%v", v)
			return true
		}
	}
	return false
}

// BindInt binds the key value to the target int.
func (c *Config) BindInt(key string, target *int) bool {
	sec, lastKey := c.resolvePath(key)
	if sec == nil {
		return false
	}
	if v, ok := sec[lastKey]; ok {
		switch val := v.(type) {
		case int:
			*target = val
			return true
		case int64:
			*target = int(val)
			return true
		case string:
			i, err := strconv.Atoi(val)
			if err == nil {
				*target = i
				return true
			}
		}
	}
	return false
}

// BindBool binds the key value to the target bool.
func (c *Config) BindBool(key string, target *bool) bool {
	sec, lastKey := c.resolvePath(key)
	if sec == nil {
		return false
	}
	if v, ok := sec[lastKey]; ok {
		switch val := v.(type) {
		case bool:
			*target = val
			return true
		case string:
			b, err := strconv.ParseBool(val)
			if err == nil {
				*target = b
				return true
			}
		}
	}
	return false
}

// BindFloat64 binds the key value to the target float64.
func (c *Config) BindFloat64(key string, target *float64) bool {
	sec, lastKey := c.resolvePath(key)
	if sec == nil {
		return false
	}
	if v, ok := sec[lastKey]; ok {
		switch val := v.(type) {
		case float64:
			*target = val
			return true
		case string:
			f, err := strconv.ParseFloat(val, 64)
			if err == nil {
				*target = f
				return true
			}
		}
	}
	return false
}

// BindDuration binds the key value to the target duration.
func (c *Config) BindDuration(key string, target *time.Duration) bool {
	sec, lastKey := c.resolvePath(key)
	if sec == nil {
		return false
	}
	if v, ok := sec[lastKey]; ok {
		switch val := v.(type) {
		case time.Duration:
			*target = val
			return true
		case string:
			d, err := time.ParseDuration(val)
			if err == nil {
				*target = d
				return true
			}
		}
	}
	return false
}

// BindStrings binds the key value to the target string slice.
func (c *Config) BindStrings(key string, target *[]string) bool {
	sec, lastKey := c.resolvePath(key)
	if sec == nil {
		return false
	}
	res := sec.getStrings(lastKey)
	if res != nil {
		*target = res
		return true
	}
	return false
}

// FetchString returns the string value and a boolean indicating if the key exists.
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

// FetchInt returns the int value and a boolean indicating if the key exists and is a valid int.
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

// FetchBool returns the bool value and a boolean indicating if the key exists and is a valid bool.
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

// FetchFloat64 returns the float64 value and a boolean indicating if the key exists and is a valid float64.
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

// FetchStrings returns the string slice value and a boolean indicating if the key exists.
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

// NewConfig create a instance of Config
func NewConfig() *Config {
	conf := &Config{
		CaseSensitive: true,
	}
	conf.data.Store(make(section))
	return conf
}

// Load is a shorthand for NewConfig().ParseFile(path).
func Load(path string) (*Config, error) {
	c := NewConfig()
	if err := c.ParseFile(path); err != nil {
		return nil, err
	}
	return c, nil
}

// ParseFile opens the config file and parses it. 
// It supports common extensions like .cfg, .ini, .conf, etc.
func (c *Config) ParseFile(fileName string) error {
	absPath, err := filepath.Abs(fileName)
	if err == nil {
		c.mu.Lock()
		c.fileName = absPath
		c.mu.Unlock()
	}

	file, err := os.Open(fileName)
	if err != nil {
		return err
	}
	defer file.Close()

	// Parse into a new temporary root for COW
	tempRoot := make(section)
	p := &parser{
		config: &Config{CaseSensitive: c.CaseSensitive}, // temporary config for parser
		reader: bufio.NewReader(file),
	}
	p.config.data.Store(tempRoot)

	if err := p.parse(); err != nil {
		return err
	}

	c.data.Store(tempRoot)
	return nil
}

// parse config string
func (c *Config) ParseBytes(conf []byte) error {
	// Parse into a new temporary root for COW
	tempRoot := make(section)
	p := &parser{
		config: &Config{CaseSensitive: c.CaseSensitive},
		reader: bufio.NewReader(bytes.NewReader(conf)),
	}
	p.config.data.Store(tempRoot)

	if err := p.parse(); err != nil {
		return err
	}

	c.data.Store(tempRoot)
	return nil
}

/*
* return all key-value in map
 */
func (c *Config) GetAllConfigOptions() section {
	return c.root()
}

func (p *parser) getCurrentSection(currentLevel int) (section, error) {
	levelCount := len(p.order)
	if currentLevel > levelCount {
		return nil, fmt.Errorf("syntax error: please check indentation.")
	}

	return p.order[currentLevel-1], nil
}

// update the level if already exist, or add a new level
func (p *parser) updateOrAddLevel(currentLevel int, newSection section) (section, error) {
	levelCount := len(p.order)
	if currentLevel > levelCount {
		return nil, fmt.Errorf("syntax error: please check indentation.")
	}

	if currentLevel < levelCount {
		//update
		p.order[currentLevel] = newSection
		// Reset deeper levels to maintain correct state for future sibling sections
		p.order = p.order[:currentLevel+1]
	} else if currentLevel == levelCount {
		//new level
		p.order = append(p.order, newSection)
	}

	return newSection, nil
}

func (p *parser) parse() error {
	root := p.config.root()
	p.order = []section{root}
	p.currentSection = root
	p.scopeStack = []section{root}

	for {
		p.line++
		row, err := p.reader.ReadString('\n')
		if err != nil && err != io.EOF {
			return err
		}

		if p.inMultiline {
			if done := p.handleMultiline(row, err); done {
				if err == io.EOF {
					break
				}
				continue
			}
		}

		if err == io.EOF && len(row) == 0 {
			break
		}

		row = strings.TrimRight(row, "\r\n")
		if p.shouldSkip(row) {
			if err == io.EOF {
				break
			}
			continue
		}

		if strings.Contains(row, "${") {
			row = expandEnv(row)
		}

		// Indentation support
		currentLevel, _ := getTabCount(row)
		currentLevel++ // level 1 is 0 spaces

		if sectionFromLevel, err := p.getCurrentSection(currentLevel); err == nil {
			p.currentSection = sectionFromLevel
		}

		// If we are at level 1 and the current line is an assignment,
		// and the current section is root, but we have a section in p.order[1],
		// it means we are in an INI-style section.
		if currentLevel == 1 && !strings.HasPrefix(strings.TrimSpace(row), "[") && len(p.order) > 1 {
			p.currentSection = p.order[len(p.order)-1]
		}

		row = strings.TrimSpace(row)

		if err := p.handleLine(row, currentLevel); err != nil {
			return err
		}

		if err == io.EOF {
			break
		}
	}
	return nil
}

type parser struct {
	config          *Config
	reader          *bufio.Reader
	line            int
	inMultiline     bool
	multilineKey    string
	multilineVal    strings.Builder
	multilineQuotes string
	multilineBase   section
	currentSection  section
	scopeStack      []section
	order           []section
}

func (p *parser) shouldSkip(row string) bool {
	rowNospace := strings.TrimSpace(row)
	return len(rowNospace) == 0 || strings.HasPrefix(rowNospace, "#") || strings.HasPrefix(rowNospace, ";")
}

func (p *parser) handleMultiline(row string, err error) bool {
	trimmedRow := strings.TrimRight(row, "\r\n")
	if strings.TrimSpace(trimmedRow) == p.multilineQuotes || err == io.EOF {
		targetSec, lastKey := p.config.locateSection(p.multilineBase, p.config.formatKey(p.multilineKey))
		targetSec[lastKey] = strings.TrimRight(p.multilineVal.String(), "\n")
		p.inMultiline = false
		p.multilineVal.Reset()
		p.multilineKey = ""
		p.multilineQuotes = ""
		p.multilineBase = nil
		return true
	}
	p.multilineVal.WriteString(row)
	return false
}

func (p *parser) handleLine(row string, currentLevel int) error {
	if row == "" {
		return nil
	}

	// Handle Brace Scopes
	if row == "}" {
		if len(p.scopeStack) > 1 {
			p.scopeStack = p.scopeStack[:len(p.scopeStack)-1]
			p.currentSection = p.scopeStack[len(p.scopeStack)-1]
		}
		return nil
	}

	if strings.HasSuffix(row, "{") {
		key := strings.TrimSpace(row[:len(row)-1])
		if key != "" {
			newSec := section{}
			baseSec := p.scopeStack[len(p.scopeStack)-1]
			targetSec, lastKey := p.config.locateSection(baseSec, p.config.formatKey(key))
			targetSec[lastKey] = newSec
			
			p.scopeStack = append(p.scopeStack, newSec)
			p.currentSection = newSec
			p.updateOrAddLevel(currentLevel, newSec)
			return nil
		}
	}

	// Inline comments
	row = p.stripComment(row)
	if row == "" {
		return nil
	}

	// Check for Multiline Start
	if index := strings.Index(row, "="); index >= 0 {
		val := strings.TrimSpace(row[index+1:])
		if val == "'''" || val == "\"\"\"" {
			key := strings.TrimSpace(row[:index])
			p.inMultiline = true
			p.multilineKey = key
			p.multilineQuotes = val
			p.multilineBase = p.currentSection
			if currentLevel == 1 || (strings.Contains(key, ".") && len(p.scopeStack) == 1) {
				p.multilineBase = p.config.root()
			}
			return nil
		}
	}

	if strings.HasPrefix(row, "[[") && strings.HasSuffix(row, "]]") {
		return p.handleSliceSection(row, currentLevel)
	} else if strings.HasPrefix(row, "[") && strings.HasSuffix(row, "]") {
		return p.handleSection(row, currentLevel)
	} else if index := strings.Index(row, "="); index >= 0 {
		return p.handleAssignment(row, index, currentLevel)
	}

	return nil
}

func (p *parser) stripComment(row string) string {
	if row == "" {
		return ""
	}

	var inQuote bool
	var quoteChar byte

	for i := 0; i < len(row); i++ {
		char := row[i]
		if (char == '"' || char == '\'') && (i == 0 || row[i-1] != '\\') {
			if !inQuote {
				inQuote = true
				quoteChar = char
			} else if char == quoteChar {
				inQuote = false
			}
			continue
		}

		if !inQuote && (char == '#' || char == ';') {
			// Found a comment outside of quotes
			return strings.TrimSpace(row[:i])
		}
	}
	return strings.TrimSpace(row)
}

func (p *parser) handleSliceSection(row string, currentLevel int) error {
	key := strings.TrimSpace(row[2 : len(row)-2])
	key = p.stripQuotes(key)
	newSec := section{}
	p.updateOrAddLevel(currentLevel, newSec)
	
	baseSec := p.currentSection
	if (strings.Contains(key, ".") && len(p.scopeStack) == 1) {
		baseSec = p.config.root()
	}
	targetSec, lastKey := p.config.locateSection(baseSec, p.config.formatKey(key))
	
	var newSlice []section
	if val, ok := targetSec[lastKey]; ok {
		if s, ok := val.([]section); ok {
			newSlice = append(s, newSec)
		} else {
			newSlice = []section{newSec}
		}
	} else {
		newSlice = []section{newSec}
	}
	targetSec[lastKey] = newSlice
	p.currentSection = newSec
	return nil
}

func (p *parser) handleSection(row string, currentLevel int) error {
	key := strings.TrimSpace(row[1 : len(row)-1])
	key = p.stripQuotes(key)
	newSec := section{}
	p.updateOrAddLevel(currentLevel, newSec)
	
	baseSec := p.currentSection
	if (strings.Contains(key, ".") && len(p.scopeStack) == 1) {
		baseSec = p.config.root()
	}
	targetSec, lastKey := p.config.locateSection(baseSec, p.config.formatKey(key))
	targetSec[lastKey] = newSec
	p.currentSection = newSec
	return nil
}

func (p *parser) handleAssignment(row string, index int, currentLevel int) error {
	val := strings.TrimSpace(row[index+1:])
	val = p.stripQuotes(val)
	key := strings.TrimSpace(row[:index])
	
	baseSec := p.currentSection
	if (strings.Contains(key, ".") && len(p.scopeStack) == 1) {
		baseSec = p.config.root()
	}
	targetSec, lastKey := p.config.locateSection(baseSec, p.config.formatKey(key))
	targetSec[lastKey] = val
	return nil
}

func (p *parser) stripQuotes(s string) string {
	if len(s) >= 2 && ((s[0] == '"' && s[len(s)-1] == '"') || (s[0] == '\'' && s[len(s)-1] == '\'')) {
		return s[1 : len(s)-1]
	}
	return s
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
	if err := c.writeSection(&builder, c.root(), ""); err != nil {
		return "", err
	}
	return builder.String(), nil
}

// SchemaRule defines validation constraints for a configuration key.
type SchemaRule struct {
	Type     string // Supported types: "string", "int", "bool", "float64", "section", "slice"
	Required bool
}

// Schema is a map of dotted paths to their validation rules.
type Schema map[string]SchemaRule

func (c *Config) writeSection(w *strings.Builder, sec section, prefix string) error {
	// Separate values and sub-sections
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

// Validate checks the configuration against the provided schema.
// Returns an error if any required key is missing or type mismatch occurs.
func (c *Config) Validate(schema Schema) error {
	for path, rule := range schema {
		sec, lastKey := c.resolvePath(path)

		// Check existence
		val, exists := sec[lastKey]
		if !exists || sec == nil {
			if rule.Required {
				return fmt.Errorf("validation error: required key '%s' is missing", path)
			}
			continue
		}

		// Check type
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
				// already cached or set as int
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
				// already cached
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
				// already cached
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
