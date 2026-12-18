// Package logging 提供 FeiCraft 应用级结构化日志、脱敏与跨平台文件输出。
package logging

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"sync"

	"gopkg.in/natefinch/lumberjack.v2"
)

const (
	// DefaultLevel 是未配置环境变量或命令行参数时的日志级别。
	DefaultLevel = "info"
	// DefaultMaxSizeMB 是单个日志文件轮转前的最大兆字节数。
	DefaultMaxSizeMB = 5
	// DefaultMaxBackups 是保留的历史日志文件数量。
	DefaultMaxBackups = 3
	defaultFilename   = "feicraft.log"
	redacted          = "[已脱敏]"
)

// Options 配置应用日志。Console 为空时写 stderr；Dir 为空时使用平台默认目录。
// DisableFile/DisableConsole 供无画面测试与嵌入场景使用。
type Options struct {
	Level          string
	Dir            string
	Filename       string
	Console        io.Writer
	DisableFile    bool
	DisableConsole bool
	MaxSizeMB      int
	MaxBackups     int
}

// Logger 同时持有文件与控制台处理器；内嵌 *slog.Logger 以便直接使用标准 API。
type Logger struct {
	*slog.Logger
	level *slog.LevelVar
	file  *lumberjack.Logger
	once  sync.Once
	err   error
}

var (
	defaultMu     sync.RWMutex
	defaultLogger = newConsoleLogger(os.Stderr)
)

func newConsoleLogger(w io.Writer) *Logger {
	level := &slog.LevelVar{}
	level.Set(slog.LevelInfo)
	return &Logger{
		Logger: slog.New(slog.NewTextHandler(w, &slog.HandlerOptions{Level: level, ReplaceAttr: replaceAttr})),
		level:  level,
	}
}

// New 创建日志器。文件为 JSON Lines，控制台为可读文本；两者共享级别并强制脱敏。
func New(opts Options) (*Logger, error) {
	levelText := strings.TrimSpace(opts.Level)
	if levelText == "" {
		levelText = strings.TrimSpace(os.Getenv("FEICRAFT_LOG_LEVEL"))
	}
	if levelText == "" {
		levelText = DefaultLevel
	}
	level, err := ParseLevel(levelText)
	if err != nil {
		return nil, err
	}
	levelVar := &slog.LevelVar{}
	levelVar.Set(level)

	console := opts.Console
	if console == nil {
		console = os.Stderr
	}
	if opts.DisableConsole {
		console = io.Discard
	}
	handlers := []slog.Handler{slog.NewTextHandler(console, &slog.HandlerOptions{Level: levelVar, ReplaceAttr: replaceAttr})}
	logger := &Logger{level: levelVar}
	if !opts.DisableFile {
		dir := strings.TrimSpace(opts.Dir)
		if dir == "" {
			dir, err = DefaultLogDir()
			if err != nil {
				return nil, err
			}
		}
		if err := os.MkdirAll(dir, 0o700); err != nil {
			return nil, fmt.Errorf("创建日志目录失败：%w", err)
		}
		if err := os.Chmod(dir, 0o700); err != nil {
			return nil, fmt.Errorf("设置日志目录权限失败：%w", err)
		}
		filename := opts.Filename
		if filename == "" {
			filename = defaultFilename
		}
		filename = filepath.Base(filename)
		if filename == "." || filename == string(filepath.Separator) {
			return nil, errors.New("日志文件名无效")
		}
		path := filepath.Join(dir, filename)
		file, err := os.OpenFile(path, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o600)
		if err != nil {
			return nil, fmt.Errorf("创建日志文件失败：%w", err)
		}
		if err := file.Close(); err != nil {
			return nil, fmt.Errorf("关闭日志文件失败：%w", err)
		}
		if err := os.Chmod(path, 0o600); err != nil {
			return nil, fmt.Errorf("设置日志文件权限失败：%w", err)
		}
		maxSize := opts.MaxSizeMB
		if maxSize <= 0 {
			maxSize = DefaultMaxSizeMB
		}
		backups := opts.MaxBackups
		if backups < 0 {
			return nil, errors.New("日志备份数量不能为负数")
		}
		if backups == 0 {
			backups = DefaultMaxBackups
		}
		logger.file = &lumberjack.Logger{
			Filename: path, MaxSize: maxSize, MaxBackups: backups,
			LocalTime: true, Compress: false,
		}
		handlers = append([]slog.Handler{slog.NewJSONHandler(logger.file, &slog.HandlerOptions{Level: levelVar, ReplaceAttr: replaceAttr})}, handlers...)
	}
	logger.Logger = slog.New(multiHandler{handlers: handlers})
	return logger, nil
}

// ParseLevel 解析 debug/info/warn/error；同时接受 warning 别名。
func ParseLevel(text string) (slog.Level, error) {
	switch strings.ToLower(strings.TrimSpace(text)) {
	case "debug":
		return slog.LevelDebug, nil
	case "info":
		return slog.LevelInfo, nil
	case "warn", "warning":
		return slog.LevelWarn, nil
	case "error":
		return slog.LevelError, nil
	default:
		return slog.LevelInfo, fmt.Errorf("未知日志级别 %q，可选：debug, info, warn, error", text)
	}
}

// SetLevel 在运行期调整日志级别。
func (l *Logger) SetLevel(text string) error {
	level, err := ParseLevel(text)
	if err != nil {
		return err
	}
	l.level.Set(level)
	return nil
}

// Close 刷新并关闭日志文件；控制台由调用方拥有，不会被关闭。
func (l *Logger) Close() error {
	l.once.Do(func() {
		if l.file != nil {
			l.err = l.file.Close()
		}
	})
	return l.err
}

// Default 返回进程默认日志器；未初始化时为 info 级别的脱敏文本控制台日志。
func Default() *Logger {
	defaultMu.RLock()
	defer defaultMu.RUnlock()
	return defaultLogger
}

// SetDefault 设置进程默认日志器，供 main 启动时安装文件日志。
func SetDefault(logger *Logger) {
	if logger == nil {
		logger = newConsoleLogger(os.Stderr)
	}
	defaultMu.Lock()
	defaultLogger = logger
	defaultMu.Unlock()
}

// SetDefaultLevel 调整默认日志器级别。
func SetDefaultLevel(text string) error { return Default().SetLevel(text) }

// Component 返回带 component 字段的标准 slog 日志器。
func Component(name string) *slog.Logger { return Default().With("component", name) }

// Close 关闭默认日志器。
func Close() error { return Default().Close() }

type multiHandler struct{ handlers []slog.Handler }

func (h multiHandler) Enabled(ctx context.Context, level slog.Level) bool {
	for _, handler := range h.handlers {
		if handler.Enabled(ctx, level) {
			return true
		}
	}
	return false
}

func (h multiHandler) Handle(ctx context.Context, record slog.Record) error {
	var first error
	for _, handler := range h.handlers {
		if err := handler.Handle(ctx, record); err != nil && first == nil {
			first = err
		}
	}
	return first
}

func (h multiHandler) WithAttrs(attrs []slog.Attr) slog.Handler {
	handlers := make([]slog.Handler, len(h.handlers))
	for i, handler := range h.handlers {
		handlers[i] = handler.WithAttrs(attrs)
	}
	return multiHandler{handlers: handlers}
}

func (h multiHandler) WithGroup(name string) slog.Handler {
	handlers := make([]slog.Handler, len(h.handlers))
	for i, handler := range h.handlers {
		handlers[i] = handler.WithGroup(name)
	}
	return multiHandler{handlers: handlers}
}
