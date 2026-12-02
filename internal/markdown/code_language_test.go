package markdown

import "testing"

func TestCodeLanguageUsesOnlyRealMyGoLanguages(t *testing.T) {
	for _, lang := range []string{"go", "javascript", "tsx", "python", "rust", "yaml", "diff"} {
		if codeLanguage(lang) == nil {
			t.Errorf("language %q should use a MyGo tokenizer", lang)
		}
	}
}

func TestCodeLanguageDoesNotImpersonateUnsupportedLanguages(t *testing.T) {
	for _, lang := range []string{"powershell", "perl", "groovy", "haskell", "julia", "clojure", "tex", "nginx", "cmake"} {
		if codeLanguage(lang) != nil {
			t.Errorf("unsupported language %q must remain plain text", lang)
		}
	}
}
