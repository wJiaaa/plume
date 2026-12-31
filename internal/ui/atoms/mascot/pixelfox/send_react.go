// send_react.go 实现 8 类发送内容纯本地分类、连续同类变体反应以及减弱动态效果下的静坐与静态表情切换。

package pixelfox

import (
	"image/color"
	"math"
	"regexp"
	"strings"
)

// SendCategory 表示发送内容在本地纯函数分类后的 8 种反应类别。
type SendCategory string

const (
	SendKindPraise     SendCategory = "praise"     // 夸奖或感谢
	SendKindError      SendCategory = "error"      // 报错或求助
	SendKindQuestion   SendCategory = "question"   // 提问
	SendKindCode       SendCategory = "code"       // 代码
	SendKindLong       SendCategory = "long"       // 长文
	SendKindAttachment SendCategory = "attachment" // 带附件或图片
	SendKindShort      SendCategory = "short"      // 很短的一句
	SendKindOther      SendCategory = "other"      // 其他
)

// SendInput 描述一次待分类的发送输入（仅用本地文本与附件数量，零网络/模型调用）。
type SendInput struct {
	Text            string
	AttachmentCount int
	ImageCount      int
}

func init() {
	actionTable["inspect"] = actionDef{
		dur:          2.4,
		maxLeftCells: 18,
		fn: func(c *Controller, s float64, st *Pose, _ *activeAction) actionResult {
			c.once("pic", func() {
				c.pop("pic", 0, -90, 0, -10, 1.1, paletteRGBA['b'])
				c.pop("star", 36, -68, 8, -16, 0.8, paletteRGBA['y'])
			})
			switch {
			case s < 0.75:
				st.Body = "crouch"
				st.Eyes = "wide"
				st.Mouth = 6
				st.EarL = "perk"
				st.EarR = "perk"
				st.FY = 1
				st.Tail = pickInt(s, 0.14, []int{0, 1, 2, 1})
			case s < 1.55:
				st.Tilt = pickInt(s, 0.35, []int{1, -1})
				st.Eyes = "wide"
				st.Mouth = 3
				st.EarL = "perk"
				st.EarR = "perk"
				st.Tail = pickInt(s, 0.12, []int{0, 2})
			default:
				st.Eyes = "happy"
				st.Mouth = 1
				st.ArmL = "up"
				st.Tail = pickInt(s, 0.14, []int{0, 1, 2, 1})
			}
			return actionResult{}
		},
	}
	actionTable["codeAlt"] = actionDef{
		dur:          3.0,
		maxLeftCells: 22,
		fn: func(c *Controller, s float64, st *Pose, _ *activeAction) actionResult {
			st.Prop = "laptop"
			st.FY = 1
			st.Turn = pickInt(s, 0.42, []int{1, 0, -1, 0})
			st.HY = float64(pickInt(s, 0.12, []int{0, 1, 0}))
			if s < 0.35 {
				st.Eyes = "happy"
			} else if math.Mod(s, 1.1) > 0.95 {
				st.Eyes = "winkR"
			} else {
				st.Eyes = "open"
			}
			st.EarL = "perk"
			st.EarR = pickStr(s, 0.35, []string{"up", "out"})
			st.Tail = pickInt(s, 0.16, []int{0, 2, 1, 0})
			c.every("ca", int(math.Floor(s/0.22)), func(n int) {
				dxs := [3]float64{24, -22, 4}
				cols := [3]color.RGBA{paletteRGBA['y'], paletteRGBA['b'], paletteRGBA['n']}
				m := n % 3
				c.pop("star", dxs[m], -42, 0, -64, 0.65, cols[m])
			})
			return actionResult{}
		},
	}
}

// 英文关键词一律整词匹配，避免 debug 命中 bug、greater 命中 great；中文没有词界，改用不会误伤常见词的词组。
var (
	reSendError = regexp.MustCompile(`(?i)\b(?:errors?|panic|exceptions?|traceback|stack\s*trace|crash(?:e[sd]|ing)?|fail(?:s|ed|ure)?|bugs?|undefined|null\s*pointer|segfault|help\s*me|stuck)\b|` +
		`报错|崩溃|崩了|闪退|失败|(?:^|[^行])不行|出错|异常|求助|救命|卡住`)
	reSendCodeLine = regexp.MustCompile(`[{};]\s*$|=>|:=|^\s*(?:func|const|let|var|package|import|return|class|def|struct|interface|function|SELECT)\b|^\s*#include|\b(?:fmt|console)\.\w+\(`)
	reSendCodeWord = regexp.MustCompile(`(?i)代码|\b(?:code|snippet)\b`)
	reSendPraise   = regexp.MustCompile(`(?i)\b(?:nice|great|love|thanks?|awesome|perfect|amazing|brilliant|well\s*done|good\s*job)\b|` +
		`谢谢|感谢|多谢|谢啦|谢了|[太真很好超]棒|^棒|棒极|厉害|爱了|真爱|[点很超太真]赞|^赞|[太真好]牛|^牛|牛逼|真好|太好|给力|(?:^|[^不])(?:喜欢|好看|完美)`)
	reSendQuestion = regexp.MustCompile(`[?？][!！?？~～)）」』”"'\s]*$`)
	reSendFence    = regexp.MustCompile("(?s)```.*?(?:```|$)")
)

// sendLongRunes 是按长文处理的字数下限（不含）。
const sendLongRunes = 200

// looksLikeCode 判断去掉代码围栏后的正文是否本身就是代码：四成以上的非空行带代码特征。
func looksLikeCode(prose string) bool {
	lines, hits := 0, 0
	for _, line := range strings.Split(prose, "\n") {
		if strings.TrimSpace(line) == "" {
			continue
		}
		lines++
		if reSendCodeLine.MatchString(line) {
			hits++
		}
	}
	return hits > 0 && hits*5 >= lines*2
}

// ClassifySend 用纯本地规则将发送内容分为 8 类，中英文通用且结果完全确定。
func ClassifySend(in SendInput) SendCategory {
	trimmed := strings.TrimSpace(in.Text)
	hasMedia := in.AttachmentCount > 0 || in.ImageCount > 0
	if trimmed == "" && hasMedia {
		return SendKindAttachment
	}
	// 围栏里的代码常带 error 之类的词，报错只看正文怎么说。
	prose := strings.TrimSpace(reSendFence.ReplaceAllString(trimmed, ""))
	bareCode := looksLikeCode(prose)
	long := len([]rune(prose)) > sendLongRunes
	switch {
	case !bareCode && !long && reSendError.MatchString(prose):
		return SendKindError
	case bareCode || prose != trimmed:
		return SendKindCode
	case hasMedia:
		return SendKindAttachment
	case long:
		return SendKindLong
	case reSendQuestion.MatchString(trimmed):
		return SendKindQuestion
	case reSendCodeWord.MatchString(trimmed):
		return SendKindCode
	case reSendPraise.MatchString(trimmed):
		return SendKindPraise
	case trimmed != "" && len([]rune(trimmed)) <= 4:
		return SendKindShort
	default:
		return SendKindOther
	}
}

var sendActionPools = map[SendCategory][]string{
	SendKindPraise:     {"praise", "laugh"},
	SendKindError:      {"error", "startle"},
	SendKindQuestion:   {"question", "lookAround"},
	SendKindCode:       {"code", "codeAlt"},
	SendKindLong:       {"readScroll", "long"},
	SendKindAttachment: {"inspect", "peek"},
	SendKindShort:      {"greet", "blep"},
	SendKindOther:      {"flip", "dance"},
}

// SendMessageInput 按 8 类内容触发对应大反应（连续同类发送自动轮换变体）；
// 开启减弱动态效果时仅瞬切对应静态表情，不产生过程动画、跳跃或粒子。
func (c *Controller) SendMessageInput(in SendInput) (SendCategory, string) {
	c.touch()
	c.typing = 0
	kind := ClassifySend(in)
	if c.sendVariant == nil {
		c.sendVariant = make(map[SendCategory]int, 8)
	}
	variant := c.sendVariant[kind]
	c.sendVariant[kind] = variant + 1

	if c.reducedMotion {
		c.act = nil
		c.returning = false
		c.hBlendActive = false
		c.parts = c.parts[:0]
		c.dip.x, c.dip.v = 0, 0
		c.foxX = c.layout.SeatX()
		c.foxH = 0
		c.foxY = c.layout.CompY
		c.pose = reducedSendPose(kind, variant)
		c.hasGrid = false
		c.syncGrid()
		return kind, string(kind)
	}

	pool := sendActionPools[kind]
	chosen := ""
	if len(pool) > 0 {
		start := variant % len(pool)
		for i := 0; i < len(pool); i++ {
			cand := pool[(start+i)%len(pool)]
			if c.ActionFitsClearance(cand) {
				chosen = cand
				break
			}
		}
	}
	if chosen == "" {
		var fallbacks []string
		switch kind {
		case SendKindPraise, SendKindShort, SendKindOther:
			fallbacks = []string{"winkHop", "laugh", "tailWag", "blep"}
		default:
			fallbacks = []string{"earWiggle", "lookAround", "blep", "yawn"}
		}
		start := variant % len(fallbacks)
		for i := 0; i < len(fallbacks); i++ {
			fb := fallbacks[(start+i)%len(fallbacks)]
			if c.ActionFitsClearance(fb) {
				chosen = fb
				break
			}
		}
	}
	if chosen != "" {
		c.Play(chosen)
	}
	c.dip.v += 50 * c.sizeScale()
	return kind, chosen
}

// SetReducedMotion 切换减弱动态效果模式；开启时立刻停掉一切过程动画并归位静坐。
func (c *Controller) SetReducedMotion(on bool) {
	if c.reducedMotion == on {
		return
	}
	c.reducedMotion = on
	if on {
		c.ResetToRestSeat()
	}
}

// ReducedMotion 返回当前是否处于减弱动态效果模式。
func (c *Controller) ReducedMotion() bool {
	return c.reducedMotion
}

// ResetToRestSeat 立即清零动作、粒子与偏移，稳稳坐在默认座位上（用于重新开启开关或切换减弱动态效果）。
func (c *Controller) ResetToRestSeat() {
	c.show = sendStageNone
	c.act = nil
	c.returning = false
	c.hasAnchor = false
	c.hBlendActive = false
	c.pendingGreetDelay = 0
	c.hasGlance = false
	c.quiet = 0
	c.typing = 0
	c.pet = 0
	c.hdAt = 0
	c.gazeX, c.gazeY = 0, 0
	c.headX, c.headY = 0, 0
	c.dip.x, c.dip.v = 0, 0
	c.parts = c.parts[:0]
	c.foxX = c.layout.SeatX()
	c.foxY = c.layout.CompY
	c.foxH = 0
	c.pose = RestPose()
	c.hasGrid = false
	c.hatFall = 0
	c.poseHat()
	c.syncGrid()
}

// RestoreReducedPose 在减弱动态效果下将临时反应表情切回静坐姿态。
func (c *Controller) RestoreReducedPose() {
	c.pose = RestPose()
	c.foxX = c.layout.SeatX()
	c.foxY = c.layout.CompY
	c.foxH = 0
	c.parts = c.parts[:0]
	c.hasGrid = false
	c.syncGrid()
}

func (c *Controller) applyReducedLook(gx, gy int) {
	c.gazeX, c.gazeY = gx, gy
	c.headX, c.headY = gx, gy
	c.hdAt = 0
	st := RestPose()
	turn := clampInt(gx, -1, 1)
	st.Turn = turn
	st.HX = float64(turn)
	if absInt(gx) > 1 {
		st.EX = signInt(gx)
	}
	st.FY = gy
	if gy < 0 {
		st.HY = -1
	} else if gy > 0 {
		st.HY = 1
	}
	c.pose = st
	c.hasGrid = false
	c.syncGrid()
}

func reducedSendPose(kind SendCategory, variant int) Pose {
	st := RestPose()
	alt := variant%2 != 0
	switch kind {
	case SendKindPraise:
		if alt {
			st.Eyes = "happy"
			st.Mouth = 1
			st.ArmL = "mouth"
			st.ArmR = "mouth"
			st.Tilt = 1
		} else {
			st.Eyes = "heart"
			st.Mouth = 1
			st.ArmL = "high"
			st.ArmR = "high"
		}
	case SendKindError:
		st.Eyes = "wide"
		st.Mouth = 6
		st.Puff = true
		st.EarL = "perk"
		st.EarR = "perk"
		if alt {
			st.Tilt = -1
		}
	case SendKindQuestion:
		st.Mouth = 6
		st.FY = -1
		if alt {
			st.Tilt = -1
			st.EarL = "perk"
			st.ArmL = "chin"
		} else {
			st.Tilt = 1
			st.EarR = "perk"
		}
	case SendKindCode:
		st.Prop = "laptop"
		st.FY = 1
		st.EarL = "perk"
		if alt {
			st.Eyes = "winkR"
			st.Turn = 1
		} else {
			st.Turn = -1
		}
	case SendKindLong:
		if alt {
			st.Eyes = "x"
			st.Mouth = 4
			st.EarL = "half"
			st.EarR = "half"
		} else {
			st.Turn = -1
			st.FY = 1
			st.Mouth = 7
			st.EarL = "perk"
			st.EarR = "perk"
		}
	case SendKindAttachment:
		st.Body = "crouch"
		st.Eyes = "wide"
		st.Mouth = 6
		st.EarL = "perk"
		st.EarR = "perk"
		if alt {
			st.Turn = 1
		}
	case SendKindShort:
		if alt {
			st.Eyes = "happy"
			st.Mouth = 1
			st.ArmL = "up"
			st.Tilt = 1
		} else {
			st.Mouth = 5
			st.Tilt = -1
			st.EarL = "out"
		}
	default:
		st.Eyes = "happy"
		st.Mouth = 1
		st.ArmL = "high"
		st.ArmR = "high"
		if alt {
			st.Eyes = "winkR"
		}
	}
	return st
}

func reducedClickPose(idx int) Pose {
	switch idx % 3 {
	case 0:
		st := RestPose()
		st.Eyes = "happy"
		st.Mouth = 1
		st.Tilt = 1
		return st
	case 1:
		st := RestPose()
		st.Eyes = "wide"
		st.Mouth = 6
		st.EarL = "perk"
		st.EarR = "perk"
		return st
	default:
		st := RestPose()
		st.Eyes = "winkR"
		st.Mouth = 5
		st.Tilt = -1
		return st
	}
}
