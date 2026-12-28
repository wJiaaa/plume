package icons

import (
	"strings"
	"testing"

	"github.com/egoist/mygo/ui"
)

func TestAllIconsParsedAndValid(t *testing.T) {
	all := map[string]*ui.SVG{
		"ArrowLeft": ArrowLeft, "ArrowRight": ArrowRight, "ArrowDown": ArrowDown,
		"Chevron": Chevron, "ChevronLeft": ChevronLeft, "ChevronDown": ChevronDown, "ChevronUp": ChevronUp,
		"Plus": Plus, "Minus": Minus, "Close": Close, "Check": Check, "CheckBold": CheckBold, "Search": Search,
		"Copy": Copy, "Share": Share, "Send": Send, "Stop": Stop, "Play": Play, "PlayOutline": PlayOutline,
		"Pause": Pause, "PauseOutline": PauseOutline, "RotateCw": RotateCw, "CircleDashed": CircleDashed,
		"ListTodo": ListTodo, "Settings": Settings, "Calendar": Calendar,
		"Sun": Sun, "Moon": Moon, "Globe": Globe, "Folder": Folder, "File": File,
		"Files": Files, "FileDiff": FileDiff,
		"FileTypeScript": FileTypeScript, "FileJavaScript": FileJavaScript, "FileReact": FileReact,
		"FileGo": FileGo, "FilePython": FilePython, "FileRust": FileRust,
		"FileDocker": FileDocker, "FileVue": FileVue, "FileMarkdown": FileMarkdown,
		"GitBranch": GitBranch, "Terminal": Terminal, "ShieldCheck": ShieldCheck, "Eraser": Eraser,
		"SquareMenu": SquareMenu, "CloudUpload": CloudUpload, "CloudDownload": CloudDownload,
		"SquareArrowOutUpRight": SquareArrowOutUpRight,
		"CornerRightDown":       CornerRightDown, "CornerLeftUp": CornerLeftUp, "UserX": UserX,
		"Cloud": Cloud, "Workflow": Workflow, "Lightbulb": Lightbulb, "Briefcase": Briefcase,
		"Users": Users, "Gamepad2": Gamepad2, "Cable": Cable, "Shapes": Shapes,
		"Eye": Eye, "EyeOff": EyeOff,
		"BellOff": BellOff, "MessageSquarePlus": MessageSquarePlus, "Inbox": Inbox, "Forward": Forward,
		"Monitor": Monitor, "Tablet": Tablet, "Table": Table, "Smartphone": Smartphone, "Sliders": Sliders, "ZoomIn": ZoomIn, "Maximize2": Maximize2, "Minimize2": Minimize2, "Volume1": Volume1,
	}
	for name, svg := range all {
		if svg == nil {
			t.Fatalf("图标 %s 未成功解析", name)
		}
	}
}

func TestNamedIconsResolve(t *testing.T) {
	if len(byName) < 150 {
		t.Fatalf("图标名表过少：%d", len(byName))
	}
	for name := range byName {
		if name != strings.ToLower(name) || strings.ContainsAny(name, " _") {
			t.Fatalf("图标名 %q 必须为 kebab-case", name)
		}
		icon, ok := Lookup(name)
		if !ok || icon == nil {
			t.Fatalf("图标名 %q 未解析到图标", name)
		}
	}
	// 已对外发布的旧名称必须保持原映射。
	published := map[string]*ui.SVG{
		"folder": FolderOpen, "file": FileText, "code": Code2, "send": Send, "grid": LayoutGrid,
		"git": GitBranch, "link": Link2, "upload": CloudUpload, "refresh": RefreshCw, "x": Close,
	}
	for name, want := range published {
		if got := ByName(" " + strings.ToUpper(name) + " "); got != want {
			t.Fatalf("已发布图标名 %q 映射被改动", name)
		}
	}
	if ByName("no-such-icon") != Puzzle {
		t.Fatal("未登记名称应回退 Puzzle")
	}
}
