// delivery.go 定义文件交付卡缓存、右侧 DiffStream 审核面板状态、单文件/整轮撤销确认框与连文件撤回/编辑重发弹窗状态。
package workflow

import (
	"fmt"
	"path/filepath"
	"strings"

	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/editor"

	"plume/internal/core/llm"
	"plume/internal/core/workspace/filechanges"
)

// DiffDocument 保存一对可被多个窗格 *editor.DiffState 并发共享的底层文档缓冲区。
// 各窗格挂载时各自创建独占的 *editor.DiffState 引用同一对 Old/New，独立管理滚动、选区、光标、标注与布局。
type DiffDocument struct {
	Old *editor.Buffer
	New *editor.Buffer
}

// NewDiffDocument 根据文件路径与旧/新文本构造共享双侧缓冲区，并按文件名后缀绑定语法高亮语言。
func NewDiffDocument(filePath, oldText, newText string) *DiffDocument {
	oldBuf := editor.NewBuffer(oldText)
	newBuf := editor.NewBuffer(newText)
	if lang := editor.LanguageFor(filepath.Base(filePath)); lang != nil {
		oldBuf.SetLanguage(lang)
		newBuf.SetLanguage(lang)
	}
	return &DiffDocument{Old: oldBuf, New: newBuf}
}

// SetLanguage 同步切换双侧共享缓冲区的语法高亮语言（nil 表示纯文本）。
func (d *DiffDocument) SetLanguage(lang *editor.Language) {
	if d == nil {
		return
	}
	if d.Old != nil {
		d.Old.SetLanguage(lang)
	}
	if d.New != nil {
		d.New.SetLanguage(lang)
	}
}

// ReviewImageDiff 缓存交付审核与悬停预览中单个图片变更的解码位图与尺寸信息。
type ReviewImageDiff struct {
	OldBmp       *ui.Bitmap
	OldW, OldH   int
	OldSizeBytes int64
	NewBmp       *ui.Bitmap
	NewW, NewH   int
	NewSizeBytes int64
}

// DeliveryEntry 保存单个回合末尾「文件交付卡」的折叠态、异步采集签名、预览状态与撤销锁。
type DeliveryEntry struct {
	TurnKey            string
	SessionID          string
	CWD                string
	Signature          string
	PendingSig         string
	Summary            filechanges.Summary
	Expanded           bool // 顶栏整卡是否展开显示文件列表（默认 false，收起为单行摘要栏）
	ShowAll            bool // 文件数超过阈值时，展开态内是否已二次展开全部剩余文件
	Undoing            bool
	PreviewPath        string
	PreviewFocus       bool
	DismissedFocusPath string
	PreviewDiffDoc     *DiffDocument
	PreviewImages      map[string]*ReviewImageDiff
	RowHandles         map[string]*ui.Element
}

// PrewarmedDelivery 保存会话加载或回合结算阶段后台预热完成的交付摘要，供交付卡首帧直接命中。
type PrewarmedDelivery struct {
	SessionID  string
	ContentKey string
	Signature  string
	Summary    filechanges.Summary
}

// DeliverySignature 基于变更引用生成稳定的内容键（不含 Revision）与含修订号签名。
// 无任何变更引用时返回空串，确保与交付卡缓存校验规则完全一致。
func DeliverySignature(sessionID, cwd string, rev int, refs []*llm.FileChangeRef) (contentKey, sig string) {
	if len(refs) == 0 {
		return "", ""
	}
	parts := make([]string, 0, len(refs)*2)
	for _, r := range refs {
		if r == nil {
			continue
		}
		parts = append(parts, strings.Join(r.IDs, "+"), r.Warning)
	}
	if len(parts) == 0 {
		return "", ""
	}
	refsKey := strings.Join(parts, "|")
	contentKey = sessionID + "|" + cwd + "|" + refsKey
	sig = fmt.Sprintf("%s|%s|r%d:%s", sessionID, cwd, rev, refsKey)
	return contentKey, sig
}

// DeliveryCache 按 sessionID:turnSeq 缓存文件交付卡状态，并按稳定内容键缓存后台预热摘要。
type DeliveryCache struct {
	Entries   map[string]*DeliveryEntry
	Prewarmed map[string]*PrewarmedDelivery
	Revision  int
	revSig    *ui.Signal[uint64]
}

// NewDeliveryCache 创建交付卡缓存。
func NewDeliveryCache() *DeliveryCache {
	return &DeliveryCache{
		Entries:   map[string]*DeliveryEntry{},
		Prewarmed: map[string]*PrewarmedDelivery{},
	}
}

// Entry 返回或创建指定回合键的交付卡状态条目。
func (c *DeliveryCache) Entry(key string) *DeliveryEntry {
	if c.Entries == nil {
		c.Entries = map[string]*DeliveryEntry{}
	}
	e, ok := c.Entries[key]
	if !ok {
		e = &DeliveryEntry{TurnKey: key, RowHandles: map[string]*ui.Element{}}
		c.Entries[key] = e
	}
	return e
}

// StorePrewarmed 写入按稳定内容键索引的预热交付摘要，并驱逐同会话旧轮次的过期预热条目。
func (c *DeliveryCache) StorePrewarmed(sessionID, contentKey, sig string, sum filechanges.Summary) {
	if c == nil || contentKey == "" {
		return
	}
	if c.Prewarmed == nil {
		c.Prewarmed = map[string]*PrewarmedDelivery{}
	}
	// 因为每个会话仅最末已结算回合会挂出交付卡，所以覆盖时同步清理同会话旧轮次预热缓存，防止跨轮累积。
	if sessionID != "" {
		for k, p := range c.Prewarmed {
			if k != contentKey && p != nil && p.SessionID == sessionID {
				delete(c.Prewarmed, k)
			}
		}
	}
	c.Prewarmed[contentKey] = &PrewarmedDelivery{
		SessionID:  sessionID,
		ContentKey: contentKey,
		Signature:  sig,
		Summary:    sum,
	}
}

// LookupPrewarmed 非破坏式查询指定内容键的预热交付摘要，兼容双分屏与独立副窗同会话挂载。
func (c *DeliveryCache) LookupPrewarmed(contentKey string) (*PrewarmedDelivery, bool) {
	if c == nil || contentKey == "" || len(c.Prewarmed) == 0 {
		return nil, false
	}
	p, ok := c.Prewarmed[contentKey]
	return p, ok && p != nil
}

// HasFreshPrewarmed 报告指定内容键的预热摘要是否已匹配最新修订签名。
func (c *DeliveryCache) HasFreshPrewarmed(contentKey, sig string) bool {
	p, ok := c.LookupPrewarmed(contentKey)
	return ok && sig != "" && p.Signature == sig
}

// CleanupSession 清除指定会话的交付卡缓存与预热摘要，防止会话关闭/删除后长期堆积。
func (c *DeliveryCache) CleanupSession(sessionID, uiKey string) {
	if c == nil {
		return
	}
	for k, e := range c.Entries {
		if (sessionID != "" && e.SessionID == sessionID) || (uiKey != "" && strings.HasPrefix(k, uiKey+":")) {
			delete(c.Entries, k)
		}
	}
	if sessionID != "" {
		for k, p := range c.Prewarmed {
			if p != nil && p.SessionID == sessionID {
				delete(c.Prewarmed, k)
			}
		}
	}
}

// WatchRev 响应式订阅交付卡缓存版本号信号，供所有交付卡即时感知磁盘状态变化与撤销资格更新。
func (c *DeliveryCache) WatchRev() uint64 {
	if c == nil {
		return 0
	}
	if c.revSig == nil {
		c.revSig = ui.NewSignal(uint64(c.Revision))
	}
	return c.revSig.Get()
}

// Bump 推进缓存版本号并唤醒原生信号，促使所有交付卡重新核查磁盘撤销资格。
func (c *DeliveryCache) Bump() {
	if c == nil {
		return
	}
	c.Revision++
	if c.revSig != nil {
		c.revSig.Set(uint64(c.Revision))
	}
}

// DeliveryUndoConfirm 描述点击交付卡单文件或整轮「撤销」后的确认弹窗状态。
type DeliveryUndoConfirm struct {
	SessionID string
	WindowID  string // 归属窗口 ID（空串兼容旧夹具按 TargetPaneID 归属）
	CWD       string
	TurnKey   string
	Title     string
	Detail    string
	ChangeIDs []string
	Single    string // 非空表示仅撤销单文件
}

// ReviewPanelState 保存隐藏审核面板（基于 DiffStream）的展示与展开状态。
type ReviewPanelState struct {
	SessionID  string
	CWD        string
	Title      string
	SingleFile string // 非空时仅展示该单个文件
	TurnKey    string
	Summary    filechanges.Summary
	OpenFiles  map[string]bool
	DiffDocs   map[string]*DiffDocument
	ImageDiffs map[string]*ReviewImageDiff
	Scroll     *ui.ScrollState
	Undoing    bool
}

func ensureScroll(dst **ui.ScrollState) *ui.ScrollState {
	if *dst == nil {
		*dst = ui.NewScrollState()
	}
	return *dst
}

func resetScroll(dst **ui.ScrollState) {
	ensureScroll(dst).ScrollTo(0, 0)
}

// ScrollState 返回审核面板的非空滚动状态（首次访问时惰性创建）。
func (s *ReviewPanelState) ScrollState() *ui.ScrollState {
	if s == nil {
		return ui.NewScrollState()
	}
	return ensureScroll(&s.Scroll)
}

// ResetScroll 将审核面板滚动位置安全复位至顶部（未初始化时先创建滚动状态）。
func (s *ReviewPanelState) ResetScroll() {
	if s == nil {
		return
	}
	resetScroll(&s.Scroll)
}

// RevertWithFilesState 保存撤回消息或编辑重发时的文件预演结果与双按钮确认弹窗状态。
type RevertWithFilesState struct {
	SessionID      string
	WindowID       string // 归属窗口 ID（空串兼容旧夹具按 TargetPaneID 归属）
	CWD            string
	Seq            int
	Preview        string
	RestoreText    string
	IsEditResend   bool
	EditedText     string
	EditedImages   []llm.Content
	EditedFileRefs []llm.FileAttachment
	Plan           filechanges.RevertPlan
	ChangeIDs      []string
	Checking       bool
	Submitting     bool
}
