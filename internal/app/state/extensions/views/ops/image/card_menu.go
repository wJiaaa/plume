// card_menu.go 提供对话流生图卡片与画廊缩略图的自研 overlay.Popover 右键菜单。
package image

import (
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"plume/internal/ui/molecules/overlay"
)

type cardShotMenuPayload struct {
	idx  int
	shot cardShot
	tile ui.Element
}

func (ctrl *cardController) bindShotContextMenu(tile ui.Element, idx int, shot cardShot) {
	if ctrl == nil || ctrl.ctxMenu == nil || !shot.ValidMedia {
		return
	}
	overlay.BindRightClick(tile, func(pt ui.Point) {
		ctrl.ctxMenu.Open(pt, shot.Prompt, cardShotMenuPayload{idx: idx, shot: shot, tile: tile})
	})
}

func (ctrl *cardController) buildCardContextMenu() {
	if ctrl == nil || ctrl.ctxMenu == nil {
		return
	}
	ctrl.ctxMenu.Host(ctrl.cardKey+"-ctx", overlay.PopoverWidthCompact, func(p cardShotMenuPayload, closeMenu func()) {
		lm := cardPeekMessages(ctrl.c)
		add := func(key, title string, run func()) {
			overlay.MenuItem(overlay.MenuItemSpec{
				Key:   key,
				Title: title,
				OnClick: func() {
					closeMenu()
					run()
				},
			})
		}
		ui.Column().Style(s.Width(s.Fill), s.Gap(2)).Children(func() {
			add("open-tab", lm.ImgGenMenuOpenInTab(), func() {
				ctrl.openShotInTab(p.idx, p.shot, p.tile.Bounds(), ctrl.r.Peek().RCard)
			})
			add("add-chat", lm.ImgGenMenuAddToChat(), func() {
				ctrl.dispatchAction(p.shot, cardActionAttach, nil)
			})
			add("copy", lm.ImgGenMenuCopy(), func() {
				ctrl.dispatchAction(p.shot, cardActionCopy, nil)
			})
			overlay.MenuSeparator()
			add("reveal", cardRevealMenuLabel(lm), func() {
				ctrl.revealShot(p.shot)
			})
			add("download", lm.ImgGenMenuDownload(), func() {
				ctrl.downloadShot(p.shot)
			})
		})
	})
}
