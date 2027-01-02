// composer_control_test.go 验证 replyAction、composerControl 与流式草稿续写令牌的严格解码与越界拒绝边界。
package uischema

import (
	"testing"
)

func TestReplyActionAndComposerControlDecodeAndValidate(t *testing.T) {
	replyDoc, err := DecodeDocument([]byte(`{
		"schemaVersion": 2,
		"slot": "reply_action",
		"id": "speak-reply",
		"icon": "volume-2",
		"tooltip": "朗读回复",
		"replyAction": {
			"activeTarget": "msg:42",
			"activeIcon": "pause",
			"activeTooltip": "暂停朗读",
			"keepVisibleWhenActive": true
		}
	}`))
	if err != nil {
		t.Fatalf("DecodeDocument reply_action failed: %v", err)
	}
	if replyDoc.ReplyAction == nil || replyDoc.ReplyAction.ActiveTarget != "msg:42" || replyDoc.ReplyAction.ActiveIcon != "pause" || !replyDoc.ReplyAction.KeepVisibleWhenActive {
		t.Fatalf("unexpected replyAction: %+v", replyDoc.ReplyAction)
	}

	compDoc, err := DecodeDocument([]byte(`{
		"schemaVersion": 2,
		"slot": "composer_item",
		"id": "voice-input",
		"icon": "mic",
		"tooltip": "停止语音 ⌃M",
		"composerControl": {
			"placement": "trailing",
			"mode": "meter_circle",
			"tone": "danger",
			"level": 0.65,
			"statusHint": "正在完成...",
			"shortcut": "Ctrl+M"
		}
	}`))
	if err != nil {
		t.Fatalf("DecodeDocument composer_item failed: %v", err)
	}
	if compDoc.ComposerControl == nil || compDoc.ComposerControl.EffectivePlacement() != ComposerPlacementTrailing ||
		compDoc.ComposerControl.EffectiveMode() != ComposerModeMeterCircle || compDoc.ComposerControl.Level != 0.65 {
		t.Fatalf("unexpected composerControl: %+v", compDoc.ComposerControl)
	}

	// 跨槽位误用必须被拒绝。
	if _, err := DecodeDocument([]byte(`{
		"schemaVersion": 2,
		"slot": "composer_item",
		"id": "bad-reply-action",
		"icon": "mic",
		"replyAction": {"activeTarget": "msg:1"}
	}`)); err == nil {
		t.Fatal("expected replyAction on composer_item to fail")
	}
	if _, err := DecodeDocument([]byte(`{
		"schemaVersion": 2,
		"slot": "reply_action",
		"id": "bad-comp-ctrl",
		"icon": "volume-2",
		"composerControl": {"placement": "trailing"}
	}`)); err == nil {
		t.Fatal("expected composerControl on reply_action to fail")
	}
	if _, err := DecodeDocument([]byte(`{
		"schemaVersion": 2,
		"slot": "composer_item",
		"id": "bad-level",
		"composerControl": {"mode": "meter_circle", "level": 1.5}
	}`)); err == nil {
		t.Fatal("expected level > 1 to fail")
	}
}

func TestDraftInSessionStreamingContinuationGestureRules(t *testing.T) {
	// 普通草稿替换与 preview_begin 必须携带真实手势令牌。
	if err := (HostAction{Kind: HostActionDraftInSession, Target: "s1", Payload: map[string]any{"text": "hi"}}).Validate(); err == nil {
		t.Fatal("plain draftInSession without gestureToken must fail")
	}
	if err := (HostAction{Kind: HostActionDraftInSession, Target: "s1", Payload: map[string]any{"mode": "preview_begin"}}).Validate(); err == nil {
		t.Fatal("preview_begin without gestureToken must fail")
	}
	// 持有合法 streamToken 的流式预览更新/定稿/取消可免重复手势令牌。
	for _, mode := range []string{"preview_update", "preview_commit", "preview_cancel"} {
		act := HostAction{
			Kind:   HostActionDraftInSession,
			Target: "s1",
			Payload: map[string]any{
				"mode":        mode,
				"streamToken": "draft-stream-123",
				"text":        "近期的天气非常好。",
			},
		}
		if err := act.Validate(); err != nil {
			t.Fatalf("mode %q with valid streamToken should pass: %v", mode, err)
		}
	}
	// 非法 streamToken 必须拒绝。
	bad := HostAction{
		Kind:   HostActionDraftInSession,
		Target: "s1",
		Payload: map[string]any{
			"mode":        "preview_update",
			"streamToken": "bad token with spaces!",
			"text":        "x",
		},
	}
	if err := bad.Validate(); err == nil {
		t.Fatal("invalid streamToken must fail validation")
	}
}
