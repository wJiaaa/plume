// welcome_quote.go 接入通用 WelcomeLineContributor（如外部插件声明的 welcome_line 轻槽位）：
// 启用时在欢迎问候语下方保留 1 行空占位防输入框跳动，内容就绪后居中原地淡入；无插件提供或空值时保持极简空白。
package running

import (
	"context"
	"hash/fnv"
	"strconv"
	"strings"

	"github.com/egoist/mygo/i18n"
	"github.com/egoist/mygo/ui"

	"plume/internal/app/state"
	"plume/internal/app/state/anim"
	"plume/internal/ui/tokens/theme"
)

type welcomeLineState struct {
	key     string
	text    string
	loading bool
}

func (a *view) resolveWelcomeLine(c *ui.Context) welcomeLineState {
	if a.RT == nil || a.RT.Plugins == nil {
		return welcomeLineState{}
	}
	wc := a.RT.Plugins.ActiveWelcomeLineContributor()
	if wc == nil {
		return welcomeLineState{}
	}

	locale := strings.TrimSpace(c.Locale())
	if locale == "" && a.Host.ChosenLocale != nil {
		locale = strings.TrimSpace(a.Host.ChosenLocale())
	}
	if locale == "" {
		locale = strings.TrimSpace(i18n.Locale())
	}
	if locale == "" {
		locale = "zh-Hans"
	}
	text, ready := wc.CurrentWelcomeLine(locale)
	if !ready {
		lifeCtx := a.RT.LifeCtx
		if lifeCtx == nil {
			lifeCtx = context.Background()
		}
		wc.RefreshWelcomeLine(lifeCtx, locale)
		return welcomeLineState{
			key:     "quote-placeholder",
			loading: true,
		}
	}
	clean := strings.TrimSpace(text)
	if clean == "" {
		return welcomeLineState{}
	}
	h := fnv.New64a()
	_, _ = h.Write([]byte(clean))
	return welcomeLineState{
		key:  "quote-" + strconv.FormatUint(h.Sum64(), 36),
		text: clean,
	}
}

func (a *view) buildWelcomeQuoteLine(c *ui.Context, p theme.Palette, cp *state.ChatPane, st welcomeLineState, subSize, subLH, subTracking float32, reduced bool) {
	if !st.loading && st.text == "" {
		return
	}
	// 始终保留 1lh 最小高度，加载占位与语录到达之间零跳动，就绪后居中原地淡入。
	ui.Column(paneKey(cp, c, "welcome-line-slot")).FillWidth().MinHeight(subSize * subLH).AlignItems(ui.Center).Children(func() {
		if st.loading || st.text == "" {
			return
		}
		line := ui.Text(paneKey(cp, c, "welcome-line-"+st.key), st.text).
			FontSize(subSize).LineHeight(subLH).LetterSpacing(subTracking).
			TextColor(p.InkMuted).TextAlign(ui.Center)
		if !reduced {
			anim.AnimateFrom(c, line, ui.Pose{Fade: 1}, ui.Pose{}, ui.Animation{
				Duration: anim.PlumeDurationSlow,
				Ease:     anim.EasePlumeOut,
			})
		}
	})
}
