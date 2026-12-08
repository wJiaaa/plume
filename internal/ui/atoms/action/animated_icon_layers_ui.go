// animated_icon_layers_ui.go 定义工作台、AI 推理、安全权限、文件、Git、终端、面板与系统设置图标的 Lucide Animated 分段图层。
// 每枚图标拆解后的全部子路径严格对齐 icons.go 的原版 24×24 路径，确保静息态像素级一致。
package action

import (
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"plume/internal/ui/tokens/icons"
)

var (
	// 对话双气泡（前气泡 + 后气泡）
	animChatFront = animSVG(`<path d="M14 9a2 2 0 0 1-2 2H6l-4 4V4a2 2 0 0 1 2-2h8a2 2 0 0 1 2 2z"/>`)
	animChatBack  = animSVG(`<path d="M18 9h2a2 2 0 0 1 2 2v11l-4-4h-6a2 2 0 0 1-2-2v-1"/>`)

	// 插件市场（屋檐 + 店身门框）
	animStoreAwning = animSVG(`<path d="m2 7 4.41-4.41A2 2 0 0 1 7.83 2h8.34a2 2 0 0 1 1.42.59L22 7"/><path d="M2 7h20"/><path d="M22 7v3a2 2 0 0 1-2 2a2.7 2.7 0 0 1-1.59-.63.7.7 0 0 0-.82 0A2.7 2.7 0 0 1 16 12a2.7 2.7 0 0 1-1.59-.63.7.7 0 0 0-.82 0A2.7 2.7 0 0 1 12 12a2.7 2.7 0 0 1-1.59-.63.7.7 0 0 0-.82 0A2.7 2.7 0 0 1 8 12a2.7 2.7 0 0 1-1.59-.63.7.7 0 0 0-.82 0A2.7 2.7 0 0 1 4 12a2 2 0 0 1-2-2V7"/>`)
	animStoreBody   = animSVG(`<path d="M4 12v8a2 2 0 0 0 2 2h12a2 2 0 0 0 2-2v-8"/><path d="M15 22v-4a2 2 0 0 0-2-2h-2a2 2 0 0 0-2 2v4"/>`)

	// PR 拉取请求与 Git 分支
	animPRTrunk   = animSVG(`<circle cx="5" cy="6" r="3"/><path d="M5 9v12"/>`)
	animPRBranch  = animSVG(`<circle cx="19" cy="18" r="3"/><path d="m15 9-3-3 3-3"/><path d="M12 6h5a2 2 0 0 1 2 2v7"/>`)
	animGitMain   = animSVG(`<line x1="6" x2="6" y1="3" y2="15"/><circle cx="6" cy="18" r="3"/>`)
	animGitBranch = animSVG(`<circle cx="18" cy="6" r="3"/><path d="M18 9a9 9 0 0 1-9 9"/>`)

	// 时钟与历史记录（表盘/外弧 + 指针）
	animClockDial    = animSVG(`<circle cx="12" cy="12" r="10"/>`)
	animClockMinute  = animSVG(`<path d="M12 6v6"/>`)
	animClockHour    = animSVG(`<path d="m12 12 4 2"/>`)
	animHistoryArc   = animSVG(`<path d="M3 12a9 9 0 1 0 9-9 9.75 9.75 0 0 0-6.74 2.74L3 8"/><path d="M3 3v5h5"/>`)
	animHistoryHands = animSVG(`<path d="M12 7v5l4 2"/>`)

	// 文件系列（外框 + 内部内容）
	animFileFrame     = animSVG(`<path d="M15 2H6a2 2 0 0 0-2 2v16a2 2 0 0 0 2 2h12a2 2 0 0 0 2-2V7Z"/><path d="M14 2v4a2 2 0 0 0 2 2h4"/>`)
	animFileLines     = animSVG(`<path d="M10 9H8"/><path d="M16 13H8"/><path d="M16 17H8"/>`)
	animFileCodeL     = animSVG(`<path d="M10 12.5 8 15l2 2.5"/>`)
	animFileCodeR     = animSVG(`<path d="m14 12.5 2 2.5-2 2.5"/>`)
	animFileImageSun  = animSVG(`<circle cx="10" cy="12" r="2"/>`)
	animFileImageHill = animSVG(`<path d="m20 17-1.296-1.296a2.41 2.41 0 0 0-3.408 0L9 22"/>`)

	// 终端（方框 + 提示符 + 下划线）
	animSqTermBox    = animSVG(`<rect width="18" height="18" x="3" y="3" rx="2" ry="2"/>`)
	animSqTermPrompt = animSVG(`<path d="m7 11 2-2-2-2"/>`)
	animSqTermLine   = animSVG(`<path d="M11 13h4"/>`)
	animTermPrompt   = animSVG(`<polyline points="4 17 10 11 4 5"/>`)
	animTermLine     = animSVG(`<line x1="12" x2="20" y1="19" y2="19"/>`)

	// 待办清单（左复选 + 右文本行）
	animTodoLeft  = animSVG(`<rect x="3" y="5" width="6" height="6" rx="1"/><path d="m3 17 2 2 4-4"/>`)
	animTodoLines = animSVG(`<path d="M13 6h8"/><path d="M13 12h8"/><path d="M13 18h8"/>`)

	// 带锁目录（目录体 + 右下锁）
	animFolderLockDir = animSVG(`<path d="M10 20H4a2 2 0 0 1-2-2V5a2 2 0 0 1 2-2h3.9a2 2 0 0 1 1.69.9l.81 1.2a2 2 0 0 0 1.67.9H20a2 2 0 0 1 2 2v2.5"/>`)
	animFolderLockPad = animSVG(`<rect width="8" height="5" x="14" y="17" rx="1"/><path d="M20 17v-2a2 2 0 1 0-4 0v2"/>`)

	// 大脑（中轴 + 左右脑瓣）
	animBrainCore  = animSVG(`<path d="M12 18V5m3 8a4.17 4.17 0 0 1-3-4a4.17 4.17 0 0 1-3 4m8.598-6.5A3 3 0 1 0 12 5a3 3 0 1 0-5.598 1.5"/><path d="M19.967 17.483A4 4 0 1 1 12 18a4 4 0 1 1-7.967-.517"/>`)
	animBrainLeft  = animSVG(`<path d="M6 18a4 4 0 0 1-2-7.464"/><path d="M6.003 5.125a4 4 0 0 0-2.526 5.77"/>`)
	animBrainRight = animSVG(`<path d="M17.997 5.125a4 4 0 0 1 2.526 5.77"/><path d="M18 18a4 4 0 0 0 2-7.464"/>`)

	// 盾牌（外廓 + 感叹号 / 对勾）
	animShieldBody  = animSVG(`<path d="M20 13c0 5-3.5 7.5-7.66 8.95a1 1 0 0 1-.67-.01C7.5 20.5 4 18 4 13V6a1 1 0 0 1 1-1c2 0 4.5-1.2 6.24-2.72a1.17 1.17 0 0 1 1.52 0C14.51 3.81 17 5 19 5a1 1 0 0 1 1 1z"/>`)
	animShieldExcl  = animSVG(`<path d="M12 8v4"/><path d="M12 16h.01"/>`)
	animShieldCheck = animSVG(`<path d="m9 12 2 2 4-4"/>`)

	// 星光（主星 + 伴星）
	animSparkleMain = animSVG(`<path d="M9.937 15.5A2 2 0 0 0 8.5 14.063l-6.135-1.582a.5.5 0 0 1 0-.962L8.5 9.936A2 2 0 0 0 9.937 8.5l1.582-6.135a.5.5 0 0 1 .963 0L14.063 8.5A2 2 0 0 0 15.5 9.937l6.135 1.581a.5.5 0 0 1 0 .964L15.5 14.063a2 2 0 0 0-1.437 1.437l-1.582 6.135a.5.5 0 0 1-.963 0z"/>`)
	animSparkleMini = animSVG(`<path d="M20 3v4"/><path d="M22 5h-4"/>`)

	// 铃铛（铃身 + 铃舌）
	animBellBody    = animSVG(`<path d="M3.262 15.326A1 1 0 0 0 4 17h16a1 1 0 0 0 .74-1.673C19.41 13.956 18 12.499 18 8A6 6 0 0 0 6 8c0 4.499-1.411 5.956-2.738 7.326"/>`)
	animBellClapper = animSVG(`<path d="M10.268 21a2 2 0 0 0 3.464 0"/>`)

	// 机架与叠层
	animServerTop    = animSVG(`<rect width="20" height="8" x="2" y="2" rx="2" ry="2"/><line x1="6" x2="6.01" y1="6" y2="6"/>`)
	animServerBottom = animSVG(`<rect width="20" height="8" x="2" y="14" rx="2" ry="2"/><line x1="6" x2="6.01" y1="18" y2="18"/>`)
	animLayersTop    = animSVG(`<path d="m12.83 2.18a2 2 0 0 0-1.66 0L2.6 6.08a1 1 0 0 0 0 1.83l8.58 3.91a2 2 0 0 0 1.66 0l8.58-3.9a1 1 0 0 0 0-1.83Z"/>`)
	animLayersMid    = animSVG(`<path d="m22 12.65-9.17 4.16a2 2 0 0 1-1.66 0L2 12.65"/>`)
	animLayersBot    = animSVG(`<path d="m22 17.65-9.17 4.16a2 2 0 0 1-1.66 0L2 17.65"/>`)

	// 积木与四宫格
	animBlocksBase = animSVG(`<path d="M10 21V8a1 1 0 0 0-1-1H4a1 1 0 0 0-1 1v12a1 1 0 0 0 1 1h12a1 1 0 0 0 1-1v-5a1 1 0 0 0-1-1H3"/>`)
	animBlocksTile = animSVG(`<rect width="7" height="7" x="14" y="3" rx="1"/>`)
	animGridDiagA  = animSVG(`<rect width="7" height="7" x="3" y="3" rx="1"/><rect width="7" height="7" x="14" y="14" rx="1"/>`)
	animGridDiagB  = animSVG(`<rect width="7" height="7" x="14" y="3" rx="1"/><rect width="7" height="7" x="3" y="14" rx="1"/>`)

	// 眼睛、挂锁、太阳、指南针、相机、剪贴板笔、告警
	animEyeOutline  = animSVG(`<path d="M2.062 12.348a1 1 0 0 1 0-.696 10.75 10.75 0 0 1 19.876 0 1 1 0 0 1 0 .696 10.75 10.75 0 0 1-19.876 0"/>`)
	animEyePupil    = animSVG(`<circle cx="12" cy="12" r="3"/>`)
	animLockBody    = animSVG(`<rect width="18" height="11" x="3" y="11" rx="2" ry="2"/>`)
	animLockShackle = animSVG(`<path d="M7 11V7a5 5 0 0 1 10 0v4"/>`)
	animSunCore     = animSVG(`<circle cx="12" cy="12" r="4"/>`)
	animSunRays     = animSVG(`<path d="M12 2v2"/><path d="M12 20v2"/><path d="m4.93 4.93 1.41 1.41"/><path d="m17.66 17.66 1.41 1.41"/><path d="M2 12h2"/><path d="M20 12h2"/><path d="m6.34 17.66-1.41 1.41"/><path d="m19.07 4.93-1.41 1.41"/>`)
	animCompassRing = animSVG(`<circle cx="12" cy="12" r="10"/>`)
	animCompassHand = animSVG(`<path d="m16.24 7.76-1.804 5.411a2 2 0 0 1-1.265 1.265L7.76 16.24l1.804-5.411a2 2 0 0 1 1.265-1.265z"/>`)
	animCamBody     = animSVG(`<path d="M14.5 4h-5L7 7H4a2 2 0 0 0-2 2v9a2 2 0 0 0 2 2h16a2 2 0 0 0 2-2V9a2 2 0 0 0-2-2h-3l-2.5-3z"/>`)
	animCamLens     = animSVG(`<circle cx="12" cy="13" r="3"/>`)
	animClipBoard   = animSVG(`<rect width="8" height="4" x="8" y="2" rx="1"/><path d="M16 4h2a2 2 0 0 1 2 2v14a2 2 0 0 1-2 2h-5.5"/><path d="M4 13.5V6a2 2 0 0 1 2-2h2"/>`)
	animClipPen     = animSVG(`<path d="M13.378 15.626a1 1 0 1 0-3.004-3.004l-5.01 5.012a2 2 0 0 0-.506.854l-.837 2.87a.5.5 0 0 0 .62.62l2.87-.837a2 2 0 0 0 .854-.506z"/>`)
	animAlertRing   = animSVG(`<circle cx="12" cy="12" r="10"/>`)
	animAlertTri    = animSVG(`<path d="m21.73 18-8-14a2 2 0 0 0-3.48 0l-8 14A2 2 0 0 0 4 21h16a2 2 0 0 0 1.73-3"/>`)
	animAlertMark   = animSVG(`<line x1="12" x2="12" y1="8" y2="12"/><line x1="12" x2="12.01" y1="16" y2="16"/>`)
	animTriMark     = animSVG(`<path d="M12 9v4"/><path d="M12 17h.01"/>`)
	animSet2Track   = animSVG(`<path d="M9 7h12M3 17h12"/>`)
	animSet2TopKnob = animSVG(`<circle cx="6" cy="7" r="3"/>`)
	animHouseFrame  = animSVG(`<path d="M3 10a2 2 0 0 1 .709-1.528l7-5.999a2 2 0 0 1 2.582 0l7 5.999A2 2 0 0 1 21 10v9a2 2 0 0 1-2 2H5a2 2 0 0 1-2-2z"/>`)
	animHouseDoor   = animSVG(`<path d="M15 21v-8a1 1 0 0 0-1-1h-4a1 1 0 0 0-1 1v8"/>`)
	animSet2BotKnob = animSVG(`<circle cx="18" cy="17" r="3"/>`)
)

func animatedUIIconLayers(icon *ui.SVG) []iconMotionLayer {
	switch icon {
	case icons.Settings:
		return []iconMotionLayer{
			{suffix: "cog", svg: icons.Settings, originX: 0.5, originY: 0.5, hasOrig: true, hoverPos: s.Transform{Rotate: 60}, anim: iconSpringSmooth},
		}
	case icons.Settings2:
		return []iconMotionLayer{
			{suffix: "track", svg: animSet2Track, hoverPos: s.Transform{}, anim: iconSpringSnappy},
			{suffix: "top", svg: animSet2TopKnob, hoverPos: s.Transform{X: 1.5}, anim: iconSpringBouncy},
			{suffix: "bot", svg: animSet2BotKnob, hoverPos: s.Transform{X: -1.5}, anim: iconSpringBouncy},
		}
	case icons.MessagesSquare:
		return []iconMotionLayer{
			{suffix: "back", svg: animChatBack, hoverPos: s.Transform{X: 0.9, Y: 0.7}, anim: iconSpringSnappy},
			{suffix: "front", svg: animChatFront, hoverPos: s.Transform{X: -0.9, Y: -0.7}, anim: iconSpringSnappy},
		}
	case icons.Store:
		return []iconMotionLayer{
			{suffix: "body", svg: animStoreBody, hoverPos: s.Transform{Y: 0.4}, anim: iconSpringSnappy},
			{suffix: "awning", svg: animStoreAwning, hoverPos: s.Transform{Y: -1.0, Scale: 1.03}, anim: iconSpringBouncy},
		}
	case icons.GitPullRequestArrow:
		return []iconMotionLayer{
			{suffix: "trunk", svg: animPRTrunk, hoverPos: s.Transform{}, anim: iconSpringSnappy},
			{suffix: "branch", svg: animPRBranch, hoverPos: s.Transform{X: -0.9, Y: -0.6}, anim: iconSpringBouncy},
		}
	case icons.GitBranch:
		return []iconMotionLayer{
			{suffix: "main", svg: animGitMain, hoverPos: s.Transform{}, anim: iconSpringSnappy},
			{suffix: "branch", svg: animGitBranch, hoverPos: s.Transform{X: 0.6, Y: -0.75}, anim: iconSpringBouncy},
		}
	case icons.Clock:
		return []iconMotionLayer{
			{suffix: "dial", svg: animClockDial, hoverPos: s.Transform{}, anim: iconSpringSmooth},
			{suffix: "hour", svg: animClockHour, originX: 0.5, originY: 0.5, hasOrig: true, hoverPos: s.Transform{Rotate: 18}, anim: iconSpringSmooth},
			{suffix: "min", svg: animClockMinute, originX: 0.5, originY: 0.5, hasOrig: true, hoverPos: s.Transform{Rotate: 45}, anim: iconSpringSmooth},
		}
	case icons.History:
		return []iconMotionLayer{
			{suffix: "arc", svg: animHistoryArc, originX: 0.5, originY: 0.5, hasOrig: true, hoverPos: s.Transform{Rotate: -22}, anim: iconSpringSmooth},
			{suffix: "hands", svg: animHistoryHands, originX: 0.5, originY: 0.5, hasOrig: true, hoverPos: s.Transform{Rotate: -40}, anim: iconSpringSmooth},
		}
	case icons.ListTodo:
		return []iconMotionLayer{
			{suffix: "left", svg: animTodoLeft, hoverPos: s.Transform{Y: -0.5, Scale: 1.04}, anim: iconSpringBouncy},
			{suffix: "lines", svg: animTodoLines, hoverPos: s.Transform{X: 0.9}, anim: iconSpringSnappy},
		}
	case icons.FileText:
		return []iconMotionLayer{
			{suffix: "frame", svg: animFileFrame, hoverPos: s.Transform{}, anim: iconSpringSnappy},
			{suffix: "lines", svg: animFileLines, hoverPos: s.Transform{X: 0.75}, anim: iconSpringSnappy},
		}
	case icons.FileCode:
		return []iconMotionLayer{
			{suffix: "frame", svg: animFileFrame, hoverPos: s.Transform{}, anim: iconSpringSnappy},
			{suffix: "l", svg: animFileCodeL, hoverPos: s.Transform{X: -0.8}, anim: iconSpringBouncy},
			{suffix: "r", svg: animFileCodeR, hoverPos: s.Transform{X: 0.8}, anim: iconSpringBouncy},
		}
	case icons.FileImage:
		return []iconMotionLayer{
			{suffix: "frame", svg: animFileFrame, hoverPos: s.Transform{}, anim: iconSpringSnappy},
			{suffix: "hill", svg: animFileImageHill, hoverPos: s.Transform{Y: -0.4}, anim: iconSpringSnappy},
			{suffix: "sun", svg: animFileImageSun, hoverPos: s.Transform{Y: -1.0, Scale: 1.08}, anim: iconSpringBouncy},
		}
	case icons.SquareTerminal:
		return []iconMotionLayer{
			{suffix: "box", svg: animSqTermBox, hoverPos: s.Transform{}, anim: iconSpringSnappy},
			{suffix: "prompt", svg: animSqTermPrompt, hoverPos: s.Transform{X: 1.05}, anim: iconSpringBouncy},
			{suffix: "line", svg: animSqTermLine, hoverPos: s.Transform{X: 0.65}, anim: iconSpringSnappy},
		}
	case icons.Terminal:
		return []iconMotionLayer{
			{suffix: "prompt", svg: animTermPrompt, hoverPos: s.Transform{X: 1.15}, anim: iconSpringBouncy},
			{suffix: "line", svg: animTermLine, hoverPos: s.Transform{X: 0.7}, anim: iconSpringSnappy},
		}
	case icons.Folder, icons.FolderOpen:
		return []iconMotionLayer{
			{suffix: "dir", svg: icon, hoverPos: s.Transform{Y: -0.75, Scale: 1.05}, anim: iconSpringSnappy},
		}
	case icons.FolderLock:
		return []iconMotionLayer{
			{suffix: "dir", svg: animFolderLockDir, hoverPos: s.Transform{}, anim: iconSpringSnappy},
			{suffix: "pad", svg: animFolderLockPad, hoverPos: s.Transform{Y: -0.9}, anim: iconSpringBouncy},
		}
	case icons.Brain:
		return []iconMotionLayer{
			{suffix: "core", svg: animBrainCore, hoverPos: s.Transform{Y: -0.35}, anim: iconSpringSnappy},
			{suffix: "l", svg: animBrainLeft, hoverPos: s.Transform{X: -0.65, Y: -0.35}, anim: iconSpringBouncy},
			{suffix: "r", svg: animBrainRight, hoverPos: s.Transform{X: 0.65, Y: -0.35}, anim: iconSpringBouncy},
		}
	case icons.Shield:
		return []iconMotionLayer{
			{suffix: "body", svg: icons.Shield, originX: 0.5, originY: 0.5, hasOrig: true, hoverPos: s.Transform{Y: -0.75, Scale: 1.06}, anim: iconSpringSnappy},
		}
	case icons.ShieldAlert:
		return []iconMotionLayer{
			{suffix: "body", svg: animShieldBody, hoverPos: s.Transform{Y: -0.4}, anim: iconSpringSnappy},
			{suffix: "excl", svg: animShieldExcl, originX: 0.5, originY: 0.5, hasOrig: true, hoverPos: s.Transform{Y: -0.95, Scale: 1.12}, anim: iconSpringBouncy},
		}
	case icons.ShieldCheck:
		return []iconMotionLayer{
			{suffix: "body", svg: animShieldBody, hoverPos: s.Transform{Y: -0.4}, anim: iconSpringSnappy},
			{suffix: "chk", svg: animShieldCheck, originX: 0.5, originY: 0.5, hasOrig: true, hoverPos: s.Transform{Scale: 1.14}, anim: iconSpringBouncy},
		}
	case icons.Sparkles:
		return []iconMotionLayer{
			{suffix: "main", svg: animSparkleMain, originX: 0.5, originY: 0.5, hasOrig: true, hoverPos: s.Transform{Rotate: 14, Scale: 1.07}, anim: iconSpringBouncy},
			{suffix: "mini", svg: animSparkleMini, originX: 0.85, originY: 0.2, hasOrig: true, hoverPos: s.Transform{Y: -0.9, Scale: 1.16}, anim: iconSpringBouncy},
		}
	case icons.Bell:
		return []iconMotionLayer{
			{suffix: "body", svg: animBellBody, originX: 0.5, originY: 0.16, hasOrig: true, hoverPos: s.Transform{Rotate: -12}, anim: iconSpringBouncy},
			{suffix: "clapper", svg: animBellClapper, originX: 0.5, originY: 0.16, hasOrig: true, hoverPos: s.Transform{X: 0.9, Rotate: 14}, anim: iconSpringBouncy},
		}
	case icons.Server:
		return []iconMotionLayer{
			{suffix: "top", svg: animServerTop, hoverPos: s.Transform{Y: -0.7}, anim: iconSpringSnappy},
			{suffix: "bottom", svg: animServerBottom, hoverPos: s.Transform{Y: 0.7}, anim: iconSpringSnappy},
		}
	case icons.Layers:
		return []iconMotionLayer{
			{suffix: "bot", svg: animLayersBot, hoverPos: s.Transform{Y: 1.1}, anim: iconSpringSnappy},
			{suffix: "mid", svg: animLayersMid, hoverPos: s.Transform{}, anim: iconSpringSnappy},
			{suffix: "top", svg: animLayersTop, hoverPos: s.Transform{Y: -1.1}, anim: iconSpringSnappy},
		}
	case icons.Blocks:
		return []iconMotionLayer{
			{suffix: "base", svg: animBlocksBase, hoverPos: s.Transform{}, anim: iconSpringSnappy},
			{suffix: "tile", svg: animBlocksTile, hoverPos: s.Transform{X: 1.05, Y: -1.05}, anim: iconSpringBouncy},
		}
	case icons.LayoutGrid:
		return []iconMotionLayer{
			{suffix: "a", svg: animGridDiagA, originX: 0.5, originY: 0.5, hasOrig: true, hoverPos: s.Transform{Scale: 1.06}, anim: iconSpringSnappy},
			{suffix: "b", svg: animGridDiagB, originX: 0.5, originY: 0.5, hasOrig: true, hoverPos: s.Transform{Scale: 0.94}, anim: iconSpringSnappy},
		}
	case icons.Plug:
		return []iconMotionLayer{
			{suffix: "plug", svg: icons.Plug, hoverPos: s.Transform{Y: -1.1}, anim: iconSpringBouncy},
		}
	case icons.Eye:
		return []iconMotionLayer{
			{suffix: "ring", svg: animEyeOutline, hoverPos: s.Transform{}, anim: iconSpringSnappy},
			{suffix: "pupil", svg: animEyePupil, originX: 0.5, originY: 0.5, hasOrig: true, hoverPos: s.Transform{X: 0.85, Scale: 1.10}, anim: iconSpringBouncy},
		}
	case icons.Lock:
		return []iconMotionLayer{
			{suffix: "body", svg: animLockBody, hoverPos: s.Transform{}, anim: iconSpringSnappy},
			{suffix: "shackle", svg: animLockShackle, hoverPos: s.Transform{Y: -1.2}, anim: iconSpringBouncy},
		}
	case icons.Sun:
		return []iconMotionLayer{
			{suffix: "core", svg: animSunCore, hoverPos: s.Transform{}, anim: iconSpringSmooth},
			{suffix: "rays", svg: animSunRays, originX: 0.5, originY: 0.5, hasOrig: true, hoverPos: s.Transform{Rotate: 30}, anim: iconSpringSmooth},
		}
	case icons.Moon:
		return []iconMotionLayer{
			{suffix: "moon", svg: icons.Moon, originX: 0.5, originY: 0.5, hasOrig: true, hoverPos: s.Transform{Rotate: -14}, anim: iconSpringSmooth},
		}
	case icons.Compass:
		return []iconMotionLayer{
			{suffix: "ring", svg: animCompassRing, hoverPos: s.Transform{}, anim: iconSpringSmooth},
			{suffix: "hand", svg: animCompassHand, originX: 0.5, originY: 0.5, hasOrig: true, hoverPos: s.Transform{Rotate: 28}, anim: iconSpringBouncy},
		}
	case icons.Camera:
		return []iconMotionLayer{
			{suffix: "body", svg: animCamBody, hoverPos: s.Transform{}, anim: iconSpringSnappy},
			{suffix: "lens", svg: animCamLens, originX: 0.5, originY: 0.54, hasOrig: true, hoverPos: s.Transform{Scale: 1.15}, anim: iconSpringBouncy},
		}
	case icons.ClipboardPen:
		return []iconMotionLayer{
			{suffix: "board", svg: animClipBoard, hoverPos: s.Transform{}, anim: iconSpringSnappy},
			{suffix: "pen", svg: animClipPen, originX: 0.35, originY: 0.75, hasOrig: true, hoverPos: s.Transform{Y: -0.8, Rotate: -10}, anim: iconSpringBouncy},
		}
	case icons.Paperclip:
		return []iconMotionLayer{
			{suffix: "clip", svg: icons.Paperclip, originX: 0.5, originY: 0.5, hasOrig: true, hoverPos: s.Transform{Y: -0.7, Rotate: -10}, anim: iconSpringBouncy},
		}
	case icons.Webhook:
		return []iconMotionLayer{
			{suffix: "hook", svg: icons.Webhook, originX: 0.5, originY: 0.5, hasOrig: true, hoverPos: s.Transform{Rotate: 24}, anim: iconSpringSmooth},
		}
	case icons.CircleAlert:
		return []iconMotionLayer{
			{suffix: "ring", svg: animAlertRing, hoverPos: s.Transform{}, anim: iconSpringSnappy},
			{suffix: "mark", svg: animAlertMark, hoverPos: s.Transform{Y: -0.85}, anim: iconSpringBouncy},
		}
	case icons.TriangleAlert:
		return []iconMotionLayer{
			{suffix: "tri", svg: animAlertTri, hoverPos: s.Transform{}, anim: iconSpringSnappy},
			{suffix: "mark", svg: animTriMark, hoverPos: s.Transform{Y: -0.85}, anim: iconSpringBouncy},
		}
	case icons.House:
		return []iconMotionLayer{
			{suffix: "frame", svg: animHouseFrame, hoverPos: s.Transform{Y: -0.55}, anim: iconSpringSnappy},
			{suffix: "door", svg: animHouseDoor, originX: 0.5, originY: 1, hasOrig: true, hoverPos: s.Transform{Y: -0.95, Scale: 1.08}, anim: iconSpringBouncy},
		}
	default:
		return nil
	}
}
