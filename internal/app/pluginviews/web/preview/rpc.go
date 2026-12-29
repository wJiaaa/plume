// rpc.go 实现交互网页预览视图的 web_surface.{state,sync_mount,action} 异步 RPC 调度、
// MountSeq 代际围栏、错误回滚以及 web_surface.{updated,captured} 订阅事件处理。
package preview

import (
	"bytes"
	"encoding/json"
	"slices"
	"strings"

	"github.com/wJiaaa/plume/pkg/pluginapi"
)

const (
	previewPanelSlotID  = "preview-panel"
	hostActionOpenPanel = "openPanel"
)

func (sc *surfaceController) callRPC(method string, req any, onDone func(json.RawMessage, error)) {
	if sc.disposed || sc.view.Call == nil {
		return
	}
	raw, err := json.Marshal(req)
	if err != nil {
		if onDone != nil {
			onDone(nil, err)
		}
		return
	}
	seq := sc.mountSeq
	sc.view.Call(method, raw, func(res json.RawMessage, callErr error) {
		// 因为挂载切换或卸载后迟到回调必须静默丢弃，所以在此核验 disposed 与 mountSeq。
		if sc.disposed || sc.mountSeq != seq {
			return
		}
		if onDone != nil {
			onDone(res, callErr)
		}
	})
}

func (sc *surfaceController) postSyncMount(vis, foc bool) {
	req := pluginapi.WebSurfaceSyncMountRequest{
		ResourceID: sc.currentSnapID(),
		MountSeq:   sc.mountSeq,
		WindowID:   strings.TrimSpace(sc.view.WindowID),
		Popout:     sc.view.Popout,
		IsPanel:    sc.isPanel,
		Visible:    vis,
		Focused:    foc,
		Width:      max(0, int(sc.peekWidth())),
		Height:     max(0, int(sc.peekHeight())),
	}
	sc.callRPC(pluginapi.WebSurfaceRPCSyncMount, req, func(res json.RawMessage, err error) {
		if err != nil {
			return
		}
		var out pluginapi.WebSurfaceSyncMountResponse
		if json.Unmarshal(res, &out) != nil {
			return
		}
		if out.MountSeq > 0 && sc.mountSeq > 0 && out.MountSeq < sc.mountSeq {
			return
		}
		if sc.fixedSnapID == "" && strings.TrimSpace(out.ResourceID) != "" && sc.lastState.ActiveID == "" {
			sc.lastState.ActiveID = strings.TrimSpace(out.ResourceID)
		}
		if out.ReloadNeeded {
			sc.viewportGen++
			sc.loadState()
			if snapID := sc.currentSnapID(); snapID != "" && sc.isViewportActiveNow() {
				if sc.isPanel {
					sc.sendAction(actionReload, snapID, nil, false)
				} else {
					sc.sendAction(actionActivate, snapID, nil, false)
				}
			}
			sc.bump()
		}
	})
}

func (sc *surfaceController) loadState() {
	sc.stateGen++
	gen := sc.stateGen
	req := pluginapi.WebSurfaceStateRequest{
		ResourceID: sc.currentSnapID(),
		MountSeq:   sc.mountSeq,
		Limit:      pluginapi.MaxViewListLimit,
	}
	sc.callRPC(pluginapi.WebSurfaceRPCState, req, func(res json.RawMessage, err error) {
		if sc.disposed || sc.stateGen != gen {
			return
		}
		if err != nil {
			sc.setErrorMessage(err.Error())
			sc.bump()
			return
		}
		var out pluginapi.WebSurfaceStateResponse
		if decErr := json.Unmarshal(res, &out); decErr != nil {
			sc.setErrorMessage(decErr.Error())
			sc.bump()
			return
		}
		if out.MountSeq > 0 && sc.mountSeq > 0 && out.MountSeq < sc.mountSeq {
			return
		}
		sc.applyStateResponse(out)
	})
}

func (sc *surfaceController) applyStateResponse(out pluginapi.WebSurfaceStateResponse) {
	prevMoved := sc.isMovedToPanel()
	if out.Mode == "" {
		out.Mode = "preview"
	}
	// 卡片固定绑定自身快照 ID：若服务端列表未含本快照则保留既有本地快照元数据，避免标题闪烁丢失。
	if sc.fixedSnapID != "" && !slices.ContainsFunc(out.Artifacts, func(a pluginapi.PreviewArtifactView) bool {
		return a.SnapshotID == sc.fixedSnapID
	}) {
		if prev := sc.activeArtifact(); prev != nil {
			out.Artifacts = append(out.Artifacts, *prev)
		}
	}
	if sc.fixedSnapID != "" {
		out.ActiveID = sc.fixedSnapID
	}
	sc.lastState = out
	sc.heightSig.Set(cardHeightOf(sc.activeArtifact()))
	sc.clearError()
	if sc.isPanel {
		nextID := strings.TrimSpace(out.ActiveID)
		art := sc.activeArtifact()
		if nextID != "" && (nextID != sc.returnedSnapID || (art != nil && art.InPanel)) {
			sc.returnedToChat = false
			sc.returnedSnapID = ""
		}
	}
	if !sc.isPanel {
		nowMoved := sc.isMovedToPanel()
		if nowMoved || prevMoved {
			// 进出侧栏时立刻贴合当前对话列宽，避免残留防抖旧宽。
			sc.activeInChat = false
			sc.commitWidthImmediate(sc.peekWidth())
		}
		if prevMoved && !nowMoved {
			sc.placedOnce = false
		}
	}
	sc.bump()
	if sc.isPanel {
		sc.maybeAutoActivatePanel()
	} else if !sc.placedOnce && !sc.isMovedToPanel() {
		sc.placedOnce = true
		sc.activateInPlace()
	}
}

func (sc *surfaceController) sendAction(actionID, snapID string, params map[string]string, withGesture bool) {
	sc.sendActionThen(actionID, snapID, params, withGesture, func(bool) {})
}

// sendActionThen 发出动作，并在结果确定后告诉调用方成没成。
func (sc *surfaceController) sendActionThen(
	actionID, snapID string,
	params map[string]string,
	withGesture bool,
	finished func(ok bool),
) {
	targetID := firstNonEmpty(snapID, sc.currentSnapID())
	if targetID == "" || sc.busyAction == actionID {
		finished(false)
		return
	}
	var gestureToken string
	if withGesture {
		// 需要真实手势令牌的敏感宿主动作严格 fail-closed：未注入、签发报错或空令牌均直接报错拦截，绝不发 RPC。
		if sc.view.Gesture == nil {
			sc.failAction("", finished)
			return
		}
		gestureAction, gestureTarget := actionID, targetID
		if actionID == actionMoveToPanel {
			// move_to_panel 在后端触发 HostActionOpenPanel(preview-panel)；按分层规范不引入 pkg/uischema，直接使用契约动作名 "openPanel"。
			gestureAction, gestureTarget = hostActionOpenPanel, previewPanelSlotID
		}
		tok, err := sc.view.Gesture(gestureAction, gestureTarget)
		if err != nil {
			sc.failAction(err.Error(), finished)
			return
		}
		gestureToken = strings.TrimSpace(tok)
		if gestureToken == "" {
			sc.failAction("", finished)
			return
		}
	}
	sc.busyAction = actionID
	sc.bump()

	req := pluginapi.WebSurfaceActionRequest{
		ActionID:     actionID,
		ResourceID:   targetID,
		MountSeq:     sc.mountSeq,
		GestureToken: gestureToken,
		Params:       params,
	}
	sc.callRPC(pluginapi.WebSurfaceRPCAction, req, func(res json.RawMessage, err error) {
		if sc.busyAction == actionID {
			sc.busyAction = ""
		}
		if err != nil {
			sc.failAction(err.Error(), finished)
			return
		}
		var out pluginapi.WebSurfaceActionResponse
		if len(bytes.TrimSpace(res)) > 0 {
			if decErr := json.Unmarshal(res, &out); decErr != nil {
				sc.failAction(decErr.Error(), finished)
				return
			}
		} else {
			out.OK = true
		}
		if !out.OK {
			sc.failAction(out.Message, finished)
			return
		}
		sc.clearError()
		sc.applyActionSuccess(actionID, targetID, out)
		sc.bump()
		finished(true)
		if out.Refresh {
			sc.loadState()
		}
	})
}

func (sc *surfaceController) failAction(msg string, finished func(ok bool)) {
	sc.setErrorMessage(msg)
	sc.bump()
	finished(false)
}

func (sc *surfaceController) applyActionSuccess(
	actionID string,
	targetID string,
	out pluginapi.WebSurfaceActionResponse,
) {
	switch actionID {
	case actionActivate:
		if !sc.isPanel {
			sc.activeInChat = true
			sc.setArtifactInPanel(targetID, false)
		}
	case actionDeactivate:
		if !sc.isPanel {
			sc.activeInChat = false
		}
		sc.commitWidthImmediate(sc.peekWidth())
	case actionMoveToPanel:
		if !sc.isPanel {
			sc.activeInChat = false
			sc.setArtifactInPanel(targetID, true)
			sc.commitWidthImmediate(sc.peekWidth())
		} else {
			sc.returnedToChat = false
			sc.returnedSnapID = ""
			sc.panelAutoActSnapID = ""
			sc.viewportGen++
		}
	case actionReturnFromPanel:
		sc.setArtifactInPanel(targetID, false)
		sc.commitWidthImmediate(sc.peekWidth())
		if sc.isPanel {
			sc.returnedToChat = true
			sc.returnedSnapID = targetID
		} else {
			sc.resumeInChat()
		}
	case actionReload:
		sc.viewportGen++
		if sc.isPanel {
			sc.returnedToChat = false
			sc.returnedSnapID = ""
		}
	case actionClose:
		sc.activeInChat = false
		sc.commitWidthImmediate(sc.peekWidth())
		if sc.isPanel {
			sc.returnedToChat = true
			sc.returnedSnapID = targetID
		}
	}
	if sc.fixedSnapID == "" && strings.TrimSpace(out.ActiveID) != "" && actionID != actionReturnFromPanel {
		sc.lastState.ActiveID = strings.TrimSpace(out.ActiveID)
	}
}

func (sc *surfaceController) setArtifactInPanel(snapID string, inPanel bool) {
	for i := range sc.lastState.Artifacts {
		if sc.lastState.Artifacts[i].SnapshotID == snapID {
			sc.lastState.Artifacts[i].InPanel = inPanel
		}
	}
}

func (sc *surfaceController) setArtifactHeight(snapID string, height int) {
	for i := range sc.lastState.Artifacts {
		if sc.lastState.Artifacts[i].SnapshotID == snapID {
			sc.lastState.Artifacts[i].Height = height
		}
	}
	sc.heightSig.Set(cardHeightOf(sc.activeArtifact()))
}

func (sc *surfaceController) handleEvent(topic string, payload json.RawMessage) {
	if sc.disposed {
		return
	}
	norm := strings.TrimSpace(topic)
	if norm != eventSurfaceUpdated && norm != eventSurfaceCapture {
		return
	}
	trimmed := bytes.TrimSpace(payload)
	if len(trimmed) == 0 {
		return
	}
	var ev struct {
		MountSeq   uint64                         `json:"mountSeq"`
		SessionID  string                         `json:"sessionId"`
		SnapshotID string                         `json:"snapshotId"`
		Reason     string                         `json:"reason"`
		Refresh    bool                           `json:"refresh"`
		Error      string                         `json:"error"`
		Notice     string                         `json:"notice"`
		Height     int                            `json:"height"`
		Hovered    *bool                          `json:"hovered"`
		Artifact   *pluginapi.PreviewArtifactView `json:"artifact"`
		Artifacts  json.RawMessage                `json:"artifacts"`
	}
	if json.Unmarshal(trimmed, &ev) != nil {
		return
	}
	// 严格丢弃旧 MountSeq 与其他会话的串台事件。
	if ev.MountSeq > 0 && sc.mountSeq > 0 && ev.MountSeq < sc.mountSeq {
		return
	}
	if evSID := strings.TrimSpace(ev.SessionID); evSID != "" {
		ownSID := firstNonEmpty(sc.view.SessionID, sc.view.OwnerSessionID)
		if ownSID != "" && evSID != ownSID {
			return
		}
	}

	if len(bytes.TrimSpace(ev.Artifacts)) > 0 && bytes.TrimSpace(ev.Artifacts)[0] == '[' {
		var full pluginapi.WebSurfaceStateResponse
		if json.Unmarshal(trimmed, &full) == nil {
			sc.applyStateResponse(full)
		}
	}

	targetSnap := strings.TrimSpace(ev.SnapshotID)
	if targetSnap == "" && ev.Artifact != nil {
		targetSnap = strings.TrimSpace(ev.Artifact.SnapshotID)
	}
	if sc.fixedSnapID != "" && targetSnap != "" && targetSnap != sc.fixedSnapID {
		return
	}

	if ev.Artifact != nil {
		sc.upsertArtifact(*ev.Artifact)
	}
	if ev.Hovered != nil {
		sc.hoverSig.Set(*ev.Hovered)
	}
	if ev.Height > 0 && targetSnap != "" {
		sc.setArtifactHeight(targetSnap, ev.Height)
	}
	if msg := strings.TrimSpace(ev.Error); msg != "" {
		sc.setErrorMessage(msg)
	}
	if note := strings.TrimSpace(ev.Notice); note != "" {
		sc.lastState.Notice = note
	}

	switch strings.TrimSpace(ev.Reason) {
	case actionMoveToPanel:
		if !sc.isPanel {
			sc.activeInChat = false
			sc.setArtifactInPanel(targetSnap, true)
			sc.commitWidthImmediate(sc.peekWidth())
		} else if targetSnap != "" {
			sc.lastState.ActiveID = targetSnap
			sc.returnedToChat = false
			sc.returnedSnapID = ""
		}
	case actionReturnFromPanel:
		sc.setArtifactInPanel(targetSnap, false)
		sc.commitWidthImmediate(sc.peekWidth())
		if sc.isPanel {
			sc.returnedToChat = true
			sc.returnedSnapID = targetSnap
		} else {
			sc.resumeInChat()
		}
	case actionActivate:
		if !sc.isPanel {
			sc.activeInChat = true
			sc.setArtifactInPanel(targetSnap, false)
		}
	case actionDeactivate:
		if !sc.isPanel {
			sc.activeInChat = false
		}
	case actionClose:
		sc.activeInChat = false
		if sc.isPanel {
			sc.returnedToChat = true
			sc.returnedSnapID = targetSnap
		}
	}

	sc.bump()
	if ev.Refresh {
		sc.loadState()
	}
}

func (sc *surfaceController) upsertArtifact(art pluginapi.PreviewArtifactView) {
	if strings.TrimSpace(art.SnapshotID) == "" {
		return
	}
	idx := slices.IndexFunc(sc.lastState.Artifacts, func(a pluginapi.PreviewArtifactView) bool {
		return a.SnapshotID == art.SnapshotID
	})
	if idx >= 0 {
		sc.lastState.Artifacts[idx] = art
	} else {
		sc.lastState.Artifacts = append(sc.lastState.Artifacts, art)
	}
}
