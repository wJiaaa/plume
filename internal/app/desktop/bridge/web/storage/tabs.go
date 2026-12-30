// tabs.go 实现内置浏览器多会话休眠标签的零互斥锁原子持久化（tabs.json）、
// 启动期协议与本地 HTML 安全复核以及关停前防空写冻结排空。
package storage

import (
	"bytes"
	"encoding/json"
	"log"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"

	webpage "plume/internal/app/desktop/bridge/web/page"
	"plume/internal/app/state/extensions/browserdata"
	"plume/internal/infra/storage/actor"
	"plume/internal/infra/storage/jsonstore"
)

const (
	browserTabsFileName      = "tabs.json"
	browserTabsSchemaVersion = 1
)

// PersistedBrowserTab 描述单条可落盘的浏览器休眠标签元数据。
type PersistedBrowserTab struct {
	ID           string                   `json:"id"`
	Kind         webpage.TargetKind       `json:"kind"`
	URL          string                   `json:"url,omitempty"`
	LocalPath    string                   `json:"localPath,omitempty"`
	AllowedRoots []string                 `json:"allowedRoots,omitempty"`
	Title        string                   `json:"title,omitempty"`
	WindowKey    string                   `json:"windowKey,omitempty"`
	Viewport     browserdata.ViewportSpec `json:"viewport,omitempty"`
}

// PersistedBrowserSession 描述单个会话的持久化标签列表及当前激活标签 ID。
type PersistedBrowserSession struct {
	ActiveTabID string                `json:"activeTabId,omitempty"`
	Tabs        []PersistedBrowserTab `json:"tabs,omitempty"`
}

// PersistedBrowserTabs 是 tabs.json 的顶层持久化结构。
type PersistedBrowserTabs struct {
	Version int                                `json:"version"`
	Pools   map[string]PersistedBrowserSession `json:"pools,omitempty"`
}

// DefaultPersistedBrowserTabs 返回带当前 Schema 版本的空持久化标签快照。
func DefaultPersistedBrowserTabs() PersistedBrowserTabs {
	return PersistedBrowserTabs{
		Version: browserTabsSchemaVersion,
		Pools:   map[string]PersistedBrowserSession{},
	}
}

// BrowserTabsFilePath 返回指定 dataDir 下的内置浏览器标签快照路径（tabs.json）。
func BrowserTabsFilePath(dataDir string) string {
	base := strings.TrimSpace(dataDir)
	if base == "" {
		return ""
	}
	return filepath.Join(base, "plugins-data", webpage.BrowserPluginID, browserTabsFileName)
}

// BrowserTabsStore 以零互斥锁方式管理 tabs.json 的安全加载、按最新状态采样落盘与关停前冻结排空。
type BrowserTabsStore struct {
	path       string
	dataDir    string
	store      *jsonstore.Store[PersistedBrowserTabs]
	writer     *actor.LatestWorker[struct{}]
	snapshotFn atomic.Pointer[func() PersistedBrowserTabs]
	finalSnap  atomic.Pointer[PersistedBrowserTabs]
	frozen     atomic.Bool
	closeOnce  sync.Once
}

// NewBrowserTabsStore 创建内置浏览器标签持久化存储；dataDir 为空时返回无盘空存储。
func NewBrowserTabsStore(dataDir string) *BrowserTabsStore {
	cleanDir := strings.TrimSpace(dataDir)
	path := BrowserTabsFilePath(cleanDir)
	if path == "" {
		return &BrowserTabsStore{dataDir: cleanDir}
	}
	st := jsonstore.New(jsonstore.Options[PersistedBrowserTabs]{
		Path:          path,
		Default:       DefaultPersistedBrowserTabs,
		BackupCorrupt: true,
		Indent:        true,
	})
	s := &BrowserTabsStore{
		path:    path,
		dataDir: cleanDir,
		store:   st,
	}
	var lastSaved []byte
	s.writer = actor.NewLatestWorker(func(struct{}) {
		var snap PersistedBrowserTabs
		// 关停冻结后一律落盘已锁定的最终快照，避免并发旧触发覆写或漏刷终态。
		if fp := s.finalSnap.Load(); fp != nil {
			snap = *fp
		} else if !s.frozen.Load() {
			fnPtr := s.snapshotFn.Load()
			if fnPtr == nil || *fnPtr == nil {
				return
			}
			snap = (*fnPtr)()
		} else {
			return
		}
		snap.Version = browserTabsSchemaVersion
		compact, err := json.Marshal(snap)
		if err != nil {
			log.Printf("plume: marshal browser tabs snapshot failed: %v", err)
			return
		}
		if bytes.Equal(compact, lastSaved) {
			return
		}
		if err := st.Save(snap); err != nil {
			log.Printf("plume: save browser tabs (%q) failed: %v", path, err)
			return
		}
		lastSaved = compact
	})
	return s
}

// Path 返回 tabs.json 的磁盘路径。
func (s *BrowserTabsStore) Path() string {
	if s == nil {
		return ""
	}
	return s.path
}

// DataDir 返回构建存储时绑定的应用数据根目录。
func (s *BrowserTabsStore) DataDir() string {
	if s == nil {
		return ""
	}
	return s.dataDir
}

// BindSnapshotFunc 绑定后台写盘协程采样当前内存标签池的回调函数。
func (s *BrowserTabsStore) BindSnapshotFunc(fn func() PersistedBrowserTabs) {
	if s == nil || fn == nil {
		return
	}
	s.snapshotFn.Store(&fn)
}

// Load 从磁盘读取已保存的浏览器标签快照；文件损坏时由 jsonstore 自动隔离为 .corrupt-*.bak 并返回空集合。
func (s *BrowserTabsStore) Load() (PersistedBrowserTabs, error) {
	if s == nil || s.store == nil {
		return DefaultPersistedBrowserTabs(), nil
	}
	loaded, err := s.store.Load()
	if err != nil {
		return DefaultPersistedBrowserTabs(), err
	}
	if loaded.Pools == nil {
		loaded.Pools = map[string]PersistedBrowserSession{}
	}
	return loaded, nil
}

// SaveAsync 通知后台单协程按当前最新内存状态去重落盘；关停冻结后自动忽略。
func (s *BrowserTabsStore) SaveAsync() {
	if s == nil || s.writer == nil || s.frozen.Load() {
		return
	}
	s.writer.Trigger(struct{}{})
}

// FlushAndClose 先锁定最终有效快照再冻结后续异步写盘并排空后台协程（严防撤租约或清内存覆写空表）。
func (s *BrowserTabsStore) FlushAndClose(finalSnap PersistedBrowserTabs) {
	if s == nil {
		return
	}
	s.closeOnce.Do(func() {
		cp := finalSnap
		s.finalSnap.Store(&cp)
		s.frozen.Store(true)
		if s.writer != nil {
			s.writer.Trigger(struct{}{})
			s.writer.Close()
		}
	})
}

// RevalidateTabTarget 对落盘恢复的单个标签执行协议白名单与本地 HTML 防穿越复核。
func RevalidateTabTarget(item PersistedBrowserTab, dataDir string) (webpage.ResolvedTarget, bool) {
	switch item.Kind {
	case webpage.TargetHTTP, "":
		rawURL := strings.TrimSpace(item.URL)
		if rawURL == "" || webpage.IsBlankOrUncommittedURL(rawURL) || strings.HasPrefix(rawURL, webpage.LocalScheme+"://") {
			return webpage.ResolvedTarget{}, false
		}
		resolved, err := webpage.ResolveTarget(rawURL, webpage.PolicyOptions{DataDir: dataDir})
		if err != nil || resolved.Kind != webpage.TargetHTTP {
			return webpage.ResolvedTarget{}, false
		}
		return resolved, true
	case webpage.TargetLocalHTML:
		cleanPath := filepath.Clean(strings.TrimSpace(item.LocalPath))
		if cleanPath == "" || cleanPath == "." {
			return webpage.ResolvedTarget{}, false
		}
		if resolvedPath, err := filepath.EvalSymlinks(cleanPath); err == nil && strings.TrimSpace(resolvedPath) != "" {
			cleanPath = filepath.Clean(resolvedPath)
		}
		roots := slices.Clone(item.AllowedRoots)
		if err := webpage.ValidateLocalHTMLReopen(cleanPath, webpage.PolicyOptions{DataDir: dataDir, ExtraRoots: roots}); err != nil {
			return webpage.ResolvedTarget{}, false
		}
		// 生成与 ResolveTarget 完全一致的规范 file:// URL，确保审批校验与同页去重命中同一键。
		fileURL := (&url.URL{Scheme: "file", Path: filepath.ToSlash(cleanPath)}).String()
		return webpage.ResolvedTarget{
			Kind:            webpage.TargetLocalHTML,
			URL:             fileURL,
			LocalPath:       cleanPath,
			ApprovalSubject: "browser:file:" + cleanPath,
			DisplayLabel:    filepath.Base(cleanPath),
			AllowedRoots:    roots,
		}, true
	default:
		return webpage.ResolvedTarget{}, false
	}
}

// ValidateLocalHTMLBeforeWake 在唤醒休眠的本地 HTML 标签前复核文件存在性与安全边界。
func ValidateLocalHTMLBeforeWake(target webpage.ResolvedTarget, polOpts webpage.PolicyOptions) error {
	if target.Kind != webpage.TargetLocalHTML {
		return nil
	}
	if err := webpage.ValidateLocalHTMLReopen(target.LocalPath, polOpts); err != nil {
		return err
	}
	info, err := os.Stat(target.LocalPath)
	if err != nil || info.IsDir() {
		return webpage.ErrInvalidLocalHTML
	}
	return nil
}

// ParseTabSeq 从 "tab-<N>" 格式标签 ID 中解析单调递增序号。
func ParseTabSeq(id string) (int64, bool) {
	raw, ok := strings.CutPrefix(strings.TrimSpace(id), "tab-")
	if !ok || raw == "" {
		return 0, false
	}
	n, err := strconv.ParseInt(raw, 10, 64)
	if err != nil || n <= 0 {
		return 0, false
	}
	return n, true
}
