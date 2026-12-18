// named.go 维护线形图标的稳定名称表（kebab-case，尽量对齐 Lucide 命名），
// 供插件声明的图标名、隔离网页的 .plume-icon-<名称> 与文档清单共用同一份映射。
package icons

import (
	"maps"
	"slices"
	"strings"

	"github.com/egoist/mygo/ui"
)

// byName 是对插件公开的图标名表。folder→FolderOpen、file→FileText、code→Code2、send→Send（上箭头）等
// 既有名称已对外发布，只增不改；同一图标的别名并列登记。
var byName = map[string]*ui.SVG{
	// 导航与方向
	"arrow-left": ArrowLeft, "arrow-right": ArrowRight, "arrow-down": ArrowDown, "arrow-up": Send,
	"arrow-up-right": ArrowUpRight, "arrow-down-to-line": ArrowDownToLine, "arrow-up-from-line": ArrowUpFromLine,
	"arrow-right-left": ArrowRightLeft, "chevron-right": Chevron, "chevron-left": ChevronLeft,
	"chevron-down": ChevronDown, "chevron-up": ChevronUp, "chevrons-up-down": ChevronsUpDown,
	"chevrons-down-up": ChevronsDownUp, "corner-up-right": CornerUpRight, "corner-down-left": CornerDownLeft,
	"corner-right-down": CornerRightDown, "corner-left-up": CornerLeftUp, "external-link": ExternalLink,
	"square-arrow-out-up-right": SquareArrowOutUpRight, "move-horizontal": MoveHorizontal,
	"grip-vertical": GripVertical, "house": House, "home": House, "compass": Compass,

	// 通用动作
	"plus": Plus, "minus": Minus, "x": Close, "close": Close, "check": Check, "search": Search,
	"copy": Copy, "send": Send, "send-plane": SendPlane, "stop": Stop, "play": Play,
	"play-outline": PlayOutline, "pause": Pause, "pause-outline": PauseOutline, "skip-forward": SkipForward,
	"pencil": Pencil, "pen-line": PenLine, "square-pen": SquarePen, "clipboard-pen": ClipboardPen,
	"clipboard-paste": ClipboardPaste, "paintbrush": Paintbrush, "trash": Trash2, "trash-2": Trash2,
	"eraser": Eraser, "refresh": RefreshCw, "refresh-cw": RefreshCw, "rotate-cw": RotateCw,
	"rotate-ccw": RotateCcw, "undo": Undo, "redo": Redo2, "forward": Forward, "delete": Delete,
	"download": Download, "upload": CloudUpload, "cloud-upload": CloudUpload, "cloud-download": CloudDownload,
	"paperclip": Paperclip, "pin": Pin, "pin-off": PinOff, "archive": Archive, "archive-restore": ArchiveRestore,
	"star": Star, "star-filled": StarFilled, "thumbs-up": ThumbsUp, "thumbs-up-filled": ThumbsUpFilled,
	"thumbs-down": ThumbsDown, "thumbs-down-filled": ThumbsDownFilled, "more-horizontal": MoreHorizontal,
	"ellipsis": MoreHorizontal, "more-vertical": MoreVertical, "ellipsis-vertical": MoreVertical,
	"zoom-in": ZoomIn, "zoom-out": ZoomOut, "maximize-2": Maximize2, "minimize-2": Minimize2,
	"link": Link2, "link-2": Link2, "scissors": Scissors, "eye": Eye, "eye-off": EyeOff,

	// 媒体
	"volume-2": Volume2, "volume-x": VolumeX, "repeat": Repeat, "shuffle": Shuffle, "music": Music,
	"film": Film, "circle-stop": CircleStop, "camera": Camera, "image": Image, "images": Images,
	"presentation": Presentation,

	// 文件与目录
	"folder": FolderOpen, "folder-open": FolderOpen, "folder-closed": Folder, "folder-plus": FolderPlus,
	"folder-input": FolderInput, "folder-tree": FolderTree, "folder-git-2": FolderGit2,
	"folder-lock": FolderLock, "folder-up": FolderUp, "file": FileText, "file-text": FileText,
	"file-blank": File, "files": Files, "file-diff": FileDiff, "file-code": FileCode, "file-plus": FilePlus,
	"file-json": FileJson, "file-image": FileImage, "file-video": FileVideo, "file-audio": FileAudio,
	"file-lock": FileLock, "file-terminal": FileTerminal, "file-search": FileSearch, "file-down": FileDown,
	"file-spreadsheet": FileSpreadsheet, "file-archive": FileArchive, "file-type": FileType,
	"braces": Braces, "hash": Hash, "binary": Binary, "hard-drive": HardDrive,

	// 开发与工具
	"code": Code2, "code-xml": Code2, "terminal": Terminal, "square-terminal": SquareTerminal,
	"git": GitBranch, "git-branch": GitBranch, "git-branch-plus": GitBranchPlus, "git-compare": GitCompare,
	"git-pull-request": GitPullRequest, "git-pull-request-closed": GitPullRequestClosed,
	"git-pull-request-draft": GitPullRequestDraft, "git-pull-request-arrow": GitPullRequestArrow,
	"git-merge": GitMerge, "git-fork": GitFork, "git-commit": GitCommit,
	"git-commit-vertical": GitCommitVertical, "split": Split, "wrench": Wrench, "hammer": Hammer,
	"bug": Bug, "database": Database, "box": Box, "server": Server, "cable": Cable, "plug": Plug,
	"webhook": Webhook, "workflow": Workflow, "flask-conical": FlaskConical, "puzzle": Puzzle,
	"blocks": Blocks, "store": Store, "shapes": Shapes, "activity": Activity, "bar-chart": BarChart3,
	"bar-chart-3": BarChart3,

	// 消息、智能与通知
	"message-circle": MessageCircle, "message-square": MessageSquare,
	"message-square-plus": MessageSquarePlus, "messages-square": MessagesSquare, "quote": Quote,
	"quote-open": QuoteOpen, "sparkles": Sparkles, "bot": Bot, "brain": Brain, "zap": Zap,
	"telescope": Telescope, "lightbulb": Lightbulb, "orbit": Orbit, "mail": Mail, "mail-open": MailOpen,
	"inbox": Inbox, "bell": Bell, "bell-off": BellOff,

	// 状态与安全
	"info": Info, "circle-help": CircleHelp, "help": CircleHelp, "circle-alert": CircleAlert,
	"triangle-alert": TriangleAlert, "check-circle": CheckCircle, "circle-check": CheckCircle,
	"x-circle": XCircle, "circle-x": XCircle, "circle-dashed": CircleDashed, "shield": Shield,
	"shield-check": ShieldCheck, "shield-alert": ShieldAlert, "lock": Lock, "hand": Hand,

	// 布局与列表
	"grid": LayoutGrid, "layout-grid": LayoutGrid, "grid-2x2": Grid2x2, "layers": Layers,
	"columns": Columns, "columns-2": Columns, "rows-3": Rows3, "wrap-text": WrapText, "list": List,
	"list-filter": ListFilter, "list-ordered": ListOrdered, "list-todo": ListTodo, "list-checks": ListChecks,
	"check-square": CheckSquare, "square-check": CheckSquare, "square": Square, "circle": Circle,
	"type": Type, "square-menu": SquareMenu, "book-open": BookOpen,

	// 设置、设备与时间
	"settings": Settings, "settings-2": Settings2, "sliders": Sliders, "palette": Palette, "sun": Sun,
	"moon": Moon, "monitor": Monitor, "tablet": Tablet, "smartphone": Smartphone, "globe": Globe,
	"cloud": Cloud, "clock": Clock, "alarm-clock": AlarmClock, "history": History, "calendar": Calendar,
	"calendar-plus": CalendarPlus,

	// 人物与场景
	"user": User, "user-plus": UserPlus, "user-x": UserX, "users": Users, "briefcase": Briefcase,
	"gamepad-2": Gamepad2,
}

// Lookup 按名称查找图标，忽略大小写与首尾空白；未登记时返回 nil, false。
func Lookup(name string) (*ui.SVG, bool) {
	icon, ok := byName[strings.ToLower(strings.TrimSpace(name))]
	return icon, ok
}

// ByName 按名称查找图标，未登记时回退 Puzzle，供插件声明的图标名直接渲染。
func ByName(name string) *ui.SVG {
	if icon, ok := Lookup(name); ok {
		return icon
	}
	return Puzzle
}

// Names 返回全部登记名称（升序），供网页样式生成与文档清单使用。
func Names() []string {
	return slices.Sorted(maps.Keys(byName))
}

// Source 返回本包线形图标的完整 SVG 源码；传入其他来源的图标时返回空串。
func Source(icon *ui.SVG) string {
	return sources[icon]
}
