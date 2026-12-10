package llm

import (
	"encoding/json"
	"testing"
)

func TestCanonicalToolArgumentsContract(t *testing.T) {
	// 与重构前 compaction.canonicalJSONString / guard.canonicalJSONBytes 冻结的逐字节输出对照。
	cases := []struct {
		name string
		raw  string
		want string
	}{
		{name: "object_keys_reordered", raw: `{"b":2,"a":1}`, want: `{"a":1,"b":2}`},
		{name: "object_keys_ordered", raw: `{"a":1,"b":2}`, want: `{"a":1,"b":2}`},
		{name: "object_keys_with_whitespace", raw: "  { \"b\" : 2 , \"a\" : 1 }  ", want: `{"a":1,"b":2}`},
		{
			name: "nested_object_keys_reordered",
			raw:  `{"z":{"d":4,"c":3},"a":[{"y":2,"x":1},{"n":false,"m":null}]}`,
			want: `{"a":[{"x":1,"y":2},{"m":null,"n":false}],"z":{"c":3,"d":4}}`,
		},
		{
			name: "nested_object_keys_ordered",
			raw:  `{"a":[{"x":1,"y":2},{"m":null,"n":false}],"z":{"c":3,"d":4}}`,
			want: `{"a":[{"x":1,"y":2},{"m":null,"n":false}],"z":{"c":3,"d":4}}`,
		},
		{name: "array_order_1_2", raw: `[1,2]`, want: `[1,2]`},
		{name: "array_order_2_1", raw: `[2,1]`, want: `[2,1]`},
		{name: "nested_array_order_1_2", raw: `{"arr":[1,2]}`, want: `{"arr":[1,2]}`},
		{name: "nested_array_order_2_1", raw: `{"arr":[2,1]}`, want: `{"arr":[2,1]}`},
		{name: "null_literal", raw: `null`, want: `null`},
		{name: "null_with_whitespace", raw: "  null  ", want: `null`},
		{name: "empty_string", raw: ``, want: `{}`},
		{name: "whitespace_only", raw: "   \n\t ", want: `{}`},
		{name: "empty_object", raw: `{}`, want: `{}`},
		{name: "empty_array", raw: `[]`, want: `[]`},
		{name: "invalid_json_trimmed", raw: "  {broken  ", want: `{broken`},
		{name: "trailing_tokens_invalid_trimmed", raw: "  {\"a\":1} {\"b\":2}  ", want: `{"a":1} {"b":2}`},
		{name: "number_int_1", raw: `1`, want: `1`},
		{name: "number_float_1_0", raw: `1.0`, want: `1`},
		{name: "number_exp_1e0", raw: `1e0`, want: `1`},
		{name: "object_number_1", raw: `{"n":1}`, want: `{"n":1}`},
		{name: "object_number_1_0", raw: `{"n":1.0}`, want: `{"n":1}`},
		{name: "object_number_1e0", raw: `{"n":1e0}`, want: `{"n":1}`},
		{name: "number_neg_zero", raw: `-0`, want: `-0`},
		{name: "number_zero_float", raw: `0.0`, want: `0`},
		{name: "number_exp_large", raw: `1e21`, want: `1e+21`},
		{name: "number_exp_small", raw: `1e-7`, want: `1e-7`},
		{name: "int_2_pow_53", raw: `9007199254740992`, want: `9007199254740992`},
		{name: "int_2_pow_53_plus_1_frozen_float64", raw: `9007199254740993`, want: `9007199254740992`},
		{name: "object_int_2_pow_53", raw: `{"id":9007199254740992}`, want: `{"id":9007199254740992}`},
		{name: "object_int_2_pow_53_plus_1_frozen_float64", raw: `{"id":9007199254740993}`, want: `{"id":9007199254740992}`},
		{name: "huge_int_frozen_float64", raw: `12345678901234567890`, want: `12345678901234567000`},
		{name: "object_huge_int_frozen_float64", raw: `{"id":12345678901234567890}`, want: `{"id":12345678901234567000}`},
		{name: "overflow_float64_preserved_trimmed", raw: "  1e309  ", want: `1e309`},
		{name: "html_escape_and_key_order", raw: `{"b":"<tag>&x>y","a":"line\n2"}`, want: `{"a":"line\n2","b":"\u003ctag\u003e\u0026x\u003ey"}`},
		{name: "scalar_string", raw: `"hello"`, want: `"hello"`},
		{name: "scalar_bool_true", raw: `true`, want: `true`},
		{name: "scalar_bool_false", raw: `false`, want: `false`},
		{name: "duplicate_key_last_wins", raw: `{"a":1,"a":2}`, want: `{"a":2}`},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := CanonicalToolArguments(tc.raw); got != tc.want {
				t.Fatalf("CanonicalToolArguments(%q) = %q, want %q", tc.raw, got, tc.want)
			}
		})
	}

	// 核心等价与区分关系断言。
	if CanonicalToolArguments(`{"b":2,"a":1}`) != CanonicalToolArguments(`{"a":1,"b":2}`) {
		t.Fatal("键换序对象规范化后应相等")
	}
	if CanonicalToolArguments(`[1,2]`) == CanonicalToolArguments(`[2,1]`) {
		t.Fatal("数组换序后规范化结果必须保持不等")
	}
	if CanonicalToolArguments(`{"arr":[1,2]}`) == CanonicalToolArguments(`{"arr":[2,1]}`) {
		t.Fatal("对象内数组换序后规范化结果必须保持不等")
	}
	if CanonicalToolArguments(`null`) == CanonicalToolArguments(``) {
		t.Fatal("null 应保留为 null，不能与空白输入 {} 混淆")
	}
	if CanonicalToolArguments(`null`) == CanonicalToolArguments("   \n\t ") {
		t.Fatal("null 不能与纯空白输入混淆")
	}
}

func TestParseAndReplayToolArgumentsContractUnchanged(t *testing.T) {
	// ParseToolArguments 保持发送解析契约：保留合法对象原始键序、空串与 null 归一化为 {}、解包双重编码、标记畸形截断。
	rawObj, malformed := ParseToolArguments(`{"b":2,"a":1}`)
	if malformed || string(rawObj) != `{"b":2,"a":1}` {
		t.Fatalf("ParseToolArguments 不应重排合法对象键序：got=(%q, %v)", string(rawObj), malformed)
	}
	for _, emptyLike := range []string{"", "   ", "null", " null "} {
		got, bad := ParseToolArguments(emptyLike)
		if bad || string(got) != `{}` {
			t.Fatalf("ParseToolArguments(%q) 应返回 ({}, false)，got=(%q, %v)", emptyLike, string(got), bad)
		}
	}
	unwrapped, bad := ParseToolArguments(`"{\"b\":2,\"a\":1}"`)
	if bad || string(unwrapped) != `{"b":2,"a":1}` {
		t.Fatalf("ParseToolArguments 应兼容双重编码对象：got=(%q, %v)", string(unwrapped), bad)
	}
	if got, bad := ParseToolArguments(`{"path":"a.go`); !bad || string(got) != `{}` {
		t.Fatalf("ParseToolArguments 应对截断 JSON 返回 ({}, true)，got=(%q, %v)", string(got), bad)
	}

	// ReplayToolArguments 保持回放前缀字节一致，畸形时退回 {}。
	replayed := ReplayToolArguments(Content{
		RawInput: `{"b":2,"a":1}`,
		Input:    json.RawMessage(`{"a":1,"b":2}`),
	})
	if string(replayed) != `{"b":2,"a":1}` {
		t.Fatalf("ReplayToolArguments 应保留未畸形 RawInput 原始字节序，got=%q", string(replayed))
	}
	fallback := ReplayToolArguments(Content{
		RawInput:       `{"broken`,
		InputMalformed: true,
	})
	if string(fallback) != `{}` {
		t.Fatalf("ReplayToolArguments 遇到畸形标记时应退回 {}，got=%q", string(fallback))
	}
}
