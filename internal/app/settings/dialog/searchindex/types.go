// types.go 定义网页搜索设置页的数据模型、可注入图标槽位、宿主契约与本地化聚合辅助。
package searchindex

import (
	"strings"

	"github.com/egoist/mygo/ui"

	"plume/internal/core/agent/runtime/websearch"
	"plume/internal/infra/locales"
	"plume/internal/ui/tokens/icons"
)

// Icons 允许总装层覆写网页搜索页面使用的图标；未指定时自动回退至 internal/ui/tokens/icons。
type Icons struct {
	Globe        *ui.SVG
	Search       *ui.SVG
	Code         *ui.SVG
	Refresh      *ui.SVG
	Lock         *ui.SVG
	Check        *ui.SVG
	CheckBold    *ui.SVG
	Alert        *ui.SVG
	Info         *ui.SVG
	Trash        *ui.SVG
	ExternalLink *ui.SVG
	Folder       *ui.SVG
	Eye          *ui.SVG
	EyeOff       *ui.SVG
	ChevronDown  *ui.SVG
	ChevronUp    *ui.SVG
	Close        *ui.SVG
	Copy         *ui.SVG
}

// Resolve 补齐默认图标。
func (ic Icons) Resolve() Icons {
	pick := func(cur, fallback *ui.SVG) *ui.SVG {
		if cur != nil {
			return cur
		}
		return fallback
	}
	return Icons{
		Globe:        pick(ic.Globe, icons.Globe),
		Search:       pick(ic.Search, icons.Search),
		Code:         pick(ic.Code, icons.Code2),
		Refresh:      pick(ic.Refresh, icons.RefreshCw),
		Lock:         pick(ic.Lock, icons.Lock),
		Check:        pick(ic.Check, icons.CheckCircle),
		CheckBold:    pick(ic.CheckBold, icons.CheckBold),
		Alert:        pick(ic.Alert, icons.CircleAlert),
		Info:         pick(ic.Info, icons.Info),
		Trash:        pick(ic.Trash, icons.Trash2),
		ExternalLink: pick(ic.ExternalLink, icons.ExternalLink),
		Folder:       pick(ic.Folder, icons.Folder),
		Eye:          pick(ic.Eye, icons.Eye),
		EyeOff:       pick(ic.EyeOff, icons.EyeOff),
		ChevronDown:  pick(ic.ChevronDown, icons.ChevronDown),
		ChevronUp:    pick(ic.ChevronUp, icons.ChevronUp),
		Close:        pick(ic.Close, icons.Close),
		Copy:         pick(ic.Copy, icons.Copy),
	}
}

// WebSearchHost 注入网页搜索设置页的加密存储、外部链接回调与变更通知。
type WebSearchHost struct {
	Store     *websearch.SettingsStore
	Reduced   bool
	Icons     Icons
	OnOpenURL func(url string)
	OnChanged func(view websearch.SettingsView)
}

func ambiguousDetailText(names []string) string {
	return locales.SidxAmbiguousDetail(strings.Join(names, locales.SidxListSep()))
}
