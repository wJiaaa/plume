package bots

import (
	"slices"
	"testing"
	"time"

	"plume/internal/infra/locales"
)

// 左栏排序：置顶在前；同一段里没拖过的在前、按最近活动倒序，拖过的按拖出来的位置；归档的群不进主列表。
func TestSidebarOrderPinnedThenDraggedThenRecent(t *testing.T) {
	at := func(d time.Duration) int64 { return testNow.Add(-d).UnixMilli() }
	bots := []botRecord{
		{ID: "late", CreatedAt: at(3 * time.Hour)},
		{ID: "second", Order: 2, CreatedAt: at(time.Minute)},
		{ID: "pin", Pinned: true, Order: 5, CreatedAt: at(5 * time.Hour)},
		{ID: "first", Order: 1, CreatedAt: at(2 * time.Hour)},
		{ID: "fresh", CreatedAt: at(time.Hour)},
	}
	none := func(string) sessionMeta { return sessionMeta{} }
	if got, want := sortedBotIDs(bots, none, ""), []string{"pin", "fresh", "late", "first", "second"}; !slices.Equal(got, want) {
		t.Fatalf("拍档顺序=%v，want %v", got, want)
	}
	groups := []groupRecord{
		{ID: "g-new", CreatedAt: at(time.Minute)},
		{ID: "g-dragged", Order: 1, LastAt: at(time.Hour)},
		{ID: "g-old", Archived: true, Pinned: true, LastAt: at(2 * time.Hour)},
		{ID: "g-gone", Archived: true, LastAt: at(time.Minute)},
	}
	if got, want := sortedGroupIDs(groups, ""), []string{"g-new", "g-dragged"}; !slices.Equal(got, want) {
		t.Fatalf("群组顺序=%v，want %v", got, want)
	}
	// 已归档的只按最近消息排，置顶不算。
	if got, want := archivedGroupIDs(groups, ""), []string{"g-gone", "g-old"}; !slices.Equal(got, want) {
		t.Fatalf("已归档顺序=%v，want %v", got, want)
	}
}

// 拍档行只在同一段（置顶或没置顶）里拖：松手后本地立刻换位并请插件存下；搜索时不让拖。
func TestSidebarDragReordersBotsWithinPinSegment(t *testing.T) {
	bots := append(twoBots(), seedBot("b000000000003", "小熊", "bear", "s-3", testNow.Add(-3*time.Hour).UnixMilli()))
	bots[0].Pinned = true
	bridge, host := newFakeBridge(bots...), newFakeHost()
	bridge.groups = newGroupFake()
	e := newBotsEnv(t, bridge, host)
	ws := e.workspace()
	row := listRows["bots-row-b000000000003"]
	if row.Drag == nil || row.Pinned == nil || row.Card == nil {
		t.Fatalf("拍档行应带拖拽、置顶与悬停卡片：%+v", row)
	}
	if got, want := row.Drag.IDs(), []string{"b000000000002", "b000000000003"}; !slices.Equal(got, want) {
		t.Fatalf("没置顶的小熊只能在没置顶的那一段里拖：got %v want %v", got, want)
	}
	row.Drag.OnReorder([]string{"b000000000003", "b000000000002"})
	e.settle()
	if got := bridge.lastArgs(rpcReorder); got["kind"] != rpcReorderBots || !slices.Equal(anyStrings(got["ids"]), []string{"b000000000003", "b000000000002"}) {
		t.Fatalf("应请插件按新顺序存下：%v", got)
	}
	if got, want := sortedBotIDs(ws.bots, host.kit().meta, ""), []string{"b000000000001", "b000000000003", "b000000000002"}; !slices.Equal(got, want) {
		t.Fatalf("松手后左栏应立刻换位：got %v want %v", got, want)
	}
	ws.query.Set("小")
	e.settle()
	if got := listRows["bots-row-b000000000003"].Drag.IDs(); got != nil {
		t.Fatalf("搜索时不该让拖：%v", got)
	}
}

// 群组从菜单归档后收进末尾的「已归档」里，点开才列出；在那里取消归档又回到主列表。悬停卡片列出工作项目。
func TestGroupArchiveMovesIntoArchivedFold(t *testing.T) {
	m := locales.In("zh-Hans")
	bridge, host := newFakeBridge(twoBots()...), newFakeHost()
	g := seedGroup("g000000000001", "攻关小组", "b000000000001", "b000000000002")
	g.Projects = []groupProject{{Dir: "/work/plume", Name: "plume"}, {Dir: "/work/docs"}}
	bridge.groups = newGroupFake(g, seedGroup("g000000000002", "周会", "b000000000001", "b000000000002"))
	e := newBotsEnv(t, bridge, host)
	if card := listRows["bots-grow-g000000000001"].Card(); card.Title != "攻关小组" || card.Folder != "plume · docs" {
		t.Fatalf("群的悬停卡片应列出工作项目：%+v", card)
	}
	if err := e.tt.RightClick("攻关小组"); err != nil {
		t.Fatal(err)
	}
	e.settle()
	e.click(m.SessionMenuArchive())
	if got := bridge.lastArgs(rpcGroupUpdate); got["archived"] != true {
		t.Fatalf("应请插件归档：%v", got)
	}
	if e.tt.HasText("攻关小组") || !e.tt.HasText(m.BotsArchivedGroups(1)) {
		t.Fatalf("归档后应从主列表收进「已归档」，texts=%q", e.tt.Texts())
	}
	e.click(m.BotsArchivedGroups(1))
	if !e.tt.HasText("攻关小组") || listRows["bots-grow-g000000000001"].Drag != nil {
		t.Fatalf("点开「已归档」应列出它，且不参与拖拽：texts=%q", e.tt.Texts())
	}
	if err := e.tt.RightClick("攻关小组"); err != nil {
		t.Fatal(err)
	}
	e.settle()
	e.click(m.SidebarRowUnarchive())
	if got := bridge.lastArgs(rpcGroupUpdate); got["archived"] != false {
		t.Fatalf("应请插件取消归档：%v", got)
	}
	if !e.tt.HasText("攻关小组") || e.tt.HasText(m.BotsArchivedGroups(1)) {
		t.Fatalf("取消归档后应回到主列表、「已归档」消失，texts=%q", e.tt.Texts())
	}
	e.assertClean()
}

func anyStrings(v any) []string {
	list, _ := v.([]any)
	out := make([]string, 0, len(list))
	for _, x := range list {
		s, _ := x.(string)
		out = append(out, s)
	}
	return out
}
