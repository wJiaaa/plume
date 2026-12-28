// turn_tools.go 实现按 (sessionId, fromMs, toMs) 复用主对话工具卡片流的通用原语 <PlumeTurnTools>，
// 仅在宿主完成 Owner == pluginID 强校验后渲染对应回合的工具调用卡片。
package embedded

import (
	"math"
	"strings"

	tsx "github.com/egoist/mygo-tsx"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

// TurnToolsOptions 描述外部 TSX 视图嵌入主对话回合工具卡片流的参数。
type TurnToolsOptions struct {
	Key       string
	SessionID string
	FromMs    int64
	ToMs      int64
}

type plumeTurnToolsProps struct {
	Key       string  `json:"key,omitempty"`
	SessionID string  `json:"sessionId"`
	FromMs    float64 `json:"fromMs,omitempty"`
	ToMs      float64 `json:"toMs,omitempty"`
}

type turnToolsKey struct {
	sessionID string
	fromMs    int64
	toMs      int64
}

func clampMillis(v float64) int64 {
	if math.IsNaN(v) || math.IsInf(v, 0) || v <= 0 {
		return 0
	}
	return int64(math.Round(v))
}

func mountPlumeTurnTools(p tsx.Props, h Hooks) {
	if h.isClosed() {
		return
	}
	baseKey := strings.TrimSpace(p.String("key"))
	if baseKey == "" {
		baseKey = nextKey("plume-turn-tools")
	}
	sidFn := p.StringFunc("sessionId")
	fromFn := p.FloatFunc("fromMs", 0)
	toFn := p.FloatFunc("toMs", 0)

	box := ui.Column().Key(baseKey).Style(s.Width(s.Fill))
	p.ApplyStyle(box)
	box.Children(func() {
		ui.DynamicOn(func() turnToolsKey {
			return turnToolsKey{
				sessionID: strings.TrimSpace(sidFn()),
				fromMs:    clampMillis(fromFn()),
				toMs:      clampMillis(toFn()),
			}
		}, func(k turnToolsKey) {
			if h.BuildTurnTools == nil || !IsValidSessionID(k.sessionID) {
				return
			}
			h.BuildTurnTools(h.PluginID, h.SurfaceID, TurnToolsOptions{
				Key:       baseKey + "-stream",
				SessionID: k.sessionID,
				FromMs:    k.fromMs,
				ToMs:      k.toMs,
			})
		})
	})
}
