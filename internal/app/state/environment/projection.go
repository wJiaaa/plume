// projection.go 定义会话环境卡片增量投影 SessionEnvProjection 与偏好响应式信号 EnvPrefsSig，
// 仅依赖标准库、core/llm、core/agent/workflow 与 mygo/ui，严守 Tier B 同域 DAG 零兄弟包导入边界。
package environment

import (
	"encoding/json"
	"path/filepath"
	"slices"
	"strings"

	"github.com/egoist/mygo/ui"

	corewf "plume/internal/core/agent/workflow"
	"plume/internal/core/llm"
)

// PrefsEqual 按值比较两份环境卡片偏好快照，供 ui.NewSignalFunc 跳过等价写入避免无效重绘。
func PrefsEqual(a, b Prefs) bool {
	return a.Open == b.Open &&
		slices.Equal(a.Hidden, b.Hidden) &&
		slices.Equal(a.Collapsed, b.Collapsed)
}

// ClonePrefs 返回归一化且切片独立的环境卡片偏好副本，避免调用方与信号共享底层数组。
func ClonePrefs(p Prefs) Prefs {
	norm := p.Normalized()
	return Prefs{
		Open:      norm.Open,
		Hidden:    slices.Clone(norm.Hidden),
		Collapsed: slices.Clone(norm.Collapsed),
	}
}

// EnvPrefsSig 封装环境卡片偏好的细粒度响应式信号（基于 ui.NewSignalFunc + slices.Equal），零值惰性可用。
type EnvPrefsSig struct {
	sig *ui.Signal[Prefs]
}

// NewEnvPrefsSig 创建带初始值的环境卡片偏好响应式信号封装。
func NewEnvPrefsSig(initial Prefs) *EnvPrefsSig {
	return &EnvPrefsSig{
		sig: ui.NewSignalFunc(ClonePrefs(initial), PrefsEqual),
	}
}

// Signal 返回底层偏好信号（首次读取时按 fallback 归一化惰性构造，零构建期 Set 写入）。
func (s *EnvPrefsSig) Signal(fallback Prefs) *ui.Signal[Prefs] {
	if s == nil {
		return ui.NewSignalFunc(ClonePrefs(fallback), PrefsEqual)
	}
	if s.sig == nil {
		s.sig = ui.NewSignalFunc(ClonePrefs(fallback), PrefsEqual)
	}
	return s.sig
}

// Get 响应式读取当前环境卡片偏好快照（首次访问时以 fallback 初始化）。
func (s *EnvPrefsSig) Get(fallback Prefs) Prefs {
	if s == nil {
		return ClonePrefs(fallback)
	}
	return s.Signal(fallback).Get()
}

// Peek 非追踪读取当前环境卡片偏好快照（未初始化时直接返回归一化 fallback，不分配信号）。
func (s *EnvPrefsSig) Peek(fallback Prefs) Prefs {
	if s == nil || s.sig == nil {
		return ClonePrefs(fallback)
	}
	return s.sig.Peek()
}

// Set 在主线程推送最新环境卡片偏好快照；等价切片与开关由 PrefsEqual 自动抑制多余通知。
func (s *EnvPrefsSig) Set(next Prefs) {
	if s == nil {
		return
	}
	cloned := ClonePrefs(next)
	if s.sig == nil {
		s.sig = ui.NewSignalFunc(cloned, PrefsEqual)
		return
	}
	s.sig.Set(cloned)
}

// Sync 仅在信号已由订阅者惰性初始化后同步最新偏好快照，避免挂载前预写入提前固化初值。
func (s *EnvPrefsSig) Sync(next Prefs) {
	if s == nil || s.sig == nil {
		return
	}
	s.sig.Set(ClonePrefs(next))
}

// ProjectionToolCall 描述供环境投影提取已批准计划的最小只读工具调用输入，避免反向依赖 state 包。
type ProjectionToolCall struct {
	ID      string
	Name    string
	IsError bool
	Details []byte
}

// ProjectionMessage 描述供环境投影提取文件引用、图片引用与已批准计划的最小只读消息输入。
type ProjectionMessage struct {
	Mine       bool
	FileRefs   []llm.FileAttachment
	Images     []llm.Content
	ToolImages []llm.Content
	ToolCalls  []ProjectionToolCall
}

// DecodeApprovedPlan 解析 submit_plan 工具结果载荷并提取已批准的计划记录；非已批准状态返回 false。
func DecodeApprovedPlan(toolCallID string, details []byte) (corewf.ApprovedPlanEntry, bool) {
	if len(details) == 0 {
		return corewf.ApprovedPlanEntry{}, false
	}
	var det corewf.PlanDetails
	if json.Unmarshal(details, &det) != nil || det.Status != "approved" {
		return corewf.ApprovedPlanEntry{}, false
	}
	return corewf.ApprovedPlanEntry{
		ToolCallID: toolCallID,
		Title:      det.Title,
		Plan:       det.Plan,
		File:       det.File,
		Notes:      det.Notes,
		Handoff:    det.Handoff,
		Model:      det.HandoffModel,
	}, true
}

// SessionEnvProjection 为单个会话维护去重引用、已批准计划与压缩计数的增量投影与独立修订号信号，
// 替代每帧扫描整条会话消息流与重复 json.Unmarshal（主线程独占，零锁，零值可用）。
type SessionEnvProjection struct {
	files           []ReferenceFile
	seenFiles       map[string]struct{}
	images          []llm.Content
	seenImages      map[string]struct{}
	plans           []corewf.ApprovedPlanEntry
	compactionCount int
	initialized     bool

	refsRev       *ui.Signal[uint64]
	plansRev      *ui.Signal[uint64]
	compactionRev *ui.Signal[uint64]
}

// Initialized 报告本投影是否已由会话消息加载、增量写入或静默水合初始化。
func (p *SessionEnvProjection) Initialized() bool {
	return p != nil && p.initialized
}

// RefsRev 响应式读取并订阅本会话文件与图片引用投影的修订号。
func (p *SessionEnvProjection) RefsRev() uint64 {
	if p == nil {
		return 0
	}
	return ensureProjectionRev(&p.refsRev).Get()
}

// PlansRev 响应式读取并订阅本会话已批准计划投影的修订号。
func (p *SessionEnvProjection) PlansRev() uint64 {
	if p == nil {
		return 0
	}
	return ensureProjectionRev(&p.plansRev).Get()
}

// CompactionRev 响应式读取并订阅本会话压缩记录计数投影的修订号。
func (p *SessionEnvProjection) CompactionRev() uint64 {
	if p == nil {
		return 0
	}
	return ensureProjectionRev(&p.compactionRev).Get()
}

// RefsRevPeek 非追踪读取引用投影修订号（不分配信号，供诊断与测试校验使用）。
func (p *SessionEnvProjection) RefsRevPeek() uint64 {
	if p == nil || p.refsRev == nil {
		return 0
	}
	return p.refsRev.Peek()
}

// PlansRevPeek 非追踪读取已批准计划投影修订号（不分配信号，供诊断与测试校验使用）。
func (p *SessionEnvProjection) PlansRevPeek() uint64 {
	if p == nil || p.plansRev == nil {
		return 0
	}
	return p.plansRev.Peek()
}

// CompactionRevPeek 非追踪读取压缩计数投影修订号（不分配信号，供诊断与测试校验使用）。
func (p *SessionEnvProjection) CompactionRevPeek() uint64 {
	if p == nil || p.compactionRev == nil {
		return 0
	}
	return p.compactionRev.Peek()
}

// FileRefs 返回去重后的文件引用快照副本（按首次出现保序）。
func (p *SessionEnvProjection) FileRefs() []ReferenceFile {
	if p == nil || len(p.files) == 0 {
		return nil
	}
	return slices.Clone(p.files)
}

// ImageRefs 返回去重后的消息与工具图片快照副本（按首次出现保序）。
func (p *SessionEnvProjection) ImageRefs() []llm.Content {
	if p == nil || len(p.images) == 0 {
		return nil
	}
	return slices.Clone(p.images)
}

// ApprovedPlans 返回会话历史上已批准的计划快照副本（按出现顺序排列）。
func (p *SessionEnvProjection) ApprovedPlans() []corewf.ApprovedPlanEntry {
	if p == nil || len(p.plans) == 0 {
		return nil
	}
	return slices.Clone(p.plans)
}

// CompactionCount 返回当前投影记录的压缩次数。
func (p *SessionEnvProjection) CompactionCount() int {
	if p == nil {
		return 0
	}
	return p.compactionCount
}

// HydrateQuiet 在未初始化时静默按全量消息与压缩次数填充投影数据，严禁触发任何 Signal.Set（供构建期与裸测试夹具惰性对齐）。
func (p *SessionEnvProjection) HydrateQuiet(msgs []ProjectionMessage, compactionCount int) {
	if p == nil || p.initialized {
		return
	}
	files, seenFiles, images, seenImages, plans := projectMessages(msgs)
	p.files = files
	p.seenFiles = seenFiles
	p.images = images
	p.seenImages = seenImages
	p.plans = plans
	p.compactionCount = max(0, compactionCount)
	p.initialized = true
}

// Rebuild 按全量消息与压缩次数重建投影，仅在对应分区实际变化时递增 RefsRev / PlansRev / CompactionRev。
func (p *SessionEnvProjection) Rebuild(msgs []ProjectionMessage, compactionCount int) {
	if p == nil {
		return
	}
	files, seenFiles, images, seenImages, plans := projectMessages(msgs)
	nextComp := max(0, compactionCount)

	refsChanged := !slices.Equal(p.files, files) || !projectionImagesEqual(p.images, images)
	plansChanged := !approvedPlansEqual(p.plans, plans)
	compChanged := p.compactionCount != nextComp

	p.files = files
	p.seenFiles = seenFiles
	p.images = images
	p.seenImages = seenImages
	p.plans = plans
	p.compactionCount = nextComp
	p.initialized = true

	if refsChanged {
		bumpProjectionRev(&p.refsRev)
	}
	if plansChanged {
		bumpProjectionRev(&p.plansRev)
	}
	if compChanged {
		bumpProjectionRev(&p.compactionRev)
	}
}

// Reset 原地清空投影数据并按需推进发生变化的修订号，同时保留底层信号指针不切断订阅。
func (p *SessionEnvProjection) Reset() {
	if p == nil {
		return
	}
	p.Rebuild(nil, 0)
}

// RecordMessage 增量合入单条新增消息的文件引用、图片引用与已批准计划，仅在实际新增或变化时推进对应修订号。
func (p *SessionEnvProjection) RecordMessage(msg ProjectionMessage) {
	if p == nil {
		return
	}
	p.initialized = true
	refsChanged := false
	plansChanged := false

	if msg.Mine {
		for _, f := range msg.FileRefs {
			if p.appendFileRef(f) {
				refsChanged = true
			}
		}
		for _, img := range msg.Images {
			if p.appendImageRef(img) {
				refsChanged = true
			}
		}
	}
	for _, img := range msg.ToolImages {
		if p.appendImageRef(img) {
			refsChanged = true
		}
	}
	if !msg.Mine {
		for _, tc := range msg.ToolCalls {
			if tc.Name != "submit_plan" || tc.IsError || len(tc.Details) == 0 {
				continue
			}
			if entry, ok := DecodeApprovedPlan(tc.ID, tc.Details); ok {
				if p.upsertApprovedPlan(entry) {
					plansChanged = true
				}
			}
		}
	}

	if refsChanged {
		bumpProjectionRev(&p.refsRev)
	}
	if plansChanged {
		bumpProjectionRev(&p.plansRev)
	}
}

// RecordToolImages 增量合入工具返回图片并在出现新图片时推进 RefsRev。
func (p *SessionEnvProjection) RecordToolImages(images []llm.Content) {
	if p == nil || len(images) == 0 {
		return
	}
	p.initialized = true
	changed := false
	for _, img := range images {
		if p.appendImageRef(img) {
			changed = true
		}
	}
	if changed {
		bumpProjectionRev(&p.refsRev)
	}
}

// RecordApprovedPlanTool 在 submit_plan 工具完成时增量合入已批准计划并在内容变化时推进 PlansRev。
func (p *SessionEnvProjection) RecordApprovedPlanTool(toolCallID, toolName string, isError bool, details []byte) {
	if p == nil || toolName != "submit_plan" || isError || len(details) == 0 {
		return
	}
	p.initialized = true
	entry, ok := DecodeApprovedPlan(toolCallID, details)
	if !ok {
		return
	}
	if p.upsertApprovedPlan(entry) {
		bumpProjectionRev(&p.plansRev)
	}
}

// SyncCompactionCount 同步会话压缩记录计数，仅当数量变化时推进 CompactionRev。
func (p *SessionEnvProjection) SyncCompactionCount(count int) {
	if p == nil {
		return
	}
	next := max(0, count)
	if p.compactionCount == next {
		return
	}
	p.compactionCount = next
	bumpProjectionRev(&p.compactionRev)
}

func (p *SessionEnvProjection) appendFileRef(f llm.FileAttachment) bool {
	path := strings.TrimSpace(f.Path)
	if path == "" {
		return false
	}
	if p.seenFiles == nil {
		p.seenFiles = map[string]struct{}{}
	}
	if _, dup := p.seenFiles[path]; dup {
		return false
	}
	p.seenFiles[path] = struct{}{}
	name := strings.TrimSpace(f.Name)
	if name == "" {
		name = filepath.Base(path)
	}
	p.files = append(p.files, ReferenceFile{Name: name, Path: path})
	return true
}

func (p *SessionEnvProjection) appendImageRef(img llm.Content) bool {
	key := projectionImageKey(img)
	if key == "" {
		return false
	}
	if p.seenImages == nil {
		p.seenImages = map[string]struct{}{}
	}
	if _, dup := p.seenImages[key]; dup {
		return false
	}
	p.seenImages[key] = struct{}{}
	p.images = append(p.images, img)
	return true
}

func (p *SessionEnvProjection) upsertApprovedPlan(entry corewf.ApprovedPlanEntry) bool {
	if entry.ToolCallID != "" {
		for i := range p.plans {
			if p.plans[i].ToolCallID == entry.ToolCallID {
				if approvedPlanEqual(p.plans[i], entry) {
					return false
				}
				p.plans[i] = entry
				return true
			}
		}
	}
	p.plans = append(p.plans, entry)
	return true
}

func projectMessages(msgs []ProjectionMessage) (
	files []ReferenceFile,
	seenFiles map[string]struct{},
	images []llm.Content,
	seenImages map[string]struct{},
	plans []corewf.ApprovedPlanEntry,
) {
	tmp := SessionEnvProjection{}
	for _, msg := range msgs {
		if msg.Mine {
			for _, f := range msg.FileRefs {
				tmp.appendFileRef(f)
			}
			for _, img := range msg.Images {
				tmp.appendImageRef(img)
			}
		}
		for _, img := range msg.ToolImages {
			tmp.appendImageRef(img)
		}
		if !msg.Mine {
			for _, tc := range msg.ToolCalls {
				if tc.Name != "submit_plan" || tc.IsError || len(tc.Details) == 0 {
					continue
				}
				if entry, ok := DecodeApprovedPlan(tc.ID, tc.Details); ok {
					tmp.upsertApprovedPlan(entry)
				}
			}
		}
	}
	return tmp.files, tmp.seenFiles, tmp.images, tmp.seenImages, tmp.plans
}

func projectionImageKey(img llm.Content) string {
	if path := strings.TrimSpace(img.Path); path != "" {
		return path
	}
	return strings.TrimSpace(img.Data)
}

func projectionImageEqual(a, b llm.Content) bool {
	return strings.TrimSpace(a.Path) == strings.TrimSpace(b.Path) &&
		strings.TrimSpace(a.Data) == strings.TrimSpace(b.Data) &&
		strings.TrimSpace(a.Name) == strings.TrimSpace(b.Name) &&
		strings.TrimSpace(a.Label) == strings.TrimSpace(b.Label) &&
		strings.TrimSpace(a.SourcePath) == strings.TrimSpace(b.SourcePath) &&
		strings.TrimSpace(a.MediaType) == strings.TrimSpace(b.MediaType)
}

func projectionImagesEqual(a, b []llm.Content) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if !projectionImageEqual(a[i], b[i]) {
			return false
		}
	}
	return true
}

func approvedPlanEqual(a, b corewf.ApprovedPlanEntry) bool {
	return a.ToolCallID == b.ToolCallID &&
		a.Title == b.Title &&
		a.Plan == b.Plan &&
		a.File == b.File &&
		a.Notes == b.Notes &&
		a.Handoff == b.Handoff &&
		a.Model == b.Model &&
		a.ApprovedAt.Equal(b.ApprovedAt)
}

func approvedPlansEqual(a, b []corewf.ApprovedPlanEntry) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if !approvedPlanEqual(a[i], b[i]) {
			return false
		}
	}
	return true
}

func ensureProjectionRev(slot **ui.Signal[uint64]) *ui.Signal[uint64] {
	if *slot == nil {
		*slot = ui.NewSignal(uint64(0))
	}
	return *slot
}

func bumpProjectionRev(slot **ui.Signal[uint64]) {
	sig := ensureProjectionRev(slot)
	sig.Set(sig.Peek() + 1)
}
