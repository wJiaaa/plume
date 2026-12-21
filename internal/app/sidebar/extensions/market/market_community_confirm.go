// market_community_confirm.go 实现第三方市场源可执行插件安装前的来源与权限审阅确认弹窗。
package market

import (
	"fmt"
	"net/url"
	"strings"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	stateext "plume/internal/app/state/extensions"
	coremarket "plume/internal/core/commands/market"
	"plume/internal/infra/locales"
	"plume/internal/ui/atoms/action"
	"plume/internal/ui/atoms/display"
	"plume/internal/ui/atoms/feedback"
	"plume/internal/ui/molecules/overlay"
	"plume/internal/ui/tokens/icons"
	"plume/internal/ui/tokens/theme"
)

// BuildCommunityConfirmDialog 渲染第三方源可执行插件的来源与权限确认模态弹窗（须在顶层 Overlay 调用）。
func BuildCommunityConfirmDialog(st *stateext.HubState, onConfirm func(entry coremarket.Entry)) {
	if st == nil {
		return
	}
	lc := NewLiveColors()
	sig, _ := AcquireHubSignals(st)
	closeDialog := WithSync(st.Market.CloseCommunityConfirm, sig.SyncFromState)

	ui.Show(sig.CommunityConfirmOpen, func() {
		entry := st.Market.CommunityConfirm.Entry
		if strings.TrimSpace(entry.ID) == "" {
			return
		}
		overlay.ModalDialog(overlay.ModalDialogSpec{
			BackdropKey: "market-community-confirm-backdrop",
			DialogKey:   "market-community-confirm-dialog",
			Label:       locales.ExtMarketCommunityConfirmTitle,
			Width:       480,
			OnClose:     closeDialog,
			Body: func() {
				buildCommunityConfirmBody(lc, entry, closeDialog, func() {
					st.Market.CloseCommunityConfirm()
					sig.SyncFromState()
					if onConfirm != nil {
						onConfirm(entry)
					}
				})
			},
		})
	})
}

func buildCommunityConfirmBody(lc LiveColors, entry coremarket.Entry, onCancel, onConfirm func()) {
	srcName := strings.TrimSpace(entry.SourceName)
	if srcName == "" {
		srcName = entry.EffectiveSourceID()
	}
	downloadHost := extractDownloadHost(entry.BuildURL)
	observeAll := detailHasObserveAll(entry, "")
	manageSessions := detailHasManageSessions(entry, "")

	ui.Column().Style(s.Width(s.Fill), s.Padding(theme.Space20), s.Gap(theme.Space12)).Children(func() {
		ui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Gap(theme.Space10)).Children(func() {
			ui.Icon(icons.ShieldAlert).Style(s.Width(20), s.Height(20), s.TextColor(lc.Warning), s.NoShrink(true))
			ui.Column().Style(s.Grow(1), s.MinWidth(0), s.Gap(2)).Children(func() {
				ui.Text(locales.ExtMarketCommunityConfirmTitle).Style(
					s.FontSize(theme.FontH2), s.FontWeight(s.Weight(theme.WeightSemibold)), s.TextColor(lc.Ink),
				)
				sub := entry.Name
				if entry.Version != "" {
					sub += " v" + entry.Version
				}
				ui.Text(sub).Style(s.FontSize(theme.FontCaption), s.TextColor(lc.InkMuted), s.SingleLine(true))
			})
		})

		feedback.Banner(feedback.BannerSpec{
			Key:    "market-community-confirm-warn",
			Tone:   feedback.BannerWarning,
			Icon:   icons.TriangleAlert,
			Detail: locales.ExtMarketCommunityConfirmNotice,
		})

		ui.Column().Style(
			s.Width(s.Fill), s.Padding(theme.Space12), s.Gap(theme.Space8), s.BorderWidth(1), lc.CardBox(),
		).Children(func() {
			buildConfirmMetaRow(lc, locales.ExtMarketCommunityConfirmSource, srcName)
			if downloadHost != "" {
				buildConfirmMetaRow(lc, locales.ExtMarketCommunityConfirmHost, downloadHost)
			}
			if rtLbl := RuntimeDisplayLabel(entry.Runtime); rtLbl != "" {
				buildConfirmMetaRow(lc, func() string { return "Runtime" }, rtLbl)
			}
			if observeAll || manageSessions || len(entry.Permissions) > 0 {
				ui.Row().Style(s.Width(s.Fill), s.Wrap(true), s.Align(s.Center), s.Gap(theme.Space6)).Children(func() {
					ui.Text(locales.ExtMarketPermissionsTitle).Style(
						s.FontSize(theme.FontCaption), s.FontWeight(s.Weight(theme.WeightMedium)), s.TextColor(lc.InkMuted),
					)
					if observeAll {
						display.Badge(display.BadgeSpec{
							Text: locales.ExtMarketObserveAllBadge,
							Tone: display.BadgeWarning,
							Dot:  true,
						})
					}
					for i, perm := range entry.Permissions {
						val := strings.TrimSpace(perm)
						if val == "" {
							continue
						}
						display.Badge(display.BadgeSpec{
							Key:      fmt.Sprintf("market-comm-perm-%d", i),
							Text:     func() string { return val },
							Tone:     display.BadgeNeutral,
							Outlined: true,
							FontSize: theme.FontCaption,
						})
					}
				})
			}
		})

		ui.Row().Style(s.Width(s.Fill), s.Justify(s.End), s.Gap(theme.Space8)).Children(func() {
			action.Button(action.ButtonSpec{
				Key:     "market-community-confirm-cancel",
				Label:   locales.ExtCancel,
				Tone:    action.ToneOutline,
				Size:    action.SizeMD,
				OnClick: onCancel,
			})
			action.Button(action.ButtonSpec{
				Key:     "market-community-confirm-ok",
				Label:   locales.ExtMarketCommunityConfirmInstall,
				Icon:    icons.Download,
				Tone:    action.TonePrimary,
				Size:    action.SizeMD,
				OnClick: onConfirm,
			})
		})
	})
}

func buildConfirmMetaRow(lc LiveColors, labelFn func() string, value string) {
	ui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Justify(s.SpaceBetween), s.Gap(theme.Space8)).Children(func() {
		ui.Text(labelFn).Style(s.FontSize(theme.FontCaption), s.TextColor(lc.InkMuted), s.NoShrink(true))
		ui.Text(value).Style(
			s.Font("monospace"), s.FontSize(theme.FontCaption),
			s.TextColor(lc.Ink), s.SingleLine(true), s.Ellipsis("…"),
		)
	})
}

func extractDownloadHost(rawURL string) string {
	u, err := url.Parse(strings.TrimSpace(rawURL))
	if err != nil || u.Host == "" {
		return ""
	}
	return u.Host
}
