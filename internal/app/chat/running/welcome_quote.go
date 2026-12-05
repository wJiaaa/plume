// welcome_quote.go 接入 WelcomeLineContributor（如「每日一句」）：
// 有活跃插件时先留 1 行空占位防输入框跳动，返回后原地淡入，失败或空值回退默认副标题。
package running

import (
	"context"
	"hash/fnv"
	"strconv"
	"strings"

	"github.com/egoist/mygo/ui"

	"plume/internal/app/state"
	"plume/internal/app/state/anim"
	"plume/internal/infra/locales"
	"plume/internal/ui/tokens/theme"
)

type welcomeLineState struct {
	key        string
	text       string
	isQuote    bool
	loading    bool
	allowFadeY bool
}

func (a *view) resolveWelcomeLine(c *ui.Context, m locales.Messages, sid string) welcomeLineState {
	fallbackKey := "default"
	fallbackText := m.WelcomeSubtitleDefault()
	if curProj := a.ProjectForSession(sid); curProj != nil {
		fallbackKey = "project-" + curProj.ID
		fallbackText = m.WelcomeSubtitleProject(curProj.Name)
	}
	if _, ok := a.ActiveModel(); !ok {
		return welcomeLineState{
			key:        "connect",
			text:       m.WelcomeSubtitleConnectMagpie(),
			allowFadeY: true,
		}
	}

	if a.AgentRuntime.Plugins == nil {
		return welcomeLineState{key: fallbackKey, text: fallbackText, allowFadeY: true}
	}
	wc := a.AgentRuntime.Plugins.ActiveWelcomeLineContributor()
	if wc == nil {
		return welcomeLineState{key: fallbackKey, text: fallbackText, allowFadeY: true}
	}

	locale := c.Locale()
	text, ready := wc.CurrentWelcomeLine(locale)
	if !ready {
		lifeCtx := a.LifeCtx
		if lifeCtx == nil {
			lifeCtx = context.Background()
		}
		wc.RefreshWelcomeLine(lifeCtx, locale)
		return welcomeLineState{
			key:     "quote-placeholder",
			text:    "",
			isQuote: true,
			loading: true,
		}
	}
	clean := strings.TrimSpace(text)
	if clean == "" {
		// 刷新失败或返回空值：回退到默认副标题。
		return welcomeLineState{key: fallbackKey, text: fallbackText, allowFadeY: true}
	}
	h := fnv.New64a()
	_, _ = h.Write([]byte(clean))
	return welcomeLineState{
		key:     "quote-" + strconv.FormatUint(h.Sum64(), 36),
		text:    clean,
		isQuote: true,
	}
}

func (a *view) buildWelcomeSubtitleLine(c *ui.Context, p theme.Palette, cp *state.ChatPane, st welcomeLineState, subSize, subLH, subTracking float32, reduced bool) {
	// 始终保留 1lh 最小高度，占位态留空不把下方输入框顶跳，返回后原地淡入。
	ui.Box(paneKey(cp, c, "welcome-line-slot")).FillWidth().MinHeight(subSize * subLH).Children(func() {
		if st.loading || st.text == "" {
			return
		}
		line := ui.Text(paneKey(cp, c, "welcome-line-"+st.key), st.text).
			FontSize(subSize).LineHeight(subLH).LetterSpacing(subTracking).TextColor(p.InkMuted)
		if !reduced {
			from := ui.Pose{Fade: 1}
			if st.allowFadeY {
				from.Y = 6
			}
			anim.AnimateFrom(c, line, from, ui.Pose{}, ui.Animation{
				Duration: anim.PlumeDurationSlow,
				Ease:     anim.EasePlumeOut,
			})
		}
	})
}
