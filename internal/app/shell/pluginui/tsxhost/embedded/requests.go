// requests.go 实现通用跨插件审批/提问/计划确认卡承接原语 <PlumeRequests>，
// 仅承接归属当前插件的会话请求，隐藏或卸载时自动释放认领并恢复主舞台承接。
package embedded

import (
	"encoding/json"
	"maps"
	"slices"
	"strings"

	tsx "github.com/egoist/mygo-tsx"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

// RequestsOptions 描述外部 TSX 视图就地承接插件自有会话待处理请求卡的配置契约。
type RequestsOptions struct {
	Key        string
	SessionIDs func() []string
	Source     func(sessionID string) string
	Prefer     func() string
	Focus      func() int
	Others     bool
	Visible    func() bool
}

type plumeRequestsProps struct {
	Key        string  `json:"key,omitempty"`
	SessionIDs string  `json:"sessionIds,omitempty"`
	SourceMap  string  `json:"sourceMap,omitempty"`
	Prefer     string  `json:"prefer,omitempty"`
	FocusSeq   float64 `json:"focusSeq,omitempty"`
	Others     bool    `json:"others,omitempty"`
	Disabled   bool    `json:"disabled,omitempty"`
}

func parseSessionIDList(raw string) []string {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return nil
	}
	if strings.HasPrefix(trimmed, "[") {
		var list []string
		if json.Unmarshal([]byte(trimmed), &list) == nil {
			return normalizeSessionIDList(list)
		}
	}
	return normalizeSessionIDList(strings.Split(trimmed, ","))
}

func normalizeSessionIDList(raw []string) []string {
	if len(raw) == 0 {
		return nil
	}
	out := make([]string, 0, len(raw))
	seen := make(map[string]struct{}, len(raw))
	for _, item := range raw {
		sid := strings.TrimSpace(item)
		if !IsValidSessionID(sid) {
			continue
		}
		if _, dup := seen[sid]; dup {
			continue
		}
		seen[sid] = struct{}{}
		out = append(out, sid)
	}
	return out
}

func parseSourceMap(raw string) map[string]string {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return nil
	}
	var m map[string]string
	if json.Unmarshal([]byte(trimmed), &m) != nil {
		return nil
	}
	return m
}

func mountPlumeRequests(p tsx.Props, h Hooks) {
	if h.isClosed() {
		return
	}
	baseKey := strings.TrimSpace(p.String("key"))
	if baseKey == "" {
		baseKey = nextKey("plume-requests")
	}
	idsFn := p.StringFunc("sessionIds")
	sourceMapFn := p.StringFunc("sourceMap")
	preferFn := p.StringFunc("prefer")
	disabledFn := p.BoolFunc("disabled", false)
	others := p.Bool("others", false)

	var focusFn func() int
	if p.Has("focusSeq") {
		rawFocus := p.FloatFunc("focusSeq", 0)
		focusFn = func() int { return int(rawFocus()) }
	}

	activeFn := func() bool {
		if h.isClosed() || disabledFn() {
			return false
		}
		return h.SurfaceVisible == nil || h.SurfaceVisible()
	}

	idsMemo := ui.NewMemoFunc(func() []string {
		return parseSessionIDList(idsFn())
	}, slices.Equal)
	srcMemo := ui.NewMemoFunc(func() map[string]string {
		return parseSourceMap(sourceMapFn())
	}, maps.Equal)

	box := ui.Column().Key(baseKey).Style(s.Width(s.Fill), s.NoShrink(true))
	p.ApplyStyle(box)
	box.Children(func() {
		// 使用 ui.Show 将底层 BuildSessionRequests 的挂载生命周期绑定至页面可见态与启用态：
		// PageKeepAlive 切入隐藏态时立即卸载子树并触发 OnCleanup 释放审批认领，恢复主舞台承接。
		ui.Show(activeFn, func() {
			if h.BuildRequests == nil {
				return
			}
			h.BuildRequests(h.PluginID, h.SurfaceID, RequestsOptions{
				Key: baseKey + "-host",
				SessionIDs: func() []string {
					if !activeFn() {
						return nil
					}
					return idsMemo.Get()
				},
				Source: func(sessionID string) string {
					m := srcMemo.Get()
					if m == nil {
						return ""
					}
					return strings.TrimSpace(m[strings.TrimSpace(sessionID)])
				},
				Prefer: func() string {
					return strings.TrimSpace(preferFn())
				},
				Focus:   focusFn,
				Others:  others,
				Visible: activeFn,
			})
		})
	})
}
