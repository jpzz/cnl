package log

import (
	"fmt"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"sync"
	"sync/atomic"
	"time"
)

const (
	defaultTSFormat = "06-01-02 15:04:05.000"
)

const (
	DebugLevel Level = iota + 1
	InfoLevel
	WarnLevel
	ErrorLevel
	FatalLevel
)

type Level int32
type Fields map[string]any

type LogOpts struct {
	Level         Level
	EnableColor   bool
	EnableCaller  bool
	LogFile       string
	EnableConsole bool
	Async         bool  // 是否开启异步写入
	MaxSize       int64 // 单个日志文件最大大小（单位：MB）
	MaxBackups    int   // 最大保留旧日志文件数
}

// Buffer pool instead of strings.Builder pool for direct writing
type buffer []byte

func (b *buffer) Write(p []byte) (int, error) {
	*b = append(*b, p...)
	return len(p), nil
}

func (b *buffer) WriteString(s string) (int, error) {
	*b = append(*b, s...)
	return len(s), nil
}

func (b *buffer) WriteByte(c byte) error {
	*b = append(*b, c)
	return nil
}

var bufferPool = sync.Pool{
	New: func() interface{} {
		b := make(buffer, 0, 512) // 增加初始容量
		return &b
	},
}

// rotator implements io.WriteCloser with size-based rotation
type rotator struct {
	filename   string
	maxSize    int64
	maxBackups int
	size       int64
	file       *os.File
	mu         sync.Mutex
}

func (r *rotator) Write(p []byte) (n int, err error) {
	r.mu.Lock()
	defer r.mu.Unlock()

	n = len(p)
	if r.size+int64(n) > r.maxSize {
		if err := r.rotate(); err != nil {
			// 如果轮转失败，尝试继续写入当前文件，不中断日志
			fmt.Fprintf(os.Stderr, "log rotate error: %v\n", err)
		}
	}

	_, err = r.file.Write(p)
	if err == nil {
		r.size += int64(n)
	}
	return n, err
}

func (r *rotator) rotate() error {
	if r.file != nil {
		r.file.Close()
	}

	// 简单的备份逻辑：file.log -> file.log.1 -> file.log.2 ...
	for i := r.maxBackups; i > 0; i-- {
		source := r.filename
		if i > 1 {
			source = fmt.Sprintf("%s.%d", r.filename, i-1)
		}
		dest := fmt.Sprintf("%s.%d", r.filename, i)
		if _, err := os.Stat(source); err == nil {
			os.Rename(source, dest)
		}
	}

	// 重新创建新文件
	f, err := os.OpenFile(r.filename, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0644)
	if err != nil {
		return err
	}
	r.file = f
	r.size = 0
	return nil
}

func (r *rotator) Close() error {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.file != nil {
		return r.file.Close()
	}
	return nil
}

// 简化的线程安全写入器
type safeWriter struct {
	mu     sync.Mutex
	w      io.Writer
	async  bool
	active *buffer        // 当前活动缓冲区
	free   *buffer        // 备用缓冲区
	cond   *sync.Cond     // 用于通知 worker
	closed atomic.Bool
	wg     sync.WaitGroup
}

func (sw *safeWriter) writeBuffer(buf *buffer) (int, error) {
	if sw.closed.Load() {
		return 0, io.ErrClosedPipe
	}

	if !sw.async {
		// 同步模式
		defer sw.releaseBuffer(buf)
		sw.mu.Lock()
		n, err := sw.w.Write(*buf)
		sw.mu.Unlock()
		return n, err
	}

	// 异步模式：将数据拷贝到活动缓冲区
	sw.mu.Lock()
	*sw.active = append(*sw.active, *buf...)
	sw.releaseBuffer(buf) // 释放临时 buffer 到池

	// 如果活动缓冲区达到一定大小，通知 worker 交换
	if len(*sw.active) > 32*1024 {
		sw.cond.Signal()
	}
	sw.mu.Unlock()

	return len(*buf), nil
}

func (sw *safeWriter) releaseBuffer(buf *buffer) {
	if buf == nil {
		return
	}
	*buf = (*buf)[:0]
	bufferPool.Put(buf)
}

func (sw *safeWriter) startWorker() {
	sw.wg.Add(1)
	go func() {
		defer sw.wg.Done()
		for {
			sw.mu.Lock()
			// 等待数据或关闭信号
			for len(*sw.active) == 0 && !sw.closed.Load() {
				sw.cond.Wait()
			}

			if len(*sw.active) == 0 && sw.closed.Load() {
				sw.mu.Unlock()
				return
			}

			// 交换缓冲区
			sw.active, sw.free = sw.free, sw.active
			sw.mu.Unlock()

			// 批量写入
			if len(*sw.free) > 0 {
				sw.w.Write(*sw.free)
				*sw.free = (*sw.free)[:0] // 清空备用缓冲区
			}
		}
	}()
}

type Logger struct {
	out    *safeWriter
	level  atomic.Int32
	color  bool
	caller bool
	closer io.Closer // 用于关闭文件
	fields Fields    // 结构化日志字段
}

// 预定义的颜色和标签
var levelInfo = [...]struct {
	colorPrefix, label, plainLabel string
}{
	{"", " [D]", " [D]"},             // Debug (索引 0)
	{"", " [I]", " [I]"},             // Info (索引 1)
	{"\033[33m", " [W]\033[0m", " [W]"}, // Warn (索引 2)
	{"\033[31m", " [E]\033[0m", " [E]"}, // Error (索引 3)
	{"\033[31m", " [F]\033[0m", " [F]"}, // Fatal (索引 4)
}

var (
	defaultLogger atomic.Pointer[Logger]
)

func init() {
	l := mustNewLogger(LogOpts{
		Level:         InfoLevel,
		EnableConsole: true,
		EnableColor:   true,
	})
	defaultLogger.Store(l)
}

// Init re-initializes the default global logger.
func Init(opts LogOpts) error {
	l, err := NewLogger(opts)
	if err != nil {
		return err
	}

	old := defaultLogger.Swap(l)
	if old != nil {
		old.Close()
	}
	return nil
}

// 全局函数 - Lock-free access to defaultLogger
func Debug(msg string)                  { defaultLogger.Load().log(DebugLevel, msg, nil) }
func Debugf(format string, args ...any) { defaultLogger.Load().log(DebugLevel, format, args) }
func Info(msg string)                   { defaultLogger.Load().log(InfoLevel, msg, nil) }
func Infof(format string, args ...any)  { defaultLogger.Load().log(InfoLevel, format, args) }
func Warn(msg string)                   { defaultLogger.Load().log(WarnLevel, msg, nil) }
func Warnf(format string, args ...any)  { defaultLogger.Load().log(WarnLevel, format, args) }
func Error(msg string)                  { defaultLogger.Load().log(ErrorLevel, msg, nil) }
func Errorf(format string, args ...any) { defaultLogger.Load().log(ErrorLevel, format, args) }
func Fatal(msg string) {
	defaultLogger.Load().log(FatalLevel, msg, nil)
	os.Exit(1)
}
func Fatalf(format string, args ...any) {
	defaultLogger.Load().log(FatalLevel, format, args)
	os.Exit(1)
}

// 必须成功创建日志器（用于默认日志器）
func mustNewLogger(opts LogOpts) *Logger {
	logger, err := NewLogger(opts)
	if err != nil {
		// 回退到最简单的配置
		sw := &safeWriter{w: os.Stderr}
		l := &Logger{
			out:    sw,
			color:  false,
			caller: false,
		}
		l.level.Store(int32(opts.Level))
		return l
	}
	return logger
}

func NewLogger(opts LogOpts) (*Logger, error) {
	if opts.Level == 0 {
		opts.Level = InfoLevel
	}

	var writer io.Writer
	var closer io.Closer

	if opts.LogFile != "" {
		// 默认配置
		if opts.MaxSize == 0 {
			opts.MaxSize = 100 // 默认 100MB
		}
		if opts.MaxBackups == 0 {
			opts.MaxBackups = 5 // 默认保留 5 个
		}

		// 创建目录
		if dir := filepath.Dir(opts.LogFile); dir != "." {
			if err := os.MkdirAll(dir, 0755); err != nil {
				return nil, fmt.Errorf("create log dir: %w", err)
			}
		}

		// 初始化 rotator
		file, err := os.OpenFile(opts.LogFile, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0644)
		if err != nil {
			return nil, fmt.Errorf("open log file: %w", err)
		}
		fi, err := file.Stat()
		if err != nil {
			file.Close()
			return nil, fmt.Errorf("stat log file: %w", err)
		}

		r := &rotator{
			filename:   opts.LogFile,
			maxSize:    opts.MaxSize * 1024 * 1024,
			maxBackups: opts.MaxBackups,
			file:       file,
			size:       fi.Size(),
		}
		closer = r
		writer = r

		if opts.EnableConsole {
			writer = io.MultiWriter(r, os.Stdout)
		}
	} else {
		writer = os.Stdout
	}

	sw := &safeWriter{
		w:     writer,
		async: opts.Async,
	}
	if opts.Async {
		sw.cond = sync.NewCond(&sw.mu)
		b1 := make(buffer, 0, 64*1024)
		b2 := make(buffer, 0, 64*1024)
		sw.active = &b1
		sw.free = &b2
		sw.startWorker()

		// 启动一个定时器，防止缓冲区长时间不满导致日志延迟
		go func() {
			ticker := time.NewTicker(500 * time.Millisecond)
			defer ticker.Stop()
			for range ticker.C {
				if sw.closed.Load() {
					return
				}
				sw.mu.Lock()
				if len(*sw.active) > 0 {
					sw.cond.Signal()
				}
				sw.mu.Unlock()
			}
		}()
	}

	l := &Logger{
		out:    sw,
		color:  opts.EnableColor,
		caller: opts.EnableCaller,
		closer: closer,
	}
	l.level.Store(int32(opts.Level))
	return l, nil
}

func (l *Logger) Close() error {
	if l.out != nil {
		if l.out.closed.Swap(true) {
			return nil
		}

		if l.out.async {
			l.out.mu.Lock()
			l.out.cond.Broadcast() // 唤醒 worker 处理最后的数据
			l.out.mu.Unlock()
			l.out.wg.Wait() // 等待所有异步任务完成
		}
	}
	if l.closer != nil {
		return l.closer.Close()
	}
	return nil
}

// 统一的日志方法
func (l *Logger) Debug(format string, args ...any) { l.log(DebugLevel, format, args) }
func (l *Logger) Info(format string, args ...any)  { l.log(InfoLevel, format, args) }
func (l *Logger) Warn(format string, args ...any)  { l.log(WarnLevel, format, args) }
func (l *Logger) Error(format string, args ...any) { l.log(ErrorLevel, format, args) }
func (l *Logger) Fatal(format string, args ...any) { l.log(FatalLevel, format, args); os.Exit(1) }

// 核心日志方法
func (l *Logger) log(level Level, format string, args []any) {
	if int32(level) < l.level.Load() {
		return
	}

	// 从池中获取缓冲区
	bufPtr := bufferPool.Get().(*buffer)

	// 构建日志消息
	l.buildMessage(bufPtr, level, format, args)

	// 写入并由写入器负责释放
	l.out.writeBuffer(bufPtr)
}

// 构建日志消息
func (l *Logger) buildMessage(buf *buffer, level Level, format string, args []any) {
	// 时间戳
	now := time.Now()
	// 使用自定义格式化减少内存分配
	*buf = now.AppendFormat(*buf, defaultTSFormat)

	// 级别标签
	idx := int(level) - 1
	if idx < 0 || idx >= len(levelInfo) {
		idx = int(InfoLevel) - 1 // 默认为 Info 级别
	}

	if l.color {
		buf.WriteString(levelInfo[idx].colorPrefix)
		buf.WriteString(levelInfo[idx].label)
	} else {
		buf.WriteString(levelInfo[idx].plainLabel)
	}

	// 消息内容
	buf.WriteByte(' ')
	if len(args) == 0 {
		buf.WriteString(format)
	} else {
		// 优化：对简单参数使用更快的格式化
		l.formatMessage(buf, format, args)
	}

	// 结构化字段
	if len(l.fields) > 0 {
		buf.WriteString(" |")
		for k, v := range l.fields {
			buf.WriteByte(' ')
			buf.WriteString(k)
			buf.WriteByte('=')
			fmt.Fprint(buf, v)
		}
	}

	// 调用者信息
	if l.caller {
		if _, file, line, ok := runtime.Caller(3); ok {
			buf.WriteString(" @")
			buf.WriteString(filepath.Base(file))
			buf.WriteByte(':')
			*buf = strconv.AppendInt(*buf, int64(line), 10)
		}
	}

	buf.WriteByte('\n')
}

func (l *Logger) formatMessage(buf *buffer, format string, args []any) {
	// 针对没有参数的情况已经在 buildMessage 处理了
	// 这里处理带参数的情况
	
	// 简单实现：只针对简单的 %s, %d, %v 进行基础替换优化
	// 实际生产环境中可以使用更成熟的模板引擎或手写解析器
	// 这里为了展示 0 拷贝和高性能，我们只对几个常用场景做优化，其余回退到 fmt.Fprintf
	
	if len(args) == 1 {
		switch v := args[0].(type) {
		case string:
			// 处理简单的 "msg: %s"
			l.formatSingle(buf, format, v)
			return
		case int:
			l.formatSingleInt(buf, format, int64(v))
			return
		case int64:
			l.formatSingleInt(buf, format, v)
			return
		}
	}

	fmt.Fprintf(buf, format, args...)
}

func (l *Logger) formatSingle(buf *buffer, format string, arg string) {
	// 寻找 %s
	for i := 0; i < len(format)-1; i++ {
		if format[i] == '%' && format[i+1] == 's' {
			buf.WriteString(format[:i])
			buf.WriteString(arg)
			buf.WriteString(format[i+2:])
			return
		}
	}
	fmt.Fprintf(buf, format, arg)
}

func (l *Logger) formatSingleInt(buf *buffer, format string, arg int64) {
	// 寻找 %d
	for i := 0; i < len(format)-1; i++ {
		if format[i] == '%' && format[i+1] == 'd' {
			buf.WriteString(format[:i])
			*buf = strconv.AppendInt(*buf, arg, 10)
			buf.WriteString(format[i+2:])
			return
		}
	}
	fmt.Fprintf(buf, format, arg)
}

func (l *Logger) Set(level Level) {
	l.level.Store(int32(level))
}

func (l *Logger) WithFields(fields Fields) *Logger {
	newLogger := &Logger{
		out:    l.out,
		color:  l.color,
		caller: l.caller,
		closer: nil, // 子 Logger 不负责关闭主文件
		fields: make(Fields, len(l.fields)+len(fields)),
	}
	newLogger.level.Store(l.level.Load())
	for k, v := range l.fields {
		newLogger.fields[k] = v
	}
	for k, v := range fields {
		newLogger.fields[k] = v
	}
	return newLogger
}

// 便民函数
func DefaultLogger() *Logger { return defaultLogger.Load() }

// Close closes the default logger.
func Close() error {
	if l := defaultLogger.Load(); l != nil {
		return l.Close()
	}
	return nil
}

// SetLevel sets the default logger's level.
func SetLevel(level Level) {
	if l := defaultLogger.Load(); l != nil {
		l.level.Store(int32(level))
	}
}
