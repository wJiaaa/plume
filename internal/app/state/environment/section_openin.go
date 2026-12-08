// section_openin.go 实现环境卡片页头首个内建分节「打开方式」（openIn），基于 EnvironmentSplitRow 提供一键打开与目标切换入口。
package environment

import (
	"strings"

	"github.com/egoist/mygo/ui"

	"plume/internal/infra/locales"
	"plume/internal/ui/molecules/table"
	"plume/internal/ui/tokens/icons"
	"plume/internal/ui/tokens/theme"
)

const openTargetRevealID = "reveal"

// BuildOpenInSection 构建「打开方式」分区快照：
// 无论当前工作目录或目标列表是否为空，均保留分区元数据供右键「显示哪些内容」目录展示；
// 当存在有效工作目录与打开目标时渲染分体行，左击立即打开目录，右击下拉箭头切换默认目标菜单。
func BuildOpenInSection(p theme.Palette, m locales.Messages, st *State, host Host) SectionSnapshot {
	_ = p
	snap := SectionSnapshot{
		ID:    SectionOpenIn,
		Place: PlaceHead,
		Order: 0,
		Label: m.EnvSectionOpenIn(),
	}
	cwd := strings.TrimSpace(host.CWD)
	if st == nil || cwd == "" || len(host.OpenTargets) == 0 {
		return snap
	}

	cur := selectOpenTarget(host.OpenTargets, host.SelectedOpenID)
	title := openTargetActionTitle(m, cur)
	iconSVG, iconBmp := openTargetIcons(cur)
	targetID := cur.ID

	snap.HasContent = true
	snap.Render = func(p theme.Palette) {
		table.EnvironmentSplitRow(p, table.EnvironmentSplitRowSpec{
			Key:        "env-open-in",
			Icon:       iconSVG,
			IconBitmap: iconBmp,
			Title:      title,
			Tip:        cwd,
			AriaLabel:  m.EnvSectionOpenIn(),
			MenuLabel:  m.EnvSectionOpenIn(),
			OpenFunc: func() bool {
				_ = st.Version()
				return st.OpenInMenu
			},
			Anchor: &st.OpenInAnchor,
			OnClick: func() {
				if host.OnOpenProject != nil {
					host.OnOpenProject(targetID, cwd)
				}
			},
			OnMenuClick: func() {
				wasOpen := st.OpenInMenu
				st.CloseMenus()
				st.OpenInMenu = !wasOpen
				st.Touch()
			},
		})
	}
	return snap
}

func selectOpenTarget(targets []OpenTarget, selectedID string) OpenTarget {
	want := strings.TrimSpace(selectedID)
	if want != "" {
		for _, t := range targets {
			if t.ID == want {
				return t
			}
		}
	}
	return targets[0]
}

func openTargetActionTitle(m locales.Messages, target OpenTarget) string {
	if target.ID == openTargetRevealID {
		return target.Label
	}
	return m.EnvOpenInApp(target.Label)
}

func openTargetIcons(target OpenTarget) (*ui.SVG, *ui.Bitmap) {
	if target.Icon != nil {
		return nil, target.Icon
	}
	if target.ID == openTargetRevealID {
		return icons.FolderOpen, nil
	}
	return icons.SquareArrowOutUpRight, nil
}
