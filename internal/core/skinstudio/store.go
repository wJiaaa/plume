// store.go 实现线程安全、原子落盘的换肤工坊皮肤库（skins.json），损坏文件绝不覆盖。
package skinstudio

import (
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
)

const (
	// MaxCustomSkins 是用户自定义皮肤的保存上限。
	MaxCustomSkins = 200
	// maxLibraryFileBytes 防止异常超大文件阻塞启动或耗尽内存（30 MiB，对齐旧版）。
	maxLibraryFileBytes = 30 * 1024 * 1024
)

var reCustomSkinID = regexp.MustCompile(`^custom-[0-9a-f-]{36}$`)

type persistedLibrary struct {
	Custom   []StudioSkin `json:"custom"`
	ActiveID *string      `json:"activeId"`
}

// Store 维护内置预设与用户自定义皮肤库，提供原子持久化与实时变更回调。
type Store struct {
	filePath string

	mu              sync.Mutex
	custom          []StudioSkin
	externalByOwner map[string][]StudioSkin
	external        []StudioSkin
	activeID        *string
	loadErr         error
	onChange        func(View)
}

// NewStore 在 dataDir/skin-studio/skins.json 处打开或初始化皮肤库。
// 若已有文件损坏，返回非空 *Store 且 LoadErr() 为 ErrInvalidLibrary，绝不覆盖原文件。
func NewStore(dataDir string, onChange func(View)) *Store {
	file := ""
	if dataDir != "" {
		file = filepath.Join(dataDir, "skin-studio", "skins.json")
	}
	s := &Store{
		filePath: file,
		onChange: onChange,
	}
	_ = s.Reload()
	return s
}

// SetOnChange 更新皮肤库变更回调（主线程用于同步渲染与弹出窗口）。
func (s *Store) SetOnChange(fn func(View)) {
	s.mu.Lock()
	s.onChange = fn
	s.mu.Unlock()
}

// LoadErr 返回最近一次从磁盘加载皮肤库时的错误（坏库时非 nil，正常或空库为 nil）。
func (s *Store) LoadErr() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.loadErr
}

// Reload 从磁盘重新读取 skins.json。缺失文件视为空库；坏文件返回 ErrInvalidLibrary 且保留磁盘原样。
func (s *Store) Reload() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.filePath == "" {
		s.custom = nil
		s.activeID = nil
		s.loadErr = nil
		return nil
	}
	custom, activeID, err := readLibraryFile(s.filePath)
	if err != nil {
		s.loadErr = err
		return err
	}
	s.custom = custom
	// 保留当前已激活且仍在内存中的外部插件只读皮肤（外部皮肤不落盘 skins.json，避免 Reload 误清回默认外观）。
	if s.activeID != nil && IsExternalSkinID(*s.activeID) && hasSkinID(s.external, *s.activeID) {
		// keep current runtime external activeID
	} else {
		s.activeID = activeID
	}
	s.loadErr = nil
	return nil
}

// View 返回当前皮肤库（12 套内置预设 + 用户自定义作品与 activeId）的只读深拷贝快照。
func (s *Store) View() (View, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.loadErr != nil {
		return View{}, s.loadErr
	}
	return s.snapshotLocked(), nil
}

// Apply 切换当前激活皮肤；传 nil 或空指针表示撤下工坊皮肤、恢复用户原外观。
func (s *Store) Apply(id *string) (View, error) {
	return s.mutate(func(custom []StudioSkin, _ *string) ([]StudioSkin, *string, error) {
		if id == nil || *id == "" {
			return custom, nil, nil
		}
		target := *id
		if _, ok := s.findSkinByIDLocked(custom, target); !ok {
			return nil, nil, newCodeError(ErrMissingSkin, nil)
		}
		cp := target
		return custom, &cp, nil
	})
}

// Save 校验并新增一套自定义皮肤，applyNow 为真时立即切换为当前激活皮肤。
func (s *Store) Save(skin Skin, applyNow bool) (View, error) {
	validated, err := ValidateSkin(skin)
	if err != nil {
		return View{}, err
	}
	return s.mutate(func(custom []StudioSkin, active *string) ([]StudioSkin, *string, error) {
		if len(custom) >= MaxCustomSkins {
			return nil, nil, newCodeError(ErrTooMany, nil)
		}
		entry := newCustomStudioSkin(newCustomSkinID(), validated)
		next := append(cloneSkinSlice(custom), entry)
		nextActive := active
		if applyNow {
			cp := entry.ID
			nextActive = &cp
		}
		return next, nextActive, nil
	})
}

// SaveCurrent 将当前激活的工坊皮肤以新名称保存为副本；applyNow 为真时立即切换至新副本，为假时保持原激活皮肤不变。
func (s *Store) SaveCurrent(name string, applyNow bool) (View, error) {
	trimmed := strings.TrimSpace(name)
	if trimmed == "" || len([]rune(trimmed)) > 80 {
		return View{}, newCodeError(ErrInvalidName, nil)
	}
	return s.mutate(func(custom []StudioSkin, active *string) ([]StudioSkin, *string, error) {
		if active == nil || *active == "" {
			return nil, nil, newCodeError(ErrNoCurrent, nil)
		}
		cur, ok := s.findSkinByIDLocked(custom, *active)
		if !ok {
			return nil, nil, newCodeError(ErrNoCurrent, nil)
		}
		if len(custom) >= MaxCustomSkins {
			return nil, nil, newCodeError(ErrTooMany, nil)
		}
		cpSkin := cur.ToSkin()
		cpSkin.Name = trimmed
		validated, err := ValidateSkin(cpSkin)
		if err != nil {
			return nil, nil, err
		}
		entry := newCustomStudioSkin(newCustomSkinID(), validated)
		next := append(cloneSkinSlice(custom), entry)
		nextActive := active
		if applyNow {
			idCopy := entry.ID
			nextActive = &idCopy
		}
		return next, nextActive, nil
	})
}

// Remove 删除一套自定义皮肤；内置预设与外置插件只读皮肤拒绝删除；若删除的是当前激活皮肤则恢复原外观。
func (s *Store) Remove(id string) (View, error) {
	return s.mutate(func(custom []StudioSkin, active *string) ([]StudioSkin, *string, error) {
		if isBuiltinID(id) || s.isExternalIDLocked(id) {
			return nil, nil, newCodeError(ErrBuiltinSkin, nil)
		}
		idx := -1
		for i, sk := range custom {
			if sk.ID == id {
				idx = i
				break
			}
		}
		if idx < 0 {
			return nil, nil, newCodeError(ErrMissingSkin, nil)
		}
		next := make([]StudioSkin, 0, len(custom)-1)
		for i, sk := range custom {
			if i != idx {
				next = append(next, sk.Clone())
			}
		}
		nextActive := active
		if active != nil && *active == id {
			nextActive = nil
		}
		return next, nextActive, nil
	})
}

func (s *Store) mutate(edit func(custom []StudioSkin, active *string) ([]StudioSkin, *string, error)) (View, error) {
	s.mu.Lock()
	if s.loadErr != nil {
		err := s.loadErr
		s.mu.Unlock()
		return View{}, err
	}
	nextCustom, nextActive, err := edit(cloneSkinSlice(s.custom), cloneStringPtr(s.activeID))
	if err != nil {
		s.mu.Unlock()
		return View{}, err
	}
	if s.filePath != "" {
		persistedActive := nextActive
		if persistedActive != nil && IsExternalSkinID(*persistedActive) {
			// 外置插件只读皮肤不写入 skins.json，避免重启早于插件加载时误判库文件损坏。
			persistedActive = nil
		}
		if err := writeLibraryFileAtomic(s.filePath, persistedLibrary{
			Custom:   nonNilSlice(nextCustom),
			ActiveID: persistedActive,
		}); err != nil {
			s.mu.Unlock()
			return View{}, err
		}
	}
	s.custom = nextCustom
	s.activeID = nextActive
	snap := s.snapshotLocked()
	cb := s.onChange
	s.mu.Unlock()
	if cb != nil {
		cb(snap)
	}
	return snap, nil
}

func (s *Store) snapshotLocked() View {
	skins := make([]StudioSkin, 0, len(builtinPresets)+len(s.external)+len(s.custom))
	for _, p := range builtinPresets {
		skins = append(skins, p.Clone())
	}
	for _, ext := range s.external {
		skins = append(skins, ext.Clone())
	}
	for _, c := range s.custom {
		skins = append(skins, c.Clone())
	}
	return View{
		Skins:    skins,
		ActiveID: cloneStringPtr(s.activeID),
	}
}

func readLibraryFile(filePath string) ([]StudioSkin, *string, error) {
	info, err := os.Stat(filePath)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil, nil, nil
		}
		return nil, nil, newCodeError(ErrInvalidLibrary, err)
	}
	if info.IsDir() || info.Size() > maxLibraryFileBytes {
		return nil, nil, newCodeError(ErrInvalidLibrary, nil)
	}
	data, err := os.ReadFile(filePath)
	if err != nil {
		return nil, nil, newCodeError(ErrInvalidLibrary, err)
	}
	var raw map[string]any
	if err := json.Unmarshal(data, &raw); err != nil || raw == nil {
		return nil, nil, newCodeError(ErrInvalidLibrary, err)
	}
	customArr, ok := raw["custom"].([]any)
	if !ok || len(customArr) > MaxCustomSkins {
		return nil, nil, newCodeError(ErrInvalidLibrary, nil)
	}
	var activeID *string
	if aidVal, exists := raw["activeId"]; exists && aidVal != nil {
		aidStr, ok := aidVal.(string)
		if !ok {
			return nil, nil, newCodeError(ErrInvalidLibrary, nil)
		}
		activeID = &aidStr
	}

	seen := make(map[string]bool, len(customArr))
	custom := make([]StudioSkin, 0, len(customArr))
	for _, item := range customArr {
		entryMap, ok := item.(map[string]any)
		if !ok {
			return nil, nil, newCodeError(ErrInvalidLibrary, nil)
		}
		id, ok := entryMap["id"].(string)
		if !ok || !reCustomSkinID.MatchString(id) || seen[id] {
			return nil, nil, newCodeError(ErrInvalidLibrary, nil)
		}
		seen[id] = true
		parsed, err := ParseSkinMap(entryMap)
		if err != nil {
			return nil, nil, newCodeError(ErrInvalidLibrary, err)
		}
		custom = append(custom, newCustomStudioSkin(id, parsed))
	}
	if activeID != nil && !hasSkinID(custom, *activeID) {
		return nil, nil, newCodeError(ErrInvalidLibrary, nil)
	}
	return custom, activeID, nil
}

func writeLibraryFileAtomic(filePath string, lib persistedLibrary) error {
	dir := filepath.Dir(filePath)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	payload, err := json.MarshalIndent(lib, "", "\t")
	if err != nil {
		return err
	}
	payload = append(payload, '\n')
	tmpPath := filePath + ".tmp"
	if err := os.WriteFile(tmpPath, payload, 0o600); err != nil {
		return err
	}
	if err := os.Rename(tmpPath, filePath); err != nil {
		_ = os.Remove(tmpPath)
		return err
	}
	return nil
}

func hasSkinID(custom []StudioSkin, id string) bool {
	_, ok := findSkinByID(custom, id)
	return ok
}

func findSkinByID(custom []StudioSkin, id string) (StudioSkin, bool) {
	for _, p := range builtinPresets {
		if p.ID == id {
			return p, true
		}
	}
	for _, c := range custom {
		if c.ID == id {
			return c, true
		}
	}
	return StudioSkin{}, false
}

func cloneSkinSlice(src []StudioSkin) []StudioSkin {
	if len(src) == 0 {
		return nil
	}
	out := make([]StudioSkin, len(src))
	for i, s := range src {
		out[i] = s.Clone()
	}
	return out
}

func nonNilSlice(src []StudioSkin) []StudioSkin {
	if src == nil {
		return []StudioSkin{}
	}
	return src
}

func cloneStringPtr(p *string) *string {
	if p == nil {
		return nil
	}
	cp := *p
	return &cp
}

func newCustomSkinID() string {
	var b [16]byte
	_, _ = rand.Read(b[:])
	b[6] = (b[6] & 0x0f) | 0x40
	b[8] = (b[8] & 0x3f) | 0x80
	return fmt.Sprintf("custom-%08x-%04x-%04x-%04x-%012x", b[0:4], b[4:6], b[6:8], b[8:10], b[10:16])
}
