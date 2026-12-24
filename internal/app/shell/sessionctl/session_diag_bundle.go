// session_diag_bundle.go 负责将完整会话树（主会话、全部子智能体与侧边聊天）、
// 合并调用轨迹、协作任务与脱敏运行日志原子打包为独立 .zip 诊断包。
package sessionctl

import (
	"archive/zip"
	"bytes"
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"time"

	"plume/internal/core/agent/delivery"
	"plume/internal/core/agent/runtime/bgjobs"
	"plume/internal/core/session"
	"plume/internal/infra/storage/atomicfile"
)

const (
	diagnosticBundleVersion = 1
	maxPlumeLogTailBytes    = 2 * 1024 * 1024
	maxPlumeLogRotatedBytes = 512 * 1024
	smallPrimaryLogBytes    = 256 * 1024
	maxCrashLogTailBytes    = 1 * 1024 * 1024
)

// DiagnosticPluginInfo 记录诊断包 manifest 中的单个插件状态摘要（不含凭据与配置密钥）。
type DiagnosticPluginInfo struct {
	ID             string `json:"id"`
	Version        string `json:"version,omitempty"`
	Origin         string `json:"origin,omitempty"`
	DesiredEnabled bool   `json:"desiredEnabled"`
	Phase          string `json:"phase,omitempty"`
	Status         string `json:"status,omitempty"`
	Reason         string `json:"reason,omitempty"`
}

// DiagnosticPrefsSnapshot 记录诊断包 manifest 中非敏感的用户运行偏好摘要。
type DiagnosticPrefsSnapshot struct {
	PermissionMode   string `json:"permissionMode,omitempty"`
	DefaultModel     string `json:"defaultModel,omitempty"`
	ThinkingEffort   string `json:"thinkingEffort,omitempty"`
	Locale           string `json:"locale,omitempty"`
	UpdateChannel    string `json:"updateChannel,omitempty"`
	SplitViewEnabled bool   `json:"splitViewEnabled"`
}

// DiagnosticBundleInput 描述一次无 GUI 诊断包构建所需的全部输入快照。
type DiagnosticBundleInput struct {
	Store              *session.Store
	SessionID          string
	DataDir            string
	HomeDir            string
	AppVersion         string
	UpdateChannel      string
	Prefs              DiagnosticPrefsSnapshot
	Plugins            []DiagnosticPluginInfo
	CollabTasks        []delivery.TaskRecord
	BgJobs             []bgjobs.JobSnapshot
	NativeUIDiagCounts map[string]int
	Now                time.Time
}

// DiagnosticBundleResult 返回诊断包成功落盘后的核心统计计数，供 Toast 与测试校验使用。
type DiagnosticBundleResult struct {
	RootSessionID    string
	TotalSessions    int
	SubagentCount    int
	SideChatCount    int
	OtherChildCount  int
	RelatedCount     int
	RecordsCount     int
	TraceEventsCount int
	CollabTaskCount  int
	BgJobCount       int
	HasPlumeLog      bool
	HasCrashLog      bool
}

type diagnosticManifest struct {
	BundleVersion      int                         `json:"bundleVersion"`
	ExportedAt         string                      `json:"exportedAt"`
	App                diagnosticAppMeta           `json:"app"`
	Redaction          diagnosticRedactionMeta     `json:"redaction"`
	RequestedSessionID string                      `json:"requestedSessionId"`
	RootSessionID      string                      `json:"rootSessionId"`
	Counts             diagnosticCountsMeta        `json:"counts"`
	Sessions           []diagnosticSessionMeta     `json:"sessions"`
	RelatedSessions    []session.RelatedSessionRef `json:"relatedSessions,omitempty"`
	Runtime            diagnosticRuntimeMeta       `json:"runtime"`
}

type diagnosticAppMeta struct {
	Version       string `json:"version,omitempty"`
	Channel       string `json:"channel,omitempty"`
	OS            string `json:"os"`
	Arch          string `json:"arch"`
	GoVersion     string `json:"goVersion"`
	SchemaVersion int    `json:"schemaVersion"`
}

type diagnosticRedactionMeta struct {
	SecretsRedacted    bool   `json:"secretsRedacted"`
	HomeDirAnonymized  bool   `json:"homeDirAnonymized"`
	MediaBlobsIncluded bool   `json:"mediaBlobsIncluded"`
	Note               string `json:"note"`
}

type diagnosticCountsMeta struct {
	TotalSessions   int  `json:"totalSessions"`
	Subagents       int  `json:"subagents"`
	SideChats       int  `json:"sideChats"`
	OtherChildren   int  `json:"otherChildren"`
	RelatedSessions int  `json:"relatedSessions"`
	Records         int  `json:"records"`
	TraceEvents     int  `json:"traceEvents"`
	TimelineEntries int  `json:"timelineEntries"`
	CollabTasks     int  `json:"collabTasks"`
	BgJobs          int  `json:"bgJobs"`
	MediaAssets     int  `json:"mediaAssets"`
	MediaLineage    int  `json:"mediaLineage"`
	HasPlumeLog     bool `json:"hasPlumeLog"`
	HasCrashLog     bool `json:"hasCrashLog"`
}

type diagnosticSessionMeta struct {
	ID                   string                   `json:"id"`
	ParentID             string                   `json:"parentId,omitempty"`
	Owner                string                   `json:"owner,omitempty"`
	Role                 string                   `json:"role"`
	Title                string                   `json:"title,omitempty"`
	CWD                  string                   `json:"cwd,omitempty"`
	Model                string                   `json:"model,omitempty"`
	ThinkingEffort       string                   `json:"thinkingEffort,omitempty"`
	HarnessID            string                   `json:"harnessId,omitempty"`
	PermissionMode       string                   `json:"permissionMode,omitempty"`
	Archived             bool                     `json:"archived,omitempty"`
	CreatedAt            int64                    `json:"createdAt,omitempty"`
	UpdatedAt            int64                    `json:"updatedAt,omitempty"`
	RecordsCount         int                      `json:"recordsCount"`
	TraceCount           int                      `json:"traceCount"`
	QueueCount           int                      `json:"queueCount"`
	HasDraft             bool                     `json:"hasDraft,omitempty"`
	SpendCount           int                      `json:"spendCount"`
	SpendTotalUSD        float64                  `json:"spendTotalUsd,omitempty"`
	Stop                 *session.TurnStop        `json:"stop,omitempty"`
	CompactionCount      int                      `json:"compactionCount,omitempty"`
	CompactionRunsCount  int                      `json:"compactionRunsCount,omitempty"`
	ContextEstimate      *session.ContextEstimate `json:"contextEstimate,omitempty"`
	PendingNativeUIDiags int                      `json:"pendingNativeUiDiags,omitempty"`
}

type diagnosticRuntimeMeta struct {
	Prefs       DiagnosticPrefsSnapshot `json:"prefs"`
	Plugins     []DiagnosticPluginInfo  `json:"plugins,omitempty"`
	CollabTasks []delivery.TaskRecord   `json:"collabTasks,omitempty"`
	BgJobs      []diagnosticBgJob       `json:"bgJobs,omitempty"`
}

type diagnosticBgJob struct {
	ID          string   `json:"id"`
	SessionID   string   `json:"sessionId"`
	ToolCallID  string   `json:"toolCallId,omitempty"`
	Kind        string   `json:"kind,omitempty"`
	Command     string   `json:"command,omitempty"`
	Description string   `json:"description,omitempty"`
	CWD         string   `json:"cwd,omitempty"`
	Status      string   `json:"status,omitempty"`
	ExitCode    *int     `json:"exitCode,omitempty"`
	ErrText     string   `json:"errText,omitempty"`
	Standing    bool     `json:"standing,omitempty"`
	StartedAt   string   `json:"startedAt,omitempty"`
	FinishedAt  string   `json:"finishedAt,omitempty"`
	Advertised  []string `json:"advertised,omitempty"`
}

type diagnosticTimelineEntry struct {
	SessionRole  string `json:"sessionRole"`
	SessionOwner string `json:"sessionOwner,omitempty"`
	SessionTitle string `json:"sessionTitle,omitempty"`
	session.TraceEvent
}

// BuildDiagnosticBundleZip 将目标会话所属整棵会话树及运行时诊断信息原子写入 dstPath 指定的 .zip 文件。
// 内部包含 manifest.json、summary.md、timeline.json、脱敏 Schema v9 子库 session.db 以及可选脱敏运行/崩溃日志。
func BuildDiagnosticBundleZip(
	ctx context.Context,
	dstPath string,
	in DiagnosticBundleInput,
) (DiagnosticBundleResult, error) {
	if in.Store == nil {
		return DiagnosticBundleResult{}, errors.New("diagnostic bundle: session store is nil")
	}
	if strings.TrimSpace(in.SessionID) == "" {
		return DiagnosticBundleResult{}, errors.New("diagnostic bundle: session ID is empty")
	}
	if strings.TrimSpace(dstPath) == "" {
		return DiagnosticBundleResult{}, errors.New("diagnostic bundle: destination path is empty")
	}

	now := in.Now
	if now.IsZero() {
		now = time.Now()
	}
	homeDir := strings.TrimSpace(in.HomeDir)
	if homeDir == "" {
		if h, err := os.UserHomeDir(); err == nil {
			homeDir = h
		}
	}

	workDir, err := os.MkdirTemp("", "plume-diag-work-*")
	if err != nil {
		return DiagnosticBundleResult{}, fmt.Errorf("diagnostic bundle: create temp work dir: %w", err)
	}
	defer func() { _ = os.RemoveAll(workDir) }()

	tmpDBPath := filepath.Join(workDir, "session.db")
	tree, err := in.Store.ExportSessionTreeSQLite(ctx, in.SessionID, tmpDBPath, session.TreeExportOptions{
		Redact:  true,
		HomeDir: homeDir,
	})
	if err != nil {
		return DiagnosticBundleResult{}, err
	}

	treeIDs := make(map[string]bool, len(tree.Sessions))
	for _, s := range tree.Sessions {
		treeIDs[s.Summary.ID] = true
	}

	var res DiagnosticBundleResult
	res.RootSessionID = tree.RootSessionID
	res.TotalSessions = len(tree.Sessions)
	res.RelatedCount = len(tree.RelatedSessions)

	sessionMetas := make([]diagnosticSessionMeta, 0, len(tree.Sessions))
	for _, s := range tree.Sessions {
		role := diagnosticSessionRole(s.Summary, tree.RootSessionID)
		switch role {
		case "subagent":
			res.SubagentCount++
		case "side-chat":
			res.SideChatCount++
		case "child":
			res.OtherChildCount++
		}
		res.RecordsCount += s.RecordsCount
		res.TraceEventsCount += s.TraceCount

		stop := s.Context.Stop
		if stop == nil {
			stop = s.Summary.Stop
		}
		sessionMetas = append(sessionMetas, diagnosticSessionMeta{
			ID:                   s.Summary.ID,
			ParentID:             s.Summary.ParentSessionID,
			Owner:                s.Summary.Owner,
			Role:                 role,
			Title:                s.Summary.Title,
			CWD:                  s.Summary.CWD,
			Model:                s.Summary.Model,
			ThinkingEffort:       s.Summary.ThinkingEffort,
			HarnessID:            s.Summary.HarnessID,
			PermissionMode:       s.Summary.PermissionMode,
			Archived:             s.Summary.Archived,
			CreatedAt:            s.Summary.CreatedAt,
			UpdatedAt:            s.Summary.UpdatedAt,
			RecordsCount:         s.RecordsCount,
			TraceCount:           s.TraceCount,
			QueueCount:           s.QueueCount,
			HasDraft:             s.HasDraft,
			SpendCount:           s.SpendCount,
			SpendTotalUSD:        s.SpendTotalUSD,
			Stop:                 stop,
			CompactionCount:      len(s.Context.Compactions),
			CompactionRunsCount:  len(s.Context.Runs),
			ContextEstimate:      s.Context.Estimate,
			PendingNativeUIDiags: in.NativeUIDiagCounts[s.Summary.ID],
		})
	}

	redactedTasks := redactCollabTasks(in.CollabTasks, tree.RootSessionID, treeIDs, homeDir)
	redactedJobs := redactBgJobs(in.BgJobs, treeIDs, homeDir)
	redactedPlugins := redactPlugins(in.Plugins, homeDir)
	res.CollabTaskCount = len(redactedTasks)
	res.BgJobCount = len(redactedJobs)

	timeline := buildMergedTimeline(tree.Sessions, tree.RootSessionID)

	var plumeLog, crashLog string
	if dir := strings.TrimSpace(in.DataDir); dir != "" {
		logsDir := filepath.Join(filepath.Clean(dir), "logs")
		plumeLog, res.HasPlumeLog = readRedactedLogTail(
			logsDir, "plume.log", "plume.log.1",
			maxPlumeLogTailBytes, maxPlumeLogRotatedBytes, homeDir,
		)
		crashLog, res.HasCrashLog = readRedactedLogTail(
			logsDir, "crash.log", "crash.log.1",
			maxCrashLogTailBytes, maxCrashLogTailBytes, homeDir,
		)
	}

	manifest := diagnosticManifest{
		BundleVersion: diagnosticBundleVersion,
		ExportedAt:    now.UTC().Format(time.RFC3339),
		App: diagnosticAppMeta{
			Version:       strings.TrimSpace(in.AppVersion),
			Channel:       strings.TrimSpace(in.UpdateChannel),
			OS:            runtime.GOOS,
			Arch:          runtime.GOARCH,
			GoVersion:     runtime.Version(),
			SchemaVersion: session.CurrentSchemaVersion,
		},
		Redaction: diagnosticRedactionMeta{
			SecretsRedacted:    true,
			HomeDirAnonymized:  homeDir != "",
			MediaBlobsIncluded: false,
			Note:               "API keys/tokens/credentials are redacted with [secret] and home paths with <HOME>; conversation text and code snippets remain for debugging.",
		},
		RequestedSessionID: tree.RequestedSessionID,
		RootSessionID:      tree.RootSessionID,
		Counts: diagnosticCountsMeta{
			TotalSessions:   res.TotalSessions,
			Subagents:       res.SubagentCount,
			SideChats:       res.SideChatCount,
			OtherChildren:   res.OtherChildCount,
			RelatedSessions: res.RelatedCount,
			Records:         res.RecordsCount,
			TraceEvents:     res.TraceEventsCount,
			TimelineEntries: len(timeline),
			CollabTasks:     res.CollabTaskCount,
			BgJobs:          res.BgJobCount,
			MediaAssets:     tree.MediaAssetsCount,
			MediaLineage:    tree.MediaLineageCount,
			HasPlumeLog:     res.HasPlumeLog,
			HasCrashLog:     res.HasCrashLog,
		},
		Sessions:        sessionMetas,
		RelatedSessions: tree.RelatedSessions,
		Runtime: diagnosticRuntimeMeta{
			Prefs:       in.Prefs,
			Plugins:     redactedPlugins,
			CollabTasks: redactedTasks,
			BgJobs:      redactedJobs,
		},
	}

	manifestBytes, err := marshalPrettyJSON(manifest)
	if err != nil {
		return DiagnosticBundleResult{}, fmt.Errorf("diagnostic bundle: encode manifest: %w", err)
	}
	timelineBytes, err := marshalPrettyJSON(timeline)
	if err != nil {
		return DiagnosticBundleResult{}, fmt.Errorf("diagnostic bundle: encode timeline: %w", err)
	}
	summaryMD := formatDiagnosticSummaryMarkdown(manifest, timeline, plumeLog, crashLog)

	if err := writeDiagnosticZipAtomic(dstPath, now, []zipMemEntry{
		{name: "manifest.json", data: manifestBytes},
		{name: "summary.md", data: []byte(summaryMD)},
		{name: "timeline.json", data: timelineBytes},
	}, tmpDBPath, plumeLog, crashLog); err != nil {
		return DiagnosticBundleResult{}, err
	}
	return res, nil
}

type zipMemEntry struct {
	name string
	data []byte
}

func writeDiagnosticZipAtomic(
	dstPath string,
	modTime time.Time,
	memEntries []zipMemEntry,
	dbFilePath string,
	plumeLog string,
	crashLog string,
) (retErr error) {
	if err := os.MkdirAll(filepath.Dir(dstPath), 0o700); err != nil {
		return err
	}
	var suffix [6]byte
	if _, err := rand.Read(suffix[:]); err != nil {
		return err
	}
	tmpZip := fmt.Sprintf("%s.diag-%s.tmp", dstPath, hex.EncodeToString(suffix[:]))
	f, err := os.OpenFile(tmpZip, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
	if err != nil {
		return fmt.Errorf("diagnostic bundle: create temp archive: %w", err)
	}
	closed := false
	renamed := false
	defer func() {
		if renamed {
			return
		}
		if !closed {
			_ = f.Close()
		}
		_ = os.Remove(tmpZip)
	}()

	zw := zip.NewWriter(f)
	for _, entry := range memEntries {
		if err := writeZipBytes(zw, entry.name, entry.data, modTime); err != nil {
			_ = zw.Close()
			return err
		}
	}
	if err := writeZipFileStream(zw, "session.db", dbFilePath, modTime); err != nil {
		_ = zw.Close()
		return err
	}
	if plumeLog != "" {
		if err := writeZipBytes(zw, "logs/plume.log", []byte(plumeLog), modTime); err != nil {
			_ = zw.Close()
			return err
		}
	}
	if crashLog != "" {
		if err := writeZipBytes(zw, "logs/crash.log", []byte(crashLog), modTime); err != nil {
			_ = zw.Close()
			return err
		}
	}
	if err := zw.Close(); err != nil {
		return fmt.Errorf("diagnostic bundle: finalize zip: %w", err)
	}
	if err := f.Sync(); err != nil {
		return fmt.Errorf("diagnostic bundle: sync zip: %w", err)
	}
	closed = true
	if err := f.Close(); err != nil {
		return fmt.Errorf("diagnostic bundle: close zip: %w", err)
	}
	if err := os.Chmod(tmpZip, 0o600); err != nil {
		return fmt.Errorf("diagnostic bundle: chmod zip: %w", err)
	}
	if err := atomicfile.RenameWithRetry(tmpZip, dstPath); err != nil {
		return fmt.Errorf("diagnostic bundle: replace target: %w", err)
	}
	renamed = true
	return nil
}

func writeZipBytes(zw *zip.Writer, name string, data []byte, modTime time.Time) error {
	hdr := &zip.FileHeader{
		Name:     name,
		Method:   zip.Deflate,
		Modified: modTime,
	}
	hdr.SetMode(0o600)
	w, err := zw.CreateHeader(hdr)
	if err != nil {
		return fmt.Errorf("diagnostic bundle: create %s: %w", name, err)
	}
	if _, err := w.Write(data); err != nil {
		return fmt.Errorf("diagnostic bundle: write %s: %w", name, err)
	}
	return nil
}

func writeZipFileStream(zw *zip.Writer, zipName, srcPath string, modTime time.Time) error {
	src, err := os.Open(srcPath)
	if err != nil {
		return fmt.Errorf("diagnostic bundle: open %s: %w", zipName, err)
	}
	defer func() { _ = src.Close() }()
	hdr := &zip.FileHeader{
		Name:     zipName,
		Method:   zip.Deflate,
		Modified: modTime,
	}
	hdr.SetMode(0o600)
	w, err := zw.CreateHeader(hdr)
	if err != nil {
		return fmt.Errorf("diagnostic bundle: create %s: %w", zipName, err)
	}
	if _, err := io.Copy(w, src); err != nil {
		return fmt.Errorf("diagnostic bundle: stream %s: %w", zipName, err)
	}
	return nil
}

func marshalPrettyJSON(v any) ([]byte, error) {
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	enc.SetIndent("", "  ")
	if err := enc.Encode(v); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}
