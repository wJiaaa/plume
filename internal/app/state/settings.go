// settings.go 定义设置弹窗、字体、项目分层、存储及模型供应商编辑模态框状态模型。
package state

import (
	"strconv"

	"github.com/egoist/mygo/ui"
	"plume/internal/app/state/prefs"
	"plume/internal/core/llm"
	"plume/internal/core/llm/catalog"
	"plume/internal/core/llm/transfer"
	"plume/internal/core/session"
	"plume/internal/core/workspace/project"
	"plume/internal/infra/locales"
	"plume/internal/ui/tokens/icons"
)

// settingsUIState 封装设置浮层、已归档列表检索选择与存储统计状态。
type SettingsUIState struct {
	SettingsOpen                  bool
	SettingsSection               SettingsSectionID
	SettingsScroll                *ui.ScrollState
	SettingsGeneralActive         bool
	SettingsPersonalizationActive bool
	SettingsCommandsActive        bool
	SettingsOverlay               SettingsOverlayState
	SettingsModels                SettingsModelsState
	OpenAtLoginState              bool
	OpenAtLoginLoaded             bool
	RetryOpenKind                 llm.FailureKind
	ProjectLayers                 ProjectLayersState
	ColorPickerKey                string
	ColorPickerAnchors            map[string]*ui.Element
	AppearanceFonts               AppearanceFontsState

	ArchivedQuery          string
	ArchivedProjectFilter  string
	ArchivedExpandedGroups map[string]bool
	ArchivedSelectMode     bool
	ArchivedSelected       map[string]bool
	ArchivedClearConfirm   bool
	ArchivedClearBusy      bool
	ArchivedScroll         *ui.ScrollState
	ArchivedCacheValid     bool
	ArchivedCacheSig       uint64
	ArchivedCacheCount     int
	ArchivedAllCount       int
	ArchivedFiltered       []session.Summary

	StorageStats          session.StorageStats
	StorageLoaded         bool
	StorageLoading        bool
	StoragePurgeBusy      bool
	StorageDateStart      string
	StorageDateEnd        string
	StorageDateErr        string
	StorageDatePickerOpen bool
	StorageRangeBusy      bool

	archivedRev              *ui.Signal[uint64]
	archivedClearConfirmSig  *ui.Signal[bool]
	storageRev               *ui.Signal[uint64]
	storageDatePickerOpenSig *ui.Signal[bool]

	openSig               *ui.Signal[bool]
	sectionSig            *ui.Signal[SettingsSectionID]
	colorPickerKeySig     *ui.Signal[string]
	retryOpenKindSig      *ui.Signal[llm.FailureKind]
	pluginDetailRev       *ui.Signal[uint64]
	openAtLoginSig        *ui.Signal[bool]
	motionDraft           prefs.MotionDraftSnap
	motionDraftSig        *ui.Signal[prefs.MotionDraftSnap]
	markdownStyleDraft    prefs.MarkdownStyleDraftSnap
	markdownStyleDraftSig *ui.Signal[prefs.MarkdownStyleDraftSnap]
	alwaysAllowRev        *ui.Signal[uint64]
	sideChatModel         string
	sideChatModelSig      *ui.Signal[string]
	sideChatEnabled       bool
	sideChatEnabledSet    bool
	sideChatEnabledSig    *ui.Signal[bool]
	memoryModel           string
	memoryModelSig        *ui.Signal[string]
	memoryAutoEnabled     bool
	memoryAutoEnabledSig  *ui.Signal[bool]
}

func watchLazySignal[T comparable](sig **ui.Signal[T], cur T) T {
	if *sig == nil {
		*sig = ui.NewSignal(cur)
	}
	return (*sig).Get()
}

func setLazySignal[T comparable](dst *T, sig **ui.Signal[T], next T) bool {
	changed := *dst != next
	*dst = next
	if *sig != nil && (*sig).Peek() != next {
		(*sig).Set(next)
	}
	return changed
}

// WatchArchivedRev 响应式订阅已归档设置页的非偏好交互修订号。
func (s *SettingsUIState) WatchArchivedRev() uint64 {
	if s == nil {
		return 0
	}
	return ensureRevSignal(&s.archivedRev).Get()
}

// BumpArchivedRev 在主线程递增已归档设置页的私有修订号。
func (s *SettingsUIState) BumpArchivedRev() {
	if s != nil {
		bumpRevSignal(&s.archivedRev)
	}
}

// SetArchivedQuery 在主线程更新已归档检索词并推进私有修订号。
func (s *SettingsUIState) SetArchivedQuery(query string) {
	if s == nil {
		return
	}
	s.ArchivedQuery = query
	s.BumpArchivedRev()
}

// WatchArchivedClearConfirm 响应式订阅「清空全部已归档」确认弹窗打开态。
func (s *SettingsUIState) WatchArchivedClearConfirm() bool {
	if s == nil {
		return false
	}
	return watchLazySignal(&s.archivedClearConfirmSig, s.ArchivedClearConfirm)
}

// SetArchivedClearConfirm 在主线程切换「清空全部已归档」确认弹窗打开态并同步原生信号。
func (s *SettingsUIState) SetArchivedClearConfirm(open bool) {
	if s != nil {
		setLazySignal(&s.ArchivedClearConfirm, &s.archivedClearConfirmSig, open)
	}
}

// WatchStorageRev 响应式订阅存储设置页的统计、忙碌态与日期表单修订号。
func (s *SettingsUIState) WatchStorageRev() uint64 {
	if s == nil {
		return 0
	}
	return ensureRevSignal(&s.storageRev).Get()
}

// BumpStorageRev 在主线程递增存储设置页的私有修订号。
func (s *SettingsUIState) BumpStorageRev() {
	if s != nil {
		bumpRevSignal(&s.storageRev)
	}
}

// WatchStorageDatePickerOpen 响应式订阅存储页日期区间日历弹层打开态。
func (s *SettingsUIState) WatchStorageDatePickerOpen() bool {
	if s == nil {
		return false
	}
	return watchLazySignal(&s.storageDatePickerOpenSig, s.StorageDatePickerOpen)
}

// SetStorageDatePickerOpen 在主线程更新存储页日历弹层打开态并同步原生信号。
func (s *SettingsUIState) SetStorageDatePickerOpen(open bool) {
	if s != nil {
		setLazySignal(&s.StorageDatePickerOpen, &s.storageDatePickerOpenSig, open)
	}
}

// SettingsSectionID 标识设置弹窗左侧导航的各个分组。
type SettingsSectionID string

// 设置弹窗各分组 ID 常量。
const (
	SecAppearance      SettingsSectionID = "appearance"      // 外观与主题
	SecReading         SettingsSectionID = "reading"         // 阅读排版与 Markdown 渲染风格
	SecMotion          SettingsSectionID = "motion"          // 交互动效与减少动态效果
	SecStreaming       SettingsSectionID = "streaming"       // 流式对话文字入场与等待效果
	SecGeneral         SettingsSectionID = "general"         // 常规与项目配置层
	SecPersonalization SettingsSectionID = "personalization" // 个性化（全局指令、语气、身份预设）
	SecModels          SettingsSectionID = "models"          // 模型与供应商
	SecDefaultModels   SettingsSectionID = "default-models"  // 默认模型（对话、生图、标题、记忆与侧边聊天）
	SecAgents          SettingsSectionID = "agents"          // 智能体与子智能体配置
	SecCommands        SettingsSectionID = "commands"        // 自定义斜杠命令
	SecPlugins         SettingsSectionID = "plugins"         // 内置与外部插件管理
	SecWebSearch       SettingsSectionID = "web-search"      // 网页搜索源与密钥
	SecMemory          SettingsSectionID = "memory"          // 长期记忆（用户与项目）
	SecScripts         SettingsSectionID = "scripts"         // 项目脚本
	SecWorktree        SettingsSectionID = "worktree"        // Git 工作树
	SecBrowser         SettingsSectionID = "browser"         // 内置浏览器
	SecUsage           SettingsSectionID = "usage"           // 使用统计
	SecStorage         SettingsSectionID = "storage"         // 本地存储与清理
	SecArchived        SettingsSectionID = "archived"        // 已归档会话
	SecAbout           SettingsSectionID = "about"           // 关于与更新
)

type AppearanceFontsState struct {
	ProbeStarted      bool
	Probed            bool
	ProbedSig         *ui.Signal[bool]
	AllFamilies       map[string]bool // lower-case family name -> installed
	ExtraMono         []string
	CodeCustomOpen    bool
	codeCustomOpenSig *ui.Signal[bool]
	UiFontEditing     bool
	UiFontDraft       string
	UiFontHandle      ui.Element
	CodeFontEditing   bool
	CodeFontDraft     string
	CodeFontHandle    ui.Element
}

// EnsureProbedSignal 惰性返回本机等宽字体探测完成信号，避免探测完成误触发代码预览卡重建。
func (s *AppearanceFontsState) EnsureProbedSignal() *ui.Signal[bool] {
	if s.ProbedSig == nil {
		s.ProbedSig = ui.NewSignal(s.Probed)
	}
	return s.ProbedSig
}

// WatchProbed 响应式订阅本机等宽字体探测完成态。
func (s *AppearanceFontsState) WatchProbed() bool {
	if s == nil {
		return false
	}
	return watchLazySignal(&s.ProbedSig, s.Probed)
}

// SetProbed 在主线程更新等宽字体探测完成态并直接推送信号。
func (s *AppearanceFontsState) SetProbed(probed bool) {
	if s != nil {
		setLazySignal(&s.Probed, &s.ProbedSig, probed)
	}
}

// WatchCodeCustomOpen 响应式订阅自定义等宽字体输入框展开态。
func (s *AppearanceFontsState) WatchCodeCustomOpen() bool {
	if s == nil {
		return false
	}
	return watchLazySignal(&s.codeCustomOpenSig, s.CodeCustomOpen)
}

// SetCodeCustomOpen 在主线程更新自定义等宽字体输入框展开态并同步信号。
func (s *AppearanceFontsState) SetCodeCustomOpen(open bool) {
	if s != nil {
		setLazySignal(&s.CodeCustomOpen, &s.codeCustomOpenSig, open)
	}
}

type ProviderAddModalState struct {
	Name      string
	Api       llm.APIFormat
	BaseURL   string
	ApiKey    string
	ShowKey   bool
	AutoFetch bool
	ErrText   string
	NameH     ui.Element
	UrlH      ui.Element
	KeyH      ui.Element
}

// modelEditorModalState 是新建/编辑模型弹窗的草稿。base 是被编辑的原模型：表单不展示的字段（思考档位、生图标记）原样带回。
// storedPricing 是表单这组价格对应的完整价格记录（目录填入的带阶梯和来源，或已保存的）；
// 价格框与 pricesAtStore 不再一致时它作废，保存时按表单数字存成手动价格。
type ModelEditorModalState struct {
	ProviderID       string
	API              llm.APIFormat
	Route            string
	BaseURL          string
	OrigModelID      string // 空表示新建
	Base             llm.ProviderModel
	ModelID          string
	LastModelID      string
	Name             string
	ContextWindow    string
	MaxOutputTokens  string
	SupportsThinking bool
	ThinkingOptions  []llm.ThinkingOption
	SupportsFastMode bool
	FastModeTouched  bool
	SupportsImages   bool
	SupportsTools    bool
	ImageOutput      bool
	ImageTouched     bool
	Prices           [4]string // 输入、输出、缓存命中、缓存写入
	PricesAtStore    [4]string
	StoredPricing    *llm.ModelPricing
	CatalogQuery     string
	CatalogScroll    *ui.ScrollState
	BodyScroll       *ui.ScrollState
	ErrText          string
	IdH              ui.Element
	NameH            ui.Element
	CtxH             ui.Element
	OutH             ui.Element
	CatalogH         ui.Element
}

type FetchModelsModalState struct {
	ProviderID string
	Listed     []string
	Custom     []string
	Search     string
	Unchecked  map[string]bool
	Scroll     *ui.ScrollState
	SearchH    ui.Element
}

type ProviderImportModalState struct {
	Preview  transfer.ProviderImportPreview
	Selected map[string]bool
	Scroll   *ui.ScrollState
}

type ProviderDeleteConfirmState struct {
	ProviderID, ProviderName string
	ModelCount               int
}
type ModelDeleteConfirmState struct {
	ProviderID string
	ModelIDs   []string
}

// settingsModelsState 保存模型设置页选中供应商、表单草稿、异步测速/拉取态与子弹窗状态。
type SettingsModelsState struct {
	SelectedID string

	DraftForID   string
	DraftName    string
	DraftBaseURL string
	DraftAPIKey  string
	ShowAPIKey   bool
	Renaming     bool
	RenameH      ui.Element
	UrlH         ui.Element
	KeyH         ui.Element
	SaveError    string

	ProviderListScroll *ui.ScrollState
	EditorScroll       *ui.ScrollState

	SelectingModels bool
	SelectedModels  map[string]bool

	TestingProviders    map[string]bool
	ProviderTestResults map[string]llm.ProviderTestResult
	TestingModels       map[string]bool
	ModelTestResults    map[string]llm.ProviderTestResult
	TestElapsedTick     *ui.Signal[uint64]
	FetchingProviders   map[string]bool
	FetchError          string

	UpdatingCatalog bool
	CatalogResult   *catalog.CatalogSyncResult

	TransferMenuOpen   bool
	TransferBtnH       ui.Element
	ManagedBusy        map[string]bool
	RowMenuModelID     string
	RowMenuProviderID  string
	RowMenuHandles     map[string]*ui.Element
	AddModal           *ProviderAddModalState
	ModelModal         *ModelEditorModalState
	FetchModal         *FetchModelsModalState
	ImportModal        *ProviderImportModalState
	DeleteProviderConf *ProviderDeleteConfirmState
	DeleteModelsConf   *ModelDeleteConfirmState
	ExportConfirm      bool

	pageRev               *ui.Signal[uint64]
	catalogRev            *ui.Signal[uint64]
	selectedSig           *ui.Signal[string]
	overlayRev            *ui.Signal[uint64]
	transferMenuOpenSig   *ui.Signal[bool]
	rowMenuKeySig         *ui.Signal[string]
	addModalSig           *ui.Signal[*ProviderAddModalState]
	modelModalSig         *ui.Signal[*ModelEditorModalState]
	fetchModalSig         *ui.Signal[*FetchModelsModalState]
	importModalSig        *ui.Signal[*ProviderImportModalState]
	deleteProviderConfSig *ui.Signal[*ProviderDeleteConfirmState]
	deleteModelsConfSig   *ui.Signal[*ModelDeleteConfirmState]
	exportConfirmSig      *ui.Signal[bool]
}

func (s *SettingsModelsState) SyncEditorDraft(p *llm.ProviderConfig) {
	if s.RowMenuHandles != nil {
		clear(s.RowMenuHandles)
	}
	s.DraftForID = ""
	s.DraftName = ""
	s.DraftBaseURL = ""
	s.DraftAPIKey = ""
	s.ShowAPIKey = false
	if p != nil {
		s.DraftForID = p.ID
		s.DraftName = p.Name
		s.DraftBaseURL = p.BaseURL
	}
}
func (s *SettingsModelsState) EnsureTestElapsedTick() *ui.Signal[uint64] {
	if s.TestElapsedTick == nil {
		s.TestElapsedTick = ui.NewSignal(uint64(0))
	}
	return s.TestElapsedTick
}
func (s *SettingsModelsState) OpenAddModal() {
	s.SetAddModal(&ProviderAddModalState{Api: llm.APIOpenAIChat, AutoFetch: true})
}

func (s *SettingsModelsState) OpenModelModal(provider llm.ProviderConfig, m *llm.ProviderModel) {
	base := llm.DefaultModelLimits
	if m != nil {
		base = *m
	}
	d := &ModelEditorModalState{
		ProviderID:       provider.ID,
		API:              provider.API,
		Route:            provider.Route,
		BaseURL:          provider.BaseURL,
		Base:             base,
		ModelID:          base.ModelID,
		LastModelID:      base.ModelID,
		Name:             base.Name,
		ContextWindow:    strconv.Itoa(base.ContextWindow),
		MaxOutputTokens:  strconv.Itoa(base.MaxOutputTokens),
		SupportsThinking: base.SupportsThinking,
		ThinkingOptions:  llm.DecodeThinkingOptions(base.ThinkingOptions),
		SupportsFastMode: llm.SupportsFastMode(provider, base),
		FastModeTouched:  base.SupportsFastMode != nil,
		SupportsImages:   base.SupportsImages,
		SupportsTools:    base.SupportsTools,
		ImageOutput:      llm.IsImageModel(base),
		ImageTouched:     base.ImageOutput != nil,
	}
	if m != nil {
		d.OrigModelID = m.ModelID
	}
	d.SetStoredPricing(base.Pricing)
	s.SetModelModal(d)
}

// setStoredPricing 把一份完整价格记录填进价格框，并记下此刻的框值用来判断之后有没有被改过。
func (d *ModelEditorModalState) SetStoredPricing(pricing *llm.ModelPricing) {
	d.StoredPricing = pricing
	d.Prices = [4]string{}
	if pricing != nil {
		d.Prices = [4]string{FormatPrice(&pricing.Input), FormatPrice(&pricing.Output), FormatPrice(pricing.CacheRead), FormatPrice(pricing.CacheWrite)}
	}
	d.PricesAtStore = d.Prices
}

func FormatPrice(v *float64) string {
	if v == nil {
		return ""
	}
	return strconv.FormatFloat(*v, 'f', -1, 64)
}
func (s *SettingsModelsState) OpenFetchModal(providerID string, listed []string) {
	s.SetFetchModal(&FetchModelsModalState{ProviderID: providerID, Listed: append([]string(nil), listed...), Unchecked: map[string]bool{}})
}
func (s *SettingsModelsState) OpenImportModal(preview transfer.ProviderImportPreview) {
	sel := make(map[string]bool, len(preview.Entries))
	for _, e := range preview.Entries {
		sel[e.Provider.ID] = true
	}
	s.SetImportModal(&ProviderImportModalState{Preview: preview, Selected: sel})
}
func (s *SettingsModelsState) RowMenuHandleFor(providerID, modelID string) *ui.Element {
	if s.RowMenuHandles == nil {
		s.RowMenuHandles = map[string]*ui.Element{}
	}
	key := providerID + "/" + modelID
	if h, ok := s.RowMenuHandles[key]; ok {
		return h
	}
	var h ui.Element
	s.RowMenuHandles[key] = &h
	return &h
}

// HasSettingsModelsOverlay 判断模型设置子页是否存在展开中的菜单或子弹窗。
func (a *App) HasSettingsModelsOverlay() bool {
	st := &a.Settings.SettingsModels
	return st.TransferMenuOpen || st.RowMenuModelID != "" || st.AddModal != nil ||
		st.ModelModal != nil || st.FetchModal != nil || st.ImportModal != nil ||
		st.DeleteProviderConf != nil ||
		st.DeleteModelsConf != nil || st.ExportConfirm
}

// settingsOverlayState 追踪设置浮层的打开边沿与初始焦点落位，避免散落字段堆入 app。
// focusStage 采用两帧延迟（1=等待 coreOverlay 记录打开前焦点，2=把焦点切到当前选中章节），
// 确保 MyGo 的 openOverlay 先保存原焦点，关闭设置时能自动归还给打开前的控件。
type SettingsOverlayState struct {
	WasOpen               bool
	FocusStage            uint8
	SuppressBackdropPress bool
}

type ProjectLayerCard struct {
	Name string
	Cfg  project.ProjectConfig
}

type ProjectLayersState struct {
	Loaded, Loading bool
	Gen             int
	Sig             uint64
	Items           []ProjectLayerCard
	rev             *ui.Signal[uint64]
}

// WatchRev 响应式订阅项目配置分层扫描结果的变更修订号。
func (s *ProjectLayersState) WatchRev() uint64 {
	if s == nil {
		return 0
	}
	return ensureRevSignal(&s.rev).Get()
}

// BumpRev 在主线程递增项目配置分层修订号。
func (s *ProjectLayersState) BumpRev() {
	if s != nil {
		bumpRevSignal(&s.rev)
	}
}

// SettingsNavItem 与 SettingsNavGroup 定义设置侧栏及命令面板共享的静态导航分组元数据。
type SettingsNavItem struct {
	ID    SettingsSectionID
	Label func(locales.Messages) string
	Icon  *ui.SVG
}

type SettingsNavGroup struct {
	ID    string
	Title func(locales.Messages) string
	Items []SettingsNavItem
}

var SettingsNavGroups = []SettingsNavGroup{
	{ID: "basic", Title: func(m locales.Messages) string { return m.SettingsNavGroupBasic() }, Items: []SettingsNavItem{
		{ID: SecGeneral, Label: func(m locales.Messages) string { return m.SettingsNavGeneral() }, Icon: icons.Settings2},
		{ID: SecAppearance, Label: func(m locales.Messages) string { return m.SettingsNavAppearance() }, Icon: icons.Palette},
		{ID: SecReading, Label: func(m locales.Messages) string { return m.SettingsNavReading() }, Icon: icons.BookOpen},
		{ID: SecMotion, Label: func(m locales.Messages) string { return m.SettingsNavMotion() }, Icon: icons.Zap},
		{ID: SecStreaming, Label: func(m locales.Messages) string { return m.SettingsNavStreaming() }, Icon: icons.Activity},
		{ID: SecModels, Label: func(m locales.Messages) string { return m.SettingsNavModels() }, Icon: icons.Layers},
		{ID: SecDefaultModels, Label: func(m locales.Messages) string { return m.SettingsNavDefaultModels() }, Icon: icons.Sliders},
		{ID: SecPersonalization, Label: func(m locales.Messages) string { return m.SettingsNavPersonalization() }, Icon: icons.Sparkles},
		{ID: SecMemory, Label: func(m locales.Messages) string { return m.SettingsNavMemory() }, Icon: icons.Brain},
	}},
	{ID: "agent", Title: func(m locales.Messages) string { return m.SettingsNavGroupAgent() }, Items: []SettingsNavItem{
		{ID: SecAgents, Label: func(m locales.Messages) string { return m.SettingsNavAgents() }, Icon: icons.Bot},
		{ID: SecCommands, Label: func(m locales.Messages) string { return m.SettingsNavCommands() }, Icon: icons.SquareTerminal},
		{ID: SecWebSearch, Label: func(m locales.Messages) string { return m.SettingsNavWebSearch() }, Icon: icons.Globe},
		{ID: SecBrowser, Label: func(m locales.Messages) string { return m.SettingsNavBrowser() }, Icon: icons.Compass},
		{ID: SecPlugins, Label: func(m locales.Messages) string { return m.SettingsNavPlugins() }, Icon: icons.Box},
	}},
	{ID: "vcs", Title: func(m locales.Messages) string { return m.SettingsNavGroupVCS() }, Items: []SettingsNavItem{
		{ID: SecScripts, Label: func(m locales.Messages) string { return m.SettingsNavScripts() }, Icon: icons.PlayOutline},
		{ID: SecWorktree, Label: func(m locales.Messages) string { return m.SettingsNavWorktree() }, Icon: icons.GitFork},
	}},
	{ID: "data", Title: func(m locales.Messages) string { return m.SettingsNavGroupData() }, Items: []SettingsNavItem{
		{ID: SecUsage, Label: func(m locales.Messages) string { return m.SettingsNavUsage() }, Icon: icons.BarChart3},
		{ID: SecStorage, Label: func(m locales.Messages) string { return m.SettingsNavStorage() }, Icon: icons.HardDrive},
	}},
	{ID: "about", Title: func(m locales.Messages) string { return m.SettingsNavGroupAbout() }, Items: []SettingsNavItem{
		{ID: SecAbout, Label: func(m locales.Messages) string { return m.SettingsNavAbout() }, Icon: icons.Info},
		{ID: SecArchived, Label: func(m locales.Messages) string { return m.SettingsNavArchived() }, Icon: icons.Archive},
	}},
}

// WatchNotifyOpen 响应式订阅本窗口活动栏通知菜单打开态。
func (w *WindowScope) WatchNotifyOpen() bool {
	if w == nil {
		return false
	}
	return watchLazySignal(&w.notifyOpenSig, w.NotifyOpen)
}

// SetNotifyOpen 在主线程更新本窗口活动栏通知菜单打开态并同步原生信号。
func (w *WindowScope) SetNotifyOpen(open bool) {
	if w != nil {
		setLazySignal(&w.NotifyOpen, &w.notifyOpenSig, open)
	}
}

// WatchMaximized 响应式订阅本窗口最大化态（供自绘窗口控制按钮使用）。
func (w *WindowScope) WatchMaximized() bool {
	if w == nil {
		return false
	}
	return watchLazySignal(&w.maximizedSig, w.Maximized)
}

// SetMaximized 在主线程更新本窗口最大化态并同步原生信号。
func (w *WindowScope) SetMaximized(maximized bool) {
	if w != nil {
		setLazySignal(&w.Maximized, &w.maximizedSig, maximized)
	}
}

// WatchAnyPanePopoverOpen 响应式订阅本窗口内是否存在任一窗格打开瞬态弹层的聚合状态。
func (w *WindowScope) WatchAnyPanePopoverOpen() bool {
	if w == nil {
		return false
	}
	if w.anyPanePopoverSig == nil {
		w.anyPanePopoverSig = ui.NewSignal(w.HasAnyPanePopoverOpen())
	}
	return w.anyPanePopoverSig.Get()
}

// RefreshPanePopoverState 差量同步本窗口的窗格弹层聚合信号与活跃浮层窗格修订号。
func (w *WindowScope) RefreshPanePopoverState() {
	if w == nil {
		return
	}
	open := w.HasAnyPanePopoverOpen()
	if w.anyPanePopoverSig != nil && w.anyPanePopoverSig.Peek() != open {
		w.anyPanePopoverSig.Set(open)
	}
	bumpOverlayRev(w.activePanesRev)
}

// WatchActiveOverlayPaneIDs 响应式订阅本窗口应挂载窗格级浮层的持久窗格 ID 列表。
func (w *WindowScope) WatchActiveOverlayPaneIDs() []string {
	if w == nil {
		return nil
	}
	_ = ensureRevSignal(&w.activePanesRev).Get()
	if w.app != nil {
		_ = w.app.WatchStageNav()
	}
	return w.ActiveOverlayPaneIDs()
}
