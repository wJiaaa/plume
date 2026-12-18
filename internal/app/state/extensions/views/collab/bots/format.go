// format.go 提供「智能体」视图的纯函数：左栏排序与过滤、时间格式、状态档位、头像轮换与权限档位换算。
package bots

import (
	"cmp"
	"fmt"
	"slices"
	"strings"
	"time"

	"plume/internal/infra/locales"
)

// nowFunc 供测试固定当前时间。
var nowFunc = time.Now

// rowStatus 是左栏第二行显示的状态档位。
type rowStatus int

const (
	statusIdle rowStatus = iota
	statusReplying
	statusAwaiting
	statusFailed
)

// statusOf 按「等你确认 > 回复中 > 出错了」的优先级换算状态。等审批时会话也在运行，所以先判审批。
func statusOf(m sessionMeta) rowStatus {
	switch {
	case m.AwaitingApproval:
		return statusAwaiting
	case m.Running:
		return statusReplying
	case m.Failed:
		return statusFailed
	default:
		return statusIdle
	}
}

// mdInline 是摘要里要去掉的行内 Markdown 标记；单个 * 和 _ 保留，免得误伤乘号和 snake_case。
var mdInline = strings.NewReplacer("**", "", "__", "", "~~", "", "`", "")

// plainLine 把一段回复摘成纯文本：去掉行首的标题、引用和列表标记，以及粗体、删除线和行内代码标记。
// 左栏第二行和执行流程卡片只显示文字，不显示 Markdown 符号。
func plainLine(text string) string {
	t := strings.TrimSpace(text)
	if h := strings.TrimLeft(t, "#"); len(h) < len(t) && strings.HasPrefix(h, " ") {
		t = h
	} else if strings.HasPrefix(t, ">") {
		t = t[1:]
	} else if len(t) > 2 && strings.ContainsRune("-*+", rune(t[0])) && t[1] == ' ' {
		t = t[2:]
	} else if n := len(t) - len(strings.TrimLeft(t, "0123456789")); n > 0 && len(t) > n+1 && (t[n] == '.' || t[n] == ')') && t[n+1] == ' ' {
		t = t[n+2:]
	}
	return strings.TrimSpace(mdInline.Replace(t))
}

// botStatus 在会话状态之外再看技能草稿：有草稿待确认时，空闲或出错的智能体也显示「等你确认」。
// 回复中仍显示回复中，回复完再提醒确认。
func botStatus(b botRecord, m sessionMeta) rowStatus {
	st := statusOf(m)
	if b.PendingSkills > 0 && (st == statusIdle || st == statusFailed) {
		return statusAwaiting
	}
	return st
}

// lastActivity 返回排序用的最近活动时间：会话更新时间，缺失时退回创建时间。
func lastActivity(b botRecord, m sessionMeta) int64 {
	return max(m.UpdatedAt, b.CreatedAt)
}

// sortedBotIDs 置顶在前，其余按最近活动时间倒序返回智能体 ID；query 非空时只保留名称包含它的项（不区分大小写）。
func sortedBotIDs(bots []botRecord, meta func(string) sessionMeta, query string) []string {
	q := strings.ToLower(strings.TrimSpace(query))
	type item struct {
		id     string
		at     int64
		pinned bool
	}
	items := make([]item, 0, len(bots))
	for _, b := range bots {
		if q != "" && !strings.Contains(strings.ToLower(b.Name), q) {
			continue
		}
		items = append(items, item{id: b.ID, at: lastActivity(b, meta(b.SessionID)), pinned: b.Pinned})
	}
	slices.SortStableFunc(items, func(a, b item) int {
		if a.pinned != b.pinned {
			if a.pinned {
				return -1
			}
			return 1
		}
		if c := cmp.Compare(b.at, a.at); c != 0 {
			return c
		}
		return cmp.Compare(a.id, b.id)
	})
	out := make([]string, len(items))
	for i, it := range items {
		out[i] = it.id
	}
	return out
}

// formatWhen 把 Unix 毫秒格式化为左栏时间：今天显示时分，昨天显示「昨天」，30 天内显示「N 天前」，更早显示月/日。
func formatWhen(ms int64, now time.Time) string {
	if ms <= 0 {
		return ""
	}
	t := time.UnixMilli(ms).In(now.Location())
	ty, tm, td := t.Date()
	ny, nm, nd := now.Date()
	if ty == ny && tm == nm && td == nd {
		return t.Format("15:04")
	}
	days := int(time.Date(ny, nm, nd, 0, 0, 0, 0, time.UTC).Sub(time.Date(ty, tm, td, 0, 0, 0, 0, time.UTC)).Hours() / 24)
	switch {
	case days == 1:
		return locales.SessionCardYesterday()
	case days > 1 && days < 30:
		return locales.SessionCardDaysAgo(days)
	default:
		return fmt.Sprintf("%d/%d", int(tm), td)
	}
}

// nextAvatar 给新智能体分一只还没被用过的小动物；全部用过后按数量轮换。
func nextAvatar(keys []string, bots []botRecord) string {
	if len(keys) == 0 {
		return ""
	}
	used := make(map[string]bool, len(bots))
	for _, b := range bots {
		used[b.Avatar] = true
	}
	for _, k := range keys {
		if !used[k] {
			return k
		}
	}
	return keys[len(bots)%len(keys)]
}

// permValues 与配置页三档分段一一对应：跟随全局、帮我批准、请求批准。
var permValues = [...]string{permFollow, permAuto, permAsk}

func permIndex(p string) int {
	if i := slices.Index(permValues[:], p); i >= 0 {
		return i
	}
	return 0
}

func permValue(i int) string {
	if i < 0 || i >= len(permValues) {
		return permFollow
	}
	return permValues[i]
}

// permAllowed 报告档位在全局设置下是否允许。只能收紧：全局是「请求批准」时，「帮我批准」更宽松，不允许。
func permAllowed(p, global string) bool {
	return !(global == permAsk && p == permAuto)
}

// charCount 按字符（而非字节）统计指令长度。
func charCount(text string) int {
	return len([]rune(text))
}
