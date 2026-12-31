// prefix_wire_test.go 通过反射校验 StreamOptions 与 PrefixWireOptions 的字段集合对齐，
// 确保新增前缀线字段不静默漂移且 6 个非前缀字段在 ApplyPrefixWire 时不被覆写。
package llm

import (
	"reflect"
	"testing"
	"time"
)

func TestStreamOptionsPrefixWireReflectParity(t *testing.T) {
	streamType := reflect.TypeOf(StreamOptions{})
	prefixType := reflect.TypeOf(PrefixWireOptions{})

	// 严格记录 §0.2 锁定的 6 个非前缀请求字段；若 StreamOptions 新增字段未决定归属，单测立刻拦截。
	nonPrefixFields := map[string]bool{
		"ResponseFormat": true,
		"MaxTokens":      true,
		"Retry":          true,
		"RetrySource":    true,
		"SessionID":      true,
		"IdleTimeout":    true,
	}

	prefixFields := make(map[string]reflect.StructField, prefixType.NumField())
	for i := range prefixType.NumField() {
		f := prefixType.Field(i)
		prefixFields[f.Name] = f
		sf, ok := streamType.FieldByName(f.Name)
		if !ok {
			t.Fatalf("PrefixWireOptions 字段 %s 在 StreamOptions 中不存在", f.Name)
		}
		if sf.Type != f.Type {
			t.Fatalf("字段 %s 类型不一致：PrefixWireOptions=%v StreamOptions=%v", f.Name, f.Type, sf.Type)
		}
		if nonPrefixFields[f.Name] {
			t.Fatalf("字段 %s 不能同时属于 PrefixWireOptions 与非前缀豁免集", f.Name)
		}
	}

	seenNonPrefix := 0
	for i := range streamType.NumField() {
		sf := streamType.Field(i)
		if _, inPrefix := prefixFields[sf.Name]; inPrefix {
			continue
		}
		if !nonPrefixFields[sf.Name] {
			t.Fatalf("StreamOptions 新增字段 %s 未同步到 PrefixWireOptions，也未显式归类为非前缀字段", sf.Name)
		}
		seenNonPrefix++
	}
	if seenNonPrefix != len(nonPrefixFields) {
		t.Fatalf("非前缀字段豁免集存在失效项：matched=%d want=%d", seenNonPrefix, len(nonPrefixFields))
	}

	// 验证全非零 PrefixWire() / ApplyPrefixWire() 往返无遗漏，且不触碰非前缀字段。
	supportsThinking := true
	supportsImages := false
	retryPol := DefaultRetryPolicy()
	src := StreamOptions{
		System:             []SystemSegment{{ID: "s0", Text: "charter", CacheBreak: true}},
		Tools:              []ToolDefinition{{Name: "read", Description: "read file", InputSchema: map[string]any{"type": "object"}}},
		Thinking:           ThinkingHigh,
		ResponseFormat:     &ResponseFormat{Type: "json_object", Name: "resp", Strict: true},
		ServiceTier:        ServiceTierPriority,
		SupportsThinking:   &supportsThinking,
		SupportsImages:     &supportsImages,
		ThinkingOptions:    []ThinkingOption{{ID: ThinkingHigh, Label: "High", BudgetTokens: 16384}},
		MaxTokens:          8192,
		Retry:              &retryPol,
		RetrySource:        DefaultRetryPolicy,
		SessionID:          "sess-src",
		ResponsesImageMode: "lifted",
		IdleTimeout:        3 * time.Minute,
		Route:              ProviderRouteChatGPTPlan,
		MediaDir:           "/tmp/media-src",
	}

	pw := src.PrefixWire()
	pwVal := reflect.ValueOf(pw)
	for i := range prefixType.NumField() {
		f := prefixType.Field(i)
		if pwVal.Field(i).IsZero() {
			t.Fatalf("PrefixWire() 漏拷贝非零字段 %s", f.Name)
		}
	}

	origRF := &ResponseFormat{Type: "json_schema", Name: "keep"}
	origRetry := NoRetryPolicy()
	dst := StreamOptions{
		ResponseFormat: origRF,
		MaxTokens:      4096,
		Retry:          &origRetry,
		RetrySource:    NoRetryPolicy,
		SessionID:      "sess-keep",
		IdleTimeout:    90 * time.Second,
	}
	dst.ApplyPrefixWire(pw)

	srcVal := reflect.ValueOf(src)
	dstVal := reflect.ValueOf(dst)
	for i := range prefixType.NumField() {
		name := prefixType.Field(i).Name
		if !reflect.DeepEqual(dstVal.FieldByName(name).Interface(), srcVal.FieldByName(name).Interface()) {
			t.Fatalf("ApplyPrefixWire 字段 %s 未一致往返：got=%#v want=%#v",
				name, dstVal.FieldByName(name).Interface(), srcVal.FieldByName(name).Interface())
		}
	}
	if dst.ResponseFormat != origRF || dst.MaxTokens != 4096 || dst.Retry != &origRetry ||
		dst.RetrySource == nil || dst.SessionID != "sess-keep" || dst.IdleTimeout != 90*time.Second {
		t.Fatalf("ApplyPrefixWire 意外修改了非前缀字段：%+v", dst)
	}

	// nil 接收者应安全短路不 panic。
	var nilOpts *StreamOptions
	nilOpts.ApplyPrefixWire(pw)
}
