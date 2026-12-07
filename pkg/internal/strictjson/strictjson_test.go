package strictjson

import (
	"math"
	"reflect"
	"strings"
	"testing"
)

func TestParseBasicTypesAndDepth(t *testing.T) {
	raw := []byte(" \t\r\n{\"n\":null,\"b\":true,\"f\":false,\"i\":42,\"d\":3.5,\"s\":\"hi\",\"arr\":[1,{\"k\":\"v\"}]}\n ")
	root, err := Parse(raw, 8)
	if err != nil {
		t.Fatalf("Parse valid JSON failed: %v", err)
	}
	if root.Kind != KindObject || root.Depth != 1 || len(root.Fields) != 7 {
		t.Fatalf("unexpected root node: kind=%v depth=%d fields=%d", root.Kind, root.Depth, len(root.Fields))
	}
	if root.Get("n").Kind != KindNull || root.Get("n").Depth != 1 {
		t.Fatalf("unexpected null field: %+v", root.Get("n"))
	}
	if bv, err := root.Get("b").AsBool(); err != nil || !bv {
		t.Fatalf("expected true bool, got (%v, %v)", bv, err)
	}
	if bv, err := root.Get("f").AsBool(); err != nil || bv {
		t.Fatalf("expected false bool, got (%v, %v)", bv, err)
	}
	if iv, err := root.Get("i").AsInt64(); err != nil || iv != 42 || !root.Get("i").IsInt {
		t.Fatalf("expected int 42, got (%v, %v)", iv, err)
	}
	if fv, err := root.Get("d").AsFloat64(); err != nil || fv != 3.5 || root.Get("d").IsInt {
		t.Fatalf("expected float 3.5, got (%v, %v)", fv, err)
	}
	if sv, err := root.Get("s").AsString(); err != nil || sv != "hi" {
		t.Fatalf("expected string hi, got (%q, %v)", sv, err)
	}
	arr := root.Get("arr")
	if arr == nil || arr.Kind != KindArray || arr.Depth != 2 || len(arr.Elems) != 2 {
		t.Fatalf("unexpected arr node: %+v", arr)
	}
	nested := arr.Elems[1]
	if nested.Kind != KindObject || nested.Depth != 3 || nested.Get("k").StrVal != "v" {
		t.Fatalf("unexpected nested object: %+v", nested)
	}
	// CloneRaw 必须返回独立副本，修改返回值不得影响 AST Raw。
	cloned := nested.CloneRaw()
	if string(cloned) != `{"k":"v"}` {
		t.Fatalf("unexpected CloneRaw: %q", string(cloned))
	}
	cloned[0] = 'X'
	if string(nested.Raw) != `{"k":"v"}` {
		t.Fatalf("CloneRaw aliased underlying Raw buffer")
	}
	if (*Node)(nil).CloneRaw() != nil || (*Node)(nil).Get("x") != nil {
		t.Fatal("nil Node CloneRaw/Get should return nil")
	}
	// 手工构造无 index 的对象节点也应可正常按字段名查找。
	manual := &Node{Kind: KindObject, Fields: []Field{{Key: "a", Value: &Node{Kind: KindString, StrVal: "ok"}}}}
	if manual.Get("a") == nil || manual.Get("a").StrVal != "ok" || manual.Get("missing") != nil {
		t.Fatalf("manual object Get failed")
	}
}

func TestParseRejectsDuplicateKeysAndSyntaxErrors(t *testing.T) {
	cases := []struct {
		name string
		raw  []byte
	}{
		{"empty", []byte("")},
		{"whitespace_only", []byte(" \t\r\n ")},
		{"invalid_utf8", []byte("{\"a\":\"\xff\"}")},
		{"duplicate_key", []byte(`{"a":1,"a":2}`)},
		{"escaped_duplicate_key", []byte(`{"id":"1","\u0069d":"2"}`)},
		{"nested_duplicate_key", []byte(`{"outer":{"k":1,"k":2}}`)},
		{"trailing_object", []byte(`{}{} `)},
		{"trailing_scalar", []byte(`123 456`)},
		{"trailing_comma_object", []byte(`{"a":1,}`)},
		{"trailing_comma_array", []byte(`[1,]`)},
		{"missing_colon", []byte(`{"a" 1}`)},
		{"non_string_key", []byte(`{1:2}`)},
		{"unterminated_object", []byte(`{"a":1`)},
		{"unterminated_array", []byte(`[1,2`)},
		{"unterminated_string", []byte(`"abc`)},
		{"unterminated_escape", []byte(`"abc\`)},
		{"invalid_escape", []byte(`"\a"`)},
		{"unescaped_control_char", []byte("\"a\x00b\"")},
		{"unescaped_newline", []byte("\"a\nb\"")},
		{"bad_literal_true", []byte(`tru`)},
		{"bad_literal_false", []byte(`fals`)},
		{"bad_literal_null", []byte(`nul`)},
		{"invalid_token", []byte(`undefined`)},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if _, err := Parse(tc.raw, 16); err == nil {
				t.Fatalf("expected Parse error for %s, got nil", tc.name)
			}
		})
	}
}

func TestParseUTF16SurrogatesAndEscapes(t *testing.T) {
	n, err := Parse([]byte(`"\"\\\/\b\f\n\r\t\u0041\u4e2d\uD83D\uDE00\uD834\uDD1E"`), 4)
	if err != nil {
		t.Fatalf("valid escapes and surrogate pairs rejected: %v", err)
	}
	want := "\"\\/\b\f\n\r\tA中😀𝄞"
	if n.StrVal != want {
		t.Fatalf("decoded string mismatch: got %q want %q", n.StrVal, want)
	}

	badStrings := []struct {
		name string
		raw  string
	}{
		{"lone_low_surrogate", `"\uDC00"`},
		{"lone_low_surrogate_max", `"\uDFFF"`},
		{"unpaired_high_at_end", `"\uD83D"`},
		{"unpaired_high_followed_by_char", `"\uD83Dx"`},
		{"high_followed_by_non_low", `"\uD83D\u0041"`},
		{"high_followed_by_high", `"\uD83D\uD83D"`},
		{"truncated_unicode_escape", `"\u12"`},
		{"invalid_hex_digit", `"\u123g"`},
	}
	for _, tc := range badStrings {
		t.Run(tc.name, func(t *testing.T) {
			if _, err := Parse([]byte(tc.raw), 4); err == nil {
				t.Fatalf("expected error for %s, got nil", tc.name)
			}
		})
	}
}

func TestParseNumberBoundariesAndConversions(t *testing.T) {
	badNums := []string{
		`01`, `-01`, `+1`, `.5`, `1.`, `1e`, `1e+`, `1E-`, `-`, `-.5`, `00`,
	}
	for _, raw := range badNums {
		if _, err := Parse([]byte(raw), 4); err == nil {
			t.Fatalf("expected invalid number %q to be rejected", raw)
		}
	}

	checkInt64 := func(raw string, want int64) {
		t.Helper()
		n, err := Parse([]byte(raw), 4)
		if err != nil {
			t.Fatalf("Parse(%q) failed: %v", raw, err)
		}
		got, err := n.AsInt64()
		if err != nil || got != want {
			t.Fatalf("AsInt64(%q) = (%d, %v), want (%d, nil)", raw, got, err, want)
		}
	}
	checkInt64("0", 0)
	checkInt64("-0", 0)
	checkInt64("9223372036854775807", math.MaxInt64)
	checkInt64("-9223372036854775808", math.MinInt64)

	for _, raw := range []string{"9223372036854775808", "-9223372036854775809", "1.0", "1e2", `"1"`} {
		n, err := Parse([]byte(raw), 4)
		if err != nil {
			t.Fatalf("Parse(%q) unexpected error: %v", raw, err)
		}
		if _, err := n.AsInt64(); err == nil {
			t.Fatalf("AsInt64(%q) expected error, got nil", raw)
		}
	}

	// uint16 边界
	if n, _ := Parse([]byte("65535"), 4); n != nil {
		if v, err := n.AsUint16(); err != nil || v != math.MaxUint16 {
			t.Fatalf("AsUint16(65535) = (%d, %v)", v, err)
		}
	}
	for _, raw := range []string{"-1", "65536", "1.0"} {
		n, _ := Parse([]byte(raw), 4)
		if _, err := n.AsUint16(); err == nil {
			t.Fatalf("AsUint16(%q) expected error", raw)
		}
	}

	// uint64 边界
	if n, _ := Parse([]byte("18446744073709551615"), 4); n != nil {
		if v, err := n.AsUint64(); err != nil || v != math.MaxUint64 {
			t.Fatalf("AsUint64(MaxUint64) = (%d, %v)", v, err)
		}
	}
	for _, raw := range []string{"-0", "-1", "18446744073709551616", "1.0", `"0"`} {
		n, _ := Parse([]byte(raw), 4)
		if _, err := n.AsUint64(); err == nil {
			t.Fatalf("AsUint64(%q) expected error", raw)
		}
	}

	// float64 边界（含溢出至 Inf 拒绝）
	if n, _ := Parse([]byte("-2.5E+3"), 4); n != nil {
		if v, err := n.AsFloat64(); err != nil || v != -2500 {
			t.Fatalf("AsFloat64(-2.5E+3) = (%v, %v)", v, err)
		}
	}
	for _, raw := range []string{"1e309", "-1e309", "true"} {
		n, _ := Parse([]byte(raw), 4)
		if _, err := n.AsFloat64(); err == nil {
			t.Fatalf("AsFloat64(%q) expected error", raw)
		}
	}
}

func TestParseDepthLimits(t *testing.T) {
	// 顶层标量在 maxDepth=0 时合法，容器被拒绝；负 maxDepth 直接拒绝。
	if n, err := Parse([]byte(`"ok"`), 0); err != nil || n.Depth != 0 {
		t.Fatalf("scalar at maxDepth=0 failed: node=%+v err=%v", n, err)
	}
	if _, err := Parse([]byte(`{}`), 0); err == nil {
		t.Fatal("object at maxDepth=0 must fail")
	}
	if _, err := Parse([]byte(`1`), -1); err == nil {
		t.Fatal("negative maxDepth must fail")
	}

	depth4Arr := strings.Repeat("[", 4) + strings.Repeat("]", 4)
	if _, err := Parse([]byte(depth4Arr), 4); err != nil {
		t.Fatalf("array depth 4 should pass maxDepth 4: %v", err)
	}
	if _, err := Parse([]byte(depth4Arr), 3); err == nil {
		t.Fatal("array depth 4 must fail maxDepth 3")
	}

	depth4Obj := strings.Repeat(`{"a":`, 4) + `1` + strings.Repeat(`}`, 4)
	if _, err := Parse([]byte(depth4Obj), 4); err != nil {
		t.Fatalf("object depth 4 should pass maxDepth 4: %v", err)
	}
	if _, err := Parse([]byte(depth4Obj), 3); err == nil {
		t.Fatal("object depth 4 must fail maxDepth 3")
	}
}

func TestEqualSemantics(t *testing.T) {
	mustParse := func(s string) *Node {
		t.Helper()
		n, err := Parse([]byte(s), 16)
		if err != nil {
			t.Fatalf("Parse(%q) failed: %v", s, err)
		}
		return n
	}

	if !Equal(nil, nil) {
		t.Fatal("Equal(nil, nil) must be true")
	}
	if Equal(nil, mustParse("null")) || Equal(mustParse("null"), nil) {
		t.Fatal("Equal(nil, non-nil) must be false")
	}

	equalPairs := [][2]string{
		{`null`, `null`},
		{`true`, `true`},
		{`"abc"`, `"\u0061bc"`},
		{`1`, `1.0`},
		{`1`, `1e0`},
		{`-0`, `0`},
		{`0`, `0.0`},
		{`9007199254740993`, `9007199254740993`},
		{`18446744073709551615`, `18446744073709551615`},
		{`{"a":1,"b":[2,{"x":true,"y":null}]}`, `{"b":[2.0,{"y":null,"x":true}],"a":1e0}`},
	}
	for _, pair := range equalPairs {
		if !Equal(mustParse(pair[0]), mustParse(pair[1])) {
			t.Fatalf("expected Equal(%s, %s) == true", pair[0], pair[1])
		}
	}

	unequalPairs := [][2]string{
		{`1`, `"1"`},
		{`null`, `false`},
		{`true`, `false`},
		{`"a"`, `"b"`},
		{`9007199254740992`, `9007199254740993`},
		{`18446744073709551614`, `18446744073709551615`},
		{`1e309`, `1e309`},
		{`[1,2]`, `[2,1]`},
		{`[1]`, `[1,2]`},
		{`{"a":1}`, `{"a":1,"b":2}`},
		{`{"a":1}`, `{"b":1}`},
		{`{"a":1}`, `{"a":2}`},
	}
	for _, pair := range unequalPairs {
		if Equal(mustParse(pair[0]), mustParse(pair[1])) {
			t.Fatalf("expected Equal(%s, %s) == false", pair[0], pair[1])
		}
	}
}

func TestToAny(t *testing.T) {
	if v, err := (*Node)(nil).ToAny(); err != nil || v != nil {
		t.Fatalf("nil ToAny = (%v, %v), want (nil, nil)", v, err)
	}
	n, err := Parse([]byte(`{"n":null,"b":true,"s":"ok","num":12.5,"arr":[1,"x",false]}`), 8)
	if err != nil {
		t.Fatalf("Parse failed: %v", err)
	}
	got, err := n.ToAny()
	if err != nil {
		t.Fatalf("ToAny failed: %v", err)
	}
	want := map[string]any{
		"n":   nil,
		"b":   true,
		"s":   "ok",
		"num": float64(12.5),
		"arr": []any{float64(1), "x", false},
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("ToAny mismatch:\ngot:  %#v\nwant: %#v", got, want)
	}

	overflow, err := Parse([]byte(`{"bad":[1e309]}`), 8)
	if err != nil {
		t.Fatalf("Parse overflow literal failed: %v", err)
	}
	if _, err := overflow.ToAny(); err == nil {
		t.Fatal("ToAny must reject non-finite float64 overflow")
	}
}

func TestObjectHelpersAndFieldReader(t *testing.T) {
	n, err := Parse([]byte(`{"id":"p1","flag":true,"tags":["a","b"],"count":7,"meta":{"k":1},"items":[{"v":"x"},{"v":"y"}]}`), 8)
	if err != nil {
		t.Fatalf("Parse failed: %v", err)
	}
	if err := n.CheckObjectFields([]string{"id"}, []string{"flag", "tags", "count", "meta", "items"}); err != nil {
		t.Fatalf("CheckObjectFields valid failed: %v", err)
	}
	if err := n.CheckObjectFields([]string{"id", "missing"}, []string{"flag", "tags", "count", "meta", "items"}); err == nil {
		t.Fatal("CheckObjectFields should reject missing required field")
	}
	if err := n.CheckObjectFields([]string{"id"}, nil); err == nil {
		t.Fatal("CheckObjectFields should reject unknown field")
	}
	nullObj, _ := Parse([]byte(`{"id":null}`), 4)
	if err := nullObj.CheckObjectFields([]string{"id"}, nil); err == nil {
		t.Fatal("CheckObjectFields should reject null field")
	}

	r := FieldReader{Node: n}
	if id := r.ReqStr("id"); id != "p1" {
		t.Fatalf("ReqStr = %q", id)
	}
	if opt := r.OptStr("absent"); opt != "" {
		t.Fatalf("OptStr absent = %q", opt)
	}
	if !r.OptBool("flag") {
		t.Fatal("OptBool(flag) expected true")
	}
	if tags := r.OptStrs("tags"); !reflect.DeepEqual(tags, []string{"a", "b"}) {
		t.Fatalf("OptStrs = %v", tags)
	}
	if meta := r.RawMax("meta", true, true, 32); string(meta) != `{"k":1}` {
		t.Fatalf("RawMax(meta) = %q", string(meta))
	}
	if r.Err != nil {
		t.Fatalf("unexpected FieldReader.Err: %v", r.Err)
	}
	if v, ok, err := n.OptInt64("count"); err != nil || !ok || v != 7 {
		t.Fatalf("OptInt64(count) = (%d, %v, %v)", v, ok, err)
	}

	// 验证 RawMax 字节上限与错误锁存。
	r2 := FieldReader{Node: n}
	_ = r2.RawMax("meta", true, true, 4)
	if r2.Err == nil {
		t.Fatal("RawMax should reject value exceeding maxBytes")
	}
	firstErr := r2.Err
	_ = r2.ReqStr("absent")
	if r2.Err != firstErr {
		t.Fatal("FieldReader must latch first error")
	}

	items, err := DecodeArrayField(n, "items", func(elem *Node) (string, error) {
		return elem.ReqString("v")
	})
	if err != nil || !reflect.DeepEqual(items, []string{"x", "y"}) {
		t.Fatalf("DecodeArrayField = (%v, %v)", items, err)
	}
	if missing, err := DecodeArrayField(n, "none", func(elem *Node) (string, error) {
		return elem.AsString()
	}); err != nil || missing != nil {
		t.Fatalf("DecodeArrayField missing = (%v, %v)", missing, err)
	}
	if _, err := DecodeArrayField(n, "meta", func(elem *Node) (string, error) {
		return elem.AsString()
	}); err == nil {
		t.Fatal("DecodeArrayField on non-array must fail")
	}
}
