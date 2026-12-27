// clearance.go 负责动作空隙过滤、动作池查询及发送消息反应的安全降级。

package pixelfox

import (
	"math"
)

// IdlePoolNames 返回闲时动作池中全部去重动作名称（保持声明顺序）。
func IdlePoolNames() []string {
	seen := make(map[string]bool, len(idleActionPool))
	out := make([]string, 0, len(idleActionPool))
	for _, n := range idleActionPool {
		if !seen[n] {
			seen[n] = true
			out = append(out, n)
		}
	}
	return out
}

// ClickPoolNames 返回点击反应池中全部动作名称。
func ClickPoolNames() []string {
	out := make([]string, len(clickReactionPool))
	copy(out, clickReactionPool)
	return out
}

// ActionMaxLeftCells 返回指定动作（含道具与粒子）的最大左伸格数；未知动作返回 0。
func ActionMaxLeftCells(name string) int {
	if def, ok := actionTable[name]; ok {
		return def.maxLeftCells
	}
	return 0
}

// ActionNames 返回全部已注册动作名称列表。
func ActionNames() []string {
	return []string{
		"lookAround", "blep", "stretch", "scratch", "chase", "dance",
		"peek", "doze", "laugh", "shy", "pounce", "patrol", "sneeze",
		"earWiggle", "yawn", "tailWag", "winkHop",
		"startle", "dizzy", "greet", "praise", "error", "question",
		"code", "codeAlt", "long", "readScroll", "flip", "inspect",
	}
}

// ActionFitsClearance 判断指定动作在当前缩放与左侧空隙下是否不会向左侵入障碍物区域。
func (c *Controller) ActionFitsClearance(name string) bool {
	def, ok := actionTable[name]
	if !ok {
		return false
	}
	if c.layout.LeftClearance <= 0 {
		return true
	}
	eff := c.layout.EffectiveCellSize()
	return float64(def.maxLeftCells)*eff <= c.layout.LeftClearance
}

func (c *Controller) pickFittingAction(pool []string, avoid string) (string, bool) {
	opts := make([]string, 0, len(pool))
	for _, n := range pool {
		if c.ActionFitsClearance(n) && n != avoid {
			opts = append(opts, n)
		}
	}
	if len(opts) == 0 {
		for _, n := range pool {
			if c.ActionFitsClearance(n) {
				opts = append(opts, n)
			}
		}
	}
	if len(opts) == 0 {
		return "", false
	}
	idx := int(math.Floor(c.nextRand() * float64(len(opts))))
	if idx >= len(opts) {
		idx = len(opts) - 1
	}
	return opts[idx], true
}

// ClassifyText 按样片规则为纯文本发送内容分类并返回对应反应类别名。
func ClassifyText(s string) string {
	return string(ClassifySend(SendInput{Text: s}))
}

// SendMessage 触发发送消息后的反应动作与轻微下压弹跳；若当前空隙放不下分类动作则自动降级为安全原地反应。
func (c *Controller) SendMessage(text string) string {
	_, act := c.SendMessageInput(SendInput{Text: text})
	return act
}
