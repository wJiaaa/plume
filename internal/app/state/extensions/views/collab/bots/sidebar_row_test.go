package bots

import (
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"plume/internal/ui/atoms/primitive"
	"plume/internal/ui/engines/pluginsurface"
)

// fakeListRow 替身宿主的 ListRow：只画可点的名称、悬停提示文字与时分，右键转给 OnMenu；外观由真宿主的会话行负责。
func fakeListRow(spec pluginsurface.ListRowSpec) {
	row := primitive.ClickableBox(primitive.ClickableBoxSpec{
		Key: spec.Key, Label: spec.Title, Tone: primitive.ToneBare, OnClick: spec.OnClick,
		Children: func(primitive.InteractiveState) {
			ui.Row().Children(func() {
				if spec.Leading != nil {
					spec.Leading()
				}
				ui.Text(spec.Title)
				ui.Text(spec.Tooltip)
				ui.Text(func() string {
					if ms := spec.UpdatedAt(); ms > 0 {
						return time.UnixMilli(ms).Format("15:04")
					}
					return ""
				})
			})
		},
	})
	row.OnPointer(func(ev ui.PointerEvent) {
		if ev.Kind == ui.PointerPress && ev.Button == 1 && spec.OnMenu != nil {
			spec.OnMenu(ev.Window)
		}
	})
}

// 拍档与群的状态按「等你确认 > 回复中 > 出错 > 未读」映射成会话行同款的状态点。
func TestListStatusFollowsSessionRowOrder(t *testing.T) {
	cases := []struct {
		st     rowStatus
		unread bool
		want   pluginsurface.RowStatus
	}{
		{statusAwaiting, true, pluginsurface.RowWaiting},
		{statusReplying, true, pluginsurface.RowRunning},
		{statusFailed, true, pluginsurface.RowFailed},
		{statusIdle, true, pluginsurface.RowUnread},
		{statusIdle, false, pluginsurface.RowIdle},
	}
	for _, c := range cases {
		if got := listStatus(c.st, c.unread); got != c.want {
			t.Fatalf("listStatus(%v,%v)=%v want %v", c.st, c.unread, got, c.want)
		}
	}
}
