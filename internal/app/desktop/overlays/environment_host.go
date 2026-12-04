// environment_host.go 承载会话右上角环境卡片的宿主装配、本机编辑器目标读取、会话引用采集与顶栏开关/浮层挂载。
package overlays

import (
	"encoding/json"
	"fmt"
	"path/filepath"
	"strings"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"

	"plume/internal/app/desktop/media"
	"plume/internal/app/state"
	envview "plume/internal/app/state/environment"
	"plume/internal/app/state/kit"
	statewf "plume/internal/app/state/workflow"
	"plume/internal/core/agent/workflow"
	"plume/internal/core/llm"
	"plume/internal/infra/locales"
	"plume/internal/ui/tokens/theme"
)

// environmentOpenTargets 读取已预热的本机编辑器缓存组装「打开方式」目标列表，
// 渲染热路径绝不同步调 os.Stat/LookPath；仅在首次展开下拉菜单且尚未预热时补读。
func (a *view) environmentOpenTargets(m locales.Messages) ([]envview.OpenTarget, string) {
	eds, done := kit.CachedInstalledEditors()
	if !done && a.EnvCard.OpenInMenu {
		eds = kit.DetectInstalledEditors()
	}

	targets := make([]envview.OpenTarget, 0, len(eds)+1)
	for _, ed := range eds {
		targets = append(targets, envview.OpenTarget{
			ID:    ed.ID,
			Label: ed.Name,
			Icon:  ed.Bitmap,
		})
	}
	targets = append(targets, envview.OpenTarget{
		ID:    kit.PreferredEditorReveal,
		Label: kit.PreferredEditorRevealLabel(m),
	})

	selectedID := strings.TrimSpace(a.Prefs.PreferredEditor)
	if selectedID == "" {
		if ed, ok := kit.PreferredEditorCachedFor(a.Prefs.PreferredEditor); ok {
			selectedID = ed.ID
		} else if len(eds) > 0 {
			selectedID = eds[0].ID
		} else {
			selectedID = kit.PreferredEditorReveal
		}
	}
	return targets, selectedID
}

func (a *view) openCWDWithTarget(targetID, cwd string) {
	cwd = strings.TrimSpace(cwd)
	if cwd == "" {
		return
	}
	if targetID == kit.PreferredEditorReveal {
		mygo.Shell.ShowItemInFolder(cwd)
		return
	}
	for _, ed := range kit.DetectInstalledEditors() {
		if ed.ID == targetID {
			if err := kit.OpenPathInEditor(ed, cwd, 0); err != nil {
				a.PushToast(ui.Toast{Title: err.Error(), Type: "error"})
			}
			return
		}
	}
	if ed, ok := kit.PreferredEditorFor(a.Prefs.PreferredEditor); ok {
		if err := kit.OpenPathInEditor(ed, cwd, 0); err != nil {
			a.PushToast(ui.Toast{Title: err.Error(), Type: "error"})
		}
		return
	}
	if err := mygo.Shell.OpenPath(cwd); err != nil {
		a.PushToast(ui.Toast{Title: err.Error(), Type: "error"})
	}
}

func (a *view) saveEnvironmentCardPrefs(next envview.Prefs) {
	norm := next.Normalized()
	a.Prefs.EnvironmentCard = &norm
	a.SavePreferences()
}

// populateEnvironmentRefHost 从当前会话消息流按序去重采集文件引用与图片缩略图（零同步磁盘 I/O）并挂接预览/灯箱回调。
func (a *view) populateEnvironmentRefHost(c *ui.Context, host *envview.Host, view *state.SessionView) {
	if host == nil || view == nil || len(view.Messages) == 0 {
		return
	}
	seenFiles := make(map[string]struct{})
	seenImages := make(map[string]struct{})
	var refFiles []envview.ReferenceFile
	var refImages []envview.ReferenceImage
	var dedupedImages []llm.Content
	var approvedPlans []envview.ApprovedPlanRef

	addImage := func(img llm.Content) {
		path, data := strings.TrimSpace(img.Path), strings.TrimSpace(img.Data)
		key := path
		if key == "" {
			key = data
		}
		if key == "" {
			return
		}
		if _, dup := seenImages[key]; dup {
			return
		}
		seenImages[key] = struct{}{}
		var bmp *ui.Bitmap
		if path != "" {
			bmp, _ = media.MediaThumbBitmapState(a.App, path, state.MediaThumbSmallMax)
		} else {
			bmp, _ = a.inlineImageBitmapState(data)
		}
		refImages = append(refImages, envview.ReferenceImage{Key: key, Bitmap: bmp})
		dedupedImages = append(dedupedImages, img)
	}

	for _, msg := range view.Messages {
		if msg == nil {
			continue
		}
		if msg.Mine {
			for _, f := range msg.FileRefs {
				p := strings.TrimSpace(f.Path)
				if p == "" {
					continue
				}
				if _, dup := seenFiles[p]; dup {
					continue
				}
				seenFiles[p] = struct{}{}
				name := strings.TrimSpace(f.Name)
				if name == "" {
					name = filepath.Base(p)
				}
				refFiles = append(refFiles, envview.ReferenceFile{Name: name, Path: p})
			}
			for _, img := range msg.Images {
				addImage(img)
			}
		}
		for _, img := range msg.ToolImages {
			addImage(img)
		}
	}

	if cachedPlans := a.cachedApprovedPlansForEnv(view); len(cachedPlans) > 0 {
		approvedPlans = make([]envview.ApprovedPlanRef, 0, len(cachedPlans))
		for _, pl := range cachedPlans {
			approvedPlans = append(approvedPlans, envview.ApprovedPlanRef{
				Title:    pl.Title,
				FilePath: pl.File,
				Markdown: pl.Plan,
			})
		}
	}

	host.RefFiles = refFiles
	host.RefImages = refImages
	host.ApprovedPlans = approvedPlans
	if len(refFiles) > 0 {
		host.OnOpenFile = func(path string) { a.Bus.OpenFilePreview(c, path) }
	}
	if len(dedupedImages) > 0 {
		host.OnOpenImage = func(index int) { a.openContentImagesLightbox(c, dedupedImages, index) }
	}
	if len(approvedPlans) > 0 && a.Bus.OpenPlanPanel != nil {
		sid := view.Id
		host.OnOpenPlan = func(pl envview.ApprovedPlanRef) {
			a.Bus.OpenPlanPanel(c, sid, "", pl.Title, pl.FilePath, pl.Markdown)
		}
	}
}

func (a *view) cachedApprovedPlansForEnv(view *state.SessionView) []statewf.ApprovedPlanEntry {
	if view == nil {
		return nil
	}
	var sigBuf strings.Builder
	fmt.Fprintf(&sigBuf, "m:%d", len(view.Messages))
	for i, msg := range view.Messages {
		if msg == nil || msg.Mine {
			continue
		}
		for j, tc := range msg.ToolCalls {
			if tc != nil && tc.Name == "submit_plan" && !tc.IsError && len(tc.Details) > 0 {
				fmt.Fprintf(&sigBuf, "|%d:%d:%s:%d", i, j, tc.Id, len(tc.Details))
			}
		}
	}
	sig := sigBuf.String()
	sid := view.UiKey()
	a.AgentRuntime.Workflow.EnsureInit()
	if cached, ok := a.AgentRuntime.Workflow.ApprovedPlansCache[sid]; ok && cached.Signature == sig {
		return cached.Items
	}
	var out []statewf.ApprovedPlanEntry
	for _, msg := range view.Messages {
		if msg == nil || msg.Mine {
			continue
		}
		for _, tc := range msg.ToolCalls {
			if tc == nil || tc.Name != "submit_plan" || tc.IsError || len(tc.Details) == 0 {
				continue
			}
			var det workflow.PlanDetails
			if json.Unmarshal(tc.Details, &det) == nil && det.Status == "approved" {
				out = append(out, statewf.ApprovedPlanEntry{
					ToolCallID: tc.Id,
					Title:      det.Title,
					Plan:       det.Plan,
					File:       det.File,
					Notes:      det.Notes,
					Handoff:    det.Handoff,
					Model:      det.HandoffModel,
				})
			}
		}
	}
	a.AgentRuntime.Workflow.ApprovedPlansCache[sid] = statewf.ApprovedPlansCacheEntry{
		Signature: sig,
		Items:     out,
	}
	return out
}

func (a *view) environmentHost(c *ui.Context, m locales.Messages, includeDetails bool) envview.Host {
	sessionID := a.CurrentID
	cwd := a.SessionCWD(sessionID)
	host := envview.Host{
		SessionID:   sessionID,
		CWD:         cwd,
		Running:     a.IsRunning(sessionID),
		Reduced:     a.ReduceMotion(c),
		Prefs:       a.Prefs.EnvironmentCardPrefs(),
		OnSavePrefs: a.saveEnvironmentCardPrefs,
	}
	if !includeDetails {
		return host
	}
	targets, selectedID := a.environmentOpenTargets(m)
	host.OpenTargets = targets
	host.SelectedOpenID = selectedID
	host.OnOpenProject = a.openCWDWithTarget
	host.OnSelectOpenTarget = func(targetID string) {
		a.Prefs.PreferredEditor = strings.TrimSpace(targetID)
		a.SavePreferences()
		a.Bus.NotifyPopoutWindows()
	}
	a.Bus.PopulateEnvironmentGitHost(&host, cwd)
	a.populateEnvironmentRefHost(c, &host, a.CurrentView())
	return host
}

func (a *view) buildEnvironmentToggle(c *ui.Context, p theme.Palette) {
	if a.CurrentID == "" {
		return
	}
	m := locales.In(c.Locale())
	host := a.environmentHost(c, m, false)
	sections := envview.BuildSections(c, p, m, &a.EnvCard, host)
	envview.BuildToggle(c, p, m, &a.EnvCard, host, sections)
}

func (a *view) buildEnvironmentCard(c *ui.Context, sv *state.SessionView, width float32, p theme.Palette) {
	if a.CurrentID == "" || sv == nil {
		return
	}
	prefs := a.Prefs.EnvironmentCardPrefs()
	if !prefs.Open {
		progress, moving, _ := a.EnvCard.Motion.Sample(c.Now())
		if !moving && progress <= 0.001 {
			a.EnvCard.ResetForSession(a.CurrentID, a.SessionCWD(a.CurrentID))
			return
		}
	}
	m := locales.In(c.Locale())
	host := a.environmentHost(c, m, true)
	sections := envview.BuildSections(c, p, m, &a.EnvCard, host)
	envview.BuildCard(c, p, m, &a.EnvCard, host, width, sections)
}

func (a *view) buildEnvironmentOverlays(c *ui.Context, p theme.Palette) {
	if a.CurrentID == "" {
		a.EnvCard.CloseMenus()
		return
	}
	m := locales.In(c.Locale())
	host := a.environmentHost(c, m, true)
	sections := envview.BuildSections(c, p, m, &a.EnvCard, host)
	envview.BuildOverlays(c, p, m, &a.EnvCard, host, sections)
}
