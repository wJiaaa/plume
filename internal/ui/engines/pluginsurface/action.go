// action.go 维护原生轻槽位文档的唯一修订核验动作提交入口、宿主真实手势签发与草稿表单校验收集。
package pluginsurface

import (
	"encoding/json"
	"fmt"
	"strings"

	"github.com/wJiaaa/plume/pkg/uischema"
)

func (st *State) issueGestureToken(target Surface, actionID string) (string, error) {
	if st == nil || st.gestureIssuer == nil {
		return "", fmt.Errorf("plugin surface action %s/%s requires host gesture issuer", target.Owner, actionID)
	}
	tok, err := st.gestureIssuer(target.Owner, target.Generation, target.SurfaceID, actionID, target.Document.ID)
	if err != nil {
		return "", fmt.Errorf("issue host gesture token for %s/%s: %w", target.Owner, actionID, err)
	}
	tok = strings.TrimSpace(tok)
	if tok == "" {
		return "", fmt.Errorf("host gesture issuer returned empty token for %s/%s", target.Owner, actionID)
	}
	return tok, nil
}

// SubmitActionForRevision 按绘制/按下时刻的完整表面快照身份与修订号核验并提交动作。
// 若表面已替换、代际/表面标识/会话/修订失配、文档已禁用、手势签发失败或表单校验未通过，则拒绝派发回调。
// 投递回调返回 nil 仅记录提交版本快照（submittedSeq），不直接清除草稿脏标记。
func (st *State) SubmitActionForRevision(surf Surface, mountID, actionID string) error {
	return st.SubmitActionForRevisionTarget(surf, mountID, actionID, "")
}

// SubmitActionForRevisionTarget 与 SubmitActionForRevision 相同，并附带宿主按条目实例透传的目标标识 target（如单条消息 ID）。
func (st *State) SubmitActionForRevisionTarget(surf Surface, mountID, actionID, targetID string) error {
	return st.SubmitActionForRevisionTargetInSession(surf, mountID, actionID, targetID, "")
}

// SubmitActionForRevisionTargetInSession 在核验修订号与手势后提交动作；当目标文档为全局表面（SessionID 为空）时，
// 将挂载窗格所属 sessionID 透传给插件动作回调，避免双分屏或多窗口下误判当前会话。
func (st *State) SubmitActionForRevisionTargetInSession(surf Surface, mountID, actionID, targetID, sessionID string) error {
	if st == nil {
		return fmt.Errorf("plugin surface state is nil")
	}
	if surf.Owner == "" || surf.Document.ID == "" {
		return fmt.Errorf("plugin surface owner and document id are required")
	}
	if surf.Generation == "" {
		return fmt.Errorf("plugin surface generation is empty")
	}
	if surf.Revision == 0 {
		return fmt.Errorf("plugin surface revision must be positive")
	}

	target, err := st.matchSurfaceForRevision(surf)
	if err != nil {
		return err
	}
	if target.Document.Disabled {
		return fmt.Errorf("plugin surface %s/%s is disabled", target.Owner, target.Document.ID)
	}

	requiresGesture, err := resolveActionTarget(target.Document, actionID)
	if err != nil {
		return err
	}

	scopeNodes := target.Document.Nodes
	draft := st.drafts[draftIdentityFor(target, mountID)]
	values := make(map[string]json.RawMessage)
	captured := make(map[draftFieldKey]submittedFieldSnapshot)
	if err := collectDraftValues(scopeNodes, draft, values, captured); err != nil {
		return err
	}

	if err := st.prevalidateDraftNodes(scopeNodes, draft, values); err != nil {
		return err
	}

	gestureToken := ""
	if requiresGesture {
		gestureToken, err = st.issueGestureToken(target, actionID)
		if err != nil {
			return err
		}
	}

	ev := uischema.ActionEvent{
		DocumentID:   target.Document.ID,
		Slot:         target.Document.Slot,
		Revision:     target.Revision,
		ActionID:     actionID,
		Target:       strings.TrimSpace(targetID),
		Values:       values,
		GestureToken: gestureToken,
	}
	if err := uischema.ValidateAction(target.Document, ev); err != nil {
		st.applyDraftValidationErrors(scopeNodes, draft)
		return err
	}
	if draft != nil {
		draft.clearAllErrors()
		// 在派发前先登记待确认修订，确保同步/异步回执 AckActionResult 均能精确命中；若派发同步失败立即回滚待确认副本。
		draft.recordSubmission(target.Revision, captured)
	}
	if st.onAction != nil {
		effectiveSID := target.SessionID
		if effectiveSID == "" {
			effectiveSID = strings.TrimSpace(sessionID)
		}
		if err := st.onAction(target.Owner, target.Generation, target.SurfaceID, effectiveSID, ev); err != nil {
			if draft != nil {
				draft.revertSubmission(target.Revision, captured)
			}
			return err
		}
	}
	return nil
}

func (st *State) matchSurfaceForRevision(want Surface) (Surface, error) {
	var (
		genMismatch Surface
		hasGenDiff  bool
	)
	for _, cur := range st.surfaces {
		if cur.Owner != want.Owner || cur.SurfaceID != want.SurfaceID || cur.SessionID != want.SessionID || cur.Document.ID != want.Document.ID {
			continue
		}
		if cur.Generation != want.Generation {
			if !hasGenDiff {
				genMismatch = cur
				hasGenDiff = true
			}
			continue
		}
		if cur.Revision != want.Revision {
			return Surface{}, fmt.Errorf(
				"plugin surface %s/%s revision mismatch: displayed=%d current=%d",
				want.Owner, want.Document.ID, want.Revision, cur.Revision,
			)
		}
		return cur, nil
	}
	if hasGenDiff {
		return Surface{}, fmt.Errorf(
			"plugin surface %s/%s generation mismatch: displayed=%s current=%s",
			want.Owner, want.Document.ID, want.Generation, genMismatch.Generation,
		)
	}
	return Surface{}, fmt.Errorf("plugin surface %s/%s not found", want.Owner, want.Document.ID)
}

type resolvedActionInfo struct {
	disabled        bool
	requiresGesture bool
}

func resolveActionTarget(doc uischema.Document, actionID string) (requiresGesture bool, err error) {
	actions := make(map[string]resolvedActionInfo)
	autoSub := make(map[string]uischema.Node)
	collectActionNodes(doc.Nodes, actions, autoSub)
	if doc.Footer != nil {
		if doc.Footer.ClickActionID != "" {
			actions[doc.Footer.ClickActionID] = resolvedActionInfo{}
		}
		if doc.Footer.HeaderActionID != "" {
			actions[doc.Footer.HeaderActionID] = resolvedActionInfo{requiresGesture: doc.Footer.HeaderActionRequiresGesture}
		}
	}

	if act, ok := actions[actionID]; ok {
		if act.disabled {
			return false, fmt.Errorf("action button %q is disabled", actionID)
		}
		return act.requiresGesture, nil
	}
	if ctl, ok := autoSub[actionID]; ok {
		if ctl.Disabled {
			return false, fmt.Errorf("action control %q is disabled", actionID)
		}
		return ctl.RequiresGesture, nil
	}
	if len(actions) == 0 && len(autoSub) == 0 {
		if doc.Slot == uischema.SlotStartPaneItem {
			if doc.StartPaneItem != nil && doc.StartPaneItem.ActionID != "" && actionID == doc.StartPaneItem.ActionID {
				return true, nil
			}
			if actionID == doc.ID {
				return true, nil
			}
			return false, fmt.Errorf("unknown actionId %q", actionID)
		}
		if actionID == doc.ID {
			isGestureIconSlot := doc.Slot == uischema.SlotComposerItem || doc.Slot == uischema.SlotReplyAction
			return isGestureIconSlot && (isIconOnlySurface(doc) || (doc.Slot == uischema.SlotComposerItem && doc.ComposerControl != nil)), nil
		}
	}
	return false, fmt.Errorf("unknown actionId %q", actionID)
}

func collectActionNodes(nodes []uischema.Node, actions map[string]resolvedActionInfo, autoSub map[string]uischema.Node) {
	for _, n := range nodes {
		switch n.Kind {
		case uischema.NodeButton:
			actions[n.ID] = resolvedActionInfo{disabled: n.Disabled, requiresGesture: n.RequiresGesture}
		case uischema.NodeInput, uischema.NodeToggle, uischema.NodeSelect:
			if n.SubmitOnChange {
				autoSub[n.ID] = n
			}
		case uischema.NodeCardGrid:
			if n.CardGrid != nil {
				for _, it := range n.CardGrid.Items {
					actions[it.ActionID] = resolvedActionInfo{requiresGesture: it.RequiresGesture}
				}
			}
		}
		if len(n.Children) > 0 {
			collectActionNodes(n.Children, actions, autoSub)
		}
	}
}

// prevalidateDraftNodes 在申请一次性宿主手势令牌前校验必填项与有效选项，避免校验失败浪费限频手势。
func (st *State) prevalidateDraftNodes(nodes []uischema.Node, draft *draftState, values map[string]json.RawMessage) error {
	if err := validateNodeFieldValues(nodes, values); err != nil {
		st.applyDraftValidationErrors(nodes, draft)
		return err
	}
	return nil
}

func validateNodeFieldValues(nodes []uischema.Node, values map[string]json.RawMessage) error {
	for _, n := range nodes {
		switch n.Kind {
		case uischema.NodeInput:
			var val string
			if err := json.Unmarshal(values[n.ID], &val); err != nil {
				return fmt.Errorf("input %q requires string value", n.ID)
			}
			if n.Required && strings.TrimSpace(val) == "" {
				return fmt.Errorf("required input %q must not be blank", n.ID)
			}
		case uischema.NodeSelect:
			var val string
			if err := json.Unmarshal(values[n.ID], &val); err != nil {
				return fmt.Errorf("select %q requires string option id", n.ID)
			}
			if val == "" && n.Presentation != "" && !n.Required {
				continue
			}
			valid := false
			for _, opt := range n.Options {
				if opt.ID == val {
					valid = true
					break
				}
			}
			if !valid {
				return fmt.Errorf("select %q value %q is not a declared option", n.ID, val)
			}
		}
		if len(n.Children) > 0 {
			if err := validateNodeFieldValues(n.Children, values); err != nil {
				return err
			}
		}
	}
	return nil
}

func (st *State) applyDraftValidationErrors(nodes []uischema.Node, draft *draftState) {
	if draft == nil {
		return
	}
	draft.clearAllErrors()
	st.populateFieldErrors(nodes, draft)
	draft.setValidationErrorKey(TextValidationSummary)
}

func (st *State) populateFieldErrors(nodes []uischema.Node, draft *draftState) {
	if draft == nil {
		return
	}
	for _, n := range nodes {
		switch n.Kind {
		case uischema.NodeInput:
			k := draftFieldKey{id: n.ID, kind: n.Kind}
			val := ""
			if f := draft.fields[k]; f != nil && f.textSig != nil {
				val = f.textSig.Peek()
			}
			if n.Required && strings.TrimSpace(val) == "" {
				draft.setFieldErrorKey(k, TextValidationRequired)
			}
		case uischema.NodeSelect:
			k := draftFieldKey{id: n.ID, kind: n.Kind}
			cur := ""
			if f := draft.fields[k]; f != nil && f.textSig != nil {
				cur = f.textSig.Peek()
			}
			if cur == "" && n.Presentation != "" && !n.Required {
				continue
			}
			valid := false
			for _, opt := range n.Options {
				if opt.ID == cur {
					valid = true
					break
				}
			}
			if !valid {
				draft.setFieldErrorKey(k, TextValidationInvalidOption)
			}
		}
		if len(n.Children) > 0 {
			st.populateFieldErrors(n.Children, draft)
		}
	}
}

func collectDraftValues(
	nodes []uischema.Node,
	draft *draftState,
	values map[string]json.RawMessage,
	captured map[draftFieldKey]submittedFieldSnapshot,
) error {
	for _, n := range nodes {
		switch n.Kind {
		case uischema.NodeInput, uischema.NodeSelect:
			k := draftFieldKey{id: n.ID, kind: n.Kind}
			val := ""
			var seq uint64
			if draft != nil && draft.fields[k] != nil && draft.fields[k].textSig != nil {
				f := draft.fields[k]
				val = f.textSig.Peek()
				seq = f.editSeq
			} else if sv, ok := n.StringValue(); ok {
				val = sv
			}
			raw, err := json.Marshal(val)
			if err != nil {
				return err
			}
			values[n.ID] = raw
			captured[k] = submittedFieldSnapshot{editSeq: seq, textVal: val}
		case uischema.NodeToggle:
			k := draftFieldKey{id: n.ID, kind: n.Kind}
			val := false
			var seq uint64
			if draft != nil && draft.fields[k] != nil && draft.fields[k].boolSig != nil {
				f := draft.fields[k]
				val = f.boolSig.Peek()
				seq = f.editSeq
			} else if bv, ok := n.BoolValue(); ok {
				val = bv
			}
			raw, err := json.Marshal(val)
			if err != nil {
				return err
			}
			values[n.ID] = raw
			captured[k] = submittedFieldSnapshot{editSeq: seq, boolVal: val}
		}
		if len(n.Children) > 0 {
			if err := collectDraftValues(n.Children, draft, values, captured); err != nil {
				return err
			}
		}
	}
	return nil
}
