// Package image 提供 plume.image 生图与画廊内置插件的领域存储、衍生谱系索引、
// session-media 内容寻址与缩略图（800/128 跳过 GIF）以及 image_generate Agent 工具。
// 本包零 GUI 依赖，属于 DOMAIN_OR_BASE 领域层。
// store.go 实现线程安全、原子落盘的画廊谱系索引与按天非子会话聚合查询。
package image

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"
)

const (
	// PluginID 是 AI 生图与画廊内置插件的保留插件 ID。
	PluginID = "plume.image"
	// ToolName 是注册给 Agent 的生图/改图工具名。
	ToolName = "image_generate"
	// RecordKindDrawn 表示由 image_generate 生成的图片记录。
	RecordKindDrawn = "drawn"
	// RecordKindGiven 表示作为参考输入（附件、截图、标注副本等）记录的非生成图。
	RecordKindGiven = "given"
)

// Record 描述画廊索引中的单张图片（生成图或参考输入图）及其衍生谱系元数据。
type Record struct {
	ID              string    `json:"id"`
	Kind            string    `json:"kind,omitempty"` // 空串按 "drawn" 兼容旧索引
	SessionID       string    `json:"sessionId"`
	ParentSessionID string    `json:"parentSessionId,omitempty"` // 非空表示子会话生图，画廊主页默认过滤
	SessionTitle    string    `json:"sessionTitle,omitempty"`
	ToolCallID      string    `json:"toolCallId,omitempty"`
	MessageSeq      int       `json:"messageSeq,omitempty"`
	Prompt          string    `json:"prompt"`
	RevisedPrompt   string    `json:"revisedPrompt,omitempty"`
	Model           string    `json:"model"`
	ModelName       string    `json:"modelName,omitempty"`
	AskText         string    `json:"askText,omitempty"`
	Protocol        string    `json:"protocol,omitempty"`
	AspectRatio     string    `json:"aspectRatio,omitempty"`
	Quality         string    `json:"quality,omitempty"`
	Background      string    `json:"background,omitempty"`
	DurationMs      int64     `json:"durationMs,omitempty"`
	BatchIndex      int       `json:"batchIndex,omitempty"`
	BatchCount      int       `json:"batchCount,omitempty"`
	MediaPath       string    `json:"mediaPath"` // 相对 session-media/ 文件名（内容寻址）
	MediaType       string    `json:"mediaType"`
	Width           int       `json:"width,omitempty"`
	Height          int       `json:"height,omitempty"`
	ParentImageID   string    `json:"parentImageId,omitempty"` // 改图来源谱系父 ID
	SourceRefs      []string  `json:"sourceRefs,omitempty"`    // 输入来源引用（如 #1 或文件路径）
	SourceMedia     []string  `json:"sourceMedia,omitempty"`   // 内容寻址来源媒体文件名（session-media/）
	FromMedia       string    `json:"fromMedia,omitempty"`     // given 标注副本对应的原图媒体文件名
	CreatedAt       time.Time `json:"createdAt"`
}

// DayGroup 按本地日期（YYYY-MM-DD）汇总当天的非子会话生成图（时间倒序）。
type DayGroup struct {
	Day     string
	Records []Record
}

type persistedIndex struct {
	Version int      `json:"version"`
	Records []Record `json:"records"`
}

// Store 维护 <dataDir>/image-gallery/index.json 的线程安全读写与衍生谱系检索。
type Store struct {
	filePath string
	mu       sync.RWMutex
	records  []Record
}

// NewStore 在 dataDir 下打开或初始化生图画廊谱系索引。
func NewStore(dataDir string) (*Store, error) {
	file := ""
	if strings.TrimSpace(dataDir) != "" {
		file = filepath.Join(dataDir, "image-gallery", "index.json")
	}
	s := &Store{filePath: file}
	if err := s.Reload(); err != nil {
		return nil, err
	}
	return s, nil
}

// Reload 从磁盘加载画廊索引；文件不存在视为空库。
func (s *Store) Reload() error {
	if s == nil {
		return nil
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.filePath == "" {
		s.records = nil
		return nil
	}
	raw, err := os.ReadFile(s.filePath)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			s.records = nil
			return nil
		}
		return err
	}
	if len(strings.TrimSpace(string(raw))) == 0 {
		s.records = nil
		return nil
	}
	var idx persistedIndex
	if err := json.Unmarshal(raw, &idx); err != nil {
		return err
	}
	s.records = idx.Records
	return nil
}

// Add 追加一条或多条生成图记录并原子落盘。
func (s *Store) Add(recs ...Record) error {
	if s == nil || len(recs) == 0 {
		return nil
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, r := range recs {
		if strings.TrimSpace(r.ID) == "" {
			r.ID = newImageRecordID()
		}
		if r.CreatedAt.IsZero() {
			r.CreatedAt = time.Now()
		}
		s.records = append(s.records, cloneRecord(r))
	}
	return s.saveLocked()
}

// Get 按 ID 查找单条记录。
func (s *Store) Get(id string) (Record, bool) {
	if s == nil || strings.TrimSpace(id) == "" {
		return Record{}, false
	}
	s.mu.RLock()
	defer s.mu.RUnlock()
	for _, r := range s.records {
		if r.ID == id {
			return cloneRecord(r), true
		}
	}
	return Record{}, false
}

// FindByMediaPath 按 session-media 相对文件名查找最近一次生成记录（用于 #N 关联衍生谱系）。
func (s *Store) FindByMediaPath(sessionID, mediaPath string) (Record, bool) {
	if s == nil || strings.TrimSpace(mediaPath) == "" {
		return Record{}, false
	}
	base := filepath.Base(mediaPath)
	s.mu.RLock()
	defer s.mu.RUnlock()
	for i := len(s.records) - 1; i >= 0; i-- {
		r := s.records[i]
		if !isDrawnKind(r.Kind) {
			continue
		}
		if filepath.Base(r.MediaPath) == base && (sessionID == "" || r.SessionID == sessionID) {
			return cloneRecord(r), true
		}
	}
	return Record{}, false
}

// SessionRecords 按时间顺序返回指定会话内由 image_generate 生成的全部图片记录。
func (s *Store) SessionRecords(sessionID string) []Record {
	if s == nil || strings.TrimSpace(sessionID) == "" {
		return nil
	}
	s.mu.RLock()
	defer s.mu.RUnlock()
	var out []Record
	for _, r := range s.records {
		if r.SessionID == sessionID && isDrawnKind(r.Kind) {
			out = append(out, cloneRecord(r))
		}
	}
	sort.SliceStable(out, func(i, j int) bool {
		return out[i].CreatedAt.Before(out[j].CreatedAt)
	})
	return out
}

// ListTopLevelByDay 汇总全部非子会话（ParentSessionID == ""）生图记录，按查询词过滤并按天倒序分组。
func (s *Store) ListTopLevelByDay(query string) []DayGroup {
	if s == nil {
		return nil
	}
	q := strings.ToLower(strings.TrimSpace(query))
	s.mu.RLock()
	filtered := make([]Record, 0, len(s.records))
	for _, r := range s.records {
		if strings.TrimSpace(r.ParentSessionID) != "" || !isDrawnKind(r.Kind) {
			continue
		}
		if q != "" {
			hay := strings.ToLower(r.Prompt + " " + r.Model + " " + r.SessionTitle)
			if !strings.Contains(hay, q) {
				continue
			}
		}
		filtered = append(filtered, cloneRecord(r))
	}
	s.mu.RUnlock()

	sort.SliceStable(filtered, func(i, j int) bool {
		return filtered[i].CreatedAt.After(filtered[j].CreatedAt)
	})

	var groups []DayGroup
	byDay := map[string]int{}
	for _, r := range filtered {
		day := r.CreatedAt.Local().Format("2006-01-02")
		idx, ok := byDay[day]
		if !ok {
			idx = len(groups)
			byDay[day] = idx
			groups = append(groups, DayGroup{Day: day})
		}
		groups[idx].Records = append(groups[idx].Records, r)
	}
	return groups
}

// Lineage 返回目标作品的祖先链路（从最远父图到直接父图）与直接衍生子作品列表。
func (s *Store) Lineage(id string) (ancestors []Record, children []Record) {
	if s == nil || strings.TrimSpace(id) == "" {
		return nil, nil
	}
	s.mu.RLock()
	defer s.mu.RUnlock()

	byID := make(map[string]Record, len(s.records))
	for _, r := range s.records {
		byID[r.ID] = r
		if r.ParentImageID == id {
			children = append(children, cloneRecord(r))
		}
	}
	seen := map[string]bool{id: true}
	cur, ok := byID[id]
	for ok && cur.ParentImageID != "" && !seen[cur.ParentImageID] {
		seen[cur.ParentImageID] = true
		parent, exists := byID[cur.ParentImageID]
		if !exists {
			break
		}
		ancestors = append(ancestors, cloneRecord(parent))
		cur = parent
	}
	// 反转为最远祖先 -> 直接父图顺序
	for i, j := 0, len(ancestors)-1; i < j; i, j = i+1, j-1 {
		ancestors[i], ancestors[j] = ancestors[j], ancestors[i]
	}
	sort.SliceStable(children, func(i, j int) bool {
		return children[i].CreatedAt.After(children[j].CreatedAt)
	})
	return ancestors, children
}

// DeleteBySession 在会话删除时移除关联的画廊索引条目。
func (s *Store) DeleteBySession(sessionID string) (int, error) {
	if s == nil || strings.TrimSpace(sessionID) == "" {
		return 0, nil
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	kept := make([]Record, 0, len(s.records))
	removed := 0
	for _, r := range s.records {
		if r.SessionID == sessionID {
			removed++
			continue
		}
		kept = append(kept, r)
	}
	if removed == 0 {
		return 0, nil
	}
	s.records = kept
	return removed, s.saveLocked()
}

func (s *Store) saveLocked() error {
	if s.filePath == "" {
		return nil
	}
	body, err := json.MarshalIndent(persistedIndex{
		Version: 1,
		Records: s.records,
	}, "", "  ")
	if err != nil {
		return err
	}
	body = append(body, '\n')
	return writeFileAtomic(s.filePath, body, 0o600)
}

func cloneRecord(r Record) Record {
	out := r
	if len(r.SourceRefs) > 0 {
		out.SourceRefs = append([]string(nil), r.SourceRefs...)
	}
	if len(r.SourceMedia) > 0 {
		out.SourceMedia = append([]string(nil), r.SourceMedia...)
	}
	return out
}

func newImageRecordID() string {
	var b [8]byte
	_, _ = rand.Read(b[:])
	return "img-" + hex.EncodeToString(b[:])
}
