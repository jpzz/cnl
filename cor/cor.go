package cor

import (
	"cnl/cfg"
	"cnl/log"
	"strings"
	"sync"
)

var (
	globalConfig *cfg.Config
	mu           sync.RWMutex
)

// Init initializes the core module with a config file.
func Init(configFile string) error {
	mu.Lock()
	defer mu.Unlock()

	c, err := cfg.Load(configFile)
	if err != nil {
		return err
	}
	globalConfig = c

	// 自动初始化日志
	logOpts := log.LogOpts{
		Level:         log.InfoLevel,
		EnableConsole: true,
	}

	if levelStr := c.GetString("log.level"); levelStr != "" {
		switch strings.ToLower(levelStr) {
		case "debug":
			logOpts.Level = log.DebugLevel
		case "info":
			logOpts.Level = log.InfoLevel
		case "warn":
			logOpts.Level = log.WarnLevel
		case "error":
			logOpts.Level = log.ErrorLevel
		}
	}

	logOpts.LogFile = c.GetString("log.file")
	logOpts.EnableCaller = c.GetBool("log.caller")
	logOpts.Async = c.GetBool("log.async")

	if err := log.Init(logOpts); err != nil {
		// 如果初始化失败，至少保持默认控制台日志
		log.Errorf("Failed to initialize logger: %v", err)
	}

	return nil
}

func config() *cfg.Config {
	mu.RLock()
	defer mu.RUnlock()
	if globalConfig == nil {
		// 返回一个空的 Config 对象以防止 panic
		return cfg.NewConfig()
	}
	return globalConfig
}

// ConfigInstance returns the global configuration instance.
func ConfigInstance() *cfg.Config {
	return config()
}

// Config Accessors
func GetString(key string) string              { return config().GetString(key) }
func GetInt(key string) int                    { return config().GetInt(key) }
func GetBool(key string) bool                  { return config().GetBool(key) }
func GetFloat64(key string) float64            { return config().GetFloat64(key) }
func GetSection(key string) (*cfg.Config, bool) { return config().GetSection(key) }
func GetSlice(key string) ([]*cfg.Config, bool) { return config().GetSlice(key) }
func Bind(key string, target any) bool         { return config().Bind(key, target) }

// Log Accessors
func Debug(msg string)                         { log.Debug(msg) }
func Debugf(format string, args ...any)        { log.Debugf(format, args...) }
func Info(msg string)                          { log.Info(msg) }
func Infof(format string, args ...any)         { log.Infof(format, args...) }
func Warn(msg string)                          { log.Warn(msg) }
func Warnf(format string, args ...any)         { log.Warnf(format, args...) }
func Error(msg string)                         { log.Error(msg) }
func Errorf(format string, args ...any)        { log.Errorf(format, args...) }
func Fatal(msg string)                         { log.Fatal(msg) }
func Fatalf(format string, args ...any)        { log.Fatalf(format, args...) }

// SetLogLevel sets the global log level.
func SetLogLevel(level log.Level) {
	log.SetLevel(level)
}

// Close closes the default logger.
func Close() error {
	return log.Close()
}

// NewLogger creates a new logger instance via the facade.
func NewLogger(opts log.LogOpts) (*log.Logger, error) {
	return log.NewLogger(opts)
}
