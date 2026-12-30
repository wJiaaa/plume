// turn_rows.go 管理在对话流虚拟列表中合成为单行渲染的回合（TurnRows）、条目/行号双向换算与按条目滚动定位。
package viewport

import (
	"fmt"
	"strings"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	statetranscript "plume/internal/app/state/interaction/transcript"
)

// TurnRow 表示一个以整行形式挂载在虚拟列表中的活跃或已结束回合。
type TurnRow struct {
	RowH      float32
	ContentH  float32
	LastRound int
	Subs      map[string]ui.Element
}

// TurnRows 按回合首条用户消息 ID 索引当前已挂载的整行回合，并在卸载时自动摘除。
type TurnRows map[int]*TurnRow

// Mount 登记一个已挂载的整行回合，并在组件卸载时自动清理与通知外层重算窗口。
func (r TurnRows) Mount(msgID, lastRound int, onUnmount func()) *TurnRow {
	row := &TurnRow{LastRound: lastRound, Subs: map[string]ui.Element{}}
	r[msgID] = row
	ui.OnCleanup(func() {
		if r[msgID] == row {
			delete(r, msgID)
			if onUnmount != nil {
				onUnmount()
			}
		}
	})
	return row
}

// Track 登记整行回合内某个子条目的渲染元素句柄，供按条目精准滚动定位，卸载时自动摘除。
func (row *TurnRow) Track(key string, el ui.Element) {
	row.Subs[key] = el
	ui.OnCleanup(func() {
		if row.Subs[key] == el {
			delete(row.Subs, key)
		}
	})
}

// RowSpan 是快照中合成一行显示的连续条目区间，起点为该回合的用户消息。
type RowSpan struct {
	MsgID     int
	Start     int
	LastRound int
	Items     []statetranscript.TranscriptItem
	Row       *TurnRow
}

// Spans 找出应合成一行显示的全部回合：正在输出的回合一直延续到末尾，其余已挂着的回合延续到自己的最后一轮。
func (r TurnRows) Spans(items []statetranscript.TranscriptItem, activeIdx int) []RowSpan {
	starts := func(i int) bool {
		return i == activeIdx || (items[i].Kind == statetranscript.ItemUser && items[i].Msg != nil && r[items[i].Msg.Id] != nil)
	}
	var out []RowSpan
	for i := 0; i < len(items); i++ {
		if !starts(i) {
			continue
		}
		sp := RowSpan{MsgID: items[i].Msg.Id, Start: i, LastRound: items[i].RoundIdx, Row: r[items[i].Msg.Id]}
		if sp.Row != nil {
			sp.LastRound = max(sp.LastRound, sp.Row.LastRound)
		}
		end := i + 1
		for ; end < len(items) && !starts(end) && (i == activeIdx || items[end].RoundIdx <= sp.LastRound); end++ {
			sp.LastRound = max(sp.LastRound, items[end].RoundIdx)
		}
		if sp.Row != nil {
			sp.Row.LastRound = sp.LastRound
		}
		sp.Items = items[i:end:end]
		out = append(out, sp)
		i = end - 1
	}
	return out
}

// GroupTurnRows 将快照中命中 spans 的连续条目折叠为单个 ItemAnchoredTurn 列表行。
func GroupTurnRows(items []statetranscript.TranscriptItem, spans []RowSpan) []statetranscript.TranscriptItem {
	if len(spans) == 0 {
		return items
	}
	out, at := make([]statetranscript.TranscriptItem, 0, len(items)), 0
	for _, sp := range spans {
		out = append(out, items[at:sp.Start]...)
		out = append(out, statetranscript.TranscriptItem{
			Kind:     statetranscript.ItemAnchoredTurn,
			Key:      fmt.Sprintf("turn-anchor-%d", sp.MsgID),
			Turn:     sp.MsgID,
			RoundIdx: sp.Items[0].RoundIdx,
		})
		at = sp.Start + len(sp.Items)
	}
	return append(out, items[at:]...)
}

// FindTurnSpan 按用户消息 ID 查找对应的整行回合区间。
func FindTurnSpan(spans []RowSpan, msgID int) RowSpan {
	for _, sp := range spans {
		if sp.MsgID == msgID {
			return sp
		}
	}
	return RowSpan{}
}

// ItemOfRow 返回列表第 row 行对应的第一个条目下标（整行回合占 1 行却含多个条目）。
func ItemOfRow(spans []RowSpan, row int) int {
	for _, sp := range spans {
		if row <= sp.Start {
			break
		}
		row += len(sp.Items) - 1
	}
	return row
}

// RowOfItem 是 ItemOfRow 的反向换算：返回条目在折叠后列表中的行下标。
func RowOfItem(spans []RowSpan, item int) int {
	folded := 0
	for _, sp := range spans {
		if item < sp.Start {
			break
		}
		if item < sp.Start+len(sp.Items) {
			return sp.Start - folded
		}
		folded += len(sp.Items) - 1
	}
	return item - folded
}

// ScrollToItem 将条目滚到指定对齐位置；条目位于整行回合内部时优先对准该条目元素本身。
func ScrollToItem(spans []RowSpan, list *ui.ListElement[statetranscript.TranscriptItem, string], item int, align s.Alignment) {
	for _, sp := range spans {
		if item <= sp.Start || item >= sp.Start+len(sp.Items) || sp.Row == nil {
			continue
		}
		if el, ok := sp.Row.Subs[sp.Items[item-sp.Start].Key]; ok && el.Valid() {
			el.ScrollIntoView(ui.ScrollIntoViewOptions{Align: align})
			return
		}
	}
	list.ScrollTo(RowOfItem(spans, item), align)
}

// HoldsRow 报告单条对话流内容滚出视口后是否保留挂载：正文与提问重建最耗时，含图片或视频的行照旧卸载释放资源。
func HoldsRow(it statetranscript.TranscriptItem) bool {
	switch it.Kind {
	case statetranscript.ItemReply:
		return it.Msg != nil && len(it.Msg.ToolImages) == 0 && !strings.Contains(it.Msg.Text, "![")
	case statetranscript.ItemUser:
		return it.Msg != nil && len(it.Msg.Images) == 0
	}
	return false
}

// HoldsTurn 报告整行回合滚出视口后是否保留挂载；正在输出的回合始终保留，含图片或视频的已结束回合照旧卸载。
func HoldsTurn(spans []RowSpan, turnAnchorMsgID, msgID int) bool {
	if msgID == turnAnchorMsgID {
		return true
	}
	for _, it := range FindTurnSpan(spans, msgID).Items {
		if (it.Kind == statetranscript.ItemReply || it.Kind == statetranscript.ItemUser) && !HoldsRow(it) {
			return false
		}
	}
	return true
}
