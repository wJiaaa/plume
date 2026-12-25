// ask_user.go 定义非审批人工请求契约（HumanRequester）与纯单轨多题 ask_user 领域模型、链接校验及入参规整。
package workflow

import (
	"context"
	"encoding/json"
	"fmt"
	"math"
	"net/url"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"
)

// DefaultAskUserTimeout 是完全访问与派生子会话场景下 ask_user 卡片的默认自动推进等待时长（5 分钟）。
const DefaultAskUserTimeout = 5 * time.Minute

// ask_user 领域结构化边界常量。
const (
	MaxAskUserQuestions      = 4
	MaxAskHeaderRunes        = 16
	MaxAskOptionPreviewBytes = 8 * 1024
	MaxAskActionURLLen       = 2048
	MaxAskActionLabelRunes   = 80
)

// HumanRequestKind 区分非审批人工请求通道中的问答与计划审批两类请求。
type HumanRequestKind string

// HumanKindQuestion 与 HumanKindPlan 区分人工确认卡片是自由问答还是计划审批。
const (
	HumanKindQuestion HumanRequestKind = "question"
	HumanKindPlan     HumanRequestKind = "plan"
)

// AskQuestionKind 区分单道提问的交互题型（选项、自由文本或数值输入）。
type AskQuestionKind string

// AskKindChoice、AskKindText 与 AskKindNumber 定义 ask_user 支持的三类单题交互形态。
const (
	AskKindChoice AskQuestionKind = "choice"
	AskKindText   AskQuestionKind = "text"
	AskKindNumber AskQuestionKind = "number"
)

// AskOption 描述 ask_user 选择题的单个候选项及可选 Markdown 预览片段（<= 8 KiB）。
type AskOption struct {
	Label       string `json:"label"`
	Description string `json:"description,omitempty"`
	Recommended bool   `json:"recommended,omitempty"`
	Preview     string `json:"preview,omitempty"`
}

// AskQuestion 描述单轨多题 ask_user 请求中的单个问题项（单题即 Questions 长度为 1）。
type AskQuestion struct {
	ID                 string          `json:"id"`                      // 校验规整后必填唯一（缺省自动赋 q1..q4）
	Header             string          `json:"header,omitempty"`        // 短标签（<= 16 rune），多题步进条使用
	Question           string          `json:"question"`                // 必填题干
	Kind               AskQuestionKind `json:"kind,omitempty"`          // 缺省 "choice"
	Options            []AskOption     `json:"options,omitempty"`       // choice 必填 2..8 项；text/number 严禁携带
	SelectionMode      string          `json:"selectionMode,omitempty"` // "single"(默认) | "multi"
	AllowCustomInput   bool            `json:"allowCustomInput,omitempty"`
	AllowSkip          bool            `json:"allowSkip,omitempty"`
	DefaultOptionIndex *int            `json:"defaultOptionIndex,omitempty"`
	Placeholder        string          `json:"placeholder,omitempty"`
	Min                *float64        `json:"min,omitempty"`
	Max                *float64        `json:"max,omitempty"`
	Step               *float64        `json:"step,omitempty"`
	Unit               string          `json:"unit,omitempty"`
}

// EffectiveKind 返回缺省补齐为 AskKindChoice 的生效题型。
func (q AskQuestion) EffectiveKind() AskQuestionKind {
	if q.Kind == "" {
		return AskKindChoice
	}
	return q.Kind
}

// AskAction 描述提问卡附带的可选外部操作链接（唯一安全来源：仅接受无凭据 https://）。
type AskAction struct {
	URL   string `json:"url"`
	Label string `json:"label,omitempty"`
}

// DisplayHost 严格校验 Action.URL 为无凭据、无控制与空白字符的 https:// 地址（<= 2048 字节）。
// 合法时返回供界面展示的主机名（非 443 端口保留 host:port），非法或为空返回空串。
func (a AskAction) DisplayHost() string {
	rawURL := a.URL
	if rawURL == "" || len(rawURL) > MaxAskActionURLLen || !strings.HasPrefix(rawURL, "https://") || !utf8.ValidString(rawURL) {
		return ""
	}
	for _, r := range rawURL {
		if r < 0x20 || r == 0x7f || unicode.IsControl(r) || unicode.IsSpace(r) {
			return ""
		}
	}
	u, err := url.Parse(rawURL)
	if err != nil || u.Scheme != "https" || u.Host == "" || u.Hostname() == "" || u.User != nil {
		return ""
	}
	if port := u.Port(); port != "" && port != "443" {
		return u.Host
	}
	return u.Hostname()
}

// AskUserInput 是 ask_user 工具的唯一规范化输入载荷（1..4 题，单题即 1 元素）。
type AskUserInput struct {
	Questions  []AskQuestion `json:"questions"`
	Action     *AskAction    `json:"action,omitempty"`
	ChildTitle string        `json:"childTitle,omitempty"`
}

// AskOutcome 表示 ask_user 卡片结算时的四种权威终态。
type AskOutcome string

// AskOutcomeAnswered 等常量定义 ask_user 答复终态枚举。
const (
	AskOutcomeAnswered      AskOutcome = "answered"
	AskOutcomeDismissed     AskOutcome = "dismissed"
	AskOutcomeExpired       AskOutcome = "expired"
	AskOutcomeRepliedInChat AskOutcome = "replied_in_chat"
)

// AskAnswer 表示单道问题的类型化用户作答，严格正交区分预设选项索引、自定义文本、数值与补充说明。
type AskAnswer struct {
	QuestionID string   `json:"questionId"`
	Selected   []int    `json:"selected,omitempty"`
	CustomText string   `json:"customText,omitempty"`
	Number     *float64 `json:"number,omitempty"`
	Notes      string   `json:"notes,omitempty"`
	Skipped    bool     `json:"skipped,omitempty"`
}

// AskUserReply 表示用户在 ask_user 卡片或对话输入框直回的统一结构化结果。
type AskUserReply struct {
	Outcome     AskOutcome  `json:"outcome"`
	Answers     []AskAnswer `json:"answers,omitempty"`
	ChatMessage string      `json:"chatMessage,omitempty"`
}

// HumanRequest 表示工具经非审批通道发往宿主的交互请求。
type HumanRequest struct {
	ID        string
	CallID    string
	SessionID string
	// ToolName 为宿主从权威 CallBinding 注入的 <pluginID>/<toolName>，仅用于 request_card 精准匹配。
	ToolName string
	Kind     HumanRequestKind
	Title    string
	Payload  json.RawMessage
}

// HumanResponse 返回用户在非审批交互卡片上的序列化答复或取消/超时状态。
type HumanResponse struct {
	AnsweredBy string
	Payload    json.RawMessage
	Declined   bool
	Expired    bool
}

// HumanRequester 由宿主实现：挂入统一非审批队列并绕过权限模式/alwaysAllow/tool.approve 钩子。
type HumanRequester func(ctx context.Context, req HumanRequest) (HumanResponse, error)

// ValidateAskUserInput 校验并规范化纯单轨 ask_user 入参（1..4 题、唯一 ID 自动补齐、三题型边界与 HTTPS 动作链接）。
func ValidateAskUserInput(in AskUserInput) (AskUserInput, error) {
	if len(in.Questions) == 0 {
		return in, fmt.Errorf("ask_user: questions is required (1 to %d items)", MaxAskUserQuestions)
	}
	if len(in.Questions) > MaxAskUserQuestions {
		return in, fmt.Errorf("ask_user: questions must contain at most %d items (got %d)", MaxAskUserQuestions, len(in.Questions))
	}

	if in.Action != nil {
		act, err := validateAskAction(*in.Action)
		if err != nil {
			return in, err
		}
		in.Action = &act
	}

	// 先登记所有显式声明的唯一 ID，再为缺失 ID 的题目顺序分配不冲突的 q1..q4。
	claimedIDs := make(map[string]struct{}, len(in.Questions))
	for i, q := range in.Questions {
		id := strings.TrimSpace(q.ID)
		if id == "" {
			continue
		}
		if hasControlOrSpace(id) || len(id) > 64 {
			return in, fmt.Errorf("ask_user: questions[%d].id %q is invalid", i, id)
		}
		if _, dup := claimedIDs[id]; dup {
			return in, fmt.Errorf("ask_user: duplicate question id %q", id)
		}
		claimedIDs[id] = struct{}{}
	}

	normQs := make([]AskQuestion, 0, len(in.Questions))
	nextAuto := 1
	for i, q := range in.Questions {
		prefix := ""
		if len(in.Questions) > 1 {
			prefix = fmt.Sprintf("questions[%d].", i)
		}
		id := strings.TrimSpace(q.ID)
		if id == "" {
			for {
				cand := fmt.Sprintf("q%d", nextAuto)
				nextAuto++
				if _, used := claimedIDs[cand]; !used {
					id = cand
					claimedIDs[cand] = struct{}{}
					break
				}
			}
		}
		q.ID = id
		nq, err := validateAskQuestion(q, prefix)
		if err != nil {
			return in, err
		}
		normQs = append(normQs, nq)
	}
	in.Questions = normQs
	in.ChildTitle = strings.TrimSpace(in.ChildTitle)
	return in, nil
}

func validateAskAction(act AskAction) (AskAction, error) {
	if act.DisplayHost() == "" {
		return act, fmt.Errorf("ask_user: action.url must be a credential-free https:// URL within %d bytes", MaxAskActionURLLen)
	}
	if act.Label != "" {
		lbl := strings.TrimSpace(act.Label)
		if lbl == "" || hasControlRune(lbl) || utf8.RuneCountInString(lbl) > MaxAskActionLabelRunes {
			return act, fmt.Errorf("ask_user: action.label must be valid text within %d runes", MaxAskActionLabelRunes)
		}
		act.Label = lbl
	}
	return act, nil
}

func validateAskQuestion(q AskQuestion, prefix string) (AskQuestion, error) {
	q.Header = strings.TrimSpace(q.Header)
	if q.Header != "" {
		if !utf8.ValidString(q.Header) || hasControlRune(q.Header) || utf8.RuneCountInString(q.Header) > MaxAskHeaderRunes {
			return q, fmt.Errorf("ask_user: %sheader must be valid text within %d runes", prefix, MaxAskHeaderRunes)
		}
	}
	q.Question = strings.TrimSpace(q.Question)
	q.Placeholder = strings.TrimSpace(q.Placeholder)
	if q.Question == "" {
		return q, fmt.Errorf("ask_user: %squestion is required", prefix)
	}

	kind := AskQuestionKind(strings.ToLower(strings.TrimSpace(string(q.Kind))))
	if kind == "" {
		kind = AskKindChoice
	}
	q.Kind = kind
	hasNumField := q.Min != nil || q.Max != nil || q.Step != nil || strings.TrimSpace(q.Unit) != ""

	switch kind {
	case AskKindChoice:
		if hasNumField {
			return q, fmt.Errorf("ask_user: %schoice question must not set min/max/step/unit", prefix)
		}
		if len(q.Options) == 1 {
			return q, fmt.Errorf("ask_user: %schoice question needs 2 to 8 distinct options (got 1); provide at least 2 options or use kind='text'", prefix)
		}
		if len(q.Options) < 2 || len(q.Options) > 8 {
			return q, fmt.Errorf("ask_user: %soptions must contain between 2 and 8 items (got %d)", prefix, len(q.Options))
		}
		seen := make(map[string]bool, len(q.Options))
		opts := make([]AskOption, 0, len(q.Options))
		for i, opt := range q.Options {
			lbl := strings.TrimSpace(opt.Label)
			if lbl == "" {
				return q, fmt.Errorf("ask_user: %soption[%d] label cannot be empty", prefix, i)
			}
			if seen[lbl] {
				return q, fmt.Errorf("ask_user: %sduplicate option label %q", prefix, lbl)
			}
			seen[lbl] = true
			if !utf8.ValidString(opt.Preview) || len(opt.Preview) > MaxAskOptionPreviewBytes {
				return q, fmt.Errorf("ask_user: %soption[%d] preview must be valid UTF-8 within %d bytes", prefix, i, MaxAskOptionPreviewBytes)
			}
			opts = append(opts, AskOption{
				Label:       lbl,
				Description: strings.TrimSpace(opt.Description),
				Recommended: opt.Recommended,
				Preview:     opt.Preview,
			})
		}
		q.Options = opts

		mode := strings.ToLower(strings.TrimSpace(q.SelectionMode))
		if mode == "" {
			mode = "single"
		}
		if mode != "single" && mode != "multi" {
			return q, fmt.Errorf("ask_user: %sselectionMode must be 'single' or 'multi' (got %q)", prefix, q.SelectionMode)
		}
		q.SelectionMode = mode

		if q.DefaultOptionIndex != nil {
			idx := *q.DefaultOptionIndex
			if idx < 0 || idx >= len(q.Options) {
				return q, fmt.Errorf("ask_user: %sdefaultOptionIndex %d out of range [0, %d)", prefix, idx, len(q.Options))
			}
		}
		return q, nil

	case AskKindText:
		if len(q.Options) > 0 {
			return q, fmt.Errorf("ask_user: %stext question must not carry options", prefix)
		}
		if q.DefaultOptionIndex != nil || strings.TrimSpace(q.SelectionMode) != "" || hasNumField {
			return q, fmt.Errorf("ask_user: %stext question forbids selectionMode, defaultOptionIndex, and number bounds", prefix)
		}
		return q, nil

	case AskKindNumber:
		if len(q.Options) > 0 {
			return q, fmt.Errorf("ask_user: %snumber question must not carry options", prefix)
		}
		if q.DefaultOptionIndex != nil || strings.TrimSpace(q.SelectionMode) != "" {
			return q, fmt.Errorf("ask_user: %snumber question forbids selectionMode and defaultOptionIndex", prefix)
		}
		if err := validateAskNumberSpec(prefix, q.Min, q.Max, q.Step, q.Unit); err != nil {
			return q, err
		}
		q.Unit = strings.TrimSpace(q.Unit)
		return q, nil

	default:
		return q, fmt.Errorf("ask_user: %skind must be 'choice', 'text', or 'number' (got %q)", prefix, q.Kind)
	}
}

func validateAskNumberSpec(prefix string, minV, maxV, step *float64, unit string) error {
	if minV != nil && (math.IsNaN(*minV) || math.IsInf(*minV, 0)) {
		return fmt.Errorf("ask_user: %smin must be a finite number", prefix)
	}
	if maxV != nil && (math.IsNaN(*maxV) || math.IsInf(*maxV, 0)) {
		return fmt.Errorf("ask_user: %smax must be a finite number", prefix)
	}
	if minV != nil && maxV != nil && *minV > *maxV {
		return fmt.Errorf("ask_user: %smin (%g) cannot exceed max (%g)", prefix, *minV, *maxV)
	}
	if step != nil && (math.IsNaN(*step) || math.IsInf(*step, 0) || *step <= 0) {
		return fmt.Errorf("ask_user: %sstep must be a positive finite number", prefix)
	}
	if u := strings.TrimSpace(unit); u != "" {
		if !utf8.ValidString(u) || hasControlRune(u) || utf8.RuneCountInString(u) > 32 {
			return fmt.Errorf("ask_user: %sunit must be valid text within 32 runes", prefix)
		}
	}
	return nil
}

// ResolveAskQuestionDefaultOption 返回单道选择题在跳过或超时时的优先回退选项：
// 优先采用显式指定的 DefaultOptionIndex，其次采用首个标记 Recommended 的选项；非 choice 题返回 false。
func ResolveAskQuestionDefaultOption(q AskQuestion) (AskOption, bool) {
	if q.EffectiveKind() != AskKindChoice {
		return AskOption{}, false
	}
	if q.DefaultOptionIndex != nil {
		idx := *q.DefaultOptionIndex
		if idx >= 0 && idx < len(q.Options) {
			return q.Options[idx], true
		}
	}
	for _, opt := range q.Options {
		if opt.Recommended {
			return opt, true
		}
	}
	return AskOption{}, false
}

func hasControlRune(s string) bool {
	for _, r := range s {
		if r < 0x20 || r == 0x7f || unicode.IsControl(r) {
			return true
		}
	}
	return false
}

func hasControlOrSpace(s string) bool {
	for _, r := range s {
		if r < 0x20 || r == 0x7f || unicode.IsControl(r) || unicode.IsSpace(r) {
			return true
		}
	}
	return false
}
