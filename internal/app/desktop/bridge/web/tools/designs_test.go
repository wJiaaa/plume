// designs_test.go 校验设计方案的合成：内容不会提前结束脚本、名称唯一、只在需要时出现切换。
package tools

import (
	"encoding/json"
	"strings"
	"testing"

	"plume/internal/infra/locales"
)

func TestComposeDesignsKeepsEachPageIntact(t *testing.T) {
	page := `<!doctype html><html><head><style>a{color:red}</style></head><body><script>let a="</b>"</script><!-- 注释 --></body></html>`
	out, err := composeDesigns([]designInput{{Name: "甲<1>", Note: "说明", HTML: page}, {Name: "乙", HTML: "<p>好</p>"}}, "")
	if err != nil {
		t.Fatal(err)
	}
	_, rest, _ := strings.Cut(out, `id="designs">`)
	payload, _, _ := strings.Cut(rest, "</script>")
	var got struct {
		Designs []designInput `json:"designs"`
	}
	if err := json.Unmarshal([]byte(payload), &got); err != nil || len(got.Designs) != 2 || got.Designs[0].HTML != page {
		t.Fatalf("方案源码应原样保留：%v %+v", err, got)
	}
	for _, want := range []string{"甲&lt;1&gt;", locales.PreviewWebWidthComputer(), locales.PreviewWebWidthPhone(), "说明"} {
		if !strings.Contains(out, want) {
			t.Errorf("页面缺少 %q", want)
		}
	}
	single, err := composeDesigns([]designInput{{Name: "甲", HTML: "<p>好</p>"}}, devicePhone)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(single, `class="bar"`) || strings.Contains(single, `class="note"`) {
		t.Error("只有一个方案且限定屏幕时不应出现切换和说明")
	}
}

func TestComposeDesignsRejectsUnusableInput(t *testing.T) {
	ok := designInput{Name: "甲", HTML: "<p>好</p>"}
	for name, tc := range map[string]struct {
		designs []designInput
		device  string
	}{
		"重名":   {designs: []designInput{ok, ok}},
		"没名字":  {designs: []designInput{{HTML: "<p>好</p>"}}},
		"没内容":  {designs: []designInput{{Name: "甲"}}},
		"屏幕不对": {designs: []designInput{ok}, device: "tv"},
		"太多":   {designs: make([]designInput, maxDesigns+1)},
	} {
		if _, err := composeDesigns(tc.designs, tc.device); err == nil {
			t.Errorf("%s：应当报错", name)
		}
	}
}

func TestPlaceholderPageIsRejected(t *testing.T) {
	for _, html := range []string{"<!-- quiz rendered via ui block below -->", " Quiz blocks handle everything", "占位", "<!-- <p>x</p>"} {
		if _, err := buildPreviewCreateRequest("s", "", nil, previewToolInput{HTML: html}); err == nil {
			t.Fatalf("没有内容的网页应当被拒绝：%q", html)
		}
	}
	for _, html := range []string{"<h1>x</h1>", "<!-- 说明 --><p>内容</p>", "<!DOCTYPE html><html><body>x</body></html>"} {
		if _, err := buildPreviewCreateRequest("s", "", nil, previewToolInput{HTML: html}); err != nil {
			t.Fatalf("%q 被误拒：%v", html, err)
		}
	}
}
