// ui_page_actions.go 处理定时任务声明式独立页（SlotPage）的全部用户动作事件、
// 卡片内联校验草稿、删除确认 SubDialog 编排、打开执行会话与 2.5s 焦点高亮自动淡出。
package scheduled

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"slices"
	"strings"
	"time"

	"github.com/wJiaaa/plume/pkg/pluginapi"
	"github.com/wJiaaa/plume/pkg/pluginsdk"
	"github.com/wJiaaa/plume/pkg/uischema"
)

func parseMountShown(raw json.RawMessage) bool {
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) == 0 || bytes.Equal(trimmed, []byte("null")) {
		return false
	}
	var payload struct {
		Shown bool `json:"shown"`
	}
	if err := json.Unmarshal(trimmed, &payload); err != nil {
		return false
	}
	return payload.Shown
}

func (s *scheduledService) handlePageUIAction(
	ctx context.Context,
	host *pluginsdk.Host,
	actionID string,
	ev uischema.ActionEvent,
) error {
	if host == nil {
		return pluginapi.NewError(pluginapi.CodeProcessExited, "host transport is not initialized")
	}
	switch actionID {
	case pageActionNew:
		return s.handlePageNewTask(ctx, host)
	case pageActionDismissErr:
		s.mu.Lock()
		s.pageError = ""
		s.mu.Unlock()
		return s.syncNativeUIAndBadge(ctx, host, false)
	case pageActionCancelDelete:
		s.mu.Lock()
		s.pendingDeleteID = ""
		s.mu.Unlock()
		return s.syncNativeUIAndBadge(ctx, host, false)
	case pageActionConfirmDelete:
		return s.handlePageConfirmDelete(ctx, host)
	}

	switch {
	case strings.HasPrefix(actionID, ctrlPrefixName):
		return s.handlePageEditText(ctx, host, strings.TrimPrefix(actionID, ctrlPrefixName), actionID, ev, true)
	case strings.HasPrefix(actionID, ctrlPrefixPrompt):
		return s.handlePageEditText(ctx, host, strings.TrimPrefix(actionID, ctrlPrefixPrompt), actionID, ev, false)
	case strings.HasPrefix(actionID, ctrlPrefixKind):
		return s.handlePageChangeKind(ctx, host, strings.TrimPrefix(actionID, ctrlPrefixKind), actionID, ev)
	case strings.HasPrefix(actionID, ctrlPrefixHour):
		return s.handlePageChangeTimePart(ctx, host, strings.TrimPrefix(actionID, ctrlPrefixHour), actionID, ev, false)
	case strings.HasPrefix(actionID, ctrlPrefixMin):
		return s.handlePageChangeTimePart(ctx, host, strings.TrimPrefix(actionID, ctrlPrefixMin), actionID, ev, true)
	case strings.HasPrefix(actionID, ctrlPrefixInterval):
		return s.handlePageChangeInterval(ctx, host, strings.TrimPrefix(actionID, ctrlPrefixInterval), actionID, ev)
	case strings.HasPrefix(actionID, ctrlPrefixEnabled):
		return s.handlePageToggleEnabled(ctx, host, strings.TrimPrefix(actionID, ctrlPrefixEnabled), actionID, ev)
	case strings.HasPrefix(actionID, ctrlPrefixRun):
		return s.handlePageRunNow(ctx, host, strings.TrimPrefix(actionID, ctrlPrefixRun))
	case strings.HasPrefix(actionID, ctrlPrefixDelete):
		return s.handlePageRequestDelete(ctx, host, strings.TrimPrefix(actionID, ctrlPrefixDelete))
	case strings.HasPrefix(actionID, ctrlPrefixOpen):
		return s.handlePageOpenSession(ctx, host, strings.TrimPrefix(actionID, ctrlPrefixOpen), ev.GestureToken)
	default:
		return nil
	}
}

func (s *scheduledService) findTaskByToken(tok string) (pluginapi.ScheduledTask, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, item := range s.tasks {
		if taskIDToken(item.ID) == tok {
			return item, true
		}
	}
	return pluginapi.ScheduledTask{}, false
}

func (s *scheduledService) setPageErrorAndSync(ctx context.Context, host *pluginsdk.Host, msg string) error {
	s.mu.Lock()
	s.pageError = strings.TrimSpace(msg)
	s.mu.Unlock()
	return s.syncNativeUIAndBadge(ctx, host, false)
}

func (s *scheduledService) clearCardInlineState(taskID string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	delete(s.cardErrors, taskID)
	delete(s.cardNameDrafts, taskID)
	delete(s.cardPromptDrafts, taskID)
}

func (s *scheduledService) handlePageNewTask(ctx context.Context, host *pluginsdk.Host) error {
	cp := pageTextsForLocale(s.currentLocale(host))
	res, err := host.Wakeups().SaveTask(ctx, pluginapi.ScheduledTaskSaveRequest{
		Task: pluginapi.ScheduledTask{
			Name:      cp.newTaskName,
			Prompt:    cp.samplePrompt,
			Enabled:   true,
			Kind:      pluginapi.ScheduledTaskKindDaily,
			DailyTime: defaultDailyTime,
		},
	})
	if err != nil {
		return s.setPageErrorAndSync(ctx, host, err.Error())
	}
	s.mu.Lock()
	s.pageError = ""
	if res.Task.ID != "" {
		s.focusTaskID = res.Task.ID
	}
	s.mu.Unlock()
	if _, _, _, err := s.refreshAndSync(ctx, host, false); err != nil {
		return err
	}
	s.notifyMountedPagesChanged(ctx, host, "")
	if res.Task.ID != "" {
		s.scheduleFocusClear(host, res.Task.ID)
	}
	return nil
}

func (s *scheduledService) handlePageEditText(
	ctx context.Context,
	host *pluginsdk.Host,
	tok, actionID string,
	ev uischema.ActionEvent,
	isName bool,
) error {
	task, ok := s.findTaskByToken(tok)
	if !ok {
		return nil
	}
	rawVal, exists := ev.Values[actionID]
	if !exists {
		return nil
	}
	var val string
	if err := json.Unmarshal(rawVal, &val); err != nil {
		return nil
	}
	cp := pageTextsForLocale(s.currentLocale(host))
	trimmed := strings.TrimSpace(val)
	if trimmed == "" {
		errMsg := cp.errPromptRequired
		if isName {
			errMsg = cp.errNameRequired
		}
		s.mu.Lock()
		s.cardErrors[task.ID] = errMsg
		if isName {
			s.cardNameDrafts[task.ID] = val
		} else {
			s.cardPromptDrafts[task.ID] = val
		}
		s.mu.Unlock()
		return s.syncNativeUIAndBadge(ctx, host, false)
	}

	next := task
	if isName {
		if trimmed == strings.TrimSpace(task.Name) {
			s.clearCardInlineState(task.ID)
			return s.syncNativeUIAndBadge(ctx, host, false)
		}
		next.Name = trimmed
	} else {
		if trimmed == strings.TrimSpace(task.Prompt) {
			s.clearCardInlineState(task.ID)
			return s.syncNativeUIAndBadge(ctx, host, false)
		}
		next.Prompt = trimmed
	}
	if _, err := host.Wakeups().SaveTask(ctx, pluginapi.ScheduledTaskSaveRequest{Task: next}); err != nil {
		s.mu.Lock()
		s.cardErrors[task.ID] = err.Error()
		s.mu.Unlock()
		return s.syncNativeUIAndBadge(ctx, host, false)
	}
	s.clearCardInlineState(task.ID)
	if _, _, _, err := s.refreshAndSync(ctx, host, false); err != nil {
		return err
	}
	s.notifyMountedPagesChanged(ctx, host, "")
	return nil
}

func (s *scheduledService) handlePageChangeKind(
	ctx context.Context,
	host *pluginsdk.Host,
	tok, actionID string,
	ev uischema.ActionEvent,
) error {
	task, ok := s.findTaskByToken(tok)
	if !ok {
		return nil
	}
	var kind string
	if raw, exists := ev.Values[actionID]; !exists || json.Unmarshal(raw, &kind) != nil {
		return nil
	}
	next := task
	if kind == pluginapi.ScheduledTaskKindInterval {
		next.Kind = pluginapi.ScheduledTaskKindInterval
		next.DailyTime = ""
		next.IntervalMinutes = defaultIntervalMinutes
	} else {
		next.Kind = pluginapi.ScheduledTaskKindDaily
		next.DailyTime = defaultDailyTime
		next.IntervalMinutes = 0
	}
	return s.saveCardScheduleUpdate(ctx, host, task.ID, next)
}

func (s *scheduledService) handlePageChangeTimePart(
	ctx context.Context,
	host *pluginsdk.Host,
	tok, actionID string,
	ev uischema.ActionEvent,
	isMinute bool,
) error {
	task, ok := s.findTaskByToken(tok)
	if !ok {
		return nil
	}
	var optID string
	if raw, exists := ev.Values[actionID]; !exists || json.Unmarshal(raw, &optID) != nil {
		return nil
	}
	curH, curM := splitDailyTime(task.DailyTime)
	part := strings.TrimPrefix(strings.TrimPrefix(optID, "h"), "m")
	nextTime := part + ":" + curM
	if isMinute {
		nextTime = curH + ":" + part
	}
	_, _, norm, valid := parseDailyTime(nextTime)
	if !valid {
		cp := pageTextsForLocale(s.currentLocale(host))
		s.mu.Lock()
		s.cardErrors[task.ID] = cp.errDailyTime
		s.mu.Unlock()
		return s.syncNativeUIAndBadge(ctx, host, false)
	}
	next := task
	next.Kind = pluginapi.ScheduledTaskKindDaily
	next.DailyTime = norm
	next.IntervalMinutes = 0
	return s.saveCardScheduleUpdate(ctx, host, task.ID, next)
}

func (s *scheduledService) handlePageChangeInterval(
	ctx context.Context,
	host *pluginsdk.Host,
	tok, actionID string,
	ev uischema.ActionEvent,
) error {
	task, ok := s.findTaskByToken(tok)
	if !ok {
		return nil
	}
	var num float64
	if raw, exists := ev.Values[actionID]; !exists || json.Unmarshal(raw, &num) != nil || math.IsNaN(num) || math.IsInf(num, 0) {
		return nil
	}
	mins := clampIntervalMinutes(int(math.Round(num)))
	next := task
	next.Kind = pluginapi.ScheduledTaskKindInterval
	next.DailyTime = ""
	next.IntervalMinutes = mins
	return s.saveCardScheduleUpdate(ctx, host, task.ID, next)
}

func (s *scheduledService) saveCardScheduleUpdate(
	ctx context.Context,
	host *pluginsdk.Host,
	taskID string,
	next pluginapi.ScheduledTask,
) error {
	if _, err := host.Wakeups().SaveTask(ctx, pluginapi.ScheduledTaskSaveRequest{Task: next}); err != nil {
		s.mu.Lock()
		s.cardErrors[taskID] = err.Error()
		s.mu.Unlock()
		return s.syncNativeUIAndBadge(ctx, host, false)
	}
	s.clearCardInlineState(taskID)
	if _, _, _, err := s.refreshAndSync(ctx, host, false); err != nil {
		return err
	}
	s.notifyMountedPagesChanged(ctx, host, "")
	return nil
}

func (s *scheduledService) handlePageToggleEnabled(
	ctx context.Context,
	host *pluginsdk.Host,
	tok, actionID string,
	ev uischema.ActionEvent,
) error {
	task, ok := s.findTaskByToken(tok)
	if !ok {
		return nil
	}
	var enabled bool
	if raw, exists := ev.Values[actionID]; !exists || json.Unmarshal(raw, &enabled) != nil {
		return nil
	}
	if _, err := host.Wakeups().SaveTask(ctx, pluginapi.ScheduledTaskSaveRequest{
		Task:          pluginapi.ScheduledTask{ID: task.ID},
		ToggleEnabled: &enabled,
	}); err != nil {
		return s.setPageErrorAndSync(ctx, host, err.Error())
	}
	if _, _, _, err := s.refreshAndSync(ctx, host, false); err != nil {
		return err
	}
	s.notifyMountedPagesChanged(ctx, host, "")
	return nil
}

func (s *scheduledService) handlePageRunNow(ctx context.Context, host *pluginsdk.Host, tok string) error {
	task, ok := s.findTaskByToken(tok)
	if !ok {
		return nil
	}
	cp := pageTextsForLocale(s.currentLocale(host))
	if _, err := host.Wakeups().RunNow(ctx, pluginapi.ScheduledTaskRunNowRequest{TaskID: task.ID}); err != nil {
		msg := strings.TrimSpace(err.Error())
		var pErr *pluginapi.Error
		if errors.As(err, &pErr) {
			if pErr.Code == pluginapi.CodeBusy {
				msg = cp.toastAlreadyRunning
			} else if strings.TrimSpace(pErr.Message) != "" {
				msg = cp.toastRunFailed + strings.TrimSpace(pErr.Message)
			}
		} else {
			lower := strings.ToLower(msg)
			if strings.Contains(lower, "previous run is still active") || strings.Contains(lower, "already running") {
				msg = cp.toastAlreadyRunning
			} else {
				msg = cp.toastRunFailed + msg
			}
		}
		// 立即运行冲突/失败通过宿主通知提示用户，同时保持页面数据与按钮状态同步。
		_ = host.HostAction(ctx, uischema.HostAction{
			Kind: uischema.HostActionNotify,
			Payload: map[string]any{
				"type":  "warning",
				"title": msg,
			},
		})
		return s.syncNativeUIAndBadge(ctx, host, false)
	}
	if _, _, _, err := s.refreshAndSync(ctx, host, false); err != nil {
		return err
	}
	s.notifyMountedPagesChanged(ctx, host, "")
	return nil
}

func (s *scheduledService) handlePageRequestDelete(ctx context.Context, host *pluginsdk.Host, tok string) error {
	task, ok := s.findTaskByToken(tok)
	if !ok {
		return nil
	}
	s.mu.Lock()
	s.deleteDialogSeq++
	s.pendingDeleteID = task.ID
	s.mu.Unlock()
	return s.syncNativeUIAndBadge(ctx, host, false)
}

func (s *scheduledService) handlePageConfirmDelete(ctx context.Context, host *pluginsdk.Host) error {
	s.mu.Lock()
	taskID := s.pendingDeleteID
	s.pendingDeleteID = ""
	s.mu.Unlock()
	if taskID == "" {
		return s.syncNativeUIAndBadge(ctx, host, false)
	}
	if _, err := host.Wakeups().RemoveTask(ctx, pluginapi.ScheduledTaskRemoveRequest{TaskID: taskID}); err != nil {
		return s.setPageErrorAndSync(ctx, host, err.Error())
	}
	s.clearCardInlineState(taskID)
	s.mu.Lock()
	if s.focusTaskID == taskID {
		s.focusTaskID = ""
	}
	s.mu.Unlock()
	if _, _, _, err := s.refreshAndSync(ctx, host, false); err != nil {
		return err
	}
	s.notifyMountedPagesChanged(ctx, host, "")
	return nil
}

func (s *scheduledService) handlePageOpenSession(ctx context.Context, host *pluginsdk.Host, tok, gestureToken string) error {
	task, ok := s.findTaskByToken(tok)
	if !ok {
		return nil
	}
	sid := strings.TrimSpace(task.LastSessionID)
	if sid == "" {
		return nil
	}
	token := strings.TrimSpace(gestureToken)
	if token == "" {
		return pluginapi.NewError(pluginapi.CodeInvalidArgument, "open session requires non-empty gestureToken")
	}
	if err := host.HostAction(ctx, uischema.HostAction{
		Kind:         uischema.HostActionOpenSession,
		Target:       sid,
		GestureToken: token,
	}); err != nil {
		cp := pageTextsForLocale(s.currentLocale(host))
		msg := cp.errSessionMissing
		if !strings.Contains(strings.ToLower(err.Error()), "not found") {
			msg = fmt.Sprintf("%s", err.Error())
		}
		return s.setPageErrorAndSync(ctx, host, msg)
	}

	targetTaskIDs := s.unseenTaskIDsForSession(sid)
	if task.UnseenFailure && !slices.Contains(targetTaskIDs, task.ID) {
		targetTaskIDs = append(targetTaskIDs, task.ID)
	}
	if len(targetTaskIDs) > 0 {
		updated := make([]pluginapi.ScheduledTask, 0, len(targetTaskIDs))
		for _, tid := range targetTaskIDs {
			res, saveErr := host.Wakeups().SaveTask(ctx, pluginapi.ScheduledTaskSaveRequest{
				Task:     pluginapi.ScheduledTask{ID: tid},
				MarkSeen: true,
			})
			if saveErr == nil && res.Task.ID != "" {
				updated = append(updated, res.Task)
			}
		}
		if len(updated) > 0 {
			s.applyMarkedSeenTasksLocally(updated)
			_ = s.syncNativeUIAndBadge(ctx, host, false)
			s.notifyMountedPagesChanged(ctx, host, "")
		}
	}
	return nil
}

func (s *scheduledService) scheduleFocusClear(host *pluginsdk.Host, taskID string) {
	if host == nil || strings.TrimSpace(taskID) == "" {
		return
	}
	s.mu.Lock()
	if s.focusTimer != nil {
		s.focusTimer.Stop()
	}
	s.focusTimer = time.AfterFunc(focusHighlightDuration, func() {
		s.mu.Lock()
		changed := s.focusTaskID == taskID
		if changed {
			s.focusTaskID = ""
		}
		s.mu.Unlock()
		if !changed {
			return
		}
		ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
		defer cancel()
		_ = s.syncNativeUIAndBadge(ctx, host, false)
	})
	s.mu.Unlock()
}

func cloneStringMap(in map[string]string) map[string]string {
	if len(in) == 0 {
		return nil
	}
	out := make(map[string]string, len(in))
	for k, v := range in {
		out[k] = v
	}
	return out
}

func (s *scheduledService) snapshotPageSessionInputs() (bool, []pluginapi.ScheduledTask, map[string]pluginapi.ScheduledTaskSessionStatus) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if len(s.mountedPages) == 0 {
		return false, nil, nil
	}
	tasks := append([]pluginapi.ScheduledTask(nil), s.tasks...)
	var hostStatuses map[string]pluginapi.ScheduledTaskSessionStatus
	if len(s.hostSessionStatuses) > 0 {
		hostStatuses = make(map[string]pluginapi.ScheduledTaskSessionStatus, len(s.hostSessionStatuses))
		for k, v := range s.hostSessionStatuses {
			hostStatuses[k] = v
		}
	}
	return true, tasks, hostStatuses
}

func (s *scheduledService) publishPageDocLocked(ctx context.Context, host *pluginsdk.Host, target mountedPageSurface, doc uischema.Document) error {
	if host == nil || target.surfaceID == "" {
		return nil
	}
	if err := doc.Validate(); err != nil {
		return err
	}
	rawDoc, err := json.Marshal(doc)
	if err != nil {
		return err
	}
	if maxBytes := uischema.MaxDocumentBytesForSlot(doc.Slot); len(rawDoc) > maxBytes {
		return pluginapi.NewError(pluginapi.CodeInvalidArgument, fmt.Sprintf("ui document exceeds %d byte limit", maxBytes))
	}
	revKey := "page:" + target.surfaceID
	s.mu.Lock()
	if prev, ok := s.lastPageDocJSON[target.surfaceID]; ok && bytes.Equal(prev, rawDoc) {
		s.mu.Unlock()
		return nil
	}
	s.revs[revKey]++
	rev := s.revs[revKey]
	s.lastPageDocJSON[target.surfaceID] = append([]byte(nil), rawDoc...)
	s.mu.Unlock()

	return host.PublishUI(ctx, pluginapi.UIPublishBody{
		SurfaceID: target.surfaceID,
		SlotID:    firstNonEmpty(target.slotID, RailPageID),
		MountSeq:  target.mountSeq,
		Revision:  rev,
		Document:  rawDoc,
	})
}
