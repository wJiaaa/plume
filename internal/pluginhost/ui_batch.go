package pluginhost

import (
	"sort"
	"sync"
	"time"

	"github.com/wJiaaa/plume/pkg/uischema"
)

const (
	// MaxDocsPerPlugin 是每个插件最多保留的并发可见 UI 文档数。
	MaxDocsPerPlugin = 8
	// MaxTotalPendingUIBytes 是所有待投递与缓存 UI 文档的字节总量上限（1 MiB）。
	MaxTotalPendingUIBytes = 1024 * 1024
	// DefaultUIFrameInterval 是最高 60Hz 的最小派送节拍（16⅔ ms）。
	DefaultUIFrameInterval = time.Second / 60
)

// Clock 抽象时间与一次性定时器，便于在单测中注入手动帧时钟与假时钟。
type Clock interface {
	Now() time.Time
	AfterFunc(d time.Duration, fn func()) Stoppable
}

// Stoppable 是可停止的一次性定时器句柄。
type Stoppable interface {
	Stop() bool
}

type realClock struct{}

func (realClock) Now() time.Time { return time.Now() }
func (realClock) AfterFunc(d time.Duration, fn func()) Stoppable {
	return time.AfterFunc(d, fn)
}

// PublishedDocument 是按帧合批后投递给原生 UI 层的不可变文档快照。
type PublishedDocument struct {
	PluginID    string
	DisplayName string
	Generation  string
	Revision    uint64
	Document    uischema.Document
}

// UIBatchStats 汇报合批器累计投递、丢弃与当前容量占用。
type UIBatchStats struct {
	Deliveries   uint64
	Dropped      uint64
	ActiveDocs   int
	PendingBytes int
}

// UIBatchConfig 配置纯 Go 按帧合批器。
type UIBatchConfig struct {
	Deliver     func(fn func())
	OnSnapshot  func(docs []PublishedDocument)
	Clock       Clock
	MinInterval time.Duration
}

type docKey struct {
	pluginID   string
	generation string
	docID      string
}

type storedDoc struct {
	pub  PublishedDocument
	size int
}

// UIBatch 在后台以最高 60Hz 节拍和每窗口单 pending ticket 合并多路 ui.publish 推送，
// 空闲时不维持任何常驻 timer，进程退出/换代或窗口关闭时立即废弃旧快照。
type UIBatch struct {
	deliver     func(fn func())
	onSnapshot  func(docs []PublishedDocument)
	clock       Clock
	minInterval time.Duration

	mu             sync.Mutex
	closed         bool
	docs           map[docKey]storedDoc
	perPluginCount map[string]int
	revokedGen     map[string]map[string]struct{} // pluginID -> invalidated generations
	totalBytes     int
	dirty          bool
	ticketPending  bool
	lastDelivery   time.Time
	scheduledTimer Stoppable
	deliveries     uint64
	dropped        uint64
}

// NewUIBatch 构造按帧 UI 合批器。
func NewUIBatch(cfg UIBatchConfig) *UIBatch {
	clk := cfg.Clock
	if clk == nil {
		clk = realClock{}
	}
	interval := cfg.MinInterval
	if interval <= 0 {
		interval = DefaultUIFrameInterval
	}
	deliver := cfg.Deliver
	if deliver == nil {
		deliver = func(fn func()) { fn() }
	}
	return &UIBatch{
		deliver:        deliver,
		onSnapshot:     cfg.OnSnapshot,
		clock:          clk,
		minInterval:    interval,
		docs:           make(map[docKey]storedDoc),
		perPluginCount: make(map[string]int),
		revokedGen:     make(map[string]map[string]struct{}),
	}
}

// Publish 合并或插入一条经验证的 UI 文档。
// 遵循 (pluginID, generation, docID) 严格递增 revision、每插件 <=8 文档、总字节 <=1 MiB 约束；
// 满载时优先允许更新已有同键，新键超限直接丢弃计数且绝不阻塞。
func (b *UIBatch) Publish(pluginID, displayName, generation string, revision uint64, doc uischema.Document, rawBytes int) bool {
	if pluginID == "" || generation == "" || revision < 1 || revision > uischema.MaxRevision || rawBytes <= 0 || rawBytes > uischema.MaxDocumentBytes {
		b.recordDrop()
		return false
	}
	if err := doc.Validate(); err != nil {
		b.recordDrop()
		return false
	}

	b.mu.Lock()
	if b.closed {
		b.dropped++
		b.mu.Unlock()
		return false
	}
	if gens := b.revokedGen[pluginID]; gens != nil {
		if _, dead := gens[generation]; dead {
			b.dropped++
			b.mu.Unlock()
			return false
		}
	}

	k := docKey{pluginID: pluginID, generation: generation, docID: doc.ID}
	if prev, exists := b.docs[k]; exists {
		if revision <= prev.pub.Revision {
			b.dropped++
			b.mu.Unlock()
			return false
		}
		nextTotal := b.totalBytes - prev.size + rawBytes
		if nextTotal > MaxTotalPendingUIBytes {
			b.dropped++
			b.mu.Unlock()
			return false
		}
		b.docs[k] = storedDoc{
			pub: PublishedDocument{
				PluginID:    pluginID,
				DisplayName: displayName,
				Generation:  generation,
				Revision:    revision,
				Document:    doc.Clone(),
			},
			size: rawBytes,
		}
		b.totalBytes = nextTotal
	} else {
		if b.perPluginCount[pluginID] >= MaxDocsPerPlugin || b.totalBytes+rawBytes > MaxTotalPendingUIBytes {
			b.dropped++
			b.mu.Unlock()
			return false
		}
		b.docs[k] = storedDoc{
			pub: PublishedDocument{
				PluginID:    pluginID,
				DisplayName: displayName,
				Generation:  generation,
				Revision:    revision,
				Document:    doc.Clone(),
			},
			size: rawBytes,
		}
		b.perPluginCount[pluginID]++
		b.totalBytes += rawBytes
	}

	b.dirty = true
	dispatchNow := b.scheduleLocked()
	b.mu.Unlock()

	if dispatchNow {
		b.deliver(b.flush)
	}
	return true
}

// InvalidatePlugin 立即作废指定插件（或特定代际）的快照，阻止旧代迟到包复活界面。
func (b *UIBatch) InvalidatePlugin(pluginID, generation string) {
	b.mu.Lock()
	if b.closed {
		b.mu.Unlock()
		return
	}
	if generation != "" {
		if b.revokedGen[pluginID] == nil {
			b.revokedGen[pluginID] = make(map[string]struct{})
		}
		b.revokedGen[pluginID][generation] = struct{}{}
	}
	removed := false
	for k, v := range b.docs {
		if k.pluginID == pluginID && (generation == "" || k.generation == generation) {
			delete(b.docs, k)
			b.totalBytes -= v.size
			b.perPluginCount[pluginID]--
			if b.perPluginCount[pluginID] <= 0 {
				delete(b.perPluginCount, pluginID)
			}
			removed = true
		}
	}
	var dispatchNow bool
	if removed {
		b.dirty = true
		dispatchNow = b.scheduleLocked()
	}
	b.mu.Unlock()

	if dispatchNow {
		b.deliver(b.flush)
	}
}

// Close 废弃全部待投递状态与未触发 timer，之后所有回调与迟到推送均为 no-op。
func (b *UIBatch) Close() {
	b.mu.Lock()
	b.closed = true
	if b.scheduledTimer != nil {
		b.scheduledTimer.Stop()
		b.scheduledTimer = nil
	}
	b.docs = make(map[docKey]storedDoc)
	b.perPluginCount = make(map[string]int)
	b.totalBytes = 0
	b.dirty = false
	b.ticketPending = false
	b.mu.Unlock()
}

// Lookup 按 (pluginID, instanceGeneration, docID) 精确返回指定实例代际的当前文档快照副本，
// 供宿主在 UI 点击回传时严格核对原实例代际，阻止旧代点击串投至新代进程。
func (b *UIBatch) Lookup(pluginID, generation, docID string) (PublishedDocument, bool) {
	if pluginID == "" || generation == "" || docID == "" {
		return PublishedDocument{}, false
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.closed {
		return PublishedDocument{}, false
	}
	v, ok := b.docs[docKey{pluginID: pluginID, generation: generation, docID: docID}]
	if !ok {
		return PublishedDocument{}, false
	}
	out := v.pub
	out.Document = out.Document.Clone()
	return out, true
}

// LookupCurrent 返回指定插件与文档 ID 当前已生效的最新快照副本，供 DispatchAction 验证 revision 与字段。
func (b *UIBatch) LookupCurrent(pluginID, docID string) (PublishedDocument, bool) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.closed {
		return PublishedDocument{}, false
	}
	var (
		best  PublishedDocument
		found bool
	)
	for k, v := range b.docs {
		if k.pluginID == pluginID && k.docID == docID {
			if !found || v.pub.Revision > best.Revision {
				best = v.pub
				found = true
			}
		}
	}
	if !found {
		return PublishedDocument{}, false
	}
	best.Document = best.Document.Clone()
	return best, true
}

// Snapshot 返回当前所有已验证文档的不可变有序副本。
func (b *UIBatch) Snapshot() []PublishedDocument {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buildSnapshotLocked()
}

// Stats 返回合批器当前计数快照。
func (b *UIBatch) Stats() UIBatchStats {
	b.mu.Lock()
	defer b.mu.Unlock()
	return UIBatchStats{
		Deliveries:   b.deliveries,
		Dropped:      b.dropped,
		ActiveDocs:   len(b.docs),
		PendingBytes: b.totalBytes,
	}
}

func (b *UIBatch) recordDrop() {
	b.mu.Lock()
	b.dropped++
	b.mu.Unlock()
}

// scheduleLocked 要求调用方已持锁。返回值 true 表示调用方解锁后需立即调用 b.deliver(b.flush)。
func (b *UIBatch) scheduleLocked() bool {
	if b.closed || !b.dirty || b.ticketPending {
		return false
	}
	now := b.clock.Now()
	if b.lastDelivery.IsZero() || now.Sub(b.lastDelivery) >= b.minInterval {
		b.ticketPending = true
		return true
	}
	wait := b.minInterval - now.Sub(b.lastDelivery)
	b.ticketPending = true
	b.scheduledTimer = b.clock.AfterFunc(wait, func() {
		b.mu.Lock()
		b.scheduledTimer = nil
		if b.closed {
			b.ticketPending = false
			b.mu.Unlock()
			return
		}
		b.mu.Unlock()
		b.deliver(b.flush)
	})
	return false
}

// flush 在主线程（Window.Update 回调）运行：取本批快照、交付 UI，再释放 ticket 并按脏位决定是否安排下一拍。
func (b *UIBatch) flush() {
	b.mu.Lock()
	if b.closed {
		b.ticketPending = false
		b.mu.Unlock()
		return
	}
	snapshot := b.buildSnapshotLocked()
	b.dirty = false
	b.lastDelivery = b.clock.Now()
	b.deliveries++
	onSnap := b.onSnapshot
	b.mu.Unlock()

	// 先由 UI 消费本批快照，期间 ticketPending 仍保持 true（慢/隐藏窗口绝不积压多个回调）。
	if onSnap != nil {
		onSnap(snapshot)
	}

	b.mu.Lock()
	b.ticketPending = false
	dispatchNext := false
	if !b.closed && b.dirty {
		dispatchNext = b.scheduleLocked()
	}
	b.mu.Unlock()

	if dispatchNext {
		b.deliver(b.flush)
	}
}

func (b *UIBatch) buildSnapshotLocked() []PublishedDocument {
	if len(b.docs) == 0 {
		return nil
	}
	out := make([]PublishedDocument, 0, len(b.docs))
	for _, v := range b.docs {
		pub := v.pub
		pub.Document = pub.Document.Clone()
		out = append(out, pub)
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].PluginID != out[j].PluginID {
			return out[i].PluginID < out[j].PluginID
		}
		if out[i].Document.ID != out[j].Document.ID {
			return out[i].Document.ID < out[j].Document.ID
		}
		return out[i].Revision < out[j].Revision
	})
	return out
}
