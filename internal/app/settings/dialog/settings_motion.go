// settings_motion.go 承载设置页「交互动效」分组的宿主接线，同步交互动效偏好、减少动态效果、皮肤建议与跨窗口通知。
package dialog

import (
	motionview "plume/internal/app/settings/dialog/motion"
	"plume/internal/app/state/kit"
	"plume/internal/app/state/prefs"
	"plume/internal/core/appearance"
	"plume/internal/infra/locales"
)

func (a *view) motionState() *motionview.State {
	return a.host.motionState()
}

func (a *view) deactivateMotionSettings() {
	if a.host != nil && a.host.motion != nil {
		a.host.motion.Deactivate()
	}
}

func (a *view) motionHost() motionview.Host {
	notifyPopout := func() {
		a.app.SavePreferences()
		if a.host != nil && a.host.NotifyPopoutWindows != nil {
			a.host.NotifyPopoutWindows()
		}
	}
	return motionview.Host{
		ReadPref: func() prefs.InteractionMotionPref {
			return a.app.Prefs.ResolvedInteractionMotion()
		},
		SavePref: func(pref prefs.InteractionMotionPref) {
			a.app.Prefs.SetInteractionMotion(pref)
			notifyPopout()
		},
		ResetPref: func() {
			a.app.Prefs.ResetInteractionMotion()
			notifyPopout()
		},
		ReadReduceMotion: func() string {
			return a.app.Prefs.ReduceMotionMode()
		},
		SaveReduceMotion: func(mode string) {
			a.app.Prefs.SetReduceMotion(mode)
			notifyPopout()
		},
		EffectiveReduced: a.app.WatchReduceMotion,
		ReadSkinView: func() appearance.View {
			return a.app.Appearance.View
		},
		WatchSkinRev: func() uint64 {
			return kit.FnvMixUint64(a.app.Appearance.SkinRev(), a.app.Signals.Watch(kit.DomainPlugins))
		},
		SetDraft:  a.app.Settings.SetMotionDraft,
		PushToast: a.app.PushToast,
	}
}

func (a *view) buildMotionSettingsPage(m locales.Messages) {
	motionview.BuildPage(m, a.motionState(), a.motionHost())
}
