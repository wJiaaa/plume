// store.go 实现泛型 JSON 原子存储 Store[T]，封装默认值回落、边界单次 UpgradeRaw 升级回写、
// 幂等 Normalize 归一化、损坏文件留证隔离、同步 Save 与保序异步 SubmitSave/Flush/Close。
package jsonstore

import (
	"context"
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

	"plume/internal/infra/storage/actor"
	"plume/internal/infra/storage/atomicfile"
)

const (
	privateDirMode     os.FileMode = 0o700
	corruptSuffixBytes             = 4
)

var (
	// ErrEmptyPath 在 Store 配置的文件路径为空时返回。
	ErrEmptyPath = errors.New("jsonstore: path is empty")
	// ErrCorruptData 在磁盘文件内容不是合法 JSON 或无法反序列化/升级为目标类型时返回。
	// 调用方可通过 errors.Is(err, ErrCorruptData) 区分损坏文件与普通磁盘 I/O 错误，
	// 同时安全读取返回结果中已归一化的默认值完成优雅降级。
	ErrCorruptData = errors.New("jsonstore: corrupt json data")
	// ErrClosed 在 Store 已关闭后继续发起异步提交时作为内部状态标识。
	ErrClosed = errors.New("jsonstore: store is closed")
)

// Options 配置泛型 JSON 文件存储的路径、默认值工厂、边界升级回调、归一化函数及损坏保护策略。
type Options[T any] struct {
	// Path 是目标 JSON 文件路径。
	Path string
	// Default 生成文件不存在或损坏降级时的初始默认值；为 nil 时使用 T 的零值。
	Default func() T
	// UpgradeRaw 可选：在加载边界对原始 JSON 字节与初步反序列化结果执行一次性迁移；
	// 返回 upgraded=true 时，Store 会对结果归一化并自动原子回写纯净新格式（未启动异步队列时同步落盘，零后台协程泄漏）。
	UpgradeRaw func(raw []byte, out *T) (upgraded bool, err error)
	// Normalize 可选：每次加载返回前与每次保存编码前执行的纯函数不变量归一化。
	Normalize func(*T)
	// BackupCorrupt 为 true 时，加载遇到损坏 JSON 会经 atomicfile.RenameWithRetry
	// 将损坏原文件隔离备份为 <path>.corrupt-<unixms>.bak，保留排障现场。
	BackupCorrupt bool
	// Indent 为 true 时采用 2 空格缩进（并附尾换行）格式化 JSON；否则输出紧凑 JSON。
	Indent bool
	// OnAsyncError 可选：SubmitSave 序列化或后台异步落盘失败时的错误回调。
	OnAsyncError func(error)
}

// LoadResult 汇总单次加载的最终值及状态元数据，便于调用方感知文件是否存在、是否触发迁移与损坏备份路径。
type LoadResult[T any] struct {
	Value             T
	Existed           bool
	Upgraded          bool
	CorruptBackupPath string
}

// Store 封装单个类型安全 JSON 文件的同步与保序异步原子持久化操作。
// 所有导出方法均可在任意 goroutine 中安全并发调用：
//   - writeMu 串行化同路径的原子写盘操作；
//   - queueMu 保护按需懒启动的 actor.SerialQueue 及其关闭状态。
type Store[T any] struct {
	opts           Options[T]
	path           string
	writeMu        sync.Mutex
	queueMu        sync.Mutex
	queue          *actor.SerialQueue
	pendingData    []byte
	hasPending     bool
	closed         bool
	closingStarted bool
	closeDone      chan struct{}
}

// New 创建绑定指定配置的泛型 JSON 存储实例。
// 后台异步写盘协程仅在首次调用 SubmitSave 时懒启动，纯同步使用不占用后台协程。
func New[T any](opts Options[T]) *Store[T] {
	cleanPath := strings.TrimSpace(opts.Path)
	if cleanPath != "" {
		cleanPath = filepath.Clean(cleanPath)
	}
	opts.Path = cleanPath
	return &Store[T]{
		opts:      opts,
		path:      cleanPath,
		closeDone: make(chan struct{}),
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

// LoadWithStatus 加载数据并返回详细状态（Existed / Upgraded / CorruptBackupPath）。
//
// 损坏与迁移约定：
//   - 文件不存在：Existed=false，返回归一化默认值与 nil 错误；
//   - 文件损坏（非合法 JSON、空文件、类型不匹配或 UpgradeRaw 失败）：
//     开启 BackupCorrupt 时先经 atomicfile.RenameWithRetry 隔离为 <path>.corrupt-<unixms>.bak，
//     始终返回归一化默认值与包装 ErrCorruptData 的错误，既可区分故障类型又可安全降级；
//   - 边界单次升级：当 UpgradeRaw 返回 upgraded=true 时，若异步队列已激活则入队保序回写，否则直接同步原子回写（零后台协程开销）。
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
	unmarshalErr := json.Unmarshal(raw, &val)
	if unmarshalErr != nil {
		if s.opts.UpgradeRaw == nil {
			return s.handleCorruptFile(def, unmarshalErr)
		}
		// 合法 JSON 但旧结构与新类型不兼容时，交由 UpgradeRaw 尝试一次性异构迁移。
		val = s.newDefault()
		upgraded, uerr := s.opts.UpgradeRaw(raw, &val)
		if uerr != nil {
			return s.handleCorruptFile(def, fmt.Errorf("upgrade raw failed after unmarshal (%w): %v", unmarshalErr, uerr))
		}
		res.Upgraded = upgraded
	} else if s.opts.UpgradeRaw != nil {
		upgraded, uerr := s.opts.UpgradeRaw(raw, &val)
		if uerr != nil {
			return s.handleCorruptFile(def, fmt.Errorf("upgrade raw: %w", uerr))
		}
		res.Upgraded = upgraded
	}

	s.normalize(&val)
	res.Value = val
	if res.Upgraded {
		s.persistUpgraded(val)
	}
	return res, nil
}

func (s *Store[T]) persistUpgraded(val T) {
	s.queueMu.Lock()
	hasActiveQueue := !s.closed && s.queue != nil
	s.queueMu.Unlock()
	if hasActiveQueue && s.SubmitSave(val) {
		return
	}
	if werr := s.Save(val); werr != nil {
		s.reportAsyncError(werr)
	}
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

// SubmitSave 在调用线程完成归一化与不可变 JSON 字节快照编码后，提交至后台串行队列异步落盘。
// 突发连续提交时自动合并排队中的未执行快照仅落盘最新字节，保留 Flush 屏障与 OnAsyncError 语义。
// 若 Store 为 nil、路径为空或已关闭则返回 false；序列化或写盘错误通过 Options.OnAsyncError 回调上报。
func (s *Store[T]) SubmitSave(val T) bool {
	if s == nil || s.path == "" {
		return false
	}
	s.queueMu.Lock()
	if s.closed {
		s.queueMu.Unlock()
		return false
	}
	s.queueMu.Unlock()

	data, err := s.encodeNormalized(val)
	if err != nil {
		s.reportAsyncError(err)
		return false
	}

	s.queueMu.Lock()
	if s.closed {
		s.queueMu.Unlock()
		return false
	}
	if s.queue == nil {
		s.queue = actor.NewSerialQueue()
	}
	s.pendingData = data
	if s.hasPending {
		s.queueMu.Unlock()
		return true
	}
	s.hasPending = true
	// 因为 Submit 仅入队不阻塞，在 queueMu 内提交可保证突发合并槽与后续 Flush 屏障严格保序。
	ok := s.queue.Submit(s.drainPendingWrite)
	if !ok {
		s.pendingData = nil
		s.hasPending = false
	}
	s.queueMu.Unlock()
	return ok
}

func (s *Store[T]) drainPendingWrite() {
	s.queueMu.Lock()
	if !s.hasPending {
		s.queueMu.Unlock()
		return
	}
	snap := s.pendingData
	s.pendingData = nil
	s.hasPending = false
	s.queueMu.Unlock()

	if werr := s.writeBytes(snap); werr != nil {
		s.reportAsyncError(werr)
	}
}

// Flush 阻塞等待在调用前已提交的所有异步落盘任务执行完毕；尊重 ctx 取消或超时。
// 若从未发起过异步提交则直接返回 nil。
func (s *Store[T]) Flush(ctx context.Context) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if s == nil {
		return nil
	}

	s.queueMu.Lock()
	q := s.queue
	doneClosed := s.closeDone
	closed := s.closed
	s.queueMu.Unlock()

	if q == nil {
		return nil
	}
	if closed {
		select {
		case <-doneClosed:
			return nil
		case <-ctx.Done():
			return ctx.Err()
		}
	}

	barrier := make(chan struct{})
	if !q.Submit(func() { close(barrier) }) {
		select {
		case <-doneClosed:
			return nil
		case <-ctx.Done():
			return ctx.Err()
		}
	}

	select {
	case <-barrier:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

// Close 停止接收新的 SubmitSave 任务并排空所有在途异步落盘任务；可安全重复或并发调用，尊重 ctx 取消。
func (s *Store[T]) Close(ctx context.Context) error {
	if s == nil {
		return nil
	}

	s.queueMu.Lock()
	s.closed = true
	q := s.queue
	done := s.closeDone
	if q == nil {
		if !s.closingStarted {
			s.closingStarted = true
			close(done)
		}
		s.queueMu.Unlock()
		return nil
	}
	if !s.closingStarted {
		s.closingStarted = true
		go func(target *actor.SerialQueue, finished chan struct{}) {
			target.Close()
			close(finished)
		}(q, done)
	}
	s.queueMu.Unlock()

	select {
	case <-done:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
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

	if err := ensurePrivateDir(filepath.Dir(s.path)); err != nil {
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

func (s *Store[T]) reportAsyncError(err error) {
	if err != nil && s.opts.OnAsyncError != nil {
		s.opts.OnAsyncError(err)
	}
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

func ensurePrivateDir(dir string) error {
	if dir == "" || dir == "." {
		return nil
	}
	existed := true
	if _, err := os.Stat(dir); errors.Is(err, os.ErrNotExist) {
		existed = false
	}
	if err := os.MkdirAll(dir, privateDirMode); err != nil {
		return err
	}
	if !existed {
		if err := os.Chmod(dir, privateDirMode); err != nil {
			return err
		}
	}
	return nil
}
