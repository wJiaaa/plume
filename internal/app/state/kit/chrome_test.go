// chrome_test.go 覆盖三端普通、全屏与 Linux 左侧窗口按钮下的 WindowChrome 占位计算契约。
package kit

import (
	"runtime"
	"testing"

	"github.com/egoist/mygo/ui"
)

func TestResolveWindowChrome(t *testing.T) {
	cases := []struct {
		name string
		goos string
		bar  ui.TitleBar
		want WindowChrome
	}{
		{
			name: "mac-normal",
			goos: "darwin",
			bar:  ui.TitleBar{Height: 40, Left: 72, Bottom: 27, ControlsLeft: 12},
			want: WindowChrome{LeftInset: 72, RightInset: 0, NavStartX: 82, CustomButtons: false},
		},
		{
			name: "mac-fullscreen",
			goos: "darwin",
			bar:  ui.TitleBar{},
			want: WindowChrome{LeftInset: 0, RightInset: 0, NavStartX: 12, CustomButtons: false},
		},
		{
			name: "windows-normal",
			goos: "windows",
			bar:  ui.TitleBar{},
			want: WindowChrome{LeftInset: 0, RightInset: 138, NavStartX: 12, CustomButtons: true},
		},
		{
			name: "windows-ignores-bar-insets",
			goos: "windows",
			bar:  ui.TitleBar{Height: 40, Left: 20, Right: 100, Bottom: 40},
			want: WindowChrome{LeftInset: 0, RightInset: 138, NavStartX: 12, CustomButtons: true},
		},
		{
			name: "linux-buttons-right",
			goos: "linux",
			bar:  ui.TitleBar{Height: 40, Right: 110, Bottom: 40},
			want: WindowChrome{LeftInset: 0, RightInset: 110, NavStartX: 12, CustomButtons: false},
		},
		{
			name: "linux-buttons-left",
			goos: "linux",
			bar:  ui.TitleBar{Height: 40, Left: 110, Bottom: 40},
			want: WindowChrome{LeftInset: 110, RightInset: 0, NavStartX: 120, CustomButtons: false},
		},
		{
			name: "linux-fullscreen-no-buttons",
			goos: "linux",
			bar:  ui.TitleBar{},
			want: WindowChrome{LeftInset: 0, RightInset: 0, NavStartX: 12, CustomButtons: false},
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := ResolveWindowChrome(tc.goos, tc.bar); got != tc.want {
				t.Fatalf("ResolveWindowChrome(%q, %+v) = %+v, want %+v", tc.goos, tc.bar, got, tc.want)
			}
		})
	}

	bar := ui.TitleBar{Height: 40, Left: 72, Right: 110}
	if got, want := ResolveWindowChrome("", bar), ResolveWindowChrome(runtime.GOOS, bar); got != want {
		t.Fatalf("empty goos should default to runtime.GOOS (%s): got %+v want %+v", runtime.GOOS, got, want)
	}
}
