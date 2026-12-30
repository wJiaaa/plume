// snapshots_test.go 验证 Omnibox 2bA 单轨输入解析与单行文本清洗的边界行为。
package browserdata

import (
	"errors"
	"testing"
)

func TestResolveOmniboxInputSingleSource(t *testing.T) {
	st := DefaultBrowserSettings()
	st.CustomSearchEngines = []SearchEnginePreset{{ID: "eng-kagi", Name: "Kagi", Template: "https://kagi.com/search?q=%s"}}
	st.SearchEngine = "eng-kagi"

	blockedErr := errors.New("scheme blocked")
	validator := func(raw string) error {
		if raw == "" || raw == "javascript:alert(1)" {
			return blockedErr
		}
		return nil
	}

	if _, err := ResolveOmniboxInput(st, "   ", validator); !errors.Is(err, blockedErr) {
		t.Fatalf("empty input err = %v, want %v", err, blockedErr)
	}
	if _, err := ResolveOmniboxInput(st, "javascript:alert(1)", validator); !errors.Is(err, blockedErr) {
		t.Fatalf("blocked scheme err = %v, want %v", err, blockedErr)
	}
	if got, err := ResolveOmniboxInput(st, "./report.html", validator); err != nil || got != "./report.html" {
		t.Fatalf("local path = (%q, %v)", got, err)
	}
	if got, err := ResolveOmniboxInput(st, "localhost:3000/app", validator); err != nil || got != "http://localhost:3000/app" {
		t.Fatalf("bare localhost = (%q, %v)", got, err)
	}
	if got, err := ResolveOmniboxInput(st, "example.com/docs", validator); err != nil || got != "https://example.com/docs" {
		t.Fatalf("bare domain = (%q, %v)", got, err)
	}
	if got, err := ResolveOmniboxInput(st, "plume browser", validator); err != nil || got != "https://kagi.com/search?q=plume+browser" {
		t.Fatalf("search query = (%q, %v)", got, err)
	}
}

func TestSanitizeSingleLine(t *testing.T) {
	got := SanitizeSingleLine("  hello\t\n\r world\x7f  ", 8)
	if got != "hello wo" {
		t.Fatalf("SanitizeSingleLine = %q, want %q", got, "hello wo")
	}
	if full := SanitizeSingleLine("a\tb\nc", 0); full != "a b c" {
		t.Fatalf("SanitizeSingleLine unlimited = %q, want %q", full, "a b c")
	}
}
