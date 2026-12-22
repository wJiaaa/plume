// group_test.go 覆盖群组视图：新建群组弹窗、输入框 @ 补全与发送、消息流与回复进度面板、群设置，以及左栏群行。
package bots

import (
	"encoding/json"
	"errors"
	"fmt"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"plume/internal/infra/locales"
	"plume/internal/ui/molecules/form"
)

// groupFake 是内存版的群组 RPC：@ 名字或「所有人」决定谁回复；没 @ 人时这一轮先由群主判断，测试用 judge 给出结果。
type groupFake struct {
	groups   []groupRecord
	msgs     map[string][]groupMessage
	rounds   map[string][]replyRound
	active   map[string]bool
	epoch    map[string]int64
	nextSeq  map[string]int64
	editReqs map[string]map[string]sendResult
	nextG    int
	nextJob  int64
	// pending 是各群等用户回答的「要把 X 加进工作项目吗」。
	pending map[string]pendingProject
}

func newGroupFake(seed ...groupRecord) *groupFake {
	return &groupFake{
		groups:   append([]groupRecord(nil), seed...),
		msgs:     map[string][]groupMessage{},
		rounds:   map[string][]replyRound{},
		active:   map[string]bool{},
		epoch:    map[string]int64{},
		nextSeq:  map[string]int64{},
		editReqs: map[string]map[string]sendResult{},
		pending:  map[string]pendingProject{},
	}
}

func (g *groupFake) find(id string) int {
	return slices.IndexFunc(g.groups, func(x groupRecord) bool { return x.ID == id })
}

func (g *groupFake) route(b *fakeBridge, rec groupRecord, text string) []string {
	var all, hit []string
	for _, m := range rec.Members {
		all = append(all, m.BotID)
		if i := b.find(m.BotID); i >= 0 && strings.Contains(text, "@"+b.bots[i].Name) {
			hit = append(hit, m.BotID)
		}
	}
	switch {
	case strings.Contains(text, "@所有人"):
		return all
	case len(hit) > 0:
		return hit
	}
	return []string{}
}

// fixOwner 按插件的规则校正群主：不在群里时由排在最前的成员接任。
func fixOwner(rec *groupRecord) {
	if slices.ContainsFunc(rec.Members, func(m groupMember) bool { return m.BotID == rec.Owner }) {
		return
	}
	rec.Owner = ""
	if len(rec.Members) > 0 {
		rec.Owner = rec.Members[0].BotID
	}
}

type groupReq struct {
	ID          string   `json:"id"`
	BotID       string   `json:"botId"`
	Text        string   `json:"text"`
	Attachments []string `json:"attachments"`
	After       int64    `json:"after"`
	Epoch       int64    `json:"epoch"`
	EditSeq     int64    `json:"editSeq"`
	RequestID   string   `json:"requestId"`
	Name        string   `json:"name"`
	Members     []string `json:"members"`
	Owner       string   `json:"owner"`
	Seq         int64    `json:"seq"`
	Accept      bool     `json:"accept"`
}

func (g *groupFake) dispatch(b *fakeBridge, method string, raw json.RawMessage) (json.RawMessage, error, bool) {
	var req groupReq
	_ = json.Unmarshal(raw, &req)
	i := g.find(req.ID)
	switch method {
	case rpcReorder:
		return g.reorder(b, raw)
	case rpcGroupList:
		res, err := json.Marshal(groupListResult{Groups: g.groups})
		return res, err, true
	case rpcGroupCreate:
		g.nextG++
		rec := groupRecord{ID: fmt.Sprintf("g%012x", g.nextG), Name: req.Name, Owner: req.Owner, CreatedAt: b.clockMs}
		rec.UpdatedAt = rec.CreatedAt
		for _, id := range req.Members {
			rec.Members = append(rec.Members, groupMember{BotID: id, SessionID: "gs-" + id})
		}
		fixOwner(&rec)
		g.groups = append(g.groups, rec)
		res, err := json.Marshal(groupResult{Group: rec})
		return res, err, true
	case rpcGroupUpdate:
		var p groupPatch
		_ = json.Unmarshal(raw, &p)
		if i < 0 {
			return nil, errors.New("not found"), true
		}
		g.apply(&g.groups[i], p)
		g.groups[i].UpdatedAt = b.clockMs
		res, err := json.Marshal(groupResult{Group: g.groups[i]})
		return res, err, true
	case rpcGroupDelete:
		g.groups = slices.DeleteFunc(g.groups, func(x groupRecord) bool { return x.ID == req.ID })
		return json.RawMessage(`{"ok":true}`), nil, true
	case rpcGroupMessages:
		msgs := g.msgs[req.ID]
		ep := g.epoch[req.ID]
		var maxSeq int64
		if len(msgs) > 0 {
			maxSeq = msgs[len(msgs)-1].Seq
		}
		if req.Epoch < ep || req.After > maxSeq {
			res, err := json.Marshal(messagesResult{Messages: slices.Clone(msgs), Replace: true, Epoch: ep})
			return res, err, true
		}
		var out []groupMessage
		for _, m := range msgs {
			if m.Seq > req.After {
				out = append(out, m)
			}
		}
		res, err := json.Marshal(messagesResult{Messages: out, Epoch: ep})
		return res, err, true
	case rpcGroupSend:
		return g.send(b, i, req)
	case rpcGroupStop:
		g.stop(req.ID, req.BotID)
		return json.RawMessage(`{"ok":true}`), nil, true
	case rpcGroupRetry:
		return g.retry(b, req.ID, req.Seq)
	case rpcGroupState:
		st := stateResult{Rounds: g.rounds[req.ID], Active: g.active[req.ID], Epoch: g.epoch[req.ID]}
		if pp, ok := g.pending[req.ID]; ok {
			st.PendingProject = &pp
		}
		res, err := json.Marshal(st)
		return res, err, true
	case rpcGroupProjectConfirm:
		return g.confirmProject(i, req)
	case rpcGroupRoute:
		if i < 0 {
			return nil, errors.New("not found"), true
		}
		res, err := json.Marshal(routeResult{Recipients: g.route(b, g.groups[i], req.Text)})
		return res, err, true
	}
	return nil, nil, false
}

func (g *groupFake) apply(rec *groupRecord, p groupPatch) {
	if p.Name != nil {
		rec.Name = *p.Name
	}
	if p.Members != nil {
		var next []groupMember
		for _, id := range *p.Members {
			next = append(next, groupMember{BotID: id, SessionID: "gs-" + id})
		}
		rec.Members = next
	}
	if p.Owner != nil {
		rec.Owner = *p.Owner
	}
	fixOwner(rec)
	if p.Pinned != nil {
		rec.Pinned = *p.Pinned
	}
	if p.Muted != nil {
		rec.Muted = *p.Muted
	}
	if p.Projects != nil {
		rec.Projects = slices.Clone(*p.Projects)
	}
	if p.Archived != nil {
		rec.Archived = *p.Archived
	}
}

// reorder 模拟插件按左栏拖拽后的顺序写位置。
func (g *groupFake) reorder(b *fakeBridge, raw json.RawMessage) (json.RawMessage, error, bool) {
	var req struct {
		Kind string   `json:"kind"`
		IDs  []string `json:"ids"`
	}
	_ = json.Unmarshal(raw, &req)
	for n, id := range req.IDs {
		if i := b.find(id); req.Kind == rpcReorderBots && i >= 0 {
			b.bots[i].Order = n + 1
		}
		if i := g.find(id); req.Kind == rpcReorderGroups && i >= 0 {
			g.groups[i].Order = n + 1
		}
	}
	return json.RawMessage(`{"ok":true}`), nil, true
}

// confirmProject 模拟插件回答项目询问：同意时加进列表并留一条「已加入」提示；两种回答都清掉待确认项。
func (g *groupFake) confirmProject(i int, req groupReq) (json.RawMessage, error, bool) {
	pp, ok := g.pending[req.ID]
	if i < 0 || !ok || pp.Seq != req.Seq {
		return nil, errors.New("no pending project"), true
	}
	delete(g.pending, req.ID)
	if req.Accept {
		g.groups[i].Projects = append(g.groups[i].Projects, groupProject{Dir: pp.Dir, Name: filepath.Base(pp.Dir)})
		msgs := g.msgs[req.ID]
		g.msgs[req.ID] = append(msgs, groupMessage{Seq: msgs[len(msgs)-1].Seq + 1, Author: authorSystem, Notice: noticeProjectAdded, Project: pp.Dir})
	}
	return json.RawMessage(`{"ok":true}`), nil, true
}

func (g *groupFake) recordMaxSeq(gid string) {
	if msgs := g.msgs[gid]; len(msgs) > 0 {
		g.nextSeq[gid] = max(g.nextSeq[gid], msgs[len(msgs)-1].Seq)
	}
}

func (g *groupFake) allocSeq(gid string) int64 {
	g.recordMaxSeq(gid)
	next := g.nextSeq[gid] + 1
	g.nextSeq[gid] = next
	return next
}

func (g *groupFake) send(b *fakeBridge, i int, req groupReq) (json.RawMessage, error, bool) {
	if i < 0 {
		return nil, errors.New("not found"), true
	}
	rec := &g.groups[i]
	if req.EditSeq > 0 {
		if req.RequestID != "" {
			if prev, ok := g.editReqs[rec.ID][req.RequestID]; ok {
				res, err := json.Marshal(prev)
				return res, err, true
			}
		}
		lastUser := int64(0)
		for idx := len(g.msgs[rec.ID]) - 1; idx >= 0; idx-- {
			if g.msgs[rec.ID][idx].Author == authorUser {
				lastUser = g.msgs[rec.ID][idx].Seq
				break
			}
		}
		if lastUser != req.EditSeq {
			return nil, errors.New("only last user message can be edited"), true
		}
		if g.active[rec.ID] {
			return nil, errors.New("group is running"), true
		}
		// 撤回前先记录历史最大序号，确保新消息序号持续递增（与真实 JSONL 追加日志一致）。
		g.recordMaxSeq(rec.ID)
		g.msgs[rec.ID] = slices.DeleteFunc(slices.Clone(g.msgs[rec.ID]), func(m groupMessage) bool {
			return m.Seq >= req.EditSeq
		})
		g.rounds[rec.ID] = slices.DeleteFunc(slices.Clone(g.rounds[rec.ID]), func(r replyRound) bool {
			return r.Seq >= req.EditSeq
		})
		if pp, ok := g.pending[rec.ID]; ok && pp.Seq >= req.EditSeq {
			delete(g.pending, rec.ID)
		}
		g.epoch[rec.ID]++
	}
	seq := g.allocSeq(rec.ID)
	msg := groupMessage{Seq: seq, Author: authorUser, Text: req.Text, Attachments: slices.Clone(req.Attachments), At: b.clockMs}
	g.msgs[rec.ID] = append(g.msgs[rec.ID], msg)
	rec.LastSeq, rec.LastAt, rec.LastAuthor, rec.LastPreview = seq, b.clockMs, authorUser, req.Text
	ids := g.route(b, *rec, req.Text)
	round := replyRound{Seq: seq, Goal: req.Text, At: b.clockMs}
	for _, id := range ids {
		g.nextJob++
		round.Jobs = append(round.Jobs, replyJob{
			ID: g.nextJob, Round: seq, BotID: id, SessionID: "gs-" + id, Trigger: seq, By: authorUser,
			State: jobRunning, QueuedAt: b.clockMs, StartedAt: b.clockMs,
		})
	}
	if len(ids) == 0 {
		// 没 @ 人：这一轮先由群主判断，测试里用 judge 给出结果。
		round.Route = &routeInfo{Owner: rec.Owner, State: routeJudging}
	}
	g.rounds[rec.ID] = append(g.rounds[rec.ID], round)
	g.active[rec.ID] = true
	out := sendResult{Message: msg, Recipients: ids, Epoch: g.epoch[rec.ID]}
	if req.EditSeq > 0 && req.RequestID != "" {
		if g.editReqs[rec.ID] == nil {
			g.editReqs[rec.ID] = map[string]sendResult{}
		}
		g.editReqs[rec.ID][req.RequestID] = out
	}
	res, err := json.Marshal(out)
	return res, err, true
}

// retry 把没回复成功的成员针对同一条消息重新排上，直接进入回复中。
func (g *groupFake) retry(b *fakeBridge, gid string, seq int64) (json.RawMessage, error, bool) {
	i := slices.IndexFunc(g.msgs[gid], func(m groupMessage) bool { return m.Seq == seq && m.Status == jobFailed })
	if i < 0 {
		return nil, errors.New("nothing to retry"), true
	}
	m := g.msgs[gid][i]
	g.nextJob++
	job := replyJob{
		ID: g.nextJob, Round: m.Round, BotID: m.Author, SessionID: "gs-" + m.Author, Trigger: m.ReplyTo, By: m.By,
		State: jobRunning, QueuedAt: b.clockMs, StartedAt: b.clockMs,
	}
	if ri := slices.IndexFunc(g.rounds[gid], func(r replyRound) bool { return r.Seq == m.Round }); ri >= 0 {
		g.rounds[gid][ri].Jobs = append(g.rounds[gid][ri].Jobs, job)
	} else {
		g.rounds[gid] = append(g.rounds[gid], replyRound{Seq: m.Round, At: b.clockMs, Jobs: []replyJob{job}})
	}
	g.active[gid] = true
	return json.RawMessage(`{"ok":true}`), nil, true
}

func (g *groupFake) stop(gid, botID string) {
	live := false
	for ri := range g.rounds[gid] {
		if rt := g.rounds[gid][ri].Route; rt != nil && rt.State == routeJudging && botID == "" {
			rt.State = routeStopped
		}
		for ji := range g.rounds[gid][ri].Jobs {
			j := &g.rounds[gid][ri].Jobs[ji]
			if (j.State == jobRunning || j.State == jobQueued) && (botID == "" || j.BotID == botID) {
				j.State = jobStopped
			}
			live = live || j.State == jobRunning || j.State == jobQueued
		}
	}
	g.active[gid] = live
}

func twoBots() []botRecord {
	return []botRecord{
		seedBot("b000000000001", "小狐", "fox", "s-1", testNow.Add(-2*time.Hour).UnixMilli()),
		seedBot("b000000000002", "小猫", "cat", "s-2", testNow.Add(-time.Hour).UnixMilli()),
	}
}

func seedGroup(id, name string, members ...string) groupRecord {
	g := groupRecord{ID: id, Name: name, CreatedAt: testNow.Add(-30 * time.Minute).UnixMilli()}
	g.UpdatedAt = g.CreatedAt
	for _, m := range members {
		g.Members = append(g.Members, groupMember{BotID: m, SessionID: "gs-" + m})
	}
	fixOwner(&g)
	return g
}

func (e *botsEnv) clickAccess(role ui.AccessRole, name string) {
	e.t.Helper()
	info, ok := e.tt.AccessByRole(role, name)
	if !ok {
		e.t.Fatalf("找不到 %v %q", role, name)
	}
	e.tt.ClickAt(info.Bounds.Center())
	e.settle()
}

func TestNewGroupDialogCreatesAndSelectsGroup(t *testing.T) {
	m := locales.In("zh-Hans")
	bridge, host := newFakeBridge(twoBots()...), newFakeHost()
	bridge.groups = newGroupFake()
	e := newBotsEnv(t, bridge, host)
	if !e.tt.HasText(m.BotsSectionGroups()) {
		t.Fatalf("有 2 个拍档时左栏应显示「群组」分区，texts=%q", e.tt.Texts())
	}
	e.click(m.BotsNewGroup())
	if !e.tt.HasText(m.BotsGroupPickMembers()) {
		t.Fatalf("应弹出新建群组，texts=%q", e.tt.Texts())
	}
	if !e.tt.Focused(m.BotsGroupNameLabel()) {
		t.Fatal("弹窗打开后光标应在群名称上")
	}
	e.tt.Type("攻关小组")
	e.click(m.CommonCreate())
	if bridge.count(rpcGroupCreate) != 0 {
		t.Fatal("少于 2 个成员时「创建」不可用")
	}
	if !e.tt.HasText(m.BotsGroupOwnerPickFirst()) || !e.tt.HasText(m.BotsGroupOwnerHint()) {
		t.Fatalf("还没选成员时群主下拉提示先选成员，并说明群主做什么，texts=%q", e.tt.Texts())
	}
	e.clickAccess(ui.RoleCheckBox, "小狐")
	e.clickAccess(ui.RoleCheckBox, "小猫")
	if countText(e, m.BotsGroupOwner()) != 3 || e.tt.HasText(m.BotsGroupOwnerPickFirst()) {
		t.Fatalf("选了成员后群主默认是第一个，名字旁标「群主」，texts=%q", e.tt.Texts())
	}
	e.clickAccess(ui.RoleButton, m.BotsGroupOwner())
	e.clickAccess(ui.RoleMenuItem, "小猫")
	// 取消勾选选好的群主后退回第一个勾上的成员，再勾回来也不自动恢复。
	e.clickAccess(ui.RoleCheckBox, "小猫")
	e.clickAccess(ui.RoleCheckBox, "小猫")
	if countText(e, m.BotsGroupOwner()) != 3 {
		t.Fatalf("任何时候只有一位成员标「群主」，texts=%q", e.tt.Texts())
	}
	e.click(m.CommonCreate())
	args := bridge.lastArgs(rpcGroupCreate)
	if args["name"] != "攻关小组" || fmt.Sprint(args["members"]) != "[b000000000001 b000000000002]" || args["owner"] != "b000000000001" {
		t.Fatalf("建群参数不对：%v", args)
	}
	ws := e.workspace()
	if !isGroupID(ws.selected.Peek()) || ws.newGroup.Peek() {
		t.Fatalf("建群后应关闭弹窗并选中新群，selected=%q", ws.selected.Peek())
	}
	if !e.tt.HasText(m.BotsGroupMembers(2)) || !e.tt.HasText(m.BotsGroupEmpty()) {
		t.Fatalf("主区应显示群头与空消息提示，texts=%q", e.tt.Texts())
	}
	e.assertClean()
}

func TestNewGroupDialogNewAgentInPlace(t *testing.T) {
	m := locales.In("zh-Hans")
	bridge, host := newFakeBridge(twoBots()[0]), newFakeHost()
	bridge.groups = newGroupFake()
	e := newBotsEnv(t, bridge, host)
	if !e.tt.HasText(m.BotsSectionGroups()) {
		t.Fatalf("只有 1 个拍档时也应显示「群组」分区，texts=%q", e.tt.Texts())
	}
	e.click(m.BotsNewGroup())
	if !e.tt.HasText(m.BotsGroupPickMembers()) {
		t.Fatalf("应说明至少选 2 个成员，texts=%q", e.tt.Texts())
	}
	e.tt.Type("攻关小组")
	e.clickAccess(ui.RoleCheckBox, "小狐")
	e.click(m.BotsNewAgent())
	ws := e.workspace()
	if ws.newGroup.Peek() || !ws.newBot.Peek() {
		t.Fatalf("应收起建群、打开新建拍档，newGroup=%v newBot=%v", ws.newGroup.Peek(), ws.newBot.Peek())
	}
	e.click(m.CommonCancel())
	if !ws.newGroup.Peek() || ws.newBot.Peek() {
		t.Fatalf("放弃新建拍档后应回到建群，newGroup=%v newBot=%v", ws.newGroup.Peek(), ws.newBot.Peek())
	}
	e.click(m.BotsNewAgent())
	e.tt.Type("小猫")
	e.click(m.CommonCreate())
	newID := bridge.bots[len(bridge.bots)-1].ID
	if bridge.count(rpcCreate) != 1 || ws.newBot.Peek() || !ws.newGroup.Peek() || ws.selected.Peek() == newID {
		t.Fatalf("建好拍档后应回到建群、不跳去私聊，newGroup=%v selected=%q", ws.newGroup.Peek(), ws.selected.Peek())
	}
	e.clickAccess(ui.RoleButton, m.BotsGroupOwner())
	e.clickAccess(ui.RoleMenuItem, "小猫")
	e.click(m.CommonCreate())
	args := bridge.lastArgs(rpcGroupCreate)
	if args["name"] != "攻关小组" || fmt.Sprint(args["members"]) != "[b000000000001 "+newID+"]" || args["owner"] != newID {
		t.Fatalf("回来后表单应保留、新拍档已勾上：%v", args)
	}
	e.assertClean()
}

func TestGroupComposerMentionSendAndStopAll(t *testing.T) {
	m := locales.In("zh-Hans")
	bridge, host := newFakeBridge(twoBots()...), newFakeHost()
	bridge.groups = newGroupFake(seedGroup("g000000000001", "攻关小组", "b000000000001", "b000000000002"))
	e := newBotsEnv(t, bridge, host)
	e.click("攻关小组")
	if e.tt.HasText(m.BotsHintOwner("小狐")) {
		t.Fatalf("输入框上方不再预告由群主判断谁回复，texts=%q", e.tt.Texts())
	}
	e.focusField(m.BotsGroupPlaceholder("攻关小组"))
	e.tt.Type("@")
	e.settle()
	if !e.tt.HasText(m.BotsEveryoneMention()) || !e.tt.HasText(m.BotsEveryoneDesc()) {
		t.Fatalf("输入 @ 应弹出成员与「所有人」，texts=%q", e.tt.Texts())
	}
	e.tt.Key(0, ui.KeyDown)
	e.tt.Key(0, ui.KeyEnter)
	e.settle()
	c := e.workspace().conv("g000000000001")
	if c.draft.Peek() != "@小猫 " {
		t.Fatalf("方向键选第二位并回车应插入「@小猫 」，draft=%q", c.draft.Peek())
	}
	e.tt.Type("看看这个")
	e.tt.Advance(time.Second)
	e.settle()
	e.tt.Key(0, ui.KeyEnter)
	e.settle()
	if got := bridge.lastArgs(rpcGroupSend); got["text"] != "@小猫 看看这个" {
		t.Fatalf("回车应发送草稿：%v", got)
	}
	if c.draft.Peek() != "" || !e.tt.HasText("@小猫 看看这个") {
		t.Fatalf("发送后应清空草稿并显示消息，draft=%q texts=%q", c.draft.Peek(), e.tt.Texts())
	}
	host.setLive("gs-b000000000002", memberLive{Running: true, Activity: "读取 main.go"})
	e.settle()
	if _, ok := e.tt.AccessByRole(ui.RoleButton, m.BotsStopAll()); !e.tt.HasText("读取 main.go") || !ok {
		t.Fatalf("回复中应显示当前动作，发送键变成「全部停止」，texts=%q", e.tt.Texts())
	}
	e.clickAccess(ui.RoleButton, m.BotsStopAll())
	if got := bridge.lastArgs(rpcGroupStop); got["id"] != "g000000000001" || got["botId"] != "" {
		t.Fatalf("全部停止参数不对：%v", got)
	}
	e.assertClean()
}

func TestGroupTimelineRepliesRelayAndReplyTo(t *testing.T) {
	m := locales.In("zh-Hans")
	bridge, host := newFakeBridge(twoBots()...), newFakeHost()
	gf := newGroupFake(seedGroup("g000000000001", "攻关小组", "b000000000001", "b000000000002"))
	at := testNow.Add(-10 * time.Minute).UnixMilli()
	gf.msgs["g000000000001"] = []groupMessage{
		{Seq: 1, Author: authorUser, Text: "大家好", At: at},
		{Seq: 2, Author: "b000000000001", Text: "**收到** @小猫 接着来", At: at + 1000, Round: 1, ReplyTo: 1, By: authorUser},
		{Seq: 3, Author: "b000000000002", Text: "好的", At: at + 2000, Round: 1, ReplyTo: 2, By: "b000000000001"},
		{Seq: 4, Author: "b000000000002", At: at + 3000, Round: 1, ReplyTo: 2, By: "b000000000001", Status: jobFailed},
	}
	gf.rounds["g000000000001"] = []replyRound{{Seq: 1, Goal: "大家好", At: at, Jobs: []replyJob{
		{ID: 1, Round: 1, BotID: "b000000000001", SessionID: "gs-b000000000001", By: authorUser, State: jobDone, StartedAt: at, EndedAt: at + 1000, ReplySeq: 2},
		{ID: 2, Round: 1, BotID: "b000000000002", SessionID: "gs-b000000000002", By: "b000000000001", State: jobDone, StartedAt: at + 1000, EndedAt: at + 2000, ReplySeq: 3},
	}}}
	bridge.groups = gf
	e := newBotsEnv(t, bridge, host)
	e.click("攻关小组")
	if !e.tt.HasText(m.BotsRelayFrom("小狐")) || !e.tt.HasText(m.BotsReplyFailed()) || !e.tt.HasText("好的") {
		t.Fatalf("消息流应显示回复、接力来源与失败，texts=%q", e.tt.Texts())
	}
	if err := e.tt.Hover("好的"); err != nil {
		t.Fatal(err)
	}
	e.settle()
	for _, removed := range []string{"回复", "查看过程"} {
		if _, ok := e.tt.AccessByRole(ui.RoleButton, removed); ok {
			t.Fatalf("拍档消息操作行不应再出现 %q", removed)
		}
	}
	if _, ok := e.tt.AccessByRole(ui.RoleButton, m.CommonCopy()); !ok {
		t.Fatal("拍档消息操作行应保留「复制」")
	}
	if d := e.workspace().conv("g000000000001").draft.Peek(); d != "" {
		t.Fatalf("悬停拍档消息不应往输入框插入内容，draft=%q", d)
	}
	e.assertClean()
}

func TestGroupFailedReplyShowsReasonAndRetries(t *testing.T) {
	m := locales.In("zh-Hans")
	bridge, host := newFakeBridge(twoBots()...), newFakeHost()
	gf := newGroupFake(seedGroup("g000000000001", "攻关小组", "b000000000001", "b000000000002"))
	at := testNow.Add(-10 * time.Minute).UnixMilli()
	gf.msgs["g000000000001"] = []groupMessage{
		{Seq: 1, Author: authorUser, Text: "@小狐 开始", At: at},
		{
			Seq: 2, Author: "b000000000001", At: at + 1000, Round: 1, ReplyTo: 1, By: authorUser,
			Status: jobFailed, Reason: failError, Error: "429 Too Many Requests",
		},
	}
	bridge.groups = gf
	e := newBotsEnv(t, bridge, host)
	e.click("攻关小组")
	if !e.tt.HasText(m.BotsFailError("429 Too Many Requests")) || !e.tt.HasText(m.CommonRetry()) {
		t.Fatalf("没回复成功时应写明原因并给出「重试」，texts=%q", e.tt.Texts())
	}
	bridge.errs[rpcGroupRetry] = errors.New("忙")
	e.click(m.CommonRetry())
	if !e.tt.HasText(m.BotsRetryFailed("忙")) || !e.tt.HasText(m.CommonRetry()) {
		t.Fatalf("重试没成时应说明，按钮还在，texts=%q", e.tt.Texts())
	}
	delete(bridge.errs, rpcGroupRetry)
	e.click(m.CommonRetry())
	if got := bridge.lastArgs(rpcGroupRetry); got["id"] != "g000000000001" || got["seq"] != float64(2) {
		t.Fatalf("重试参数不对：%v", got)
	}
	if e.tt.HasText(m.CommonRetry()) || e.tt.HasText(m.BotsRetryFailed("忙")) {
		t.Fatalf("重新回复中不应再有「重试」和旧的失败说明，texts=%q", e.tt.Texts())
	}
	e.assertClean()
}

func TestGroupRetryReplacesFailedReply(t *testing.T) {
	m := locales.In("zh-Hans")
	bridge, host := newFakeBridge(twoBots()...), newFakeHost()
	gid := "g000000000001"
	gf := newGroupFake(seedGroup(gid, "攻关小组", "b000000000001", "b000000000002"))
	at := testNow.Add(-10 * time.Minute).UnixMilli()
	gf.msgs[gid] = []groupMessage{
		{Seq: 1, Author: authorUser, Text: "大家好", At: at},
		{Seq: 2, Author: "b000000000001", Text: "收到", At: at + 1000, Round: 1, ReplyTo: 1, By: authorUser},
		{Seq: 3, Author: "b000000000002", At: at + 2000, Round: 1, ReplyTo: 1, By: authorUser, Status: jobFailed, Reason: failError, Error: "超时"},
	}
	gf.rounds[gid] = []replyRound{{Seq: 1, Goal: "大家好", At: at, Jobs: []replyJob{
		{ID: 1, Round: 1, BotID: "b000000000001", Trigger: 1, By: authorUser, State: jobDone, StartedAt: at, EndedAt: at + 1000, ReplySeq: 2},
		{ID: 2, Round: 1, BotID: "b000000000002", Trigger: 1, By: authorUser, State: jobFailed, StartedAt: at, EndedAt: at + 2000, ReplySeq: 3},
	}}}
	gf.nextJob = 2
	bridge.groups = gf
	e := newBotsEnv(t, bridge, host)
	e.click("攻关小组")
	if !e.tt.HasText(m.BotsFailError("超时")) || !e.tt.HasText(m.CommonRetry()) {
		t.Fatalf("出错的回复应写明原因并给出「重试」，texts=%q", e.tt.Texts())
	}

	// 重试：插件给同一位成员排上新的一次。
	e.click(m.CommonRetry())
	if len(e.workspace().conv(gid).rounds[0].Jobs) != 3 {
		t.Fatalf("重试应排上新的一次，jobs=%+v", e.workspace().conv(gid).rounds[0].Jobs)
	}
	// 重试回来了：旧的失败说明变成历史，不再给「重试」。
	gf.rounds[gid][0].Jobs[2].State, gf.rounds[gid][0].Jobs[2].ReplySeq = jobDone, 4
	gf.active[gid] = false
	gf.msgs[gid] = append(gf.msgs[gid], groupMessage{Seq: 4, Author: "b000000000002", Text: "补上了", At: at + 5000, Round: 1, ReplyTo: 1, By: authorUser})
	for _, fn := range bridge.subs {
		if fn != nil {
			fn(topicGroupActivity, json.RawMessage(`{"groupId":"`+gid+`"}`))
		}
	}
	e.settle()
	if !e.tt.HasText("补上了") || e.tt.HasText(m.CommonRetry()) {
		t.Fatalf("重试成功后回复进群、不再有「重试」，texts=%q", e.tt.Texts())
	}
	if !e.tt.HasText(m.BotsFailError("超时")) {
		t.Fatalf("旧的失败说明作为历史保留，texts=%q", e.tt.Texts())
	}
	e.assertClean()
}

func TestGroupConfigEditsMembersOwnerAndName(t *testing.T) {
	m := locales.In("zh-Hans")
	bots := append(twoBots(), seedBot("b000000000003", "小熊", "bear", "s-3", testNow.Add(-3*time.Hour).UnixMilli()))
	bridge, host := newFakeBridge(bots...), newFakeHost()
	bridge.groups = newGroupFake(seedGroup("g000000000001", "攻关小组", "b000000000001", "b000000000002"))
	e := newBotsEnv(t, bridge, host)
	e.click("攻关小组")
	e.click(m.BotsTabConfig())
	e.click(m.BotsGroupRemoveMember("小狐"))
	if bridge.count(rpcGroupUpdate) != 0 || e.tt.HasText(m.BotsGroupRemoveOwnerAsk("小狐", "攻关小组", "小猫")) {
		t.Fatal("只剩 2 个成员时不能移出，点 × 也不展开确认")
	}
	e.click(m.BotsGroupAddMember())
	e.click("小熊")
	got := bridge.lastArgs(rpcGroupUpdate)
	if fmt.Sprint(got["members"]) != "[b000000000001 b000000000002 b000000000003]" || got["models"] != nil {
		t.Fatalf("添加成员参数不对：%v", got)
	}
	ws := e.workspace()
	if g, _ := ws.groupByID("g000000000001"); g.Owner != "b000000000001" || countText(e, m.BotsGroupOwner()) != 3 || !e.tt.HasText(m.BotsGroupOwnerHint()) {
		t.Fatalf("群主小狐名字旁应有「群主」小标，并说明群主做什么，texts=%q", e.tt.Texts())
	}
	// 移出要就地确认：先在小熊这一行按 Esc 收回，焦点回到 ×；再移出群主小狐，问话里说明小猫接任。
	updates := bridge.count(rpcGroupUpdate)
	e.click(m.BotsGroupRemoveMember("小熊"))
	if !e.tt.HasText(m.BotsGroupRemoveAsk("小熊", "攻关小组")) || !e.tt.Focused(m.BotsGroupRemoveConfirm()) {
		t.Fatalf("点 × 后这一行变成问话和「取消 / 移出」，焦点在「移出」，texts=%q", e.tt.Texts())
	}
	e.tt.Key(0, ui.KeyEscape)
	e.settle()
	if e.tt.HasText(m.BotsGroupRemoveAsk("小熊", "攻关小组")) || !e.tt.Focused(m.BotsGroupRemoveMember("小熊")) || !e.tt.HasText(m.CommonDone()) {
		t.Fatalf("Esc 只收回确认、焦点回到 ×，配置弹窗还开着，texts=%q", e.tt.Texts())
	}
	e.click(m.BotsGroupRemoveMember("小狐"))
	if !e.tt.HasText(m.BotsGroupRemoveOwnerAsk("小狐", "攻关小组", "小猫")) {
		t.Fatalf("移出群主时问话里说明谁接任，texts=%q", e.tt.Texts())
	}
	e.tt.Key(0, ui.KeyEnter)
	e.settle()
	if bridge.count(rpcGroupUpdate) != updates {
		t.Fatal("刚展开的确认不接受回车，免得双击直接移出")
	}
	e.tt.Advance(form.InlineConfirmGuard)
	e.tt.Key(0, ui.KeyEnter)
	e.settle()
	if got := bridge.lastArgs(rpcGroupUpdate); fmt.Sprint(got["members"]) != "[b000000000002 b000000000003]" {
		t.Fatalf("移出成员参数不对：%v", got)
	}
	if g, _ := ws.groupByID("g000000000001"); g.Owner != "b000000000002" || !e.tt.HasText(m.BotsGroupOwnerMoved("小猫")) || countText(e, m.BotsGroupOwner()) != 3 {
		t.Fatalf("移出群主后由排在最前的小猫接任，并在成员列表下说明，texts=%q", e.tt.Texts())
	}
	e.clickAccess(ui.RoleButton, m.BotsGroupOwner())
	e.clickAccess(ui.RoleMenuItem, "小熊")
	if got := bridge.lastArgs(rpcGroupUpdate); got["owner"] != "b000000000003" || e.tt.HasText(m.BotsGroupOwnerMoved("小猫")) {
		t.Fatalf("群主参数不对，或旧的接任说明没清掉：%v", got)
	}
	if g, _ := ws.groupByID("g000000000001"); g.Owner != "b000000000003" {
		t.Fatalf("群主应改成小熊：%+v", g)
	}
	e.focusField(m.BotsGroupNameLabel())
	for range len([]rune("攻关小组")) {
		e.tt.Key(0, ui.KeyBackspace)
	}
	e.tt.Type("新名字")
	e.tt.Key(0, ui.KeyEnter)
	e.settle()
	if got := bridge.lastArgs(rpcGroupUpdate); got["name"] != "新名字" {
		t.Fatalf("回车应保存群名：%v", got)
	}
	e.assertClean()
}

func TestGroupSidebarRowPreviewMuteAndDelete(t *testing.T) {
	m := locales.In("zh-Hans")
	bridge, host := newFakeBridge(twoBots()...), newFakeHost()
	g := seedGroup("g000000000001", "攻关小组", "b000000000001", "b000000000002")
	g.LastSeq, g.LastAt, g.LastAuthor, g.LastPreview, g.Muted = 1, testNow.Add(-time.Minute).UnixMilli(), authorUser, "**开会**", true
	bridge.groups = newGroupFake(g)
	e := newBotsEnv(t, bridge, host)
	if !e.tt.HasText(m.BotsGroupPreview(m.BotsYou(), "开会")) {
		t.Fatalf("群行第二行应是去掉 Markdown 标记的最后一条消息，texts=%q", e.tt.Texts())
	}
	host.setLive("gs-b000000000001", memberLive{Running: true})
	e.settle()
	if !e.tt.HasText(m.BotsGroupReplying("小狐")) {
		t.Fatalf("成员回复中时群行应显示「小狐 回复中…」，texts=%q", e.tt.Texts())
	}
	host.setLive("gs-b000000000002", memberLive{Running: true, AwaitingApproval: true})
	e.settle()
	if !e.tt.HasText(m.BotsStatusAwaiting()) || e.tt.HasText(m.BotsGroupReplying("小狐")) {
		t.Fatalf("有成员等审批时群行应显示「等你确认」，texts=%q", e.tt.Texts())
	}
	host.setLive("gs-b000000000002", memberLive{})
	e.settle()
	if err := e.tt.RightClick("攻关小组"); err != nil {
		t.Fatal(err)
	}
	e.settle()
	if !e.tt.HasText(m.BotsMenuUnmute()) {
		t.Fatalf("静音的群右键菜单应提供「取消静音」，texts=%q", e.tt.Texts())
	}
	if !e.tt.HasText(m.SessionMenuRename()) {
		t.Fatal("群的右键菜单应和会话列表一样有「重命名」")
	}
	e.click(m.CommonDelete())
	if !e.tt.HasText(m.BotsGroupDeleteDetail()) {
		t.Fatalf("删群前应说明后果，texts=%q", e.tt.Texts())
	}
	e.click(m.CommonDelete())
	if bridge.count(rpcGroupDelete) != 1 || e.tt.HasText("攻关小组") {
		t.Fatalf("确认后应删除群组并从左栏移除，calls=%v", bridge.calls)
	}
	e.assertClean()
}
