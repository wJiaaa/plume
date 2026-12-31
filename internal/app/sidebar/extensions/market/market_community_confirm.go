// market_community_confirm.go 实现第三方插件的权限确认弹窗：包已下载并通过校验，展示的是包内清单的真实权限。
package market

import (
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

// BuildCommunityConfirmDialog 渲染第三方插件的权限确认模态弹窗（须在顶层 Overlay 调用）。
// 用户点确认、取消或直接关掉都会回调一次 onResolve，由宿主提交或清掉暂存的安装包。
func BuildCommunityConfirmDialog(st *stateext.HubState, onResolve func(staged *coremarket.StagedInstall, accepted bool)) {
	if st == nil {
		return
	}
	lc := NewLiveColors()
	sig, _ := AcquireHubSignals(st)
	resolve := func(accepted bool) {
		staged := st.Market.CommunityConfirm.Staged
		st.Market.CloseCommunityConfirm()
		sig.SyncFromState()
		if staged != nil && onResolve != nil {
			onResolve(staged, accepted)
		}
	}
	cancel := func() { resolve(false) }

	ui.Show(sig.CommunityConfirmOpen, func() {
		staged := st.Market.CommunityConfirm.Staged
		if staged == nil {
			return
		}
		overlay.ModalDialog(overlay.ModalDialogSpec{
			BackdropKey: "market-community-confirm-backdrop",
			DialogKey:   "market-community-confirm-dialog",
			Label:       communityConfirmTitle(staged),
			Width:       480,
			OnClose:     cancel,
			Body: func() {
				buildCommunityConfirmBody(lc, staged, cancel, func() { resolve(true) })
			},
		})
	})
}

func communityConfirmTitle(staged *coremarket.StagedInstall) func() string {
	if staged.IsUpdate {
		return locales.ExtMarketCommunityUpdateTitle
	}
	return locales.ExtMarketCommunityConfirmTitle
}

// communityPermissionPreview 把包内清单的权限转成本地上传弹窗同款预览，两个确认框共用一套权限展示。
func communityPermissionPreview(perms coremarket.PluginPermissions) stateext.LocalPluginPreview {
	pv := stateext.LocalPluginPreview{
		NetworkDomains:  perms.Domains,
		Engines:         perms.Engines,
		ProcessBinaries: perms.Binaries,
		EnvNames:        perms.Env,
	}
	for _, c := range perms.Capabilities {
		pv.Capabilities = append(pv.Capabilities, stateext.LocalPluginCapPreview{Name: c.Name, Scope: c.Scope})
	}
	if perms.ObserveAll {
		pv.Observe = "all"
	}
	if perms.ManageSessions {
		pv.Manage = "sessions"
	}
	return pv
}

func buildCommunityConfirmBody(lc LiveColors, staged *coremarket.StagedInstall, onCancel, onConfirm func()) {
	entry := staged.Entry
	srcName := strings.TrimSpace(entry.SourceName)
	if srcName == "" {
		srcName = entry.EffectiveSourceID()
	}
	downloadHost := extractDownloadHost(entry.BuildURL)
	confirmLabel := locales.ExtMarketCommunityConfirmInstall
	if staged.IsUpdate {
		confirmLabel = locales.ExtMarketActionUpdate
	}

	ui.Column().Style(s.Width(s.Fill), s.Padding(theme.Space20), s.Gap(theme.Space12)).Children(func() {
		ui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Gap(theme.Space10)).Children(func() {
			ui.Icon(icons.ShieldAlert).Style(s.Width(20), s.Height(20), s.TextColor(lc.Warning), s.NoShrink(true))
			ui.Column().Style(s.Grow(1), s.MinWidth(0), s.Gap(2)).Children(func() {
				ui.Text(communityConfirmTitle(staged)).Style(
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
		})

		if missing := strings.Join(staged.MissingFromIndex, ", "); missing != "" {
			feedback.Banner(feedback.BannerSpec{
				Key:    "market-community-confirm-mismatch",
				Tone:   feedback.BannerDanger,
				Icon:   icons.ShieldAlert,
				Detail: func() string { return locales.ExtMarketCommunityMissing(missing) },
			})
		}
		buildLocalBadgeRow(lc.R, locales.ExtMarketCommunityAdded, "market-comm-added", staged.Added.Labels(), display.BadgeWarning)
		buildLocalUploadPermissions(lc, communityPermissionPreview(staged.Package.Permissions))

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
				Label:   confirmLabel,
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
