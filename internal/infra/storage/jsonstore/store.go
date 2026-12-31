// store.go 实现泛型 JSON 原子存储 Store[T]，封装默认值回落、幂等 Normalize 归一化、
// 损坏文件留证隔离与同步原子 Save。
package jsonstore

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"plume/internal/infra/storage/atomicfile"
)

const (
	corruptSuffixBytes = 4
)

var (
	// ErrEmptyPath 在 Store 配置的文件路径为空时返回。
	ErrEmptyPath = errors.New("jsonstore: path is empty")
	// ErrCorruptData 在磁盘文件内容不是合法 JSON 或无法反序列化为目标类型时返回。
	// 调用方可通过 errors.Is(err, ErrCorruptData) 区分损坏文件与普通磁盘 I/O 错误，
	// 同时安全读取返回结果中已归一化的默认值完成优雅降级。
	ErrCorruptData = errors.New("jsonstore: corrupt json data")
)

// Options 配置泛型 JSON 文件存储的路径、默认值工厂、归一化函数及损坏保护策略。
type Options[T any] struct {
	// Path 是目标 JSON 文件路径。
	Path string
	// Default 生成文件不存在或损坏降级时的初始默认值；为 nil 时使用 T 的零值。
	Default func() T
	// Normalize 可选：每次加载返回前与每次保存编码前执行的纯函数不变量归一化。
	Normalize func(*T)
	// BackupCorrupt 为 true 时，加载遇到损坏 JSON 会经 atomicfile.RenameWithRetry
	// 将损坏原文件隔离备份为 <path>.corrupt-<unixms>.bak，保留排障现场。
	BackupCorrupt bool
	// Indent 为 true 时采用 2 空格缩进（并附尾换行）格式化 JSON；否则输出紧凑 JSON。
	Indent bool
}

// LoadResult 汇总单次加载的最终值及状态元数据，便于调用方感知文件是否存在与损坏备份路径。
type LoadResult[T any] struct {
	Value             T
	Existed           bool
	CorruptBackupPath string
}

// Store 封装单个类型安全 JSON 文件的同步原子持久化操作。
// 所有导出方法均可在任意 goroutine 中安全并发调用，writeMu 串行化同路径的原子写盘操作。
type Store[T any] struct {
	opts    Options[T]
	path    string
	writeMu sync.Mutex
}

// New 创建绑定指定配置的泛型 JSON 存储实例。
func New[T any](opts Options[T]) *Store[T] {
	cleanPath := strings.TrimSpace(opts.Path)
	if cleanPath != "" {
		cleanPath = filepath.Clean(cleanPath)
	}
	opts.Path = cleanPath
	return &Store[T]{
		opts: opts,
		path: cleanPath,
	}
}

// Path 返回规范化后的目标 JSON 文件路径。
func (s *Store[T]) Path() string {
	if s == nil {
		return ""
	}
	return s.path
}

// Load 从磁盘加载并归一化数据；文件不存在时返回 (normalizedDefault, nil)。
// 当文件损坏时返回 (normalizedDefault, wrapped ErrCorruptData)，若开启 BackupCorrupt 会先隔离坏文件。
// 当发生其他 I/O 错误（如权限不足）时返回 (normalizedDefault, err)。
func (s *Store[T]) Load() (T, error) {
	res, err := s.LoadWithStatus()
	return res.Value, err
}

// LoadWithStatus 加载数据并返回详细状态（Existed / CorruptBackupPath）。
//
// 损坏约定：
//   - 文件不存在：Existed=false，返回归一化默认值与 nil 错误；
//   - 文件损坏（非合法 JSON、空文件或类型不匹配）：
//     开启 BackupCorrupt 时先经 atomicfile.RenameWithRetry 隔离为 <path>.corrupt-<unixms>.bak，
//     始终返回归一化默认值与包装 ErrCorruptData 的错误，既可区分故障类型又可安全降级。
func (s *Store[T]) LoadWithStatus() (LoadResult[T], error) {
	if s == nil || s.path == "" {
		var zero T
		return LoadResult[T]{Value: zero}, ErrEmptyPath
	}

	def := s.defaultNormalized()
	raw, err := os.ReadFile(s.path)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return LoadResult[T]{Value: def, Existed: false}, nil
		}
		return LoadResult[T]{Value: def, Existed: true}, fmt.Errorf("jsonstore: read %s: %w", s.path, err)
	}

	res := LoadResult[T]{Existed: true}
	if !json.Valid(raw) {
		return s.handleCorruptFile(def, errors.New("invalid json syntax"))
	}

	val := s.newDefault()
	if unmarshalErr := json.Unmarshal(raw, &val); unmarshalErr != nil {
		return s.handleCorruptFile(def, unmarshalErr)
	}

	s.normalize(&val)
	res.Value = val
	return res, nil
}

// Save 同步归一化、编码并以 0700 目录 + 0600 私有原子替换写入磁盘。
// 任一步骤失败均保持原有目标文件内容不受破坏并返回错误。
func (s *Store[T]) Save(val T) error {
	if s == nil || s.path == "" {
		return ErrEmptyPath
	}
	data, err := s.encodeNormalized(val)
	if err != nil {
		return err
	}
	return s.writeBytes(data)
}

func (s *Store[T]) newDefault() T {
	if s.opts.Default != nil {
		return s.opts.Default()
	}
	var zero T
	return zero
}

func (s *Store[T]) normalize(val *T) {
	if s.opts.Normalize != nil {
		s.opts.Normalize(val)
	}
}

func (s *Store[T]) defaultNormalized() T {
	val := s.newDefault()
	s.normalize(&val)
	return val
}

func (s *Store[T]) encodeNormalized(val T) ([]byte, error) {
	s.normalize(&val)
	if s.opts.Indent {
		raw, err := json.MarshalIndent(val, "", "  ")
		if err != nil {
			return nil, fmt.Errorf("jsonstore: marshal %s: %w", s.path, err)
		}
		return append(raw, '\n'), nil
	}
	raw, err := json.Marshal(val)
	if err != nil {
		return nil, fmt.Errorf("jsonstore: marshal %s: %w", s.path, err)
	}
	return raw, nil
}

func (s *Store[T]) writeBytes(data []byte) error {
	s.writeMu.Lock()
	defer s.writeMu.Unlock()

	if err := atomicfile.EnsurePrivateDir(filepath.Dir(s.path)); err != nil {
		return fmt.Errorf("jsonstore: create dir for %s: %w", s.path, err)
	}
	if err := atomicfile.WritePrivate(s.path, data); err != nil {
		return fmt.Errorf("jsonstore: atomic write %s: %w", s.path, err)
	}
	return nil
}

func (s *Store[T]) handleCorruptFile(def T, cause error) (LoadResult[T], error) {
	res := LoadResult[T]{
		Value:   def,
		Existed: true,
	}
	baseErr := fmt.Errorf("%w (%s): %v", ErrCorruptData, s.path, cause)
	if !s.opts.BackupCorrupt {
		return res, baseErr
	}

	s.writeMu.Lock()
	backupPath, berr := backupCorruptFile(s.path)
	s.writeMu.Unlock()
	if berr != nil {
		return res, errors.Join(baseErr, fmt.Errorf("jsonstore: backup corrupt file: %w", berr))
	}
	res.CorruptBackupPath = backupPath
	return res, baseErr
}

func backupCorruptFile(path string) (string, error) {
	ts := time.Now().UnixMilli()
	dst := fmt.Sprintf("%s.corrupt-%d.bak", path, ts)
	if _, err := os.Stat(dst); err == nil {
		var suffix [corruptSuffixBytes]byte
		if _, rerr := rand.Read(suffix[:]); rerr != nil {
			return "", rerr
		}
		dst = fmt.Sprintf("%s.corrupt-%d-%s.bak", path, ts, hex.EncodeToString(suffix[:]))
	}
	if err := atomicfile.RenameWithRetry(path, dst); err != nil {
		return "", err
	}
	return dst, nil
}
