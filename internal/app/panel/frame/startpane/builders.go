// builders.go 提供无副作用的动态分区文件条目映射与图标归一化辅助。
package startpane

import (
	"path/filepath"
	"strings"

	"github.com/egoist/mygo/ui"

	"plume/internal/ui/tokens/icons"
)

// FileIconForName 返回精准的语言/文档 Lucide 图标（与项目文件树、Diff 面板图标体系一致）。
func FileIconForName(name string) *ui.SVG {
	look := icons.FileLookFor(filepath.Base(strings.TrimSpace(name)), false, false)
	if look.Icon != nil {
		return look.Icon
	}
	return icons.FileText
}

// BuildFileItemWithScratch 构造带精准文件图标、文件名主标题与相对目录灰字副标题的统一文件条目；
// 若位于当前会话 scratch 根目录内，则将副标题简洁展示为 `scratch/...` 且点击直达磁盘路径。
func BuildFileItemWithScratch(
	keyPrefix, absPath, cwd, scratchRoot, statusTag string,
	tone ItemTone,
	onOpen func(path string),
) SectionItem {
	name, dir := SplitFileDisplayWithScratch(absPath, cwd, scratchRoot)
	if name == "" {
		name = absPath
	}
	target := absPath
	return SectionItem{
		Key:        keyPrefix + "-" + filepath.ToSlash(target),
		Title:      name,
		Subtitle:   dir,
		Trailing:   statusTag,
		Tooltip:    target,
		SearchText: target + " " + dir + " " + name,
		Icon:       FileIconForName(name),
		Tone:       tone,
		OnClick: func() {
			if onOpen != nil {
				onOpen(target)
			}
		},
	}
}
