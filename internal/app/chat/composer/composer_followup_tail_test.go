// composer_followup_tail_test.go 验证输入框幽灵建议经 ResolveReplyTail 遵守 choices 与 :followup 尾部互斥规则。
package composer

import (
	"strings"
	"testing"

	"plume/internal/app/state"
	statetranscript "plume/internal/app/state/interaction/transcript"
	"plume/internal/app/state/prefs"
	"plume/internal/core/session"
)

func TestComposerFollowupSuppressedByChoicesCard(t *testing.T) {
	app := &state.App{
		CurrentID: "sess-tail",
		Prefs:     prefs.NewStore(prefs.DefaultPreferences()),
		Sessions:  []session.Summary{{ID: "sess-tail"}},
	}
	v := newView(app, nil)
	cp := app.EnsurePanes().Primary
	cp.SessionID = "sess-tail"
	pc := v.composerBinding(cp)

	// 1. 纯文本带 :followup 正常提取幽灵建议。
	plainView := &state.SessionView{
		Id: "sess-tail",
		Messages: []*statetranscript.ChatMessage{
			{Id: 1, Seq: 1, Mine: false, Done: true, Text: "分析完成。\n:followup[导出完整报告]"},
		},
	}
	if got := v.activeFollowupSuggestionFor(plainView, &pc, false); got != "导出完整报告" {
		t.Fatalf("纯文本回复应提取 :followup 建议，got=%q", got)
	}

	// 2. 同时包含合法 ```choices 与 :followup 时，互斥规则必须压制 :followup 幽灵建议。
	bothText := strings.Join([]string{
		"请决策：",
		"```choices",
		`{"question":"下一步？","options":[{"label":"方案一","send":"执行方案一"},{"label":"方案二","send":"执行方案二"}]}`,
		"```",
		":followup[被压制的后续建议]",
	}, "\n")
	bothView := &state.SessionView{
		Id: "sess-tail",
		Messages: []*statetranscript.ChatMessage{
			{Id: 2, Seq: 2, Mine: false, Done: true, Text: bothText},
		},
	}
	if got := v.activeFollowupSuggestionFor(bothView, &pc, false); got != "" {
		t.Fatalf("同时存在合法 ```choices 卡片时必须压制 :followup 建议，got=%q", got)
	}

	// 3. 落盘携带 InteractionCard 时同样压制 :followup。
	cardView := &state.SessionView{
		Id: "sess-tail",
		Messages: []*statetranscript.ChatMessage{
			{
				Id:   3,
				Seq:  3,
				Mine: false,
				Done: true,
				Text: "已落盘卡片\n:followup[不应出现]",
				InteractionCard: &session.RecordInteractionCard{
					CardID:   "choice:sess-tail:3",
					Kind:     "choices",
					Question: "确认？",
					Options: []session.RecordChoiceOption{
						{OptionID: "opt-0", Label: "是", Send: "确认"},
						{OptionID: "opt-1", Label: "否", Send: "取消"},
					},
				},
			},
		},
	}
	if got := v.activeFollowupSuggestionFor(cardView, &pc, false); got != "" {
		t.Fatalf("携带持久化 InteractionCard 时必须压制 :followup 建议，got=%q", got)
	}
}
