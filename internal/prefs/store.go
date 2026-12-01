package prefs

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sync"
)

const (
	ThemeSystem = "system"
	ThemeLight  = "light"
	ThemeDark   = "dark"
)

// Value 是界面上人选过的东西，存在数据目录的 preferences.json。
type Value struct {
	// Theme 是界面主题取值：system、light、dark。
	Theme string `json:"theme"`
	// Accent 是强调色预设的下标。
	Accent int `json:"accent"`
	// Model 是输入框选着的模型（`magpie/<模型 id>`），空的时候用 Magpie 给 Plume 选的那个。
	Model         string   `json:"model,omitempty"`
	StarredModels []string `json:"starredModels,omitempty"`
	// MagpieDefault 是最近一次照着换过的 Magpie 默认模型：Magpie 在 Agent 页换了模型才跟着换，
	// 重启时不会把人后来在 Plume 里选的盖回去（和旧插件 plume.magpie 的 default-model.json 一样）。
	MagpieDefault string `json:"magpieDefault,omitempty"`
	// SidebarWidth 是人拖过的侧栏偏好宽度，落盘后下次打开沿用。
	SidebarWidth float32 `json:"sidebarWidth,omitempty"`
}

// Default 返回偏好设置的原始缺省值（UI 相关的色板下标和侧栏宽度边界归一化由调用方负责）。
func Default() Value {
	return Value{
		Theme: ThemeSystem,
	}
}

// Path 返回数据目录内的偏好文件路径。
func Path(dataDir string) string {
	return filepath.Join(dataDir, "preferences.json")
}

// Load 读偏好；还没有这个文件时用默认值。读不懂时报错，不当成默认值：存下来就把人选过的全盖掉了。
func Load(dataDir string) (Value, error) {
	v := Default()
	raw, err := os.ReadFile(Path(dataDir))
	if errors.Is(err, os.ErrNotExist) {
		return v, nil
	}
	if err != nil {
		return v, err
	}
	if err := json.Unmarshal(raw, &v); err != nil {
		return Default(), fmt.Errorf("%s 不是有效的 JSON：%w", Path(dataDir), err)
	}
	return v, nil
}

// WriteRaw 先写 0600 临时文件再原子替换目标文件，写到一半退出也不会留下半份。
func WriteRaw(dataDir string, body []byte) error {
	path := Path(dataDir)
	temporary := path + ".tmp"
	if err := os.WriteFile(temporary, body, 0o600); err != nil {
		return err
	}
	return os.Rename(temporary, path)
}

// Store 维护串行 FIFO 写入队列，保证连续多次保存按提交顺序落盘、不会后发先至。
type Store struct {
	dataDir string
	mu      sync.Mutex
	closed  bool
	writes  chan []byte
	done    chan struct{}
}

// NewStore 启动后台顺序写盘协程；写入失败时通过 onError 回报（若非 nil）。
func NewStore(dataDir string, onError func(error)) *Store {
	s := &Store{
		dataDir: dataDir,
		writes:  make(chan []byte, 16),
		done:    make(chan struct{}),
	}
	go func() {
		defer close(s.done)
		for body := range s.writes {
			if err := WriteRaw(s.dataDir, body); err != nil && onError != nil {
				onError(err)
			}
		}
	}()
	return s
}

// Save 在调用线程拍下当前偏好快照并按顺序入队落盘。
func (s *Store) Save(v Value) error {
	body, err := json.MarshalIndent(v, "", "  ")
	if err != nil {
		return err
	}
	s.mu.Lock()
	if s.closed {
		s.mu.Unlock()
		return nil
	}
	ch := s.writes
	s.mu.Unlock()
	ch <- body
	return nil
}

// Close 关闭写入队列并等待所有已入队快照完成落盘。
func (s *Store) Close() {
	s.mu.Lock()
	if s.closed {
		s.mu.Unlock()
		return
	}
	s.closed = true
	close(s.writes)
	s.mu.Unlock()
	<-s.done
}
