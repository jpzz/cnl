package cor

import (
	"cnl/cfg"
	"cnl/log"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
)

var (
	defaultKernel = &Kernel{}
)

// Kernel represents the cnl application kernel.
type Kernel struct {
	mu           sync.RWMutex
	globalConfig atomic.Pointer[cfg.Config]
	components   []Component
}

// Component defines the interface for cnl components.
type Component interface {
	Name() string
	Init(c *cfg.Config) error
	Close() error
}

// Init initializes the default kernel.
func Init(configFile string) error {
	return defaultKernel.Init(configFile)
}

// Init initializes the kernel with a config file.
func (k *Kernel) Init(configFile string) error {
	k.mu.Lock()
	defer k.mu.Unlock()

	// Clean up old state
	if old := k.globalConfig.Load(); old != nil {
		old.StopWatch()
	}

	// Set built-in env vars for use in config
	if exe, err := os.Executable(); err == nil {
		os.Setenv("EXE_DIR", filepath.Dir(exe))
	}
	if absConfig, err := filepath.Abs(configFile); err == nil {
		os.Setenv("CONF_DIR", filepath.Dir(absConfig))
	}

	c, err := cfg.Load(configFile)
	if err != nil {
		return err
	}
	k.globalConfig.Store(c)

	// Always ensure log component is first if not already present
	foundLog := false
	for _, comp := range k.components {
		if comp.Name() == "log" {
			foundLog = true
			break
		}
	}
	if !foundLog {
		k.components = append([]Component{&logComponent{}}, k.components...)
	}

	// Initialize components
	for _, comp := range k.components {
		if err := comp.Init(c); err != nil {
			return fmt.Errorf("failed to init component %s: %w", comp.Name(), err)
		}
	}

	// Enable hot reload
	_ = c.Watch()
	c.AddReloadCallback(func() {
		k.mu.RLock()
		defer k.mu.RUnlock()
		curr := k.globalConfig.Load()
		for _, comp := range k.components {
			_ = comp.Init(curr)
		}
	})

	return nil
}

// RegisterComponent registers a component to the default kernel.
func RegisterComponent(comp Component) {
	defaultKernel.RegisterComponent(comp)
}

// RegisterComponent registers a component to the kernel.
func (k *Kernel) RegisterComponent(comp Component) {
	k.mu.Lock()
	defer k.mu.Unlock()
	k.components = append(k.components, comp)
}

type logComponent struct{}

func (l *logComponent) Name() string { return "log" }

func (l *logComponent) Init(c *cfg.Config) error {
	logOpts := log.LogOpts{
		Level:         log.InfoLevel,
		EnableConsole: c.GetBoolDefault("log.console", true),
		EnableColor:   c.GetBoolDefault("log.color", true),
	}

	// Helper to parse level string
	parseLevel := func(s string, defaultLevel log.Level) log.Level {
		switch strings.ToLower(s) {
		case "debug":
			return log.DebugLevel
		case "info":
			return log.InfoLevel
		case "warn":
			return log.WarnLevel
		case "error":
			return log.ErrorLevel
		case "fatal":
			return log.FatalLevel
		}
		return defaultLevel
	}

	// 优先尝试绑定多输出流配置
	if streams, ok := c.GetSlice("log.streams"); ok {
		for _, s := range streams {
			var opts log.StreamOpts
			if s.Bind("", &opts) {
				// Manually handle level if it's a string in config
				if levelStr := s.GetString("level"); levelStr != "" {
					opts.Level = parseLevel(levelStr, logOpts.Level)
				}
				// 兼容 file 和 path 字段
				if opts.File == "" {
					opts.File = s.GetString("path")
				}
				logOpts.Streams = append(logOpts.Streams, opts)
			}
		}
	}

	// 如果没有多流配置，尝试回退到单文件配置
	if len(logOpts.Streams) == 0 {
		if levelStr := c.GetString("log.level"); levelStr != "" {
			logOpts.Level = parseLevel(levelStr, log.InfoLevel)
		}

		// 兼容 log.file 和 log.path
		logOpts.LogFile = c.GetStringDefault("log.path", c.GetString("log.file"))
		logOpts.EnableCaller = c.GetBool("log.caller")
		logOpts.Async = c.GetBool("log.async")
		logOpts.MaxSize = int64(c.GetInt("log.max_size"))
		logOpts.MaxBackups = c.GetInt("log.max_backups")
		logOpts.MaxQueueSize = c.GetInt("log.max_queue_size")
	} else {
		// 即使有多流配置，全局开关依然有效
		logOpts.EnableCaller = c.GetBool("log.caller")
		logOpts.Async = c.GetBool("log.async")
		logOpts.MaxQueueSize = c.GetInt("log.max_queue_size")
		if levelStr := c.GetString("log.level"); levelStr != "" {
			logOpts.Level = parseLevel(levelStr, logOpts.Level)
		}
	}

	return log.Init(logOpts)
}

func (l *logComponent) Close() error {
	log.Flush()
	return log.Close()
}

func (k *Kernel) config() *cfg.Config {
	c := k.globalConfig.Load()
	if c == nil {
		return cfg.NewConfig()
	}
	return c
}

// ConfigInstance returns the default kernel's config.
func ConfigInstance() *cfg.Config {
	return defaultKernel.config()
}

// Config Accessors
func GetString(key string) string              { return defaultKernel.config().GetString(key) }
func GetInt(key string) int                    { return defaultKernel.config().GetInt(key) }
func GetBool(key string) bool                  { return defaultKernel.config().GetBool(key) }
func GetFloat64(key string) float64            { return defaultKernel.config().GetFloat64(key) }
func GetSection(key string) (*cfg.Config, bool) { return defaultKernel.config().GetSection(key) }
func GetSlice(key string) ([]*cfg.Config, bool) { return defaultKernel.config().GetSlice(key) }
func Bind(key string, target any) bool         { return defaultKernel.config().Bind(key, target) }

// Log Accessors
func Debug(msg string)                  { log.Debug(msg) }
func Debugf(format string, args ...any) { log.Debugf(format, args...) }
func Info(msg string)                   { log.Info(msg) }
func Infof(format string, args ...any)  { log.Infof(format, args...) }
func Warn(msg string)                   { log.Warn(msg) }
func Warnf(format string, args ...any)  { log.Warnf(format, args...) }
func Error(msg string)                  { log.Error(msg) }
func Errorf(format string, args ...any) { log.Errorf(format, args...) }
func Fatal(msg string)                  { log.Fatal(msg) }
func Fatalf(format string, args ...any) { log.Fatalf(format, args...) }

// SetLogLevel sets the default logger's level.
func SetLogLevel(level log.Level) {
	log.SetLevel(level)
}

// Close closes the default kernel.
func Close() error {
	return defaultKernel.Close()
}

// Close closes all components in reverse order.
func (k *Kernel) Close() error {
	k.mu.Lock()
	defer k.mu.Unlock()

	var errs []string
	for i := len(k.components) - 1; i >= 0; i-- {
		if err := k.components[i].Close(); err != nil {
			errs = append(errs, fmt.Errorf("component %s close error: %w", k.components[i].Name(), err).Error())
		}
	}

	if old := k.globalConfig.Load(); old != nil {
		old.StopWatch()
	}

	if len(errs) > 0 {
		return fmt.Errorf("close errors: %s", strings.Join(errs, "; "))
	}
	return nil
}

// NewLogger creates a new logger instance via the facade.
func NewLogger(opts log.LogOpts) (*log.Logger, error) {
	return log.NewLogger(opts)
}
