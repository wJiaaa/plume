// security_prompts.go 渲染内置浏览器页面级的自签名证书信任、HTTP Basic/Digest 页内登录条
// 与网页设备/通知权限按需授权条（纯 Satin 原子组合、零硬编码色值、零重建多语切换）。
package browser

import (
	"fmt"
	"strings"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"plume/internal/infra/locales"
	"plume/internal/ui/atoms/action"
	"plume/internal/ui/molecules/form"
	"plume/internal/ui/tokens/icons"
	"plume/internal/ui/tokens/theme"
)

func formatCertFingerprintPreview(fp string) string {
	clean := strings.ToUpper(strings.TrimSpace(fp))
	if len(clean) <= 24 {
		return clean
	}
	return clean[:12] + "…" + clean[len(clean)-12:]
}

func formatAuthHostLabel(ap PanelAuthPrompt) string {
	host := strings.TrimSpace(ap.Host)
	if ap.Port > 0 && ap.Port != 80 && ap.Port != 443 {
		host = fmt.Sprintf("%s:%d", host, ap.Port)
	}
	if realm := strings.TrimSpace(ap.Realm); realm != "" {
		return host + " (" + realm + ")"
	}
	return host
}

func localizePermissionList(perms []string) string {
	msgs := locales.In(locales.ActiveLocale())
	labels := make([]string, 0, len(perms))
	for _, perm := range perms {
		switch strings.ToLower(strings.TrimSpace(perm)) {
		case "camera":
			labels = append(labels, msgs.BrowserPermCamera())
		case "microphone":
			labels = append(labels, msgs.BrowserPermMicrophone())
		case "geolocation":
			labels = append(labels, msgs.BrowserPermGeolocation())
		case "notifications":
			labels = append(labels, msgs.BrowserPermNotifications())
		default:
			if trimmed := strings.TrimSpace(perm); trimmed != "" {
				labels = append(labels, trimmed)
			}
		}
	}
	return strings.Join(labels, " / ")
}

func (st *browserPanelState) buildLoadErrorActions(ok browserViewportOverlayKey, seg string) {
	if ok.certHost == "" {
		action.Button(action.ButtonSpec{
			Key:     st.kp + "-loaderr-reload-" + seg,
			Label:   panelLocFn(locales.Messages.BrowserCrashReload),
			Icon:    icons.RefreshCw,
			Tone:    action.TonePrimary,
			Size:    action.SizeSM,
			OnClick: func() { st.navigate("reload", "") },
		})
		return
	}
	r := st.r
	if fpPreview := formatCertFingerprintPreview(ok.certFP); fpPreview != "" {
		ui.Text(func() string {
			return locales.In(locales.ActiveLocale()).BrowserCertFingerprint(fpPreview)
		}).Style(
			s.FontSize(theme.FontLabel),
			s.TextColor(panelColorOf(r, func(cur theme.Palette) s.Color { return cur.InkMuted })),
		)
	}
	ui.Row().Key(st.kp+"-loaderr-cert-actions-"+seg).Style(
		s.Gap(theme.Space8), s.Align(s.Center), s.Margin(theme.Space4, 0, 0, 0),
	).Children(func() {
		action.Button(action.ButtonSpec{
			Key:   st.kp + "-loaderr-trust-cert-" + seg,
			Label: panelLocFn(locales.Messages.BrowserCertTrustProceed),
			Icon:  icons.Shield,
			Tone:  action.TonePrimary,
			Size:  action.SizeSM,
			OnClick: func() {
				if st.deps.TrustCert != nil {
					st.deps.TrustCert(ok.tabID)
				}
			},
		})
		action.Button(action.ButtonSpec{
			Key:     st.kp + "-loaderr-reload-" + seg,
			Label:   panelLocFn(locales.Messages.BrowserCrashReload),
			Icon:    icons.RefreshCw,
			Tone:    action.ToneOutline,
			Size:    action.SizeSM,
			OnClick: func() { st.navigate("reload", "") },
		})
	})
}

func (st *browserPanelState) buildSecurityPromptBars(snap *browserPanelSnap, bk browserBarsKey) {
	if snap == nil || bk.tabID == "" {
		return
	}
	if bk.certSig != "" && snap.certErr != nil {
		st.buildSubresourceCertBar(bk.tabID, *snap.certErr)
	}
	if bk.authSig != "" && snap.authPrompt != nil {
		st.buildAuthPromptBar(bk.tabID, *snap.authPrompt)
	}
	if bk.permSig != "" && snap.permPrompt != nil {
		st.buildPermissionPromptBar(bk.tabID, *snap.permPrompt)
	}
}

func (st *browserPanelState) buildSubresourceCertBar(tabID string, cert PanelCertError) {
	r := st.r
	ink := panelColorOf(r, func(cur theme.Palette) s.Color { return cur.Ink })
	inkMuted := panelColorOf(r, func(cur theme.Palette) s.Color { return cur.InkMuted })
	lineSoft := panelColorOf(r, func(cur theme.Palette) s.Color { return cur.LineSoft })
	fpPreview := formatCertFingerprintPreview(cert.Fingerprint)
	seg := panelSanitizeKey(tabID + "-" + cert.Host)

	ui.Row().Key(st.kp+"-cert-bar-"+seg).Style(
		s.Width(s.Fill), s.MinHeight(38), s.NoShrink(true),
		s.Padding(theme.Space6, theme.Space10), s.Gap(theme.Space8), s.Align(s.Center),
		s.BorderWidth(0, 0, 1, 0), s.BorderColor(lineSoft),
		s.Background(panelColorOf(r, func(cur theme.Palette) s.Color { return cur.Warning.Alpha(0.10) })),
	).Children(func() {
		ui.Icon(icons.Shield).Style(
			s.Width(14), s.Height(14), s.NoShrink(true),
			s.TextColor(panelColorOf(r, func(cur theme.Palette) s.Color { return cur.Warning })),
		)
		ui.Column().Style(s.Grow(1), s.MinWidth(0), s.Gap(2)).Children(func() {
			ui.Text(func() string {
				return locales.In(locales.ActiveLocale()).BrowserCertErrorTitle(cert.Host)
			}).Style(
				s.FontSize(theme.FontCaption), s.FontWeight(theme.WeightMedium), s.TextColor(ink),
				s.SingleLine(true), s.Ellipsis("…"),
			)
			if fpPreview != "" {
				ui.Text(func() string {
					return locales.In(locales.ActiveLocale()).BrowserCertFingerprint(fpPreview)
				}).Style(
					s.FontSize(theme.FontLabel), s.TextColor(inkMuted),
					s.SingleLine(true), s.Ellipsis("…"),
				)
			}
		})
		action.Button(action.ButtonSpec{
			Key:   st.kp + "-cert-trust-" + seg,
			Label: panelLocFn(locales.Messages.BrowserCertTrustProceed),
			Tone:  action.TonePrimary,
			Size:  action.SizeXS,
			OnClick: func() {
				if st.deps.TrustCert != nil {
					st.deps.TrustCert(tabID)
				}
			},
		})
		action.IconButton(action.IconSpec{
			Key:        st.kp + "-cert-dismiss-" + seg,
			Icon:       icons.Close,
			Label:      panelLocFn(locales.Messages.CommonDismissToast),
			Size:       20,
			IconSize:   11,
			NoTooltip:  true,
			ShrinkZero: true,
			OnClick: func() {
				if st.deps.DismissCertErr != nil {
					st.deps.DismissCertErr(tabID)
				}
			},
		})
	})
}

func (st *browserPanelState) buildAuthPromptBar(tabID string, ap PanelAuthPrompt) {
	r := st.r
	ink := panelColorOf(r, func(cur theme.Palette) s.Color { return cur.Ink })
	danger := panelColorOf(r, func(cur theme.Palette) s.Color { return cur.Danger })
	lineSoft := panelColorOf(r, func(cur theme.Palette) s.Color { return cur.LineSoft })
	hostLabel := formatAuthHostLabel(ap)
	seg := panelSanitizeKey(tabID + "-" + hostLabel)

	submit := func() {
		user := strings.TrimSpace(st.authUserSig.Peek())
		pass := st.authPassSig.Peek()
		if user == "" && pass == "" {
			return
		}
		// 提交后立即清空密码信号，避免明文密码残留在 UI 内存态。
		st.authPassSig.Set("")
		if st.deps.SubmitAuth != nil {
			st.deps.SubmitAuth(tabID, user, pass)
		}
	}
	cancel := func() {
		st.authPassSig.Set("")
		if st.deps.DismissAuth != nil {
			st.deps.DismissAuth(tabID)
		}
	}

	ui.Column().Key(st.kp+"-auth-bar-"+seg).Style(
		s.Width(s.Fill), s.NoShrink(true),
		s.Padding(theme.Space6, theme.Space10), s.Gap(theme.Space6),
		s.BorderWidth(0, 0, 1, 0), s.BorderColor(lineSoft),
		s.Background(panelColorOf(r, func(cur theme.Palette) s.Color { return cur.Sidebar })),
	).Children(func() {
		ui.Row().Style(s.Width(s.Fill), s.Gap(theme.Space6), s.Align(s.Center)).Children(func() {
			ui.Icon(icons.Lock).Style(
				s.Width(13), s.Height(13), s.NoShrink(true),
				s.TextColor(panelColorOf(r, func(cur theme.Palette) s.Color { return cur.Accent })),
			)
			ui.Text(func() string {
				return locales.In(locales.ActiveLocale()).BrowserAuthPromptTitle(hostLabel)
			}).Style(
				s.FontSize(theme.FontCaption), s.FontWeight(theme.WeightMedium), s.TextColor(ink),
				s.SingleLine(true), s.Ellipsis("…"), s.Grow(1), s.MinWidth(0),
			)
		})
		if ap.FailedOnce {
			ui.Text(panelLocFn(locales.Messages.BrowserAuthFailedHint)).Style(
				s.FontSize(theme.FontLabel), s.TextColor(danger),
				s.SingleLine(true), s.Ellipsis("…"),
			)
		}
		ui.Row().Style(s.Width(s.Fill), s.Gap(theme.Space6), s.Align(s.Center)).Children(func() {
			ui.Box().Style(s.Grow(1), s.MinWidth(0)).Children(func() {
				form.TextField(form.TextFieldSpec{
					BoxKey:        st.kp + "-auth-user-box-" + seg,
					InputKey:      st.kp + "-auth-user-" + seg,
					Value:         st.authUserSig,
					Placeholder:   panelLocFn(locales.Messages.BrowserAuthUsernamePlaceholder),
					Height:        26,
					FontSize:      theme.FontCaption,
					NoInputMethod: true,
					OnSubmit:      submit,
				})
			})
			ui.Box().Style(s.Grow(1), s.MinWidth(0)).Children(func() {
				form.TextField(form.TextFieldSpec{
					BoxKey:      st.kp + "-auth-pass-box-" + seg,
					InputKey:    st.kp + "-auth-pass-" + seg,
					Value:       st.authPassSig,
					Placeholder: panelLocFn(locales.Messages.BrowserAuthPasswordPlaceholder),
					Height:      26,
					FontSize:    theme.FontCaption,
					Password:    true,
					OnSubmit:    submit,
				})
			})
			action.Button(action.ButtonSpec{
				Key:     st.kp + "-auth-submit-" + seg,
				Label:   panelLocFn(locales.Messages.BrowserAuthSubmit),
				Tone:    action.TonePrimary,
				Size:    action.SizeXS,
				OnClick: submit,
			})
			action.Button(action.ButtonSpec{
				Key:     st.kp + "-auth-cancel-" + seg,
				Label:   panelLocFn(locales.Messages.BrowserAuthCancel),
				Tone:    action.ToneGhost,
				Size:    action.SizeXS,
				OnClick: cancel,
			})
		})
	})
}

func (st *browserPanelState) buildPermissionPromptBar(tabID string, pp PanelPermissionPrompt) {
	r := st.r
	ink := panelColorOf(r, func(cur theme.Palette) s.Color { return cur.Ink })
	lineSoft := panelColorOf(r, func(cur theme.Palette) s.Color { return cur.LineSoft })
	permsCopy := append([]string(nil), pp.Permissions...)
	seg := panelSanitizeKey(tabID + "-" + pp.Origin + "-" + strings.Join(permsCopy, "-"))

	ui.Row().Key(st.kp+"-perm-bar-"+seg).Style(
		s.Width(s.Fill), s.MinHeight(38), s.NoShrink(true),
		s.Padding(theme.Space6, theme.Space10), s.Gap(theme.Space8), s.Align(s.Center),
		s.BorderWidth(0, 0, 1, 0), s.BorderColor(lineSoft),
		s.Background(panelColorOf(r, func(cur theme.Palette) s.Color { return cur.Accent.Alpha(0.08) })),
	).Children(func() {
		ui.Icon(icons.Shield).Style(
			s.Width(14), s.Height(14), s.NoShrink(true),
			s.TextColor(panelColorOf(r, func(cur theme.Palette) s.Color { return cur.Accent })),
		)
		ui.Text(func() string {
			return locales.In(locales.ActiveLocale()).BrowserPermPromptTitle(pp.Origin, localizePermissionList(permsCopy))
		}).Style(
			s.FontSize(theme.FontCaption), s.FontWeight(theme.WeightMedium), s.TextColor(ink),
			s.SingleLine(true), s.Ellipsis("…"), s.Grow(1), s.MinWidth(0),
		)
		action.Button(action.ButtonSpec{
			Key:   st.kp + "-perm-allow-" + seg,
			Label: panelLocFn(locales.Messages.BrowserPermAllow),
			Tone:  action.TonePrimary,
			Size:  action.SizeXS,
			OnClick: func() {
				if st.deps.GrantPermission != nil {
					st.deps.GrantPermission(tabID, false)
				}
			},
		})
		action.Button(action.ButtonSpec{
			Key:   st.kp + "-perm-allow-reload-" + seg,
			Label: panelLocFn(locales.Messages.BrowserPermAllowReload),
			Tone:  action.ToneOutline,
			Size:  action.SizeXS,
			OnClick: func() {
				if st.deps.GrantPermission != nil {
					st.deps.GrantPermission(tabID, true)
				}
			},
		})
		action.Button(action.ButtonSpec{
			Key:   st.kp + "-perm-deny-" + seg,
			Label: panelLocFn(locales.Messages.BrowserPermDeny),
			Tone:  action.ToneGhost,
			Size:  action.SizeXS,
			OnClick: func() {
				if st.deps.DenyPermission != nil {
					st.deps.DenyPermission(tabID)
				}
			},
		})
	})
}
