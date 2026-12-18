// settings_models_recovery.go 渲染密钥库读不出时的提示：启动时「找回 v0.3.11 保存的密钥」说明弹窗（挂在主窗常驻浮层，不随设置开关），
// 以及「设置 › 模型」顶部的横幅与「找回」入口。
package models

import (
	"cmp"
	"slices"
	"strings"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	setproviders "plume/internal/app/settings/providers"
	"plume/internal/app/state/kit"
	"plume/internal/infra/locales"
	"plume/internal/ui/atoms/action"
	"plume/internal/ui/atoms/feedback"
	"plume/internal/ui/molecules/overlay"
	"plume/internal/ui/tokens/icons"
	"plume/internal/ui/tokens/theme"
)

// vaultBanner 是设置页密钥库横幅要说的事：整个密钥库读不了（keyDamaged 表示是主密钥文件本身坏了）；
// 读不出的数据现在点「找回」有用（items 点名，busy 表示正在读系统凭据库）；以及确定找不回、只能重新填写的 Key 是哪几家供应商的（names 以 \x00 分隔）。
// 后两种可以同时有：SSH 主机库还能再并、Key 却已确定解不开时，两件事都要说。
type vaultBanner struct {
	wholeVault  bool
	keyDamaged  bool
	recoverable bool
	busy        bool
	items       string
	names       string
}

// buildVaultBanner 渲染「设置 › 模型」顶部的密钥库横幅。密钥库整个读不了时说清楚这次没加载、也不会改动；
// 读不出的数据可能是 v0.3.11 存的、还能去系统凭据库找回时给「找回」按钮；找不回的 Key 另起一条点名请用户重填，
// 不藏在「找回」后面让用户白等。不展示英文原文：用户看不懂，也帮不上忙。
func (a *view) buildVaultBanner(m locales.Messages) {
	ui.DynamicOn(func() vaultBanner {
		_ = a.app.Signals.Watch(kit.DomainSettings)
		_ = a.app.Signals.Watch(kit.DomainOverlays)
		store := setproviders.EnsureProviderStore(a.app)
		if store != nil && store.VaultUnreadable() {
			return vaultBanner{wholeVault: true, keyDamaged: setproviders.VaultKeyDamaged(a.app)}
		}
		// reenter 列出 Key 读不出、又不在 skip（还能找回的）里的供应商。
		reenter := func(skip []string) string {
			if store == nil || store.UnreadableError() == nil {
				return ""
			}
			var names []string
			for _, p := range a.app.Providers {
				name := cmp.Or(strings.TrimSpace(p.Name), p.ID)
				if store.KeyUnreadable(p.ID) && !slices.Contains(skip, name) {
					names = append(names, name)
				}
			}
			return strings.Join(names, "\x00")
		}
		if setproviders.VaultRecoveryActionable(a.app, a.host.Providers) {
			if needs := setproviders.VaultRecoveryNeeds(a.app, a.host.Providers); !needs.Empty() {
				return vaultBanner{
					recoverable: true, busy: setproviders.VaultRecoveryBusy(a.host.Providers),
					items: needs.Describe(m), names: reenter(needs.Providers),
				}
			}
		}
		return vaultBanner{names: reenter(nil)}
	}, func(b vaultBanner) {
		if b.wholeVault || b.recoverable {
			a.buildVaultStateBanner(m, b)
		}
		if b.names == "" {
			return
		}
		key := "models-vault-unreadable"
		if b.recoverable {
			// 与上面带「找回」的横幅并排显示，键要分开。
			key = "models-vault-reenter"
		}
		names := strings.ReplaceAll(b.names, "\x00", m.SidxListSep())
		feedback.Banner(feedback.BannerSpec{
			Key:    key,
			Tone:   feedback.BannerWarning,
			Icon:   icons.CircleAlert,
			Detail: func() string { return m.ProviderKeysUnreadableBanner(names) },
		})
	})
}

// buildVaultStateBanner 渲染密钥库整个读不了，或读不出的数据现在点「找回」有用时的横幅；后者带「找回」按钮。
func (a *view) buildVaultStateBanner(m locales.Messages, b vaultBanner) {
	spec := feedback.BannerSpec{
		Key:  "models-vault-unreadable",
		Tone: feedback.BannerWarning,
		Icon: icons.CircleAlert,
		Detail: func() string {
			switch {
			case b.keyDamaged:
				return m.ProviderVaultKeyDamagedBanner()
			case b.wholeVault:
				return m.ProviderVaultUnreadableBanner()
			}
			return m.VaultRecoveryBanner(b.items)
		},
	}
	if b.recoverable {
		spec.Actions = func() {
			action.Button(action.ButtonSpec{
				Key:      "models-vault-recover",
				Label:    func() string { return recoverLabel(m, b.busy) },
				Tone:     action.TonePrimary,
				Size:     action.SizeSM,
				Disabled: func() bool { return b.busy },
				OnClick:  func() { setproviders.RecoverVaultKeys(a.app, a.host.Providers) },
			})
		}
	}
	feedback.Banner(spec)
}

// buildVaultRecoveryDialog 渲染启动时的「找回 v0.3.11 保存的密钥」说明弹窗：先讲清哪些数据读不出、点「找回」后系统会弹什么，
// 再由用户决定找回还是稍后（Esc 与点遮罩都算稍后）。正在读系统凭据库时按钮停用、弹窗不能关，免得授权框还没答完又点一次；
// 忙碌态随读取器更新，不放进重建弹窗的键里，否则点「找回」时整个弹窗会重建、重播一次打开动画。
func (a *view) buildVaultRecoveryDialog() {
	c := ui.Current()
	type dialogKey struct {
		open       bool
		items, loc string
	}
	ui.DynamicOn(func() dialogKey {
		_ = a.app.Signals.Watch(kit.DomainOverlays)
		_ = a.app.Signals.Watch(kit.DomainSettings)
		h := a.host.Providers
		if !setproviders.VaultRecoveryDialogOpen(h) {
			return dialogKey{}
		}
		loc := c.Locale()
		return dialogKey{open: true, items: setproviders.VaultRecoveryNeeds(a.app, h).Describe(locales.In(loc)), loc: loc}
	}, func(k dialogKey) {
		if !k.open {
			return
		}
		m := locales.In(k.loc)
		r := theme.Reader()
		inkCol := theme.ColorOf(r, func(cur theme.Palette) s.Color { return cur.Ink })
		mutedCol := theme.ColorOf(r, func(cur theme.Palette) s.Color { return cur.InkMuted })
		overlay.ConfirmDialog(overlay.ConfirmDialogSpec{
			DialogKey: "vault-recovery-dialog",
			Busy: func() bool {
				_ = a.app.Signals.Watch(kit.DomainOverlays)
				return setproviders.VaultRecoveryBusy(a.host.Providers)
			},
			BusyLabel:   m.VaultRecoveryBusy(),
			Icon:        icons.ShieldCheck,
			IconColorOf: func(cur theme.Palette) s.Color { return cur.Accent },
			Title:       m.VaultRecoveryTitle(),
			Detail:      m.VaultRecoveryDetail(setproviders.VaultRecoveryStoreName(m), k.items),
			Body: func() {
				ui.Text(setproviders.VaultRecoveryHint(m)).Style(s.FontSize(theme.FontControl), s.LineHeight(1.5), s.TextColor(inkCol))
				ui.Text(m.VaultRecoveryLaterHint()).Style(s.FontSize(theme.FontCaption), s.LineHeight(1.5), s.TextColor(mutedCol))
			},
			CancelKey:    "vault-recovery-later",
			CancelLabel:  func() string { return m.VaultRecoveryLater() },
			ConfirmKey:   "vault-recovery-go",
			ConfirmLabel: m.VaultRecoveryAction(),
			ConfirmTone:  overlay.DialogTonePrimary,
			OnCancel:     func() { setproviders.DismissVaultRecovery(a.app, a.host.Providers) },
			OnConfirm:    func() { setproviders.RecoverVaultKeys(a.app, a.host.Providers) },
		})
	})
}

func recoverLabel(m locales.Messages, busy bool) string {
	if busy {
		return m.VaultRecoveryBusy()
	}
	return m.VaultRecoveryAction()
}
