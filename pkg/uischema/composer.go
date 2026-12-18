// composer.go 定义 page_composer 槽位的宿主原生输入框声明、深拷贝、严格解码与发送/停止动作校验。
package uischema

import (
	"fmt"
	"slices"
	"strings"

	"github.com/wJiaaa/plume/pkg/internal/strictjson"
)

const (
	// MaxComposerMentions 是 page_composer 单份文档允许声明的最大 @ 候选数。
	MaxComposerMentions = 64
	// MaxComposerTextRunes 是 page_composer 一次发送正文的最大 Unicode 字符数。
	MaxComposerTextRunes = 16384
	// MaxComposerModelRunes 是 page_composer 模型 ID 的最大 Unicode 字符数。
	MaxComposerModelRunes = 256
)

// ComposerSpec 描述 page_composer 槽位：宿主在插件页面底部绘制与主对话同款的原生输入框。
// 用户发送时宿主以 SubmitAction 回调插件，Values 为 text（Markdown 正文）、mentions（被 @ 的候选 ID，按出现顺序）
// 与 model（开启 Model 时为所选模型 ID，空串表示跟随默认）；Busy 为真时发送键变为停止键，点击回调 StopAction。
type ComposerSpec struct {
	SubmitAction string            `json:"submitAction"`
	StopAction   string            `json:"stopAction,omitempty"`
	Placeholder  string            `json:"placeholder,omitempty"`
	Busy         bool              `json:"busy,omitempty"`
	Mentions     []ComposerMention `json:"mentions,omitempty"`
	Model        *ComposerModel    `json:"model,omitempty"`
}

// ComposerMention 是一个 @ 候选：选中后宿主把「@Label 」插入正文，发送时按出现顺序回传 ID。
type ComposerMention struct {
	ID       string `json:"id"`
	Label    string `json:"label"`
	Subtitle string `json:"subtitle,omitempty"`
	Icon     string `json:"icon,omitempty"`
}

// ComposerModel 在输入框左下角显示模型胶囊：Current 为当前模型 ID（空串表示跟随默认），
// DefaultLabel 非空时在模型列表顶部提供「跟随默认」项。
type ComposerModel struct {
	Current      string `json:"current,omitempty"`
	DefaultLabel string `json:"defaultLabel,omitempty"`
}

// Clone 返回 ComposerSpec 的深拷贝。
func (c *ComposerSpec) Clone() *ComposerSpec {
	if c == nil {
		return nil
	}
	cp := *c
	cp.Mentions = slices.Clone(c.Mentions)
	if c.Model != nil {
		m := *c.Model
		cp.Model = &m
	}
	return &cp
}

// Validate 校验输入框声明的动作 ID、文案、@ 候选与模型配置。
func (c ComposerSpec) Validate() error {
	if !isValidID(c.SubmitAction) {
		return fmt.Errorf("composer: invalid submitAction %q", c.SubmitAction)
	}
	if c.StopAction != "" && (!isValidID(c.StopAction) || c.StopAction == c.SubmitAction) {
		return fmt.Errorf("composer: invalid stopAction %q", c.StopAction)
	}
	if c.Placeholder != "" && !isValidTooltip(c.Placeholder) {
		return fmt.Errorf("composer: invalid placeholder")
	}
	if len(c.Mentions) > MaxComposerMentions {
		return fmt.Errorf("composer: at most %d mentions", MaxComposerMentions)
	}
	seen := make(map[string]struct{}, len(c.Mentions))
	for _, m := range c.Mentions {
		if !isValidID(m.ID) {
			return fmt.Errorf("composer: invalid mention id %q", m.ID)
		}
		if _, dup := seen[m.ID]; dup {
			return fmt.Errorf("composer: duplicate mention id %q", m.ID)
		}
		seen[m.ID] = struct{}{}
		if !isValidLabel(m.Label) || strings.ContainsAny(m.Label, "@\n\t") {
			return fmt.Errorf("composer: mention %q has invalid label", m.ID)
		}
		if m.Subtitle != "" && !isValidTooltip(m.Subtitle) {
			return fmt.Errorf("composer: mention %q has invalid subtitle", m.ID)
		}
		if m.Icon != "" && !isValidIcon(m.Icon) {
			return fmt.Errorf("composer: mention %q has invalid icon %q", m.ID, m.Icon)
		}
	}
	if c.Model != nil {
		if c.Model.Current != "" && !isValidBoundedText(c.Model.Current, MaxComposerModelRunes, false) {
			return fmt.Errorf("composer: invalid model.current")
		}
		if c.Model.DefaultLabel != "" && !isValidLabel(c.Model.DefaultLabel) {
			return fmt.Errorf("composer: invalid model.defaultLabel")
		}
	}
	return nil
}

func decodeComposerSpec(n *strictjson.Node) (*ComposerSpec, error) {
	if err := n.CheckObjectFields([]string{"submitAction"}, []string{"stopAction", "placeholder", "busy", "mentions", "model"}); err != nil {
		return nil, err
	}
	r := strictjson.FieldReader{Node: n}
	out := &ComposerSpec{
		SubmitAction: r.ReqStr("submitAction"),
		StopAction:   r.OptStr("stopAction"),
		Placeholder:  r.OptStr("placeholder"),
		Busy:         r.OptBool("busy"),
	}
	if r.Err != nil {
		return nil, r.Err
	}
	mentions, err := strictjson.DecodeArrayField(n, "mentions", func(e *strictjson.Node) (ComposerMention, error) {
		if err := e.CheckObjectFields([]string{"id", "label"}, []string{"subtitle", "icon"}); err != nil {
			return ComposerMention{}, err
		}
		er := strictjson.FieldReader{Node: e}
		m := ComposerMention{ID: er.ReqStr("id"), Label: er.ReqStr("label"), Subtitle: er.OptStr("subtitle"), Icon: er.OptStr("icon")}
		return m, er.Err
	})
	if err != nil {
		return nil, err
	}
	out.Mentions = mentions
	if mn := n.Get("model"); mn != nil {
		if err := mn.CheckObjectFields(nil, []string{"current", "defaultLabel"}); err != nil {
			return nil, fmt.Errorf("model: %w", err)
		}
		mr := strictjson.FieldReader{Node: mn}
		out.Model = &ComposerModel{Current: mr.OptStr("current"), DefaultLabel: mr.OptStr("defaultLabel")}
		if mr.Err != nil {
			return nil, fmt.Errorf("model: %w", mr.Err)
		}
	}
	return out, nil
}

// validateComposerAction 校验 page_composer 的发送/停止动作；matched 为 false 表示动作不属于输入框。
// 发送须带非空 text，mentions 只能是已声明的候选 ID，model 仅在开启模型胶囊时出现。
func validateComposerAction(c ComposerSpec, ev ActionEvent) (matched bool, err error) {
	if c.StopAction != "" && ev.ActionID == c.StopAction {
		if len(ev.Values) != 0 {
			return true, fmt.Errorf("composer stop action %q must carry empty values", ev.ActionID)
		}
		return true, nil
	}
	if ev.ActionID != c.SubmitAction {
		return false, nil
	}
	if _, ok := ev.Values["text"]; !ok {
		return true, fmt.Errorf("composer submit requires text")
	}
	for key, raw := range ev.Values {
		if len(raw) == 0 || len(raw) > MaxDocumentBytes {
			return true, fmt.Errorf("composer submit value %q has invalid length", key)
		}
		val, err := strictjson.Parse(raw, MaxJSONDepth)
		if err != nil {
			return true, fmt.Errorf("composer submit value %q invalid JSON: %w", key, err)
		}
		switch key {
		case "text":
			s, err := val.AsString()
			if err != nil || strings.TrimSpace(s) == "" || !isValidBoundedText(s, MaxComposerTextRunes, true) {
				return true, fmt.Errorf("composer submit text must be non-blank and at most %d runes", MaxComposerTextRunes)
			}
		case "mentions":
			ids, err := val.AsStringSlice()
			if err != nil || len(ids) > len(c.Mentions) {
				return true, fmt.Errorf("composer submit mentions must be an array of declared mention ids")
			}
			for _, id := range ids {
				if !slices.ContainsFunc(c.Mentions, func(m ComposerMention) bool { return m.ID == id }) {
					return true, fmt.Errorf("composer submit mentions undeclared id %q", id)
				}
			}
		case "model":
			s, err := val.AsString()
			if c.Model == nil || err != nil || (s != "" && !isValidBoundedText(s, MaxComposerModelRunes, false)) {
				return true, fmt.Errorf("composer submit model requires model picker and a valid model id")
			}
		default:
			return true, fmt.Errorf("composer submit carries unknown value %q", key)
		}
	}
	return true, nil
}
