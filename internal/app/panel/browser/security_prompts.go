// security_prompts.go 渲染内置浏览器页面级的自签名证书信任、HTTP Basic/Digest 页内登录条
// 与网页设备/通知权限按需授权条（直连窄 Host、失败显式报错、零重建双语切换）。
package browser

import (
	"fmt"
	"strings"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"plume/internal/infra/locales"
	"plume/internal/ui/atoms/action"
	"plume/internal/ui/atoms/feedback"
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

func formatAuthHostLabel(ap AuthPrompt) string {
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
	labels := make([]string, 0, len(perms))
	for _, perm := range perms {
		switch strings.ToLower(strings.TrimSpace(perm)) {
		case "camera":
			labels = append(labels, locales.BrowserPermCamera())
		case "microphone":
			labels = append(labels, locales.BrowserPermMicrophone())
		case "geolocation":
			labels = append(labels, locales.BrowserPermGeolocation())
		case "notifications":
			labels = append(labels, locales.BrowserPermNotifications())
		default:
			if trimmed := strings.TrimSpace(perm); trimmed != "" {
				labels = append(labels, trimmed)
			}
		}
	}
	return strings.Join(labels, " / ")
}

// unopenedTabSpec 描述恢复回来的本地标签：它没出错，只是等用户点一下才打开。
func (st *browserPanelState) unopenedTabSpec(ok browserViewportOverlayKey, seg string) feedback.EmptySpec {
	return feedback.EmptySpec{
		Key:      st.kp + "-unopened-empty-" + seg,
		Icon:     icons.Compass,
		Title:    locales.BrowserLocalTabTitle,
		Subtitle: func() string { return ok.loadErr },
		Actions: func() {
			action.Button(action.ButtonSpec{
				Key:     st.kp + "-unopened-open-" + seg,
				Label:   locales.BrowserLocalTabOpen,
				Tone:    action.TonePrimary,
				Size:    action.SizeSM,
				OnClick: func() { st.navigate("reload", "") },
			})
		},
	}
}

func (st *browserPanelState) buildLoadErrorActions(ok browserViewportOverlayKey, seg string) {
	if ok.certHost == "" {
		action.Button(action.ButtonSpec{
			Key:     st.kp + "-loaderr-reload-" + seg,
			Label:   locales.BrowserCrashReload,
			Icon:    icons.RefreshCw,
			Tone:    action.TonePrimary,
			Size:    action.SizeSM,
			OnClick: func() { st.navigate("reload", "") },
		})
		return
	}
	if fpPreview := formatCertFingerprintPreview(ok.certFP); fpPreview != "" {
		ui.Text(func() string {
			return locales.BrowserCertFingerprint(fpPreview)
		}).Style(s.FontSize(theme.FontLabel), s.TextColor(s.Palette.TextMuted))
	}
	ui.Row().Key(st.kp+"-loaderr-cert-actions-"+seg).Style(
		s.Gap(theme.Space8), s.Align(s.Center), s.Margin(theme.Space4, 0, 0, 0),
	).Children(func() {
		action.Button(action.ButtonSpec{
			Key:   st.kp + "-loaderr-trust-cert-" + seg,
			Label: locales.BrowserCertTrustProceed,
			Icon:  icons.Shield,
			Tone:  action.TonePrimary,
			Size:  action.SizeSM,
			OnClick: func() {
				if st.host.TrustCert != nil {
					if err := st.host.TrustCert(st.sessionID(), ok.tabID); err != nil {
						st.lastErr = err.Error()
						st.bumpPanel()
					}
				}
			},
		})
		action.Button(action.ButtonSpec{
			Key:     st.kp + "-loaderr-reload-" + seg,
			Label:   locales.BrowserCrashReload,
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

func (st *browserPanelState) buildSubresourceCertBar(webTabID string, cert CertError) {
	r := st.r
	lineSoft := theme.ColorOf(r, func(cur theme.Palette) s.Color { return cur.LineSoft })
	fpPreview := formatCertFingerprintPreview(cert.Fingerprint)
	seg := panelSanitizeKey(webTabID + "-" + cert.Host)

	ui.Row().Key(st.kp+"-cert-bar-"+seg).Style(
		s.Width(s.Fill), s.MinHeight(38), s.NoShrink(true),
		s.Padding(theme.Space6, theme.Space10), s.Gap(theme.Space8), s.Align(s.Center),
		s.BorderWidth(0, 0, 1, 0), s.BorderColor(lineSoft),
		s.Background(s.Palette.Warning.Alpha(0.10)),
	).Children(func() {
		ui.Icon(icons.Shield).Style(s.Width(14), s.Height(14), s.NoShrink(true), s.TextColor(s.Palette.Warning))
		ui.Column().Style(s.Grow(1), s.MinWidth(0), s.Gap(2)).Children(func() {
			ui.Text(func() string {
				return locales.BrowserCertErrorTitle(cert.Host)
			}).Style(
				s.FontSize(theme.FontCaption), s.FontWeight(theme.WeightMedium), s.TextColor(s.Palette.Text),
				s.SingleLine(true), s.Ellipsis("…"),
			)
			if fpPreview != "" {
				ui.Text(func() string {
					return locales.BrowserCertFingerprint(fpPreview)
				}).Style(
					s.FontSize(theme.FontLabel), s.TextColor(s.Palette.TextMuted),
					s.SingleLine(true), s.Ellipsis("…"),
				)
			}
		})
		action.Button(action.ButtonSpec{
			Key:   st.kp + "-cert-trust-" + seg,
			Label: locales.BrowserCertTrustProceed,
			Tone:  action.TonePrimary,
			Size:  action.SizeXS,
			OnClick: func() {
				if st.host.TrustCert != nil {
					if err := st.host.TrustCert(st.sessionID(), webTabID); err != nil {
						st.lastErr = err.Error()
						st.bumpPanel()
					}
				}
			},
		})
		action.IconButton(action.IconSpec{
			Key:        st.kp + "-cert-dismiss-" + seg,
			Icon:       icons.Close,
			Label:      locales.CommonDismissToast,
			Size:       20,
			IconSize:   11,
			NoTooltip:  true,
			ShrinkZero: true,
			OnClick: func() {
				if st.host.DismissCertErr != nil {
					st.host.DismissCertErr(st.sessionID(), webTabID)
				}
			},
		})
	})
}

func (st *browserPanelState) buildAuthPromptBar(webTabID string, ap AuthPrompt) {
	r := st.r
	lineSoft := theme.ColorOf(r, func(cur theme.Palette) s.Color { return cur.LineSoft })
	hostLabel := formatAuthHostLabel(ap)
	seg := panelSanitizeKey(webTabID + "-" + hostLabel)

	submit := func() {
		user := strings.TrimSpace(st.authUserSig.Peek())
		pass := st.authPassSig.Peek()
		if user == "" && pass == "" {
			return
		}
		// 提交后立即清空密码信号，避免明文密码残留在 UI 内存态。
		st.authPassSig.Set("")
		if st.host.SubmitAuth != nil {
			if err := st.host.SubmitAuth(st.sessionID(), webTabID, user, pass); err != nil {
				st.lastErr = err.Error()
				st.bumpPanel()
			}
		}
	}
	cancel := func() {
		st.authPassSig.Set("")
		if st.host.DismissAuth != nil {
			st.host.DismissAuth(st.sessionID(), webTabID)
		}
	}

	ui.Column().Key(st.kp+"-auth-bar-"+seg).Style(
		s.Width(s.Fill), s.NoShrink(true),
		s.Padding(theme.Space6, theme.Space10), s.Gap(theme.Space6),
		s.BorderWidth(0, 0, 1, 0), s.BorderColor(lineSoft),
		s.Background(theme.ColorOf(r, func(cur theme.Palette) s.Color { return cur.Sidebar })),
	).Children(func() {
		ui.Row().Style(s.Width(s.Fill), s.Gap(theme.Space6), s.Align(s.Center)).Children(func() {
			ui.Icon(icons.Lock).Style(
				s.Width(13), s.Height(13), s.NoShrink(true),
				s.TextColor(theme.ColorOf(r, func(cur theme.Palette) s.Color { return cur.Accent })),
			)
			ui.Text(func() string {
				return locales.BrowserAuthPromptTitle(hostLabel)
			}).Style(
				s.FontSize(theme.FontCaption), s.FontWeight(theme.WeightMedium), s.TextColor(s.Palette.Text),
				s.SingleLine(true), s.Ellipsis("…"), s.Grow(1), s.MinWidth(0),
			)
		})
		if ap.FailedOnce {
			ui.Text(locales.BrowserAuthFailedHint).Style(
				s.FontSize(theme.FontLabel), s.TextColor(s.Palette.Danger),
				s.SingleLine(true), s.Ellipsis("…"),
			)
		}
		ui.Row().Style(s.Width(s.Fill), s.Gap(theme.Space6), s.Align(s.Center)).Children(func() {
			ui.Box().Style(s.Grow(1), s.MinWidth(0)).Children(func() {
				_, _ = form.TextField(form.TextFieldSpec{
					BoxKey: st.kp + "-auth-user-box-" + seg, InputKey: st.kp + "-auth-user-" + seg,
					Value: st.authUserSig, Placeholder: locales.BrowserAuthUsernamePlaceholder,
					Height: 26, FontSize: theme.FontCaption, NoInputMethod: true, OnSubmit: submit,
				})
			})
			ui.Box().Style(s.Grow(1), s.MinWidth(0)).Children(func() {
				_, _ = form.TextField(form.TextFieldSpec{
					BoxKey: st.kp + "-auth-pass-box-" + seg, InputKey: st.kp + "-auth-pass-" + seg,
					Value: st.authPassSig, Placeholder: locales.BrowserAuthPasswordPlaceholder,
					Height: 26, FontSize: theme.FontCaption, Password: true, OnSubmit: submit,
				})
			})
			action.Button(action.ButtonSpec{
				Key: st.kp + "-auth-submit-" + seg, Label: locales.BrowserAuthSubmit,
				Tone: action.TonePrimary, Size: action.SizeXS, OnClick: submit,
			})
			action.Button(action.ButtonSpec{
				Key: st.kp + "-auth-cancel-" + seg, Label: locales.BrowserAuthCancel,
				Tone: action.ToneGhost, Size: action.SizeXS, OnClick: cancel,
			})
		})
	})
}

func (st *browserPanelState) buildPermissionPromptBar(webTabID string, pp PermissionPrompt) {
	r := st.r
	lineSoft := theme.ColorOf(r, func(cur theme.Palette) s.Color { return cur.LineSoft })
	permsCopy := append([]string(nil), pp.Permissions...)
	seg := panelSanitizeKey(webTabID + "-" + pp.Origin + "-" + strings.Join(permsCopy, "-"))

	ui.Row().Key(st.kp+"-perm-bar-"+seg).Style(
		s.Width(s.Fill), s.MinHeight(38), s.NoShrink(true),
		s.Padding(theme.Space6, theme.Space10), s.Gap(theme.Space8), s.Align(s.Center),
		s.BorderWidth(0, 0, 1, 0), s.BorderColor(lineSoft),
		s.Background(theme.ColorOf(r, func(cur theme.Palette) s.Color { return cur.Accent.Alpha(0.08) })),
	).Children(func() {
		ui.Icon(icons.Shield).Style(
			s.Width(14), s.Height(14), s.NoShrink(true),
			s.TextColor(theme.ColorOf(r, func(cur theme.Palette) s.Color { return cur.Accent })),
		)
		ui.Text(func() string {
			return locales.BrowserPermPromptTitle(pp.Origin, localizePermissionList(permsCopy))
		}).Style(
			s.FontSize(theme.FontCaption), s.FontWeight(theme.WeightMedium), s.TextColor(s.Palette.Text),
			s.SingleLine(true), s.Ellipsis("…"), s.Grow(1), s.MinWidth(0),
		)
		action.Button(action.ButtonSpec{
			Key: st.kp + "-perm-allow-" + seg, Label: locales.BrowserPermAllow,
			Tone: action.TonePrimary, Size: action.SizeXS,
			OnClick: func() {
				if st.host.GrantPermission != nil {
					if err := st.host.GrantPermission(st.sessionID(), webTabID, false); err != nil {
						st.lastErr = err.Error()
						st.bumpPanel()
					}
				}
			},
		})
		action.Button(action.ButtonSpec{
			Key: st.kp + "-perm-allow-reload-" + seg, Label: locales.BrowserPermAllowReload,
			Tone: action.ToneOutline, Size: action.SizeXS,
			OnClick: func() {
				if st.host.GrantPermission != nil {
					if err := st.host.GrantPermission(st.sessionID(), webTabID, true); err != nil {
						st.lastErr = err.Error()
						st.bumpPanel()
					}
				}
			},
		})
		action.Button(action.ButtonSpec{
			Key: st.kp + "-perm-deny-" + seg, Label: locales.BrowserPermDeny,
			Tone: action.ToneGhost, Size: action.SizeXS,
			OnClick: func() {
				if st.host.DenyPermission != nil {
					st.host.DenyPermission(st.sessionID(), webTabID)
				}
			},
		})
	})
}
