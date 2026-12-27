// composer_state.go 定义单个聊天窗格的输入框、附件、引文、自动补全与跨窗格共享缓存状态模型。
// 本包为 internal/app/state 的纯下沉子包，严禁反向导入 plume/internal/app/state。
package pane

import (
	"fmt"
	"path/filepath"
	"strings"
	"time"

	"github.com/egoist/mygo/ui"

	"plume/internal/app/state/kit"
	"plume/internal/core/commands"
	"plume/internal/infra/locales"
	"plume/internal/ui/engines/markdown"
	"plume/internal/ui/engines/richinput"
	"plume/internal/ui/molecules/overlay"
	"plume/internal/ui/tokens/theme"
)

// ComposerDraftState 封装单个聊天窗格的输入正文、附件、引文、待写草稿与欢迎区滚动状态。
type ComposerDraftState struct {
	Input                                                                          string
	ComposerField                                                                  richinput.State
	InputHandle, ComposerHandle                                                    ui.Element
	Attachments                                                                    []PendingAttachment
	AttachmentChips                                                                AttachmentChipSessionState
	NextAttachmentID                                                               int
	Quotes                                                                         []DraftQuote
	QuoteChips                                                                     QuoteChipSessionState
	NextQuoteID                                                                    int
	QuotePreviewID, InputHistoryBackup                                             string
	PendingDraft                                                                   string
	PendingDraftSet, PendingDraftFromPopout, PendingDraftFromMain, PendingFocusEnd bool
	PendingFocus                                                                   bool
	WelcomeShown, WelcomeAnimatedShown                                             int
	WelcomeLineAnimatedKey                                                         string
	WelcomeLastH, ComposerLastCardY, ComposerLastCardH, ComposerFlightDeltaY       float32
	WelcomeScroll                                                                  *ui.ScrollState
	ComposerArriveAt, ComposerFlightStart                                          time.Time
	ComposerLastCentered, ComposerFlightPending, ComposerFlightActive              bool
	DraftModelID                                                                   string
	DraftThinkingEffort                                                            string
	DraftServiceTier                                                               string
}

// EnsureWelcomeScroll 惰性初始化并返回欢迎区滚动状态，避免 1.0 零值 ScrollState。
func (d *ComposerDraftState) EnsureWelcomeScroll() *ui.ScrollState {
	if d == nil {
		return nil
	}
	if d.WelcomeScroll == nil {
		d.WelcomeScroll = ui.NewScrollState()
	}
	return d.WelcomeScroll
}

// ComposerUIState 封装单个聊天窗格的输入框、附件、引文、历史翻阅、自动补全及窗格级 Markdown 选项绑定。
type ComposerUIState struct {
	ComposerDraftState
	PaneMarkdownState
	InputHistoryCursor  int
	Ac                  ComposerAutocompleteState
	PlaceholderOverride string
	signals             PaneComposerSignals
}

// ComposerSignals 返回本窗格持久稳定的输入框细粒度响应式信号集合（非拷贝字段，指针终身不变）。
func (s *ComposerUIState) ComposerSignals() *PaneComposerSignals {
	if s == nil {
		return nil
	}
	return &s.signals
}

// InitDefaults 原地初始化窗格级输入框状态的默认历史与补全游标，避免拷贝内嵌 PaneMarkdownState 中的图片缓存同步原语。
func (s *ComposerUIState) InitDefaults() {
	if s == nil {
		return
	}
	s.InputHistoryCursor = -1
	s.Ac.PendingCursor = -1
}

// LocalCommandError 校验 /clear 与 /commands，拒绝时由发起窗口提示并保留原稿。
func (d *ComposerDraftState) LocalCommandError(action commands.BuiltinAction, rest string) *ui.Toast {
	if action == commands.ActionClear && (len(d.Attachments) > 0 || len(d.Quotes) > 0) {
		return &ui.Toast{Title: locales.CmdNoFiles(), Type: "warning"}
	}
	if strings.TrimSpace(rest) == "" {
		return nil
	}
	if action == commands.ActionClear {
		return &ui.Toast{Title: locales.CmdNoArgs(), Type: "warning"}
	}
	return &ui.Toast{Title: locales.CmdNoArgs(), Type: "error"}
}

// ClearText 清空文本、补全和历史游标，保留附件和引文。未挂载编辑器时由下一帧消费清空指令。
func (s *ComposerUIState) ClearText(setText func(string)) {
	s.PendingDraft, s.PendingDraftSet = "", setText == nil
	s.PendingDraftFromMain, s.PendingDraftFromPopout = false, false
	if setText != nil {
		setText("")
	}
	s.Input = ""
	s.Ac.Open, s.Ac.Items, s.Ac.SlashWasActive = false, nil, false
	s.InputHistoryCursor, s.InputHistoryBackup = -1, ""
	if s.PendingDraftSet {
		s.signals.PushDraftSync("", false, false, false)
	}
	s.signals.BumpDraft()
	s.signals.BumpAutocomplete()
}

// ClearMedia 同时移除附件、引文及其编辑器芯片。
func (d *ComposerDraftState) ClearMedia() {
	d.Attachments, d.Quotes, d.QuotePreviewID = nil, nil, ""
	d.AttachmentChips.Reset()
	d.QuoteChips.Reset()
}

// NewComposerUIState 返回带有默认游标初值的窗格级输入框状态指针。
func NewComposerUIState() *ComposerUIState {
	st := &ComposerUIState{}
	st.InitDefaults()
	return st
}

// CopyInteractiveStateFrom 将另一窗格的交互草稿、历史游标、补全态与占位符复制到当前窗格，
// 刻意跳过含图片缓存同步原语的 PaneMarkdownState 与非拷贝的 PaneComposerSignals，结尾原位递增信号唤醒订阅方。
func (s *ComposerUIState) CopyInteractiveStateFrom(src *ComposerUIState) {
	if s == nil || src == nil || s == src {
		return
	}
	s.ComposerDraftState = src.ComposerDraftState
	s.InputHistoryCursor = src.InputHistoryCursor
	s.Ac = src.Ac
	s.PlaceholderOverride = src.PlaceholderOverride
	if s.PendingDraftSet {
		s.signals.PushDraftSync(s.PendingDraft, s.PendingDraftFromMain, s.PendingDraftFromPopout, s.PendingFocusEnd)
	}
	s.signals.BumpDraft()
	s.signals.BumpAutocomplete()
}

// SwapInteractiveState 原地互换两个窗格的交互草稿、历史游标、补全态与占位符，不触碰含图片缓存锁的 PaneMarkdownState 或信号指针。
func SwapInteractiveState(a, b *ComposerUIState) {
	if a == nil || b == nil || a == b {
		return
	}
	a.ComposerDraftState, b.ComposerDraftState = b.ComposerDraftState, a.ComposerDraftState
	a.InputHistoryCursor, b.InputHistoryCursor = b.InputHistoryCursor, a.InputHistoryCursor
	a.Ac, b.Ac = b.Ac, a.Ac
	a.PlaceholderOverride, b.PlaceholderOverride = b.PlaceholderOverride, a.PlaceholderOverride
	if a.PendingDraftSet {
		a.signals.PushDraftSync(a.PendingDraft, a.PendingDraftFromMain, a.PendingDraftFromPopout, a.PendingFocusEnd)
	}
	if b.PendingDraftSet {
		b.signals.PushDraftSync(b.PendingDraft, b.PendingDraftFromMain, b.PendingDraftFromPopout, b.PendingFocusEnd)
	}
	a.signals.BumpDraft()
	a.signals.BumpAutocomplete()
	b.signals.BumpDraft()
	b.signals.BumpAutocomplete()
}

// SharedComposerCaches 汇总同一窗口内各聊天窗格共享的媒体位图缓存、Markdown 主题缓存、
// 多槽文件引用解析缓存与媒体垃圾回收协调态，避免被按窗格重复实例化。
type SharedComposerCaches struct {
	MediaBitmaps      MediaBitmapCache
	VideoThumbs       VideoThumbCache
	MarkdownImages    MarkdownImageCache
	BaseMDTheme       *markdown.Theme
	MdTheme           *markdown.Theme
	BubbleMDTheme     *markdown.Theme
	ThinkingMDTheme   *markdown.Theme
	DocumentMDTheme   *markdown.Theme
	MdThemeKey        MdThemeKey
	MdAnimPalKey      MdAnimPaletteKey
	MdAnimPal         theme.Palette
	MdAnimPalValid    bool
	MdTableWrap       map[string]bool
	FileExistCache    map[string]WorkspacePathKind
	FileExistCWD      string
	FileRefCache      WorkspaceFileRefCache
	ExtFileExistCache map[string]WorkspacePathKind
}

// PendingAttachment 是输入框上挂着、尚未发出的附件（图片、文档、文本、文件夹或仅传名/路径的 bodiless 文件）。
type PendingAttachment struct {
	Id        string
	Name      string
	Kind      kit.AttachmentKind
	Label     string
	IsImage   bool
	IsFolder  bool
	Bodiless  bool
	MediaType string
	// 图片已内容寻址落盘在 <DataDir>/media/blobs/<mediaPath>
	MediaPath string
	// 本地磁盘原路径（文件/目录/磁盘图片点击或右键直达预览、外部打开或访达，且供模型工具免审读取）
	SourcePath string
	// 文本或文档抽取后的正文（超长撤回后置空仅留路径）
	TextBody   string
	Truncated  bool
	TotalChars int
	ImageOnly  bool
	Loading    bool
}

// AttachmentChipSessionState 维护当前草稿内联芯片的撤销暂存池、已落位集合与顶部图片条滚动状态。
type AttachmentChipSessionState struct {
	Detached    map[string]PendingAttachment
	Inserted    map[string]bool
	LastLocale  string
	StripScroll *ui.ScrollState
	Version     int
}

// EnsureStripScroll 惰性初始化并返回顶部附件图片条滚动状态，避免 1.0 零值 ScrollState。
func (s *AttachmentChipSessionState) EnsureStripScroll() *ui.ScrollState {
	if s == nil {
		return nil
	}
	if s.StripScroll == nil {
		s.StripScroll = ui.NewScrollState()
	}
	return s.StripScroll
}

// Reset 清空当前草稿内联芯片会话态（切会话或发送清空时调用）。
func (s *AttachmentChipSessionState) Reset() {
	if s == nil {
		return
	}
	s.Detached = nil
	s.Inserted = nil
	if s.StripScroll != nil {
		s.StripScroll.ScrollTo(0, 0)
	}
	s.Version++
}

// QuoteChipPrefix 是行内引文芯片在 richinput 芯片 ID 与【…】占位符中的统一前缀，确保与附件 ID 零冲突。
const QuoteChipPrefix = "quote:"

// QuoteChipExcerptRunes 是行内引文芯片正文摘要的最大字符数（超出时尾部截断并加省略号）。
const QuoteChipExcerptRunes = 25

// QuoteChipSessionState 维护当前草稿内联引文芯片的撤销暂存池、已落位集合与预览弹层锚点矩形。
type QuoteChipSessionState struct {
	Detached   map[string]DraftQuote
	Inserted   map[string]bool
	AnchorRect ui.Rect
	Version    int
}

// Reset 清空当前草稿内联引文芯片会话态（切会话、撤回覆盖或发送清空时调用）。
func (s *QuoteChipSessionState) Reset() {
	s.Detached = nil
	s.Inserted = nil
	s.AnchorRect = ui.Rect{}
	s.Version++
}

// QuoteChipID 返回指定引文 ID 对应的 richinput 芯片唯一 ID（与附件芯片 ID 零冲突）。
func QuoteChipID(id string) string {
	if id == "" {
		return ""
	}
	return QuoteChipPrefix + id
}

// ParseQuoteChipID 判断芯片 ID 是否属于引文芯片，并还原原始 DraftQuote.Id。
func ParseQuoteChipID(chipID string) (string, bool) {
	id, ok := strings.CutPrefix(chipID, QuoteChipPrefix)
	return id, ok && id != ""
}

// SessionChipPrefix 标识 richinput 中历史会话引用芯片的统一 ID 前缀（与附件、引文零冲突）。
const SessionChipPrefix = "session:"

// SessionChipID 返回指定历史会话 ID 对应的 richinput 芯片唯一 ID。
func SessionChipID(sessionID string) string {
	if sessionID == "" {
		return ""
	}
	return SessionChipPrefix + sessionID
}

// ParseSessionChipID 判断芯片 ID 是否属于历史会话引用芯片，并还原目标会话 ID。
func ParseSessionChipID(chipID string) (string, bool) {
	id, ok := strings.CutPrefix(chipID, SessionChipPrefix)
	return id, ok && id != ""
}

// SkillChipPrefix 标识 richinput 中本地技能引用芯片的统一 ID 前缀（与附件、引文、会话零冲突）。
const SkillChipPrefix = "skill:"

// SkillChipID 返回指定技能名对应的 richinput 芯片唯一 ID（统一小写规范化）。
func SkillChipID(name string) string {
	n := strings.ToLower(strings.TrimSpace(name))
	if n == "" {
		return ""
	}
	return SkillChipPrefix + n
}

// ParseSkillChipID 判断芯片 ID 是否属于本地技能引用芯片，并还原规范化后的技能名。
func ParseSkillChipID(chipID string) (string, bool) {
	name, ok := strings.CutPrefix(chipID, SkillChipPrefix)
	return name, ok && name != ""
}

// DraftQuote 是输入框内联的一条对话或文件划词引用。
type DraftQuote struct {
	Id            string
	Text          string
	From          string // "user" | "assistant" | "file"
	SourcePath    string // 可选：文件引用对应的磁盘绝对路径（内存文档或对话引用为空）
	SourceLabel   string // 可选：文件引用展示路径（工作区相对路径、缩短路径或内存文档名）
	StartLine     int    // 可选：代码/源码引用 1-based 起始行号（0 表示无行号）
	EndLine       int    // 可选：代码/源码引用 1-based 结束行号（0 表示单行或无行号）
	Handle        ui.Element
	PendingInsert bool
}

// HasFileSource 报告该引文是否携带右侧文件来源元数据。
func (q DraftQuote) HasFileSource() bool {
	return strings.TrimSpace(q.SourceLabel) != "" || strings.TrimSpace(q.SourcePath) != ""
}

// Equal 比较两条草稿引用的语义内容（含可选文件来源与行号）是否一致，忽略运行期 Handle 与 PendingInsert。
func (q DraftQuote) Equal(other DraftQuote) bool {
	return q.Id == other.Id &&
		q.Text == other.Text &&
		q.From == other.From &&
		q.SourcePath == other.SourcePath &&
		q.SourceLabel == other.SourceLabel &&
		q.StartLine == other.StartLine &&
		q.EndLine == other.EndLine
}

// SourceRef 返回用于预览弹层与发送正文的来源定位串（如 path/to/file.go:12-25）。
func (q DraftQuote) SourceRef() string {
	base := strings.TrimSpace(q.SourceLabel)
	if base == "" {
		base = strings.TrimSpace(q.SourcePath)
	}
	if base == "" {
		return ""
	}
	return appendQuoteLineRange(base, q.StartLine, q.EndLine)
}

// SourceShortRef 返回用于行内芯片与剪贴板的紧凑来源标识（如 file.go:12-25）。
func (q DraftQuote) SourceShortRef() string {
	base := strings.TrimSpace(q.SourceLabel)
	if base == "" {
		base = strings.TrimSpace(q.SourcePath)
	}
	if base == "" {
		return ""
	}
	name := filepath.Base(base)
	if name == "" || name == "." || name == string(filepath.Separator) {
		name = base
	}
	return appendQuoteLineRange(name, q.StartLine, q.EndLine)
}

func appendQuoteLineRange(name string, startLine, endLine int) string {
	if startLine <= 0 {
		return name
	}
	if endLine > startLine {
		return fmt.Sprintf("%s:%d-%d", name, startLine, endLine)
	}
	return fmt.Sprintf("%s:%d", name, startLine)
}

// ChipToken 返回写入输入框草稿文本的占位符内部标识（格式 quote:<id>）；Id 为空时返回空串。
func (q DraftQuote) ChipToken() string {
	return QuoteChipID(q.Id)
}

// ChipLabel 返回展示在输入框行内引文芯片中的单行摘要（折叠空白与换行，最多保留 25 个字符后尾截断；文件引用附带文件名与行号）。
func (q DraftQuote) ChipLabel() string {
	collapsed := strings.Join(strings.Fields(q.Text), " ")
	if collapsed == "" {
		return ""
	}
	excerpt := collapsed
	runes := []rune(collapsed)
	if len(runes) > QuoteChipExcerptRunes {
		head := strings.TrimRight(string(runes[:QuoteChipExcerptRunes]), " \t")
		if head == "" {
			head = string(runes[:QuoteChipExcerptRunes])
		}
		excerpt = head + "…"
	}
	if src := q.SourceShortRef(); src != "" {
		return src + " · " + excerpt
	}
	return excerpt
}

// CopyText 返回从输入框复制含引文芯片选区时的可读纯文本。
func (q DraftQuote) CopyText() string {
	t := strings.TrimSpace(q.Text)
	if t == "" {
		return ""
	}
	if src := q.SourceRef(); src != "" {
		return src + "\n“" + t + "”"
	}
	return "“" + t + "”"
}

// ComposerTriggerKind 标识输入框自动补全的触发前缀类型。
type ComposerTriggerKind uint8

const (
	TriggerNone ComposerTriggerKind = iota
	TriggerSlash
	TriggerAt
	TriggerDollar
)

// ComposerTrigger 描述输入框中当前识别到的自动补全触发片段范围与查询词。
type ComposerTrigger struct {
	Kind      ComposerTriggerKind
	StartRune int
	EndRune   int
	Query     string
}

// AcItemKind 标识输入框自动补全候选项的语义类别。
type AcItemKind uint8

const (
	AcKindCommand AcItemKind = iota
	AcKindClear
	AcKindManage
	AcKindFile
	AcKindDir
	AcKindSession
	AcKindPickFile
	AcKindSkill
)

// AcItem 表示输入框自动补全浮层中的单个可选项。
type AcItem struct {
	Id           string
	GroupKey     string
	Group        string
	Kind         AcItemKind
	Title        string
	ArgHint      string
	Subtitle     string
	Badge        string
	Insert       string
	CommandName  string
	SessionID    string
	CommandPath  string
	SkillPath    string
	Icon         *ui.SVG
	AvatarKey    string
	RenderAvatar func(size float32)
}

// AcFileEntry 缓存异步扫描得到的工作区文件/目录补全条目。
type AcFileEntry struct {
	Rel       string
	Abs       string
	IsDir     bool
	RootLabel string
}

// LocalSkill 描述已发现的本地可引用技能元数据。
type LocalSkill struct {
	Name        string
	Description string
	Path        string
	SourceKind  string
}

// AcItemsCacheKey 作为帧间自动补全候选项列表缓存的复合键。
type AcItemsCacheKey struct {
	Trig          ComposerTrigger
	FileCacheGen  int
	ExtCacheGen   int
	Locale        string
	CurrentID     string
	SessionsSig   uint64
	TouchedSig    uint64
	MCPPromptsSig uint64
	NowMin        int64
	FilesLen      int
	CommandsLen   int
	SkillsLen     int
}

// ComposerAutocompleteState 维护输入框自动补全浮层的开关、高亮项、帧间缓存与异步扫描快照。
type ComposerAutocompleteState struct {
	Open           bool
	SlashWasActive bool
	Expanding      bool
	Trigger        ComposerTrigger
	Dismissed      ComposerTrigger
	Items          []AcItem
	Active         int
	LastTriggerKey string
	Scroll         *ui.ScrollState
	MenuWidth      float32
	MenuViewH      float32
	PendingCursor  int

	// 帧间触发词与候选列表缓存：输入、光标与数据源版本号不变时直接复用，避免每帧对 2500 文件重排。
	CachedTrigValid  bool
	CachedTrigInput  string
	CachedTrigCursor int
	CachedTrig       ComposerTrigger
	CachedItemsValid bool
	CachedItemsKey   AcItemsCacheKey

	// 异步扫描缓存：按工作区和额外源目录键缓存，避免每帧触碰磁盘。
	FileCacheKey     string
	FileCacheAt      time.Time
	FileCacheLoading bool
	FileCacheGen     int
	Files            []AcFileEntry

	ExtCacheKey     string
	ExtCacheAt      time.Time
	ExtCacheLoading bool
	ExtCacheGen     int
	Commands        []commands.DiskCommand
	Skills          []LocalSkill
}

// SlashCommandMenuItems 将当前自动补全候选投影为 CommandMenu 所需的纯展示条目。
func (ac *ComposerAutocompleteState) SlashCommandMenuItems(keyFn func(id string) string) []overlay.CommandMenuItem {
	out := make([]overlay.CommandMenuItem, len(ac.Items))
	for i, it := range ac.Items {
		var key string
		if keyFn != nil {
			key = keyFn(it.Id)
		}
		out[i] = overlay.CommandMenuItem{
			Key: key, Prefix: "/",
			Name: strings.TrimPrefix(it.Title, "/"), Title: it.Title,
			Description: it.Subtitle, Source: it.Badge, Icon: it.Icon,
		}
	}
	return out
}

// EnsureScroll 惰性初始化并返回自动补全浮层滚动状态，避免 1.0 零值 ScrollState。
func (s *ComposerAutocompleteState) EnsureScroll() *ui.ScrollState {
	if s != nil && s.Scroll == nil {
		s.Scroll = ui.NewScrollState()
	}
	if s == nil {
		return nil
	}
	return s.Scroll
}

// HasLoadingAttachments 报告当前草稿中是否仍有后台优化落盘中的异步附件，发送前须等待其就绪以免静默丢图。
func (d *ComposerDraftState) HasLoadingAttachments() bool {
	if d == nil {
		return false
	}
	for i := range d.Attachments {
		if d.Attachments[i].Loading {
			return true
		}
	}
	return false
}
