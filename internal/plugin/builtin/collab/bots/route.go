// route.go 在没人被 @ 时请群主判断该谁回答：用群主自己的模型做一次简短补全，结果记进这一轮的回复进度；
// 至少交给一个人，没选出人、出错或超时都由群主自己回答。核心入口为 judge。
package bots

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/wJiaaa/plume/pkg/pluginsdk"
)

const (
	// RouteJudging 表示群主还在判断。
	RouteJudging = "judging"
	// RouteDone 表示群主选好了人，Picked 与 Reason 是它的判断。
	RouteDone = "done"
	// RouteFailed 表示没判断出来（Error 为空是没选出人，否则是出错原因），改由群主自己回答。
	RouteFailed = "failed"
	// RouteStopped 表示用户在判断途中停止了，谁也没派。
	RouteStopped = "stopped"
	// RouteTimedOut 写在 RouteInfo.Error 里，表示判断超时；其他错误写原文。
	RouteTimedOut = "timeout"

	// routeTimeout 是一次判断的上限；超时按没判断出来处理，由群主自己回答。
	routeTimeout     = 45 * time.Second
	routeHistory     = 8
	routeMaxTokens   = 300
	routeReasonRunes = 60
	routeAboutRunes  = 120
	routeLineRunes   = 300
	routeTextRunes   = 1500
)

// RouteInfo 是一轮里群主的判断：谁来判断、进行到哪一步、交给了谁、为什么，出错时写原因。
type RouteInfo struct {
	Owner  string   `json:"owner"`
	State  string   `json:"state"`
	Picked []string `json:"picked,omitempty"`
	Reason string   `json:"reason,omitempty"`
	Error  string   `json:"error,omitempty"`
}

// startRouteLocked 把这一轮标成群主判断中，返回带超时的判断上下文；调用方须持有 p.mu。
func (p *botsPlugin) startRouteLocked(round *roundState, owner string) context.Context {
	life := p.life
	if life == nil {
		life = context.Background()
	}
	ctx, cancel := context.WithTimeout(life, routeTimeout)
	round.route = &RouteInfo{Owner: owner, State: RouteJudging}
	round.cancelRoute = cancel
	return ctx
}

// judge 请群主判断这一轮交给谁，再把选中的成员排进去；用户停止、群被删除或进程退出时什么都不排。
func (p *botsPlugin) judge(ctx context.Context, host *pluginsdk.Host, rt *groupRuntime, round *roundState, g Group, bots []Bot, trigger GroupMessage) {
	owner := g.owner()
	picked, reason, err := p.askOwner(ctx, host, g, bots, owner, trigger)
	p.mu.Lock()
	round.cancelRoute()
	route := round.route
	exiting := p.life != nil && p.life.Err() != nil
	if route.State != RouteJudging || p.runtimes[g.ID] != rt || exiting {
		p.mu.Unlock()
		return
	}
	switch {
	case err != nil:
		route.State, route.Error = RouteFailed, routeError(err)
		picked = []string{owner}
	case len(picked) == 0:
		route.State = RouteFailed
		picked = []string{owner}
	default:
		route.State, route.Reason = RouteDone, reason
	}
	route.Picked = picked
	for _, id := range picked {
		rt.enqueueLocked(round, g, id, trigger.Seq, AuthorUser)
	}
	p.mu.Unlock()
	p.pump(g.ID)
	p.notify(context.WithoutCancel(ctx), host, "", EventGroupActivity, g.ID)
}

// askOwner 把成员、最近的群消息和这条新消息交给群主的模型，取回它选的成员与理由。
func (p *botsPlugin) askOwner(ctx context.Context, host *pluginsdk.Host, g Group, bots []Bot, owner string, trigger GroupMessage) ([]string, string, error) {
	msgs, err := p.readLog(g.ID, max(0, trigger.Seq-routeHistory-1), 0)
	if err != nil {
		return nil, "", err
	}
	var history []GroupMessage
	for _, m := range msgs {
		if m.Seq < trigger.Seq && m.Status != StatusFailed {
			history = append(history, m)
		}
	}
	req := routeRequest(host.Locale(), g, bots, owner, history, trigger)
	var res pluginsdk.ModelCompleteResult
	err = retryQuota(ctx, func() error {
		var callErr error
		res, callErr = host.Model().Complete(ctx, req)
		return callErr
	})
	if err != nil {
		return nil, "", err
	}
	picked, reason := parseRoute(res.Text, g, bots)
	return picked, reason, nil
}

// routeError 把判断失败的原因写短：超时写 RouteTimedOut 交给界面翻译，其余保留原文。
func routeError(err error) string {
	if errors.Is(err, context.DeadlineExceeded) {
		return RouteTimedOut
	}
	return clipDetail(err.Error())
}

const routeSystemZH = `你是群聊「%[1]s」的群主「%[2]s」。用户在群里发了一条消息，没有 @ 任何人，由你判断这条消息该由哪些成员回答，可以是你自己。
- 通常只选一个最合适的成员；只有消息明确需要几个人分别回答时才多选。
- 拿不准时选你自己。
- 只输出一行 JSON，不要任何别的内容：{"pick":[成员编号],"reason":"一句话理由，不超过 30 个字"}`

const routeSystemEN = `You are "%[2]s", the owner of the group chat "%[1]s". The user posted a message in the group without @-mentioning anyone. Decide which members should answer it; you may pick yourself.
- Usually pick the single best member; pick several only when the message clearly asks for separate answers from several members.
- If unsure, pick yourself.
- Output one line of JSON and nothing else: {"pick":[member numbers],"reason":"one short sentence"}`

// routeRequest 写给群主的判断请求：带编号的成员与简介，最近几条群消息，以及这条新消息。
func routeRequest(locale string, g Group, bots []Bot, owner string, history []GroupMessage, trigger GroupMessage) pluginsdk.ModelCompleteRequest {
	in := turnInput{locale: locale, group: g, bots: bots}
	en := in.english()
	say := func(enText, zhText string) string {
		if en {
			return enText
		}
		return zhText
	}
	var sb strings.Builder
	sb.WriteString(say("Members:\n", "成员：\n"))
	for i, m := range g.Members {
		j := indexOfBot(bots, m.BotID)
		if j < 0 {
			continue
		}
		fmt.Fprintf(&sb, "%d. %s", i+1, bots[j].Name)
		if m.BotID == owner {
			sb.WriteString(say(" (owner, that is you)", "（群主，就是你）"))
		}
		if about := botAbout(bots[j]); about != "" {
			sb.WriteString(say(": ", "：") + about)
		}
		sb.WriteString("\n")
	}
	if len(history) > 0 {
		sb.WriteString(say("\nRecent messages:\n", "\n最近的群消息：\n"))
		for _, m := range history {
			sb.WriteString(in.authorName(m.Author) + say(": ", "：") + clipRunes(singleLine(m.Text), routeLineRunes) + "\n")
		}
	}
	sb.WriteString(say("\nThe user's new message:\n", "\n用户的新消息：\n"))
	sb.WriteString(clipRunes(strings.TrimSpace(trigger.Text), routeTextRunes))
	ownerName, model := owner, ""
	if i := indexOfBot(bots, owner); i >= 0 {
		ownerName, model = bots[i].Name, bots[i].Model
	}
	return pluginsdk.ModelCompleteRequest{
		Model:     model,
		System:    fmt.Sprintf(say(routeSystemEN, routeSystemZH), g.Name, ownerName),
		Messages:  []pluginsdk.ModelMessage{{Role: "user", Content: sb.String()}},
		MaxTokens: routeMaxTokens,
	}
}

// botAbout 是判断时给群主看的成员简介：有描述用描述，没有就取指令的第一行。
func botAbout(b Bot) string {
	if d := strings.TrimSpace(b.Description); d != "" {
		return clipRunes(d, routeAboutRunes)
	}
	line, _, _ := strings.Cut(strings.TrimSpace(b.Instructions), "\n")
	return clipRunes(strings.TrimSpace(line), routeAboutRunes)
}

// parseRoute 从判断结果里取出成员：只读第一个 JSON 对象，前后多写的字不管；编号和名字（可以带 @）都认，
// 只要群里的成员，去重并保持顺序。
func parseRoute(text string, g Group, bots []Bot) ([]string, string) {
	i := strings.Index(text, "{")
	if i < 0 {
		return nil, ""
	}
	var out struct {
		Pick   []json.RawMessage `json:"pick"`
		Reason string            `json:"reason"`
	}
	if json.NewDecoder(strings.NewReader(text[i:])).Decode(&out) != nil {
		return nil, ""
	}
	var ids []string
	for _, raw := range out.Pick {
		if id := pickedMember(raw, g, bots); id != "" && !slices.Contains(ids, id) {
			ids = append(ids, id)
		}
	}
	return ids, clipRunes(singleLine(out.Reason), routeReasonRunes)
}

// pickedMember 把判断结果里的一项换成成员 botId：数字或数字字符串按编号，其余按名字匹配，对不上返回空串。
func pickedMember(raw json.RawMessage, g Group, bots []Bot) string {
	var label string
	if json.Unmarshal(raw, &label) != nil {
		var n json.Number
		if json.Unmarshal(raw, &n) != nil {
			return ""
		}
		label = n.String()
	}
	label = strings.TrimSpace(strings.TrimLeft(strings.TrimSpace(label), "@＠"))
	if n, err := strconv.Atoi(label); err == nil {
		if n >= 1 && n <= len(g.Members) {
			return g.Members[n-1].BotID
		}
		return ""
	}
	for _, m := range g.Members {
		if i := indexOfBot(bots, m.BotID); i >= 0 && strings.EqualFold(bots[i].Name, label) {
			return m.BotID
		}
	}
	return ""
}
