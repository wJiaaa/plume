// resolve.go 定义全仓唯一的权限档位（ask / auto / bypass）、值守场景、授权域、授权主体计算与五层权限求值函数 ResolvePermission。
package approval

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"

	"plume/internal/core/workspace"
)

// PermissionMode 控制工具、文件与命令沙箱的权限审批档位（全仓唯一定义）。
type PermissionMode string

// PermissionAsk、PermissionAuto 与 PermissionBypass 定义工作区操作的三档权限审批模式。
const (
	PermissionAsk    PermissionMode = "ask"
	PermissionAuto   PermissionMode = "auto"
	PermissionBypass PermissionMode = "bypass" // UI 统称「完全访问」；支持全局默认、单对话覆盖与子会话继承
)

// NormalizeMode 校验运行态与全局默认档位（ask / auto / bypass）；未知值（含历史 "full"）回落 PermissionAuto。
func NormalizeMode(m PermissionMode) PermissionMode {
	switch PermissionMode(strings.ToLower(strings.TrimSpace(string(m)))) {
	case PermissionAsk:
		return PermissionAsk
	case PermissionAuto:
		return PermissionAuto
	case PermissionBypass:
		return PermissionBypass
	default:
		return PermissionAuto
	}
}

// NormalizeCapMode 校验项目 .plume/config.json 与子会话/拍档显式收紧上限：
// 仅接受 ask / auto，其余（含 "" / "inherit" / "bypass"）返回 "" 表示不加限。
func NormalizeCapMode(m PermissionMode) PermissionMode {
	switch PermissionMode(strings.ToLower(strings.TrimSpace(string(m)))) {
	case PermissionAsk:
		return PermissionAsk
	case PermissionAuto:
		return PermissionAuto
	default:
		return ""
	}
}

// Rank 返回权限宽松度序（ask=0 < auto=1 < bypass=2），供 Tighter 与放宽重判比较。
func Rank(m PermissionMode) int {
	switch NormalizeMode(m) {
	case PermissionAsk:
		return 0
	case PermissionBypass:
		return 2
	default:
		return 1
	}
}

// Tighter 返回两档中更严的一档；空串不参与收紧。
func Tighter(a, b PermissionMode) PermissionMode {
	aEmpty := strings.TrimSpace(string(a)) == ""
	bEmpty := strings.TrimSpace(string(b)) == ""
	switch {
	case aEmpty && bEmpty:
		return ""
	case aEmpty:
		return NormalizeMode(b)
	case bEmpty:
		return NormalizeMode(a)
	}
	na := NormalizeMode(a)
	nb := NormalizeMode(b)
	if Rank(nb) < Rank(na) {
		return nb
	}
	return na
}

// Attendance 描述当前轮次的值守场景，仅驱动卡片等待超时与定时任务 ask_user 过滤（不强制降级权限档位）。
type Attendance uint8

// AttendanceDelegated、AttendanceInteractive 与 AttendanceUnattended 定义三态在场值守场景。
// 零值 AttendanceDelegated 按保守默认走 5 分钟超时，避免漏设时意外无限阻塞。
const (
	AttendanceDelegated   Attendance = iota // 子会话 / 插件派生 / 拍档后台会话（审批与提问均 5m 超时）
	AttendanceInteractive                   // 顶层主对话（交互式审批与提问均按 5m 超时推进）
	AttendanceUnattended                    // 定时任务（wakeups Cron / 定时闹钟触发）或 PurposeBackgroundTask（摘除 ask_user，auto 高危直接 auto_blocked）
)

// GrantScope 定义一次审批允许记住的最高授权作用域。
type GrantScope uint8

const (
	bashGrantPrefix = "bash:"
	// EscalatedBashGrantPrefix 是「允许这条命令离开沙箱」的授权主体前缀，后接 <canonical-cwd>:<normalized-exact-command>。
	EscalatedBashGrantPrefix = "bash-full:"
)

// GrantOnce 与 GrantAlways 定义单次与本机永久两档授权作用域。
// 零值 GrantOnce 保证未显式放开授权范围的请求默认仅放行本次。
const (
	GrantOnce   GrantScope = iota // 仅本次（自保护红线、提权、Steward 远端审批、跨会话来信放行、turn_only、空 Subject）
	GrantAlways                   // 本机永久有效（落盘 always_allow.json）
)

// PermissionInputs 汇总五层权限求值所需的全部输入信号。
type PermissionInputs struct {
	DefaultMode  PermissionMode // 全局默认档位（ask / auto / bypass）
	ParentMode   PermissionMode // 派生子会话时父对话当时的生效档位（非空时优先于 DefaultMode 作为继承基线）
	Choice       PermissionMode // "" 表示跟随继承基线；非空表示当前会话显式覆盖（可升权亦可单独收紧）
	Attendance   Attendance
	Stewarded    bool           // 仅约束远端手动点卡的 MaxGrant = GrantOnce，不剥离或降级 bypass
	RoleCeiling  PermissionMode // RoleBinding.PermissionCeiling（来自声明式 RoleDecl，"" 表示不限）
	SpawnCap     PermissionMode // Summary.PermissionMode（"" 或 "inherit" 表示不限，仅 ask / auto 收紧）
	ProjectCap   PermissionMode // .plume/config.json 显式上限（仅 ask / auto 收紧）
	PlanReadOnly bool           // 对应 ExecutionScope.EffectiveReadOnly() 传入矩阵
	TurnOnly     bool           // 外部引擎 approvalGranularity == "turn_only"
}

// PermissionResolution 是 ResolvePermission 计算出的单一权威生效权限结果。
type PermissionResolution struct {
	Mode       PermissionMode
	Attendance Attendance
	ReadOnly   bool
	Tightened  bool
	MaxGrant   GrantScope // 当前会话允许的最高授权上限（Steward / TurnOnly 下为 GrantOnce）
}

// ResolvePermission 按五层规则一次性求值当前会话生效档位、只读态与最高授权域：
//  1. 继承基线：ParentMode 非空时优先于 DefaultMode；
//  2. 会话显式覆盖：Choice 非空时双向覆盖基线（可升权亦可收紧）；
//  3. 角色与派生上限：RoleCeiling 与 NormalizeCapMode(SpawnCap) 仅收紧；
//  4. 项目上限：NormalizeCapMode(ProjectCap) 仅收紧；
//  5. 只读与授权域：Stewarded 绝不降级 bypass，仅将 MaxGrant 钳制为 GrantOnce；
//     TurnOnly 同样将 MaxGrant 钳制为 GrantOnce，且当被外部上限收紧（Tightened）时将 Mode 收口为 PermissionAsk。
func ResolvePermission(in PermissionInputs) PermissionResolution {
	base := NormalizeMode(in.DefaultMode)
	if strings.TrimSpace(string(in.ParentMode)) != "" {
		base = NormalizeMode(in.ParentMode)
	}

	mode := base
	if strings.TrimSpace(string(in.Choice)) != "" {
		mode = NormalizeMode(in.Choice)
	}
	preCap := mode

	if strings.TrimSpace(string(in.RoleCeiling)) != "" {
		mode = Tighter(mode, in.RoleCeiling)
	}
	if capMode := NormalizeCapMode(in.SpawnCap); capMode != "" {
		mode = Tighter(mode, capMode)
	}
	if capMode := NormalizeCapMode(in.ProjectCap); capMode != "" {
		mode = Tighter(mode, capMode)
	}

	tightened := Rank(mode) < Rank(preCap)
	maxGrant := GrantAlways
	if in.Stewarded || in.TurnOnly {
		maxGrant = GrantOnce
	}
	if in.TurnOnly && tightened {
		mode = PermissionAsk
	}

	return PermissionResolution{
		Mode:       mode,
		Attendance: in.Attendance,
		ReadOnly:   in.PlanReadOnly,
		Tightened:  tightened,
		MaxGrant:   maxGrant,
	}
}

// WriteGrantSubject 计算文件写入的直接父目录精确授权键 write:<canonical-parent-dir>（不隐式递归子目录）。
// 严禁对文件系统根目录、用户主目录 ~、Plume DataDir、.plume/.claude 等项目敏感配置区及持久化凭据目录签发目录级授权，命中返回空串。
func WriteGrantSubject(scope workspace.Scope, targetPath string) string {
	pair, ok := workspace.ExpandPathPair(scope.CWD, targetPath)
	if !ok || pair.Canon == "" {
		return ""
	}
	if workspace.IsProjectSensitivePair(pair) {
		return ""
	}
	parent := workspace.Canonical(filepath.Dir(pair.Canon))
	parentLex := filepath.Dir(pair.Lexical)
	if parent == "" || filepath.Dir(parent) == parent {
		return ""
	}
	if home, err := os.UserHomeDir(); err == nil && home != "" {
		if sameCanonicalPath(parent, home) {
			return ""
		}
	}
	if scope.DataDir != "" && workspace.IsDataDirPair(scope.DataDir, workspace.PathPair{Lexical: parentLex, Canon: parent}) {
		return ""
	}
	if hasProtectedDirSegment(parent, ".plume") || hasProtectedDirSegment(parent, ".claude") ||
		hasProtectedDirSegment(parentLex, ".plume") || hasProtectedDirSegment(parentLex, ".claude") ||
		workspace.IsPersistenceOrCredWritePath(parentLex) || workspace.IsPersistenceOrCredWritePath(parent) ||
		workspace.IsPersistenceOrCredWritePath(pair.Lexical) {
		return ""
	}
	return "write:" + parent
}

// BashGrantSubject 计算命令精确授权键 bash:<canonical-cwd>:<normalized-exact-command>（绝不做前缀匹配，防 -exec 提权逃逸）。
func BashGrantSubject(cwd, command string) string {
	canonCWD := workspace.Canonical(cwd)
	if canonCWD == "" {
		return ""
	}
	norm := normalizeExactCommand(command)
	if norm == "" {
		return ""
	}
	return bashGrantPrefix + canonCWD + ":" + norm
}

// normalizeExactCommand 规整引号外连续水平空白为单个空格，完整保留引号内部字面量与全部参数，确保精确匹配不降级为前缀匹配。
func normalizeExactCommand(cmd string) string {
	trimmed := strings.TrimSpace(cmd)
	if trimmed == "" {
		return ""
	}
	var b strings.Builder
	b.Grow(len(trimmed))
	var quote byte
	pendingSpace := false
	for i := 0; i < len(trimmed); i++ {
		ch := trimmed[i]
		if quote != 0 {
			b.WriteByte(ch)
			if ch == '\\' && quote == '"' && i+1 < len(trimmed) {
				i++
				b.WriteByte(trimmed[i])
				continue
			}
			if ch == quote {
				quote = 0
			}
			continue
		}
		if ch == ' ' || ch == '\t' {
			pendingSpace = b.Len() > 0
			continue
		}
		if pendingSpace {
			b.WriteByte(' ')
			pendingSpace = false
		}
		if ch == '\'' || ch == '"' {
			quote = ch
		}
		b.WriteByte(ch)
	}
	return b.String()
}

// ReadGrantRoot 为工作区外只读授权收敛目录：
// 从文件所在目录向上最多 40 步寻找 .git 仓库根，绝不扩大到用户主目录或文件系统根目录。
func ReadGrantRoot(targetPath string) string {
	abs := workspace.Canonical(targetPath)
	if abs == "" {
		return ""
	}
	dir := abs
	if info, err := os.Stat(abs); err != nil || !info.IsDir() {
		dir = filepath.Dir(abs)
	}
	homeDir, _ := os.UserHomeDir()
	homeCanon := ""
	if homeDir != "" {
		homeCanon = workspace.Canonical(homeDir)
	}
	isForbiddenRoot := func(p string) bool {
		c := workspace.Canonical(p)
		if c == "" || filepath.Dir(c) == c {
			return true
		}
		if homeCanon != "" {
			if runtime.GOOS == "darwin" || runtime.GOOS == "windows" {
				return strings.EqualFold(c, homeCanon)
			}
			return c == homeCanon
		}
		return false
	}

	cur := dir
	for step := 0; step < 40; step++ {
		if isForbiddenRoot(cur) {
			break
		}
		if _, err := os.Stat(filepath.Join(cur, ".git")); err == nil {
			return cur
		}
		parent := filepath.Dir(cur)
		if parent == cur {
			break
		}
		cur = parent
	}
	if isForbiddenRoot(dir) {
		return ""
	}
	return dir
}
