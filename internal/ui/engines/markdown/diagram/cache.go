// Package diagram 提供零外网、跨平台、无头稳定的离线 LaTeX 数学公式与 Mermaid 图表矢量 SVG 排版引擎。
//
// cache.go 实现 400 条并发安全 LRU 缓存（含失败负缓存）及通用 SVG 辅助函数。
package diagram

import (
	"container/list"
	"fmt"
	"math"
	"strings"
	"sync"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

// DefaultCacheCapacity 为数学公式与 Mermaid 图表各自的 LRU 缓存上限（含失败负缓存条目）。
const DefaultCacheCapacity = 400

// MathResult 描述一次 LaTeX 公式离线矢量排版的结果与基线度量信息。
type MathResult struct {
	SVG      *ui.SVG
	RawSVG   string
	Width    float32
	Height   float32
	Ascent   float32 // 基线以上高度（对应 markdown.InlineObject.Height）
	Descent  float32 // 基线以下深度（对应 markdown.InlineObject.Depth）
	Display  bool
	FontSize float32
}

// MermaidResult 描述一次 Mermaid 图表离线排版的结果：流程图与状态图只有 Flow，其余类型只有 SVG 与切片。
type MermaidResult struct {
	Flow   *FlowScene
	SVG    *ui.SVG
	RawSVG string
	Width  float32
	Height float32
	Kind   MermaidKind
	// Tiles 按行、列排列的切片；仅当整图超出单片边长时非空，此时应拼接切片而不是直接画 SVG。
	Tiles [][]MermaidTile
}

// ClearCaches 清空全局数学公式与 Mermaid LRU 缓存（用于测试隔离）。
func ClearCaches() {
	defaultMathCache.Clear()
	defaultMermaidCache.Clear()
}

type cacheEntry[V any] struct {
	key string
	val V
	err error
}

// lruCache 是支持失败负缓存的并发安全定容 LRU 缓存。
type lruCache[V any] struct {
	mu    sync.Mutex
	cap   int
	ll    *list.List
	items map[string]*list.Element
}

func newLRUCache[V any](capacity int) *lruCache[V] {
	if capacity <= 0 {
		capacity = DefaultCacheCapacity
	}
	return &lruCache[V]{
		cap:   capacity,
		ll:    list.New(),
		items: make(map[string]*list.Element, capacity),
	}
}

func (c *lruCache[V]) Get(key string) (val V, err error, hit bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if el, ok := c.items[key]; ok {
		c.ll.MoveToFront(el)
		ent := el.Value.(*cacheEntry[V])
		return ent.val, ent.err, true
	}
	return val, nil, false
}

func (c *lruCache[V]) Put(key string, val V, err error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if el, ok := c.items[key]; ok {
		ent := el.Value.(*cacheEntry[V])
		ent.val = val
		ent.err = err
		c.ll.MoveToFront(el)
		return
	}
	el := c.ll.PushFront(&cacheEntry[V]{key: key, val: val, err: err})
	c.items[key] = el
	for c.ll.Len() > c.cap {
		tail := c.ll.Back()
		if tail == nil {
			break
		}
		ent := tail.Value.(*cacheEntry[V])
		delete(c.items, ent.key)
		c.ll.Remove(tail)
	}
}

func (c *lruCache[V]) Len() int {
	c.mu.Lock()
	n := c.ll.Len()
	c.mu.Unlock()
	return n
}

func (c *lruCache[V]) Clear() {
	c.mu.Lock()
	c.ll.Init()
	clear(c.items)
	c.mu.Unlock()
}

var (
	defaultMathCache    = newLRUCache[MathResult](DefaultCacheCapacity)
	defaultMermaidCache = newLRUCache[MermaidResult](DefaultCacheCapacity)
)

// MathCacheLen 返回当前数学公式 LRU 缓存条目数（含负缓存，供单测验证）。
func MathCacheLen() int { return defaultMathCache.Len() }

// MermaidCacheLen 返回当前 Mermaid LRU 缓存条目数（含负缓存，供单测验证）。
func MermaidCacheLen() int { return defaultMermaidCache.Len() }

func escapeXML(s string) string {
	var b strings.Builder
	b.Grow(len(s) + 8)
	for _, r := range s {
		switch r {
		case '&':
			b.WriteString("&amp;")
		case '<':
			b.WriteString("&lt;")
		case '>':
			b.WriteString("&gt;")
		case '"':
			b.WriteString("&quot;")
		case '\'':
			b.WriteString("&#39;")
		default:
			if r >= 0x20 || r == '\t' || r == '\n' {
				b.WriteRune(r)
			}
		}
	}
	return b.String()
}

func fmtF(v float64) string {
	if math.IsNaN(v) || math.IsInf(v, 0) {
		return "0"
	}
	r := math.Round(v*100) / 100
	if r == 0 {
		return "0"
	}
	return strings.TrimRight(strings.TrimRight(fmt.Sprintf("%.2f", r), "0"), ".")
}

func cssRGBA(c style.Color) string {
	if c.A == 255 {
		return fmt.Sprintf("rgb(%d,%d,%d)", c.R, c.G, c.B)
	}
	a := float64(c.A) / 255.0
	return fmt.Sprintf("rgba(%d,%d,%d,%s)", c.R, c.G, c.B, fmtF(a))
}

// estimateTextWidth 按字符宽窄估算文本水平宽度（单位同 fontSize，纯 CPU 零依赖，兼顾 CJK 与拉丁符号）。
func estimateTextWidth(s string, fontSize float64, bold bool) float64 {
	if s == "" || fontSize <= 0 {
		return 0
	}
	scale := 1.0
	if bold {
		scale = 1.05
	}
	var w float64
	for _, r := range s {
		switch {
		case r == ' ':
			w += 0.30
		case r == 'i' || r == 'l' || r == 'I' || r == 'j' || r == '.' || r == ',' || r == ':' || r == ';' || r == '!' || r == '|' || r == '\'':
			w += 0.32
		case r == 'f' || r == 't' || r == 'r' || r == '(' || r == ')' || r == '[' || r == ']' || r == '{' || r == '}':
			w += 0.38
		case r == 'm' || r == 'w' || r == 'M' || r == 'W' || r == '@' || r == '%':
			w += 0.84
		case r >= 'A' && r <= 'Z':
			w += 0.68
		case r >= '0' && r <= '9':
			w += 0.56
		case r >= 0x20 && r <= 0x7e:
			w += 0.54
		case r >= 0x0370 && r <= 0x03ff: // 希腊字母
			w += 0.60
		case r >= 0x2190 && r <= 0x22ff: // 数学符号与箭头
			w += 0.78
		case r >= 0x2e80 && r <= 0x9fff || r >= 0xac00 && r <= 0xd7af || r >= 0xf900 && r <= 0xfaff || r >= 0xff00 && r <= 0xffef:
			w += 1.02
		default:
			w += 0.68
		}
	}
	return w * fontSize * scale
}
