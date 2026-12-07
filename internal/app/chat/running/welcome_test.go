package running

import (
	"testing"
	"time"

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

func TestGreetingForLocalizedTimeOfDay(t *testing.T) {
	zh := locales.In("zh-Hans")
	en := locales.In("en")
	at := func(hour int) time.Time { return time.Date(2026, 12, 7, hour, 30, 0, 0, time.Local) }

	cases := []struct {
		hour    int
		zhNamed string
		zhAnon  string
		enNamed string
		enAnon  string
	}{
		{2, "夜深了 Kittors，今天想做点什么？", "夜深了，今天想做点什么？", "Up late Kittors, what should we build today?", "Up late, what should we build today?"},
		{7, "早上好 Kittors，今天想做点什么？", "早上好，今天想做点什么？", "Good morning Kittors, what should we build today?", "Good morning, what should we build today?"},
		{10, "上午好 Kittors，今天想做点什么？", "上午好，今天想做点什么？", "Good morning Kittors, what should we build today?", "Good morning, what should we build today?"},
		{12, "中午好 Kittors，今天想做点什么？", "中午好，今天想做点什么？", "Good afternoon Kittors, what should we build today?", "Good afternoon, what should we build today?"},
		{15, "下午好 Kittors，今天想做点什么？", "下午好，今天想做点什么？", "Good afternoon Kittors, what should we build today?", "Good afternoon, what should we build today?"},
		{21, "晚上好 Kittors，今天想做点什么？", "晚上好，今天想做点什么？", "Good evening Kittors, what should we build today?", "Good evening, what should we build today?"},
	}

	for _, tc := range cases {
		now := at(tc.hour)
		if got := GreetingFor(zh, "Kittors", now); got != tc.zhNamed {
			t.Fatalf("hour=%d 中文带用户名不符：got=%q want=%q", tc.hour, got, tc.zhNamed)
		}
		if got := GreetingFor(zh, "", now); got != tc.zhAnon {
			t.Fatalf("hour=%d 中文空用户名不符：got=%q want=%q", tc.hour, got, tc.zhAnon)
		}
		if got := GreetingFor(en, "Kittors", now); got != tc.enNamed {
			t.Fatalf("hour=%d 英文带用户名不符：got=%q want=%q", tc.hour, got, tc.enNamed)
		}
		if got := GreetingFor(en, "  ", now); got != tc.enAnon {
			t.Fatalf("hour=%d 英文空用户名不符：got=%q want=%q", tc.hour, got, tc.enAnon)
		}
	}
}
