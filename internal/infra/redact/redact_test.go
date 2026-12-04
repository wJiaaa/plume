package redact

import (
	"strings"
	"testing"
)

func TestTextRedactsAllSecretPatterns(t *testing.T) {
	cases := []struct {
		name     string
		input    string
		mustHide string
		mustKeep string
	}{
		{
			name:     "OpenAI key in bash command",
			input:    "OPENAI_API_KEY=sk-proj-abc1234567890XYZ987654321 curl https://api.openai.com/v1/models",
			mustHide: "sk-proj-abc1234567890XYZ987654321",
			mustKeep: "https://api.openai.com/v1/models",
		},
		{
			name:     "Anthropic key",
			input:    "export ANTHROPIC_API_KEY='sk-ant-api03-abcdefghijklmnopqrstuvwx'",
			mustHide: "sk-ant-api03-abcdefghijklmnopqrstuvwx",
			mustKeep: "ANTHROPIC_API_KEY",
		},
		{
			name:     "GitHub PAT and Bearer",
			input:    "Authorization: Bearer ghp_1234567890abcdefghijklmno",
			mustHide: "ghp_1234567890abcdefghijklmno",
			mustKeep: "Authorization: Bearer",
		},
		{
			name:     "URL embedded credentials",
			input:    "git clone https://alice:superSecretPass@github.com/org/repo.git",
			mustHide: "superSecretPass",
			mustKeep: "https://alice:[secret]@github.com/org/repo.git",
		},
		{
			name:     "AWS access key",
			input:    "aws_key=AKIAIOSFODNN7EXAMPLE",
			mustHide: "AKIAIOSFODNN7EXAMPLE",
			mustKeep: "[secret]",
		},
		{
			name:     "JWT token",
			input:    "tok=eyJhbGciOiJIUzI1NiJ9.eyJzdWIiOiIxMjM0NTY3ODkwIn0.dozjgNryP4J3jVmNHl0w5N_XgL0n3I9PlFUP0THsR8U",
			mustHide: "eyJhbGciOiJIUzI1NiJ9",
			mustKeep: "[secret]",
		},
		{
			name:     "PEM private key",
			input:    "key:\n-----BEGIN RSA PRIVATE KEY-----\nMIIEowIBAAKCAQEA12345\n-----END RSA PRIVATE KEY-----\nend",
			mustHide: "MIIEowIBAAKCAQEA12345",
			mustKeep: "end",
		},
		{
			name:     "Env var reference preserved",
			input:    "API_KEY=$MY_KEY echo ok",
			mustHide: "",
			mustKeep: "API_KEY=$MY_KEY",
		},
	}

	for _, tc := range cases {
		got := Text(tc.input)
		if tc.mustHide != "" && strings.Contains(got, tc.mustHide) {
			t.Errorf("[%s] 密钥未脱敏：got=%q", tc.name, got)
		}
		if tc.mustKeep != "" && !strings.Contains(got, tc.mustKeep) {
			t.Errorf("[%s] 预期保留内容丢失：want=%q got=%q", tc.name, tc.mustKeep, got)
		}
	}
}

func TestSanitizeDiagnosticMapPreservesToolDataAndStripsMediaAndThinking(t *testing.T) {
	raw := map[string]any{
		"messages": []any{
			map[string]any{
				"type":     "image",
				"mimeType": "image/png",
				"media":    "abc.png",
				"data":     "iVBORw0KGgoAAAANSUhEUg==",
			},
			map[string]any{
				"type":      "thinking",
				"thinking":  "reasoning text",
				"signature": "sig-secret-123",
				"encrypted": "enc-blob",
			},
			map[string]any{
				"type": "tool_use",
				"name": "write",
				"input": map[string]any{
					"data":   "ordinary payload",
					"apiKey": "plain-secret-value",
				},
			},
		},
	}

	got := SanitizeDiagnosticMap(raw).(map[string]any)
	msgs := got["messages"].([]any)

	img := msgs[0].(map[string]any)
	if img["data"] != "" || img["media"] != "abc.png" {
		t.Fatalf("image data 应清空且保留 media：%#v", img)
	}
	th := msgs[1].(map[string]any)
	if _, hasSig := th["signature"]; hasSig {
		t.Fatalf("thinking.signature 应清除：%#v", th)
	}
	if _, hasEnc := th["encrypted"]; hasEnc {
		t.Fatalf("thinking.encrypted 应清除：%#v", th)
	}
	tu := msgs[2].(map[string]any)["input"].(map[string]any)
	if tu["data"] != "ordinary payload" {
		t.Fatalf("普通工具参数 data 字段不应被误清：%#v", tu)
	}
	if tu["apiKey"] != Placeholder {
		t.Fatalf("敏感键 apiKey 应脱敏：%#v", tu)
	}
}
