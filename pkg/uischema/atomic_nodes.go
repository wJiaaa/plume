// atomic_nodes.go 定义原生轻槽位紧凑色块卡片网格（card_grid）的数据契约、严格解码与校验。
package uischema

import (
	"fmt"

	"github.com/wJiaaa/plume/pkg/internal/strictjson"
)

// SwatchPreview 仅承载纯十六进制语义色值，供宿主在紧凑色块芯片中绘制双栏色块，零脚本、零自由样式。
type SwatchPreview struct {
	Bg           string `json:"bg"`
	Sidebar      string `json:"sidebar"`
	Accent       string `json:"accent"`
	InkMuted     string `json:"inkMuted,omitempty"`
	InkFaint     string `json:"inkFaint,omitempty"`
	BackdropFrom string `json:"backdropFrom,omitempty"`
	BackdropTo   string `json:"backdropTo,omitempty"`
}

// Clone 返回 SwatchPreview 的值拷贝副本。
func (p *SwatchPreview) Clone() *SwatchPreview {
	if p == nil {
		return nil
	}
	cp := *p
	return &cp
}

// CardGridItem 描述紧凑卡片网格中的单个受控条目（按业务 ID 作为渲染稳定键）。
type CardGridItem struct {
	ID              string         `json:"id"`
	Title           string         `json:"title"`
	Subtitle        string         `json:"subtitle,omitempty"`
	Selected        bool           `json:"selected,omitempty"`
	BadgeIcon       string         `json:"badgeIcon,omitempty"`
	BadgeTooltip    string         `json:"badgeTooltip,omitempty"`
	ActionID        string         `json:"actionId"`
	RequiresGesture bool           `json:"requiresGesture,omitempty"`
	Preview         *SwatchPreview `json:"preview,omitempty"`
}

// Clone 返回 CardGridItem 的深拷贝。
func (it CardGridItem) Clone() CardGridItem {
	out := it
	if it.Preview != nil {
		out.Preview = it.Preview.Clone()
	}
	return out
}

// CardGridSpec 描述原生虚拟化紧凑多列色块卡片网格配置（layout 仅支持 compact）。
type CardGridSpec struct {
	Layout  string         `json:"layout,omitempty"`
	Columns int            `json:"columns,omitempty"`
	Gap     int            `json:"gap,omitempty"`
	Items   []CardGridItem `json:"items"`
}

// EffectiveLayout 返回卡片网格生效布局（固定为 "compact"）。
func (g CardGridSpec) EffectiveLayout() string {
	return "compact"
}

// Clone 返回 CardGridSpec 的深拷贝。
func (g *CardGridSpec) Clone() *CardGridSpec {
	if g == nil {
		return nil
	}
	cp := *g
	if len(g.Items) > 0 {
		cp.Items = make([]CardGridItem, len(g.Items))
		for i := range g.Items {
			cp.Items[i] = g.Items[i].Clone()
		}
	}
	return &cp
}

func decodeCardGridSpec(n *strictjson.Node) (*CardGridSpec, error) {
	if err := n.CheckObjectFields([]string{"items"}, []string{"layout", "columns", "gap"}); err != nil {
		return nil, err
	}
	r := strictjson.FieldReader{Node: n}
	spec := &CardGridSpec{Layout: r.OptStr("layout")}
	if r.Err != nil {
		return nil, r.Err
	}
	if v, ok, err := n.OptInt64("columns"); err != nil {
		return nil, fmt.Errorf("columns: %w", err)
	} else if ok {
		spec.Columns = int(v)
	}
	if v, ok, err := n.OptInt64("gap"); err != nil {
		return nil, fmt.Errorf("gap: %w", err)
	} else if ok {
		spec.Gap = int(v)
	}
	itemsNode := n.Get("items")
	if itemsNode == nil || itemsNode.Kind != strictjson.KindArray {
		return nil, fmt.Errorf("cardGrid requires array items")
	}
	if len(itemsNode.Elems) > MaxCardGridItemsTotal {
		return nil, fmt.Errorf("cardGrid items exceeds %d", MaxCardGridItemsTotal)
	}
	spec.Items = make([]CardGridItem, len(itemsNode.Elems))
	for i, elem := range itemsNode.Elems {
		it, err := decodeCardGridItem(elem)
		if err != nil {
			return nil, fmt.Errorf("items[%d]: %w", i, err)
		}
		spec.Items[i] = it
	}
	return spec, nil
}

func decodeCardGridItem(n *strictjson.Node) (CardGridItem, error) {
	req := []string{"id", "title", "actionId"}
	opt := []string{"subtitle", "selected", "badgeIcon", "badgeTooltip", "requiresGesture", "preview"}
	if err := n.CheckObjectFields(req, opt); err != nil {
		return CardGridItem{}, err
	}
	r := strictjson.FieldReader{Node: n}
	it := CardGridItem{
		ID:              r.ReqStr("id"),
		Title:           r.ReqStr("title"),
		Subtitle:        r.OptStr("subtitle"),
		Selected:        r.OptBool("selected"),
		BadgeIcon:       r.OptStr("badgeIcon"),
		BadgeTooltip:    r.OptStr("badgeTooltip"),
		ActionID:        r.ReqStr("actionId"),
		RequiresGesture: r.OptBool("requiresGesture"),
	}
	if r.Err != nil {
		return CardGridItem{}, r.Err
	}
	if pn := n.Get("preview"); pn != nil {
		pv, err := decodeSwatchPreview(pn)
		if err != nil {
			return CardGridItem{}, fmt.Errorf("preview: %w", err)
		}
		it.Preview = pv
	}
	return it, nil
}

func decodeSwatchPreview(n *strictjson.Node) (*SwatchPreview, error) {
	req := []string{"bg", "sidebar", "accent"}
	opt := []string{"inkMuted", "inkFaint", "backdropFrom", "backdropTo"}
	if err := n.CheckObjectFields(req, opt); err != nil {
		return nil, err
	}
	r := strictjson.FieldReader{Node: n}
	pv := &SwatchPreview{
		Bg:           r.ReqStr("bg"),
		Sidebar:      r.ReqStr("sidebar"),
		Accent:       r.ReqStr("accent"),
		InkMuted:     r.OptStr("inkMuted"),
		InkFaint:     r.OptStr("inkFaint"),
		BackdropFrom: r.OptStr("backdropFrom"),
		BackdropTo:   r.OptStr("backdropTo"),
	}
	return pv, r.Err
}

func validateCardGridNode(n Node, path string, st *docValidateState) error {
	if n.CardGrid == nil {
		return fmt.Errorf("%s: card_grid node requires cardGrid spec", path)
	}
	g := n.CardGrid
	if g.Layout != "" && g.Layout != "compact" {
		return fmt.Errorf("%s: unsupported cardGrid layout %q", path, g.Layout)
	}
	if g.Columns < 0 || g.Columns > 8 {
		return fmt.Errorf("%s: cardGrid columns %d out of range [0..8]", path, g.Columns)
	}
	if g.Gap < 0 || g.Gap > MaxGapPx {
		return fmt.Errorf("%s: cardGrid gap %d out of range [0..%d]", path, g.Gap, MaxGapPx)
	}
	st.cardGridItems += len(g.Items)
	if st.cardGridItems > MaxCardGridItemsTotal {
		return fmt.Errorf("%s: total card_grid items exceeds %d", path, MaxCardGridItemsTotal)
	}
	seenItemIDs := make(map[string]struct{}, len(g.Items))
	for i, it := range g.Items {
		itemPath := fmt.Sprintf("%s.cardGrid.items[%d]", path, i)
		if !isValidID(it.ID) {
			return fmt.Errorf("%s: invalid item id %q", itemPath, it.ID)
		}
		if _, dup := seenItemIDs[it.ID]; dup {
			return fmt.Errorf("%s: duplicate item id %q", itemPath, it.ID)
		}
		seenItemIDs[it.ID] = struct{}{}
		if !isValidLabel(it.Title) {
			return fmt.Errorf("%s: invalid item title", itemPath)
		}
		if it.Subtitle != "" && !isValidTooltip(it.Subtitle) {
			return fmt.Errorf("%s: invalid item subtitle", itemPath)
		}
		if it.BadgeIcon != "" && !isValidIcon(it.BadgeIcon) {
			return fmt.Errorf("%s: invalid badgeIcon %q", itemPath, it.BadgeIcon)
		}
		if it.BadgeTooltip != "" && !isValidTooltip(it.BadgeTooltip) {
			return fmt.Errorf("%s: invalid badgeTooltip", itemPath)
		}
		if err := registerInteractiveID(it.ActionID, itemPath, st); err != nil {
			return err
		}
		if it.Preview != nil {
			if err := validateSwatchPreview(it.Preview, itemPath+".preview"); err != nil {
				return err
			}
		}
	}
	return nil
}

func validateSwatchPreview(pv *SwatchPreview, path string) error {
	if !isValidHexColor(pv.Bg) || !isValidHexColor(pv.Sidebar) || !isValidHexColor(pv.Accent) {
		return fmt.Errorf("%s: bg, sidebar, and accent must be valid hex colors", path)
	}
	if pv.InkMuted != "" && !isValidHexColor(pv.InkMuted) {
		return fmt.Errorf("%s: invalid inkMuted hex color", path)
	}
	if pv.InkFaint != "" && !isValidHexColor(pv.InkFaint) {
		return fmt.Errorf("%s: invalid inkFaint hex color", path)
	}
	if (pv.BackdropFrom == "") != (pv.BackdropTo == "") {
		return fmt.Errorf("%s: backdropFrom and backdropTo must be set together", path)
	}
	if pv.BackdropFrom != "" && (!isValidHexColor(pv.BackdropFrom) || !isValidHexColor(pv.BackdropTo)) {
		return fmt.Errorf("%s: invalid backdrop gradient hex colors", path)
	}
	return nil
}
