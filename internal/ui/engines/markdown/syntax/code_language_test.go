package syntax

import "testing"

func TestCodeLanguageUsesOnlyRealMyGoLanguages(t *testing.T) {
	for _, lang := range []string{"go", "javascript", "tsx", "python", "rust", "yaml", "diff"} {
		if CodeLanguage(lang) == nil {
			t.Errorf("language %q should use a MyGo tokenizer", lang)
		}
	}
}

func TestCodeLanguageDoesNotImpersonateUnsupportedLanguages(t *testing.T) {
	for _, lang := range []string{"powershell", "perl", "groovy", "haskell", "julia", "clojure", "tex", "nginx", "cmake"} {
		if CodeLanguage(lang) != nil {
			t.Errorf("unsupported language %q must remain plain text", lang)
		}
	}
}
