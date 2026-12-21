package bots

import (
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"plume/internal/infra/locales"
	"plume/internal/ui/atoms/primitive"
	"plume/internal/ui/engines/pluginsurface"
)

// fakeListRow 替身宿主的 ListRow：只画可点的名称、悬停提示文字与时分，右键转给 OnMenu；外观由真宿主的会话行负责。
// listRows 记下最近一次画出的每一行，测试借它直接调行上的拖拽、置顶与归档回调。
var listRows = map[string]pluginsurface.ListRowSpec{}

func fakeListRow(spec pluginsurface.ListRowSpec) {
	listRows[spec.Key] = spec
	row := primitive.ClickableBox(primitive.ClickableBoxSpec{
		Key: spec.Key, Label: spec.Title, Tone: primitive.ToneBare, OnClick: spec.OnClick,
		Children: func(primitive.InteractiveState) {
			ui.Row().Children(func() {
				if spec.Leading != nil {
					spec.Leading()
				}
				ui.Text(spec.Title)
				if spec.Tooltip != nil {
					ui.Text(spec.Tooltip)
				}
				// 悬停卡片的项目与摘要直接画在行里，测试不用等卡片弹出。
				if spec.Card != nil {
					ui.Text(func() string { return spec.Card().Folder })
					ui.Text(func() string { return spec.Card().Summary })
				}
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

// 右键菜单的「重命名」与会话列表一致：框里先填现在的名字，保存后写回拍档；空名不保存。
func TestSidebarRowRenameFromMenu(t *testing.T) {
	m := locales.In("zh-Hans")
	bridge := newFakeBridge(seedBot("b000000000001", "Alpha", "fox", "s-a", testNow.UnixMilli()))
	e := newBotsEnv(t, bridge, newFakeHost())
	if err := e.tt.RightClick("Alpha"); err != nil {
		t.Fatalf("右键失败: %v", err)
	}
	e.settle()
	e.click(m.SessionMenuRename())
	if got := e.fieldValue(m.SessionMenuRename()); got != "Alpha" {
		t.Fatalf("改名框应先填上现在的名字，got=%q", got)
	}
	e.focusField(m.SessionMenuRename())
	e.tt.Type("2")
	e.click(m.CommonSave())
	if got := bridge.lastArgs(rpcUpdate); got["name"] != "Alpha2" {
		t.Fatalf("保存应把新名字写到拍档上：%v", got)
	}
	if _, open := e.tt.AccessByRole(ui.RoleTextField, m.SessionMenuRename()); open {
		t.Fatal("保存后改名框应关闭")
	}
	e.assertClean()
}
