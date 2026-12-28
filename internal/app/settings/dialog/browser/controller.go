// controller.go 实现浏览器原生设置页的主线程零锁状态控制器：
// 严格通过 reqGen 世代围栏阻断异步乱序回包覆写，覆盖单轨搜索引擎 CRUD 与统一收藏增删跳转。
package browser

import (
	"context"
	"math"
	"strings"

	"github.com/egoist/mygo/ui"

	"plume/internal/app/state/extensions/browserdata"
	"plume/internal/infra/locales"
	"plume/internal/ui/atoms/feedback"
)

type settingsViewState struct {
	owner      *State
	host       Host
	uiCtx      *ui.Context
	lifeCtx    context.Context
	lifeCancel context.CancelFunc

	// 主线程独占状态（严禁加锁）。
	disposed                 bool
	reqGen                   uint64
	fdaGuideGen              uint64
	fdaGuideActive           bool
	pendingAutoFDAGuide      bool
	pendingFDABaselineSyncAt int64
	profilesChecked          bool
	editingEngineID          string
	snap                     Snapshot

	revSig              *ui.Signal[uint64]
	defaultOpenSig      *ui.Signal[bool]
	defaultZoomSig      *ui.Signal[float64]
	engineSig           *ui.Signal[string]
	chromeSyncSig       *ui.Signal[bool]
	chromeProfileSig    *ui.Signal[string]
	newFavTitleSig      *ui.Signal[string]
	newFavURLSig        *ui.Signal[string]
	favErrSig           *ui.Signal[string]
	engNameSig          *ui.Signal[string]
	engTemplateSig      *ui.Signal[string]
	engErrSig           *ui.Signal[string]
	engineMenuOpenSig   *ui.Signal[bool]
	zoomMenuOpenSig     *ui.Signal[bool]
	profileMenuOpenSig  *ui.Signal[bool]
	engineModalOpenSig  *ui.Signal[bool]
	syncConfirmOpenSig  *ui.Signal[bool]
	clearConfirmOpenSig *ui.Signal[bool]
	busySig             *ui.Signal[bool]
	noticeToneSig       *ui.Signal[feedback.NoticeTone]
	noticeMsgSig        *ui.Signal[string]
}

func newSettingsViewState(owner *State, host Host, uiCtx *ui.Context) *settingsViewState {
	initSnap := normalizeSnapshot(Snapshot{
		Settings: browserdata.DefaultBrowserSettings(),
	})
	lifeCtx, lifeCancel := context.WithCancel(context.Background())
	return &settingsViewState{
		owner:               owner,
		host:                host,
		uiCtx:               uiCtx,
		lifeCtx:             lifeCtx,
		lifeCancel:          lifeCancel,
		snap:                initSnap,
		revSig:              ui.NewSignal[uint64](0),
		defaultOpenSig:      ui.NewSignal(initSnap.Settings.DefaultOpenLinks),
		defaultZoomSig:      ui.NewSignal(initSnap.Settings.DefaultZoom),
		engineSig:           ui.NewSignal(initSnap.Settings.SearchEngine),
		chromeSyncSig:       ui.NewSignal(false),
		chromeProfileSig:    ui.NewSignal(""),
		newFavTitleSig:      ui.NewSignal(""),
		newFavURLSig:        ui.NewSignal(""),
		favErrSig:           ui.NewSignal(""),
		engNameSig:          ui.NewSignal(""),
		engTemplateSig:      ui.NewSignal(""),
		engErrSig:           ui.NewSignal(""),
		engineMenuOpenSig:   ui.NewSignal(false),
		zoomMenuOpenSig:     ui.NewSignal(false),
		profileMenuOpenSig:  ui.NewSignal(false),
		engineModalOpenSig:  ui.NewSignal(false),
		syncConfirmOpenSig:  ui.NewSignal(false),
		clearConfirmOpenSig: ui.NewSignal(false),
		busySig:             ui.NewSignal(false),
		noticeToneSig:       ui.NewSignal(feedback.NoticeNeutral),
		noticeMsgSig:        ui.NewSignal(""),
	}
}

func (st *settingsViewState) baseCtx() context.Context {
	if st.host.BaseCtx != nil {
		if ctx := st.host.BaseCtx(); ctx != nil {
			return ctx
		}
	}
	return st.lifeCtx
}

func (st *settingsViewState) bumpRev() {
	if !st.disposed {
		st.revSig.Set(st.revSig.Peek() + 1)
	}
}

func (st *settingsViewState) hasBlockingDialog() bool {
	return st.syncConfirmOpenSig.Peek() || st.clearConfirmOpenSig.Peek() || st.engineModalOpenSig.Peek()
}

func (st *settingsViewState) resetAllOverlays() {
	st.engineMenuOpenSig.Set(false)
	st.zoomMenuOpenSig.Set(false)
	st.profileMenuOpenSig.Set(false)
	st.engineModalOpenSig.Set(false)
	st.syncConfirmOpenSig.Set(false)
	st.clearConfirmOpenSig.Set(false)
	if st.owner != nil {
		st.owner.bumpOverlay()
	}
}

func (st *settingsViewState) setNotice(tone feedback.NoticeTone, msg string) {
	st.noticeToneSig.Set(tone)
	st.noticeMsgSig.Set(strings.TrimSpace(msg))
}

func (st *settingsViewState) clearNotice() {
	if st.noticeMsgSig.Peek() != "" {
		st.noticeMsgSig.Set("")
	}
}

// runSettingsOp 以单调 reqGen 世代围栏派发异步宿主读写操作：
// 任何乱序迟到（gen != st.reqGen）的成功或失败回包均直接丢弃，彻底根治旧回包覆写新权威态的竞态缺陷。
func (st *settingsViewState) runSettingsOp(
	work func(ctx context.Context) (Snapshot, error),
	onSuccess func(Snapshot),
	onError func(error),
) {
	if st.disposed || work == nil {
		return
	}
	st.reqGen++
	gen := st.reqGen
	st.busySig.Set(true)
	ctx := st.baseCtx()

	var result Snapshot
	runWork := func() error {
		got, err := work(ctx)
		if err != nil {
			return err
		}
		result = got
		return nil
	}
	handleDone := func(err error) {
		// 因为旧请求可能晚于新请求返回，所以必须严格核验 gen == st.reqGen，否则绝不应用回包或改写界面状态。
		if st.disposed || gen != st.reqGen {
			return
		}
		st.busySig.Set(false)
		if err != nil {
			if onError != nil {
				onError(err)
			}
			return
		}
		if onSuccess != nil {
			onSuccess(result)
		}
	}

	if st.host.RunAsync != nil {
		st.host.RunAsync(runWork, handleDone)
		return
	}
	handleDone(runWork())
}

func (st *settingsViewState) applyAuthoritative(next Snapshot) {
	norm := normalizeSnapshot(next)
	if len(norm.ChromeProfiles) == 0 && len(st.snap.ChromeProfiles) > 0 {
		norm.ChromeProfiles = append([]ChromeProfile(nil), st.snap.ChromeProfiles...)
	}
	st.snap = norm
	s := norm.Settings

	if st.defaultOpenSig.Peek() != s.DefaultOpenLinks {
		st.defaultOpenSig.Set(s.DefaultOpenLinks)
	}
	if math.Abs(st.defaultZoomSig.Peek()-s.DefaultZoom) > 0.001 {
		st.defaultZoomSig.Set(s.DefaultZoom)
	}
	if st.engineSig.Peek() != s.SearchEngine {
		st.engineSig.Set(s.SearchEngine)
	}
	syncOn := s.ChromeCookieSync && s.ChromeSyncConfirmed
	if st.chromeSyncSig.Peek() != syncOn {
		st.chromeSyncSig.Set(syncOn)
	}
	if st.chromeProfileSig.Peek() != s.ChromeProfile {
		st.chromeProfileSig.Set(s.ChromeProfile)
	}
	shouldGuide := st.consumePendingAutoFDAGuide(norm)
	st.bumpRev()
	if shouldGuide {
		st.openFDAGuideIfIdle()
	}
}

func (st *settingsViewState) loadSnapshot(fetchProfiles bool) {
	if st.disposed || st.host.LoadSnapshot == nil {
		return
	}
	st.runSettingsOp(st.host.LoadSnapshot, func(got Snapshot) {
		st.applyAuthoritative(got)
		if fetchProfiles && !st.profilesChecked && st.chromeSyncSupported() && len(st.snap.ChromeProfiles) == 0 {
			st.profilesChecked = true
			st.loadProfiles(false)
		}
	}, func(err error) {
		st.setNotice(feedback.NoticeDanger, err.Error())
	})
}

func (st *settingsViewState) loadProfiles(reportErr bool) {
	if st.disposed || st.host.ListProfiles == nil {
		return
	}
	st.runSettingsOp(st.host.ListProfiles, func(got Snapshot) {
		st.profilesChecked = true
		st.applyAuthoritative(got)
	}, func(err error) {
		if reportErr {
			st.setNotice(feedback.NoticeDanger, err.Error())
		}
	})
}

func (st *settingsViewState) saveSettings(
	next browserdata.BrowserSettings,
	onSuccess func(Snapshot),
	onFail func(error),
) {
	if st.disposed || st.host.SaveSettings == nil {
		return
	}
	prev := st.snap
	st.clearNotice()
	norm := next.Normalize()
	st.runSettingsOp(func(ctx context.Context) (Snapshot, error) {
		return st.host.SaveSettings(ctx, norm)
	}, func(got Snapshot) {
		st.applyAuthoritative(got)
		if st.host.OnMutated != nil {
			st.host.OnMutated()
		}
		if onSuccess != nil {
			onSuccess(got)
		}
	}, func(err error) {
		st.applyAuthoritative(prev)
		if onFail != nil {
			onFail(err)
			return
		}
		st.setNotice(feedback.NoticeDanger, err.Error())
	})
}

func (st *settingsViewState) setDefaultOpenLinks(on bool) {
	next := st.snap.Settings.Clone()
	next.DefaultOpenLinks = on
	st.saveSettings(next, nil, nil)
}

func (st *settingsViewState) setSearchEngine(id string) {
	st.engineMenuOpenSig.Set(false)
	next := st.snap.Settings.Clone()
	next.SearchEngine = id
	st.saveSettings(next, nil, nil)
}

func (st *settingsViewState) setDefaultZoom(zoom float64) {
	st.zoomMenuOpenSig.Set(false)
	next := st.snap.Settings.Clone()
	next.DefaultZoom = zoom
	st.saveSettings(next, nil, nil)
}

func (st *settingsViewState) setChromeProfile(dir string) {
	st.profileMenuOpenSig.Set(false)
	next := st.snap.Settings.Clone()
	next.ChromeProfile = strings.TrimSpace(dir)
	st.saveSettings(next, nil, nil)
}

func (st *settingsViewState) openAddEngineModal() {
	st.closeDropdowns()
	st.editingEngineID = ""
	st.engNameSig.Set("")
	st.engTemplateSig.Set("")
	st.engErrSig.Set("")
	st.engineModalOpenSig.Set(true)
	if st.owner != nil {
		st.owner.bumpOverlay()
	}
}

func (st *settingsViewState) openEditEngineModal(eng browserdata.SearchEnginePreset) {
	st.closeDropdowns()
	st.editingEngineID = eng.ID
	st.engNameSig.Set(eng.Name)
	st.engTemplateSig.Set(eng.Template)
	st.engErrSig.Set("")
	st.engineModalOpenSig.Set(true)
	if st.owner != nil {
		st.owner.bumpOverlay()
	}
}

func (st *settingsViewState) closeEngineModal() {
	st.editingEngineID = ""
	st.engErrSig.Set("")
	st.engineModalOpenSig.Set(false)
	if st.owner != nil {
		st.owner.bumpOverlay()
	}
}

func (st *settingsViewState) submitEngineModal() {
	name := strings.TrimSpace(st.engNameSig.Peek())
	tmpl := strings.TrimSpace(st.engTemplateSig.Peek())
	next := st.snap.Settings.Clone()
	var err error
	if st.editingEngineID == "" {
		_, err = next.AddCustomSearchEngine(name, tmpl, true)
	} else {
		_, err = next.UpdateCustomSearchEngine(st.editingEngineID, name, tmpl)
	}
	if err != nil {
		st.engErrSig.Set(locales.BrowserStartEngineInvalid())
		return
	}
	st.engErrSig.Set("")
	st.saveSettings(next, func(Snapshot) {
		st.closeEngineModal()
	}, func(saveErr error) {
		st.engErrSig.Set(saveErr.Error())
	})
}

func (st *settingsViewState) removeCustomEngine(id string) {
	next := st.snap.Settings.Clone()
	if !next.RemoveCustomSearchEngine(id) {
		return
	}
	st.saveSettings(next, nil, nil)
}

func (st *settingsViewState) addFavorite() {
	titleDraft := strings.TrimSpace(st.newFavTitleSig.Peek())
	urlDraft := strings.TrimSpace(st.newFavURLSig.Peek())
	normURL, err := browserdata.NormalizeStartPageURL(urlDraft)
	if err != nil {
		st.favErrSig.Set(locales.BrowserSettingsInvalidBookmarkUrl())
		return
	}
	next := st.snap.Settings.Clone()
	if existing, ok := next.FindBookmark(normURL); ok {
		if titleDraft != "" {
			existing.Name = titleDraft
		}
		if _, err := next.SaveStartPageApp(existing); err != nil {
			st.favErrSig.Set(err.Error())
			return
		}
	} else {
		if _, err := next.SaveStartPageApp(browserdata.StartPageApp{
			Name:     titleDraft,
			URL:      normURL,
			IconMode: browserdata.StartPageIconModeAuto,
		}); err != nil {
			st.favErrSig.Set(err.Error())
			return
		}
	}
	st.favErrSig.Set("")
	st.saveSettings(next, func(Snapshot) {
		st.newFavTitleSig.Set("")
		st.newFavURLSig.Set("")
		st.favErrSig.Set("")
	}, func(saveErr error) {
		st.favErrSig.Set(saveErr.Error())
	})
}

func (st *settingsViewState) removeFavorite(id string) {
	trimmed := strings.TrimSpace(id)
	if trimmed == "" {
		return
	}
	next := st.snap.Settings.Clone()
	next.DeleteStartPageApp(trimmed)
	st.saveSettings(next, nil, nil)
}

func (st *settingsViewState) openFavorite(rawURL string) {
	normURL, err := browserdata.NormalizeStartPageURL(rawURL)
	if err != nil {
		st.favErrSig.Set(locales.BrowserSettingsInvalidBookmarkUrl())
		return
	}
	st.clearNotice()
	if st.host.OpenURL == nil {
		return
	}
	if err := st.host.OpenURL(normURL); err != nil {
		st.setNotice(feedback.NoticeDanger, err.Error())
	}
}

func (st *settingsViewState) closeDropdowns() {
	st.engineMenuOpenSig.Set(false)
	st.zoomMenuOpenSig.Set(false)
	st.profileMenuOpenSig.Set(false)
}

func (st *settingsViewState) setSyncConfirmOpen(open bool) {
	if open {
		st.closeDropdowns()
	}
	st.syncConfirmOpenSig.Set(open)
	if st.owner != nil {
		st.owner.bumpOverlay()
	}
}

func (st *settingsViewState) setClearConfirmOpen(open bool) {
	if open {
		st.closeDropdowns()
	}
	st.clearConfirmOpenSig.Set(open)
	if st.owner != nil {
		st.owner.bumpOverlay()
	}
}
