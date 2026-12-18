package uischema

import (
	"encoding/json"
	"strings"
	"testing"
)

const composerDocJSON = `{
	"schemaVersion": 2, "slot": "page_composer", "id": "chat",
	"composer": {
		"submitAction": "send", "stopAction": "stop", "placeholder": "给 Agents 发消息", "busy": true,
		"mentions": [{"id": "writer", "label": "写手", "subtitle": "负责成稿", "icon": "pen"}, {"id": "reviewer", "label": "Reviewer"}],
		"model": {"current": "openai/gpt-5", "defaultLabel": "跟随默认"}
	}
}`

func TestComposerDocumentDecodeCloneAndValidate(t *testing.T) {
	doc, err := DecodeDocument([]byte(composerDocJSON))
	if err != nil {
		t.Fatalf("合法 page_composer 文档应通过: %v", err)
	}
	c := doc.Composer
	if c == nil || c.SubmitAction != "send" || c.StopAction != "stop" || !c.Busy || len(c.Mentions) != 2 || c.Model == nil || c.Model.Current != "openai/gpt-5" {
		t.Fatalf("解码结果不符: %+v", c)
	}
	cp := doc.Clone()
	cp.Composer.Mentions[0].Label = "改了"
	cp.Composer.Model.Current = "x"
	if doc.Composer.Mentions[0].Label != "写手" || doc.Composer.Model.Current != "openai/gpt-5" {
		t.Fatal("Clone 应深拷贝 composer 的候选与模型配置")
	}

	bad := map[string]string{
		"缺少 composer":     `{"schemaVersion":2,"slot":"page_composer","id":"chat","title":"t"}`,
		"其它槽位带 composer":  `{"schemaVersion":2,"slot":"page_sidebar","id":"s","title":"t","composer":{"submitAction":"send"}}`,
		"缺少 submitAction": `{"schemaVersion":2,"slot":"page_composer","id":"chat","composer":{}}`,
		"未知字段":            `{"schemaVersion":2,"slot":"page_composer","id":"chat","composer":{"submitAction":"send","attachments":true}}`,
		"停止与发送同名":         `{"schemaVersion":2,"slot":"page_composer","id":"chat","composer":{"submitAction":"send","stopAction":"send"}}`,
		"候选重复":            `{"schemaVersion":2,"slot":"page_composer","id":"chat","composer":{"submitAction":"send","mentions":[{"id":"a","label":"A"},{"id":"a","label":"B"}]}}`,
		"候选名带 @":          `{"schemaVersion":2,"slot":"page_composer","id":"chat","composer":{"submitAction":"send","mentions":[{"id":"a","label":"@A"}]}}`,
		"模型字段未知":          `{"schemaVersion":2,"slot":"page_composer","id":"chat","composer":{"submitAction":"send","model":{"list":[]}}}`,
	}
	for name, raw := range bad {
		if _, err := DecodeDocument([]byte(raw)); err == nil {
			t.Errorf("%s: 应被拒绝", name)
		}
	}
}

func TestComposerActionValidation(t *testing.T) {
	doc, err := DecodeDocument([]byte(composerDocJSON))
	if err != nil {
		t.Fatal(err)
	}
	ev := func(action string, values map[string]string) ActionEvent {
		raw := make(map[string]json.RawMessage, len(values))
		for k, v := range values {
			raw[k] = json.RawMessage(v)
		}
		return ActionEvent{DocumentID: "chat", Slot: SlotPageComposer, Revision: 1, ActionID: action, Values: raw}
	}
	ok := []ActionEvent{
		ev("send", map[string]string{"text": `"@写手 改一下开头"`, "mentions": `["writer"]`, "model": `"openai/gpt-5"`}),
		ev("send", map[string]string{"text": `"多行\n正文"`, "model": `""`}),
		ev("stop", nil),
	}
	for i, e := range ok {
		if err := ValidateAction(doc, e); err != nil {
			t.Errorf("合法动作 %d 应通过: %v", i, err)
		}
	}
	bad := map[string]ActionEvent{
		"缺少正文":     ev("send", map[string]string{"mentions": `[]`}),
		"空白正文":     ev("send", map[string]string{"text": `"  "`}),
		"正文超长":     ev("send", map[string]string{"text": `"` + strings.Repeat("长", MaxComposerTextRunes+1) + `"`}),
		"未声明的候选":   ev("send", map[string]string{"text": `"hi"`, "mentions": `["ghost"]`}),
		"未知取值":     ev("send", map[string]string{"text": `"hi"`, "files": `[]`}),
		"停止带取值":    ev("stop", map[string]string{"text": `"hi"`}),
		"未声明的动作":   ev("other", map[string]string{"text": `"hi"`}),
		"模型取值非字符串": ev("send", map[string]string{"text": `"hi"`, "model": `1`}),
	}
	for name, e := range bad {
		if err := ValidateAction(doc, e); err == nil {
			t.Errorf("%s: 应被拒绝", name)
		}
	}

	noModel, err := DecodeDocument([]byte(`{"schemaVersion":2,"slot":"page_composer","id":"chat","composer":{"submitAction":"send"}}`))
	if err != nil {
		t.Fatal(err)
	}
	if err := ValidateAction(noModel, ev("send", map[string]string{"text": `"hi"`, "model": `"x"`})); err == nil {
		t.Fatal("未开启模型胶囊时不应接受 model 取值")
	}
}
