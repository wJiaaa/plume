// launch.go 实现顶层派生会话创建、fork 历史复制、Git worktree 隔离与初始化脚本屏障及建议卡启动入口。
package spawnsession

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"plume/internal/core/agent/delivery"
	"plume/internal/core/llm"
	"plume/internal/core/session"
	"plume/internal/core/workspace/gitutil"
	wt "plume/internal/core/workspace/gitutil/worktree"
)

// LaunchParams 描述创建并启动一个顶层派生会话的完整参数。
type LaunchParams struct {
	OriginSessionID string
	ToolCallID      string
	ProposalID      string
	Title           string
	Prompt          string
	Context         ContextMode
	Name            string
	UseWorktree     bool
	Model           string
	ThinkingEffort  string
	ReportBack      bool
}

// LaunchResult 返回已创建的顶层派生会话摘要与可选的隔离 worktree 元信息。
type LaunchResult struct {
	Session        session.Summary
	WorktreePath   string
	WorktreeBranch string
}

// LaunchNewSession 校验来源顶层会话、短名规范与可选 Git worktree 隔离，创建新顶层会话（支持 fresh/fork）并启动首轮。
func (s *Service) LaunchNewSession(ctx context.Context, params LaunchParams) (LaunchResult, error) {
	if s == nil || s.host == nil || s.host.Store() == nil {
		return LaunchResult{}, ErrHostUnavailable
	}
	store := s.host.Store()
	origin, err := store.Get(ctx, strings.TrimSpace(params.OriginSessionID))
	if err != nil {
		return LaunchResult{}, err
	}
	if origin.IsChild() || origin.IsSubsession() {
		return LaunchResult{}, ErrTopLevelOnly
	}
	if origin.Archived {
		return LaunchResult{}, session.ErrArchivedSender
	}
	name := strings.TrimSpace(params.Name)
	if name != "" && !session.IsValidSpawnName(name) {
		return LaunchResult{}, fmt.Errorf("%w: %q", session.ErrBadSpawnName, name)
	}
	title := strings.TrimSpace(params.Title)
	if title == "" {
		return LaunchResult{}, errors.New("spawnsession: title is required")
	}
	if name == "" {
		name = DeriveSpawnName("", title)
	}

	targetCWD := origin.CWD
	var wtPath, wtBranch string
	wtHost, hasWTHost := s.host.(WorktreeLifecycleHost)
	if params.UseWorktree && !hasWTHost {
		_, subDir, _ := wt.ComputeRepoAndSubDir(ctx, origin.CWD)
		wtTarget, wErr := s.nextWorktreeDir(origin, name)
		if wErr != nil {
			return LaunchResult{}, wErr
		}
		wtInfo, wErr := gitutil.AddWorktree(ctx, origin.CWD, "", wtTarget)
		if wErr != nil {
			return LaunchResult{}, wErr
		}
		wtPath, wtBranch = wtInfo.Path, wtInfo.Branch
		targetCWD = wt.MapSubDir(wtInfo.Path, subDir)
	}
	createdID := ""
	cleanupWorktree := func() {
		bg := context.WithoutCancel(ctx)
		if hasWTHost && createdID != "" && wtPath != "" {
			_ = wtHost.RemoveSessionWorktree(bg, createdID)
			return
		}
		if wtPath != "" && origin.CWD != "" {
			_ = gitutil.RemoveWorktree(bg, origin.CWD, wtPath, true)
			if wtBranch != "" {
				_ = gitutil.DeleteWorktreeBranch(bg, origin.CWD, wtBranch)
			}
		}
	}

	// 对齐 Electron index.ts:158-159：仅在卡片显式选了模型或思考档位时写入，否则留空走全局/项目默认，不继承父会话覆盖。
	model := strings.TrimSpace(params.Model)
	effort := strings.TrimSpace(params.ThinkingEffort)
	forkedFrom := ""
	if params.Context == ContextFork {
		forkedFrom = origin.ID
	}
	toolCallID := strings.TrimSpace(params.ToolCallID)
	created, err := store.CreateWithOptions(ctx, session.CreateOptions{
		ProjectID: origin.ProjectID,
		CWD:       targetCWD,
		SpawnedFrom: &session.SpawnedFromInfo{
			SessionID:  origin.ID,
			ToolCallID: toolCallID,
			Name:       name,
			ReportBack: params.ReportBack,
		},
		ForkedFrom:                 forkedFrom,
		Title:                      title,
		TitleEdited:                true,
		Model:                      model,
		ThinkingEffort:             effort,
		AllowReportWithoutToolCall: toolCallID == "",
	})
	if err != nil {
		cleanupWorktree()
		return LaunchResult{}, err
	}
	createdID = created.ID
	if params.UseWorktree && hasWTHost {
		mappedCWD, rootDir, branchName, wErr := wtHost.CreateSessionWorktree(ctx, created.ID, origin.ProjectID, origin.CWD)
		if wErr != nil {
			_ = store.Delete(context.WithoutCancel(ctx), created.ID)
			return LaunchResult{}, wErr
		}
		wtPath, wtBranch = rootDir, branchName
		if mappedCWD != "" {
			targetCWD = mappedCWD
			if origin.ProjectID != "" {
				if moved, mErr := store.MoveToProject(ctx, created.ID, origin.ProjectID, mappedCWD); mErr == nil {
					created = moved
				}
			}
			created.CWD = mappedCWD
		}
	}

	if params.Context == ContextFork {
		if err := copyForkRecords(ctx, store, origin.ID, created.ID, toolCallID); err != nil {
			_ = store.Delete(context.WithoutCancel(ctx), created.ID)
			cleanupWorktree()
			return LaunchResult{}, err
		}
	}
	if params.UseWorktree {
		if err := s.host.RunWorktreeInit(ctx, created.ID, origin.ProjectID, origin.CWD, wtPath); err != nil {
			_ = store.Delete(context.WithoutCancel(ctx), created.ID)
			cleanupWorktree()
			return LaunchResult{}, err
		}
	}

	if tc := s.host.TurnCauses(); tc != nil {
		tc.SetCause(created.ID, delivery.TurnCause{By: delivery.CauseLaunch, SourceID: origin.ID, PluginID: PluginID})
	}
	if sr := s.host.SpawnedReports(); sr != nil && params.ReportBack {
		sr.RegisterSibling(origin.ID, created.ID, spawnedSessionLabel(created))
	}
	if promptText := strings.TrimSpace(params.Prompt); promptText != "" {
		if err := s.host.StartSessionTurn(ctx, created, promptText, model, effort); err != nil {
			if sr := s.host.SpawnedReports(); sr != nil {
				sr.ForgetSession(created.ID)
			}
			_ = store.Delete(context.WithoutCancel(ctx), created.ID)
			cleanupWorktree()
			return LaunchResult{}, err
		}
	}

	s.recordStartedProposal(toolCallID, params.ProposalID, created.ID)
	s.host.OnStateChanged()
	return LaunchResult{Session: created, WorktreePath: wtPath, WorktreeBranch: wtBranch}, nil
}

// StartProposal 响应用户点击建议卡「开始」按钮，强校验必须处于 ProposalPending（严禁开启 inherited 等不可启动态）。
func (s *Service) StartProposal(ctx context.Context, originSessionID string, prop Proposal, model, effort string, useWorktree bool) (LaunchResult, error) {
	if !prop.CanStart() {
		return LaunchResult{}, fmt.Errorf("%w: status=%s", ErrProposalNotStartable, prop.Status)
	}
	var promptText string
	if prop.Context == ContextFork {
		promptText = firstNonEmpty(prop.Prompt, prop.Summary, prop.Title)
	} else if strings.TrimSpace(prop.Background) != "" && strings.TrimSpace(prop.Prompt) != "" {
		promptText = FreshMessage(prop.Background, prop.Prompt)
	} else {
		promptText = firstNonEmpty(prop.Prompt, prop.Background, prop.Summary, prop.Title)
	}
	return s.LaunchNewSession(ctx, LaunchParams{
		OriginSessionID: originSessionID,
		ToolCallID:      prop.ToolCallID,
		ProposalID:      prop.ID,
		Title:           prop.Title,
		Prompt:          promptText,
		Context:         prop.Context,
		Name:            prop.Name,
		UseWorktree:     useWorktree,
		Model:           model,
		ThinkingEffort:  effort,
		ReportBack:      true,
	})
}

// StartedSessionForProposal 返回内存中记录的建议卡已开启新会话 ID。
func (s *Service) StartedSessionForProposal(idOrCallID string) string {
	if s == nil || strings.TrimSpace(idOrCallID) == "" {
		return ""
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.startedByProposal[strings.TrimSpace(idOrCallID)]
}

func (s *Service) recordStartedProposal(toolCallID, proposalID, spawnedID string) {
	s.mu.Lock()
	if toolCallID != "" {
		s.startedByProposal[toolCallID] = spawnedID
	}
	if proposalID != "" {
		s.startedByProposal[proposalID] = spawnedID
	}
	s.mu.Unlock()
}

func (s *Service) nextWorktreeDir(origin session.Summary, name string) (string, error) {
	base := ""
	if s.host != nil {
		base = strings.TrimSpace(s.host.WorktreeRootDir(origin))
	}
	if base == "" {
		base = filepath.Join(os.TempDir(), "plume-worktrees")
	}
	prefix := "wt"
	if name != "" {
		prefix = name
	}
	return filepath.Join(base, prefix+"-"+newShortID("")), nil
}

func copyForkRecords(ctx context.Context, store *session.Store, originID, dstID, excludeToolCallID string) error {
	recs, err := store.Records(ctx, originID)
	if err != nil {
		return err
	}
	limit := len(recs)
	if excludeToolCallID != "" {
		for i, r := range recs {
			if messageHasToolUseID(r.Message, excludeToolCallID) {
				limit = i
				break
			}
		}
	}
	for limit > 0 && hasUnmatchedToolUse(recs[:limit]) {
		limit--
	}
	for _, rec := range recs[:limit] {
		cp := rec
		cp.Seq = 0
		if _, err := store.AppendRecord(ctx, dstID, cp); err != nil {
			return err
		}
	}
	return nil
}

func messageHasToolUseID(m llm.Message, callID string) bool {
	for _, p := range m.Content {
		if p.Type == "tool_use" && p.ID == callID {
			return true
		}
	}
	return false
}

func hasUnmatchedToolUse(recs []session.Record) bool {
	if len(recs) == 0 {
		return false
	}
	last := recs[len(recs)-1].Message
	if last.Role != llm.RoleAssistant {
		return false
	}
	for _, p := range last.Content {
		if p.Type == "tool_use" {
			return true
		}
	}
	return false
}

func sessionHasToolCall(ctx context.Context, store *session.Store, sessionID, toolCallID string) bool {
	recs, err := store.Records(ctx, sessionID)
	if err != nil {
		return false
	}
	for _, r := range recs {
		if messageHasToolUseID(r.Message, toolCallID) {
			return true
		}
	}
	return false
}

func extractLastAssistantReply(recs []session.Record) string {
	for i := len(recs) - 1; i >= 0; i-- {
		if recs[i].Message.Role == llm.RoleAssistant {
			if text := strings.TrimSpace(recs[i].Message.Text()); text != "" {
				return text
			}
		}
	}
	return ""
}

func countAssistantMessages(recs []session.Record) int {
	n := 0
	for _, r := range recs {
		if r.Message.Role == llm.RoleAssistant && strings.TrimSpace(r.Message.Text()) != "" {
			n++
		}
	}
	return n
}

func normalizeStopReason(outcome string) string {
	switch strings.ToLower(strings.TrimSpace(outcome)) {
	case "", "completed", "done":
		return "done"
	case "cancelled", "canceled", "aborted", "interrupted", "stopped":
		return "cancelled"
	default:
		return strings.ToLower(strings.TrimSpace(outcome))
	}
}

func spawnedSessionLabel(sum session.Summary) string {
	if sum.SpawnedFromMeta != nil && strings.TrimSpace(sum.SpawnedFromMeta.Name) != "" {
		return strings.TrimSpace(sum.SpawnedFromMeta.Name)
	}
	return firstNonEmpty(sum.Title, sum.ID)
}

func newShortID(prefix string) string {
	var b [4]byte
	_, _ = rand.Read(b[:])
	hexID := hex.EncodeToString(b[:])
	if prefix == "" {
		return hexID
	}
	return prefix + "-" + hexID
}
