package running

import (
	"testing"

	"plume/internal/infra/locales"
)

func TestFormatWelcomeUserName(t *testing.T) {
	cases := []struct {
		displayName string
		username    string
		want        string
	}{
		{"Kittors", "kittors", "Kittors"},
		{"Kittors Wang", "kittors", "Kittors"},
		{"Alice Smith,,,", "alice", "Alice"},
		{"", "kittors", "Kittors"},
		{"", `CORP\jane`, "Jane"},
		{"", "myDev", "myDev"},
		{"张小明", "xiaoming", "张小明"},
		{"  ", "  ", ""},
	}
	for _, tc := range cases {
		if got := formatWelcomeUserName(tc.displayName, tc.username); got != tc.want {
			t.Errorf("formatWelcomeUserName(%q, %q) = %q, want %q", tc.displayName, tc.username, got, tc.want)
		}
	}
}

func TestGreetingForNameLocalized(t *testing.T) {
	zh := locales.In("zh-Hans")
	if got := GreetingForName(zh, "Kittors"); got != "嗨 Kittors，今天想做点什么？" {
		t.Fatalf("中文带用户名问候不符：%q", got)
	}
	if got := GreetingForName(zh, ""); got != "今天想做点什么？" {
		t.Fatalf("中文空用户名回退不符：%q", got)
	}

	en := locales.In("en")
	if got := GreetingForName(en, "Kittors"); got != "Hey Kittors, what should we build today?" {
		t.Fatalf("英文带用户名问候不符：%q", got)
	}
	if got := GreetingForName(en, "  "); got != "What should we build today?" {
		t.Fatalf("英文空用户名回退不符：%q", got)
	}
}
