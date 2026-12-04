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
		{
			name:     "GITHUB_TOKEN env assignment",
			input:    "GITHUB_TOKEN=custom_gh_tok_123456789 echo ok",
			mustHide: "custom_gh_tok_123456789",
			mustKeep: "GITHUB_TOKEN=[secret] echo ok",
		},
		{
			name:     "WEBHOOK_SECRET env assignment",
			input:    "WEBHOOK_SECRET=whsec_9876543210abcdef",
			mustHide: "whsec_9876543210abcdef",
			mustKeep: "WEBHOOK_SECRET=[secret]",
		},
		{
			name:     "JSON token and secret keys",
			input:    `{"token":"tok-val-998877","secret":"sec-val-112233","githubToken":"cam-tok-445566","webhookSecret":"cam-sec-778899"}`,
			mustHide: "tok-val-998877",
			mustKeep: `"token":"[secret]"`,
		},
		{
			name:     "Brave X-Subscription-Token header",
			input:    "X-Subscription-Token: brave-sub-secret-123456",
			mustHide: "brave-sub-secret-123456",
			mustKeep: "[secret]",
		},
		{
			name:     "URL query token and secret keep delimiter and closing paren",
			input:    "Refused (https://api.example.com/v1?token=mysecret999&q=golang)",
			mustHide: "mysecret999",
			mustKeep: "(https://api.example.com/v1?token=[secret]&q=golang)",
		},
		{
			name:     "Ordinary words and short tokens not falsely redacted",
			input:    "max_tokens=123456 token_count=654321 tokenizer=cl100k_base betoken=abcdef123 token=short secret=false",
			mustHide: "",
			mustKeep: "max_tokens=123456 token_count=654321 tokenizer=cl100k_base betoken=abcdef123 token=short secret=false",
		},
		{
			name:     "URL path ending in /secret inside quoted error not misredacted",
			input:    `Get "http://example.com/secret": Refused: blocked`,
			mustHide: "",
			mustKeep: `Get "http://example.com/secret": Refused: blocked`,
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

	// 单独校验 JSON 多个敏感键全数脱敏。
	jsonOut := Text(`{"token":"tok-val-998877","secret":"sec-val-112233","githubToken":"cam-tok-445566","webhookSecret":"cam-sec-778899"}`)
	for _, hidden := range []string{"tok-val-998877", "sec-val-112233", "cam-tok-445566", "cam-sec-778899"} {
		if strings.Contains(jsonOut, hidden) {
			t.Errorf("JSON 密钥 %q 未脱敏：got=%q", hidden, jsonOut)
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
					"data":           "ordinary payload",
					"apiKey":         "plain-secret-value",
					"token":          "plain-token-123",
					"github_token":   "plain-gh-token",
					"webhook_secret": "plain-wh-secret",
					"webhookSecret":  "plain-camel-secret",
					"max_tokens":     "4096",
					"tokenizer":      "cl100k_base",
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
	if tu["data"] != "ordinary payload" || tu["max_tokens"] != "4096" || tu["tokenizer"] != "cl100k_base" {
		t.Fatalf("普通工具参数字段不应被误清：%#v", tu)
	}
	for _, k := range []string{"apiKey", "token", "github_token", "webhook_secret", "webhookSecret"} {
		if tu[k] != Placeholder {
			t.Fatalf("敏感键 %s 应脱敏：%#v", k, tu)
		}
	}
}
