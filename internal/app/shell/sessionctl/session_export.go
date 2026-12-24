// session_export.go 负责会话 Markdown 与 SQLite 异步导出（后台协程仅访问 *state.Runtime 与值快照）。
package sessionctl

import (
	"cmp"
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"

	deskmedia "plume/internal/app/desktop/media"
	"plume/internal/core/agent/delivery"
	"plume/internal/core/agent/runtime/bgjobs"
	"plume/internal/infra/locales"
)

// ExportSessionMarkdown 经系统保存框导出单个会话为 Markdown。
func (s *Controller) ExportSessionMarkdown(sessionID string) {
	a := s.App
	if a.RT == nil || a.RT.Data == nil || a.RT.Data.Store == nil || a.Host.SaveFileDialog == nil {
		return
	}
	title := sanitizeFilename(s.SessionTitleByID(sessionID))
	rt, store, saveDlg := a.RT, a.RT.Data.Store, a.Host.SaveFileDialog
	rt.Spawn(func() {
		dst, err := saveDlg(mygo.SaveDialogOptions{
			Title:       locales.AppExportMarkdownTitle(),
			DefaultPath: title + ".md",
			Filters:     []mygo.FileFilter{{Name: "Markdown", Extensions: []string{"md"}}},
		})
		if err != nil || dst == "" {
			return
		}
		md, err := store.ExportMarkdown(context.Background(), sessionID)
		if err == nil {
			err = deskmedia.WriteFileAtomic(dst, []byte(md), 0o644)
		}
		rt.Dispatch(func() {
			if err != nil {
				a.PushToast(ui.Toast{Title: locales.AppExportMarkdownFailedToast(err.Error()), Type: "error"})
				return
			}
			out := dst
			a.PushToast(ui.Toast{
				Title:    locales.AppExportMarkdownDoneToast(),
				Type:     "success",
				Action:   locales.SettingsRevealInFinder(),
				OnAction: func() { mygo.Shell.ShowItemInFolder(out) },
			})
		})
	})
}

// ExportSessionSQLite 经系统保存框导出单个会话为独立 SQLite 文件。
func (s *Controller) ExportSessionSQLite(sessionID string) {
	a := s.App
	if a.RT == nil || a.RT.Data == nil || a.RT.Data.Store == nil || a.Host.SaveFileDialog == nil {
		return
	}
	title := sanitizeFilename(s.SessionTitleByID(sessionID))
	rt, store, saveDlg := a.RT, a.RT.Data.Store, a.Host.SaveFileDialog
	rt.Spawn(func() {
		dst, err := saveDlg(mygo.SaveDialogOptions{
			Title:       locales.AppExportSQLiteTitle(),
			DefaultPath: title + ".db",
			Filters:     []mygo.FileFilter{{Name: locales.AppFileFilterSQLite(), Extensions: []string{"db", "sqlite"}}},
		})
		if err != nil || dst == "" {
			return
		}
		err = store.ExportSessionSQLite(context.Background(), sessionID, dst)
		rt.Dispatch(func() {
			if err != nil {
				a.PushToast(ui.Toast{Title: locales.AppExportSQLiteFailedToast(err.Error()), Type: "error"})
				return
			}
			out := dst
			a.PushToast(ui.Toast{
				Title:    locales.AppExportSQLiteDoneToast(),
				Type:     "success",
				Action:   locales.SettingsRevealInFinder(),
				OnAction: func() { mygo.Shell.ShowItemInFolder(out) },
			})
		})
	})
}

// ExportSessionDiagnostic 经系统保存框将当前会话树（主会话、全部子智能体、侧边聊天、轨迹、协作任务与运行日志）
// 异步导出为脱敏 .zip 诊断压缩包。
func (s *Controller) ExportSessionDiagnostic(sessionID string) {
	a := s.App
	if a.RT == nil || a.RT.Data == nil || a.RT.Data.Store == nil || a.Host.SaveFileDialog == nil {
		return
	}
	sid := strings.TrimSpace(sessionID)
	if sid == "" {
		sid = strings.TrimSpace(a.ActiveSessionID())
	}
	if sid == "" {
		return
	}
	// 主线程先采集所有界面与偏好值快照，后台协程严禁回读 *state.App。
	title := sanitizeFilename(s.SessionTitleByID(sid))
	dataDir := cmp.Or(strings.TrimSpace(a.DataDir), strings.TrimSpace(a.RT.Data.DataDir))
	appVersion := ""
	if s.AppVersionString != nil {
		appVersion = strings.TrimSpace(s.AppVersionString())
	}
	var plugins []DiagnosticPluginInfo
	if s.PluginCatalogSnapshot != nil {
		plugins = s.PluginCatalogSnapshot()
	}
	channel := a.Prefs.ResolvedUpdateChannel()
	prefsSnap := DiagnosticPrefsSnapshot{
		PermissionMode:   a.Prefs.PermissionMode,
		DefaultModel:     a.Prefs.Model,
		ThinkingEffort:   a.Prefs.ThinkingEffort,
		Locale:           locales.ActiveLocale(),
		UpdateChannel:    channel,
		SplitViewEnabled: a.Prefs.IsSplitViewEnabled(),
	}
	rt, store, saveDlg := a.RT, a.RT.Data.Store, a.Host.SaveFileDialog
	rt.Spawn(func() {
		now := time.Now()
		defaultName := fmt.Sprintf("%s-diag-%s.zip", title, now.Format("20060102-150405"))
		dst, err := saveDlg(mygo.SaveDialogOptions{
			Title:       locales.AppExportDiagnosticTitle(),
			DefaultPath: defaultName,
			Filters:     []mygo.FileFilter{{Name: locales.AppFileFilterZip(), Extensions: []string{"zip"}}},
		})
		if err != nil || dst == "" {
			return
		}

		ctx := context.Background()
		var (
			collabTasks []delivery.TaskRecord
			jobs        []bgjobs.JobSnapshot
			nativeDiags map[string]int
		)
		rootID, _ := store.RootSessionID(ctx, sid)
		if rootID == "" {
			rootID = sid
		}
		if rt.Collab != nil && rt.Collab.Tasks() != nil {
			collabTasks = rt.Collab.Tasks().ListForParent(rootID)
		}
		treeSums, _ := store.ListWithChildren(ctx, rootID)
		if rt.Ext != nil && rt.Ext.BgJobs != nil {
			for _, item := range treeSums {
				jobs = append(jobs, rt.Ext.BgJobs.List(item.ID)...)
			}
		}
		if rt.Data != nil && rt.Data.NativeUIDiags != nil {
			nativeDiags = make(map[string]int, len(treeSums))
			for _, item := range treeSums {
				if n := rt.Data.NativeUIDiags.PeekCount(item.ID); n > 0 {
					nativeDiags[item.ID] = n
				}
			}
		}

		res, err := BuildDiagnosticBundleZip(ctx, dst, DiagnosticBundleInput{
			Store:              store,
			SessionID:          sid,
			DataDir:            dataDir,
			AppVersion:         appVersion,
			UpdateChannel:      channel,
			Prefs:              prefsSnap,
			Plugins:            plugins,
			CollabTasks:        collabTasks,
			BgJobs:             jobs,
			NativeUIDiagCounts: nativeDiags,
			Now:                now,
		})
		rt.Dispatch(func() {
			if err != nil {
				a.PushToast(ui.Toast{Title: locales.AppExportDiagnosticFailedToast(err.Error()), Type: "error"})
				return
			}
			out := dst
			toastTitle := locales.AppExportDiagnosticDoneSimpleToast()
			if res.SubagentCount > 0 || res.SideChatCount > 0 {
				toastTitle = locales.AppExportDiagnosticDoneToast(res.SubagentCount, res.SideChatCount)
			}
			a.PushToast(ui.Toast{
				Title:    toastTitle,
				Type:     "success",
				Action:   locales.SettingsRevealInFinder(),
				OnAction: func() { mygo.Shell.ShowItemInFolder(out) },
			})
		})
	})
}

// ExportAllSQLite 导出整个会话库。
func (s *Controller) ExportAllSQLite() {
	a := s.App
	if a.RT == nil || a.RT.Data == nil || a.RT.Data.Store == nil || a.Host.SaveFileDialog == nil {
		return
	}
	rt, store, saveDlg := a.RT, a.RT.Data.Store, a.Host.SaveFileDialog
	rt.Spawn(func() {
		dst, err := saveDlg(mygo.SaveDialogOptions{
			Title:       locales.AppExportAllTitle(),
			DefaultPath: "plume-sessions.db",
			Filters:     []mygo.FileFilter{{Name: locales.AppFileFilterSQLite(), Extensions: []string{"db", "sqlite"}}},
		})
		if err != nil || dst == "" {
			return
		}
		err = store.ExportAllSQLite(context.Background(), dst)
		rt.Dispatch(func() {
			if err != nil {
				a.PushToast(ui.Toast{Title: locales.AppExportAllFailedToast(err.Error()), Type: "error"})
				return
			}
			out := dst
			a.PushToast(ui.Toast{
				Title:    locales.AppExportAllDoneToast(),
				Type:     "success",
				Action:   locales.SettingsRevealInFinder(),
				OnAction: func() { mygo.Shell.ShowItemInFolder(out) },
			})
		})
	})
}

func sanitizeFilename(name string) string {
	replacer := strings.NewReplacer("/", "-", "\\", "-", ":", "-", "*", "-", "?", "", "\"", "", "<", "", ">", "", "|", "-")
	clean := strings.TrimSpace(replacer.Replace(name))
	if clean == "" {
		return "session"
	}
	return clean
}
