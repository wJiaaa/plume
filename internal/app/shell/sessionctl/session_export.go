// session_export.go 负责会话 Markdown 与 SQLite 异步导出（后台协程仅访问 *state.Runtime 与值快照）。
package sessionctl

import (
	"cmp"
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"

	deskmedia "plume/internal/app/desktop/media"
	"plume/internal/core/agent/delivery"
	"plume/internal/core/agent/runtime/bgjobs"
	"plume/internal/core/session"
	"plume/internal/infra/locales"
	"plume/internal/ui/engines/nativeui"
)

// ExportSessionMarkdown 经系统保存框导出单个会话为 Markdown（智能界面启用时同步带出用户修改过的值）。
func (s *Controller) ExportSessionMarkdown(sessionID string) {
	a := s.App
	if a.RT == nil || a.RT.Data == nil || a.RT.Data.Store == nil || a.Host.SaveFileDialog == nil {
		return
	}
	title := sanitizeFilename(s.SessionTitleByID(sessionID))
	useNativeUI := a.NativeUIEnabled() && a.IsTopLevelSession(sessionID)
	if useNativeUI {
		if sum, ok := a.FindSession(sessionID); ok && strings.TrimSpace(sum.Steward) != "" {
			useNativeUI = false
		}
	}
	// 主线程先对内存中的界面状态拍值快照，后台协程绝不触碰 *state.App 或共享 BlockState 指针。
	var memStates map[string]json.RawMessage
	if useNativeUI {
		if sv := a.Views[sessionID]; sv != nil {
			memStates = snapshotNativeUIStates(sv.NativeUI.Raw, sv.NativeUI.Live)
		}
	}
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
		pages := pageFiles{dst: dst, read: func(details json.RawMessage) (string, []byte, bool) { return s.PageCopy(sessionID, details) }}
		rewrite := session.ExportRewrite{}
		if s.PageCopy != nil {
			rewrite.ToolContent = pages.add
		}
		if useNativeUI {
			stateRaws := map[string]json.RawMessage{}
			if stored, lerr := store.LoadNativeUIStates(context.Background(), sessionID); lerr == nil {
				for k, v := range stored {
					stateRaws[k] = v
				}
			}
			for k, v := range memStates {
				stateRaws[k] = v
			}
			rewrite.Reply = func(seq int, text string) string {
				return nativeui.RenderMarkdownForCopyAtLine(text, func(line int) *nativeui.BlockState {
					key := fmt.Sprintf("seq:%d:idx:%d", seq, line)
					raw, ok := stateRaws[key]
					if !ok || len(raw) == 0 {
						return nil
					}
					return nativeui.UnmarshalState(raw)
				})
			}
		}
		md, err := store.ExportMarkdownWithTransform(context.Background(), sessionID, rewrite)
		if err == nil {
			err = pages.write()
		}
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

// pageFiles 收集导出时遇到的网页截图，存进文档旁边的同名文件夹，正文里按相对路径引用。
type pageFiles struct {
	dst   string
	read  func(details json.RawMessage) (text string, png []byte, ok bool)
	shots [][]byte
}

func (p *pageFiles) folder() string {
	return strings.TrimSuffix(filepath.Base(p.dst), filepath.Ext(p.dst)) + "-images"
}

func (p *pageFiles) add(details json.RawMessage) string {
	text, png, ok := p.read(details)
	if !ok || len(png) == 0 {
		return text
	}
	p.shots = append(p.shots, png)
	return text + "\n\n![](<" + p.folder() + "/" + strconv.Itoa(len(p.shots)) + ".png>)"
}

func (p *pageFiles) write() error {
	if len(p.shots) == 0 {
		return nil
	}
	dir := filepath.Join(filepath.Dir(p.dst), p.folder())
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	for i, png := range p.shots {
		if err := deskmedia.WriteFileAtomic(filepath.Join(dir, strconv.Itoa(i+1)+".png"), png, 0o644); err != nil {
			return err
		}
	}
	return nil
}

func snapshotNativeUIStates(raws map[string]json.RawMessage, live map[string]*nativeui.BlockState) map[string]json.RawMessage {
	if len(raws) == 0 && len(live) == 0 {
		return nil
	}
	out := make(map[string]json.RawMessage, len(raws)+len(live))
	for k, v := range raws {
		if len(v) > 0 {
			out[k] = append(json.RawMessage(nil), v...)
		}
	}
	for k, st := range live {
		if st == nil {
			continue
		}
		if b := st.MarshalState(); len(b) > 0 {
			out[k] = b
		}
	}
	return out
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
		PermissionMode:   a.Prefs.PermissionMode(),
		DefaultModel:     a.Prefs.Model(),
		ThinkingEffort:   a.Prefs.ThinkingEffort(),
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
