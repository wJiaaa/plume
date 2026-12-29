// models_state.go 定义模型与供应商设置页的表单草稿、6 类模态弹窗状态及主线程细粒度响应式信号。
package providers

import (
	"strconv"

	"github.com/egoist/mygo/ui"

	"plume/internal/core/llm"
	"plume/internal/core/llm/catalog"
	"plume/internal/core/llm/transfer"
)

func ensureRevSignal(slot **ui.Signal[uint64]) *ui.Signal[uint64] {
	if *slot == nil {
		*slot = ui.NewSignal(uint64(0))
	}
	return *slot
}

func bumpRevSignal(slot **ui.Signal[uint64]) {
	sig := ensureRevSignal(slot)
	sig.Set(sig.Peek() + 1)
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

// ProviderAddModalState 保存「添加供应商」模态弹窗的实时表单草稿与输入框句柄。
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

// ModelEditorModalState 保存新建/编辑模型弹窗的草稿。
// Base 为被编辑的原模型，用于原样带回表单未展示字段；
// StoredPricing 对应 PricesAtStore 时的完整价格记录，表单价格改写后失效并退化为手动价格。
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

// SetStoredPricing 将完整价格记录填入表单价格框，并记录快照用于检测后续手工改动。
func (d *ModelEditorModalState) SetStoredPricing(pricing *llm.ModelPricing) {
	d.StoredPricing = pricing
	d.Prices = [4]string{}
	if pricing != nil {
		d.Prices = [4]string{
			FormatPrice(&pricing.Input),
			FormatPrice(&pricing.Output),
			FormatPrice(pricing.CacheRead),
			FormatPrice(pricing.CacheWrite),
		}
	}
	d.PricesAtStore = d.Prices
}

// FormatPrice 将可选单价指针格式化为无科学计数法的十进制文本；nil 返回空串。
func FormatPrice(v *float64) string {
	if v == nil {
		return ""
	}
	return strconv.FormatFloat(*v, 'f', -1, 64)
}

// FetchModelsModalState 保存拉取远端模型同步弹窗的候选列表、手动追加项与取消勾选集合。
type FetchModelsModalState struct {
	ProviderID string
	Listed     []string
	Custom     []string
	Search     string
	Unchecked  map[string]bool
	Scroll     *ui.ScrollState
	SearchH    ui.Element
}

// ProviderImportModalState 保存供应商 JSON 导入预览弹窗的候选条目与勾选状态。
type ProviderImportModalState struct {
	Preview  transfer.ProviderImportPreview
	Selected map[string]bool
	Scroll   *ui.ScrollState
}

// ProviderDeleteConfirmState 保存删除供应商二次确认弹窗的目标摘要。
type ProviderDeleteConfirmState struct {
	ProviderID   string
	ProviderName string
	ModelCount   int
}

// ModelDeleteConfirmState 保存删除单个或多个模型二次确认弹窗的目标摘要。
type ModelDeleteConfirmState struct {
	ProviderID string
	ModelIDs   []string
}

// SettingsModelsState 保存模型设置页选中供应商、表单草稿、异步测速/拉取态与全部子弹窗状态（主线程零锁）。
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

// SyncEditorDraft 按目标供应商同步右侧编辑器表单草稿并清空旧行菜单锚点句柄。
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

// EnsureTestElapsedTick 惰性返回连接探测每秒计时信号，驱动测速按钮实时耗时显示。
func (s *SettingsModelsState) EnsureTestElapsedTick() *ui.Signal[uint64] {
	if s.TestElapsedTick == nil {
		s.TestElapsedTick = ui.NewSignal(uint64(0))
	}
	return s.TestElapsedTick
}

// OpenAddModal 以默认协议打开「添加供应商」弹窗。
func (s *SettingsModelsState) OpenAddModal() {
	s.SetAddModal(&ProviderAddModalState{Api: llm.APIOpenAIChat, AutoFetch: true})
}

// OpenModelModal 以指定供应商及可选原模型初始化并打开新建/编辑模型弹窗。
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

// OpenFetchModal 打开拉取远端模型同步弹窗并复制端点模型列表。
func (s *SettingsModelsState) OpenFetchModal(providerID string, listed []string) {
	s.SetFetchModal(&FetchModelsModalState{
		ProviderID: providerID,
		Listed:     append([]string(nil), listed...),
		Unchecked:  map[string]bool{},
	})
}

// OpenImportModal 以预览结果默认全选并打开供应商导入确认弹窗。
func (s *SettingsModelsState) OpenImportModal(preview transfer.ProviderImportPreview) {
	sel := make(map[string]bool, len(preview.Entries))
	for _, e := range preview.Entries {
		sel[e.Provider.ID] = true
	}
	s.SetImportModal(&ProviderImportModalState{Preview: preview, Selected: sel})
}

// RowMenuHandleFor 返回或惰性创建指定模型行的更多菜单锚点元素句柄。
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

// HasOverlay 非追踪报告模型设置页当前是否存在展开中的菜单或子弹窗。
func (s *SettingsModelsState) HasOverlay() bool {
	if s == nil {
		return false
	}
	return s.TransferMenuOpen || s.RowMenuModelID != "" || s.AddModal != nil ||
		s.ModelModal != nil || s.FetchModal != nil || s.ImportModal != nil ||
		s.DeleteProviderConf != nil || s.DeleteModelsConf != nil || s.ExportConfirm
}

// WatchHasOverlay 响应式单源订阅模型设置页子菜单与全部子弹窗的打开态。
func (s *SettingsModelsState) WatchHasOverlay() bool {
	if s == nil {
		return false
	}
	return s.WatchTransferMenuOpen() ||
		s.WatchRowMenuKey() != "" ||
		s.WatchAddModal() != nil ||
		s.WatchModelModal() != nil ||
		s.WatchFetchModal() != nil ||
		s.WatchImportModal() != nil ||
		s.WatchDeleteProviderConf() != nil ||
		s.WatchDeleteModelsConf() != nil ||
		s.WatchExportConfirm()
}

// CloseOverlays 在主线程关闭模型设置页的全部子菜单与模态子弹窗。
func (s *SettingsModelsState) CloseOverlays() {
	if s == nil {
		return
	}
	s.SetTransferMenuOpen(false)
	s.SetRowMenu("", "")
	s.SetAddModal(nil)
	s.SetModelModal(nil)
	s.SetFetchModal(nil)
	s.SetImportModal(nil)
	s.SetDeleteProviderConf(nil)
	s.SetDeleteModelsConf(nil)
	s.SetExportConfirm(false)
}

func (s *SettingsModelsState) bumpOverlay() {
	bumpRevSignal(&s.overlayRev)
}

func (s *SettingsModelsState) setOverlayBool(dst *bool, sig **ui.Signal[bool], next bool) {
	if s != nil && setLazySignal(dst, sig, next) {
		s.bumpOverlay()
	}
}

// WatchPageRev 响应式订阅模型设置页主界面（供应商列表、编辑器、测速、拉取与选择态）的修订号。
func (s *SettingsModelsState) WatchPageRev() uint64 {
	if s == nil {
		return 0
	}
	return ensureRevSignal(&s.pageRev).Get()
}

// BumpPageRev 在主线程递增模型设置页主界面修订号。
func (s *SettingsModelsState) BumpPageRev() {
	if s != nil {
		bumpRevSignal(&s.pageRev)
	}
}

// WatchCatalogRev 响应式订阅内置模型目录同步状态行的修订号。
func (s *SettingsModelsState) WatchCatalogRev() uint64 {
	if s == nil {
		return 0
	}
	return ensureRevSignal(&s.catalogRev).Get()
}

// BumpCatalogRev 在主线程递增模型目录同步状态修订号。
func (s *SettingsModelsState) BumpCatalogRev() {
	if s != nil {
		bumpRevSignal(&s.catalogRev)
	}
}

// WatchSelectedID 响应式订阅当前选中的供应商 ID。
func (s *SettingsModelsState) WatchSelectedID() string {
	if s == nil {
		return ""
	}
	return watchLazySignal(&s.selectedSig, s.SelectedID)
}

// SetSelectedID 在主线程更新当前选中的供应商 ID 并同步原生信号。
func (s *SettingsModelsState) SetSelectedID(id string) {
	if s != nil {
		setLazySignal(&s.SelectedID, &s.selectedSig, id)
	}
}

// WatchOverlayRev 响应式订阅模型设置页全部子菜单与子弹窗的聚合变更修订号。
func (s *SettingsModelsState) WatchOverlayRev() uint64 {
	if s == nil {
		return 0
	}
	return ensureRevSignal(&s.overlayRev).Get()
}

// WatchTransferMenuOpen 响应式订阅顶栏导入导出菜单展开态。
func (s *SettingsModelsState) WatchTransferMenuOpen() bool {
	if s == nil {
		return false
	}
	return watchLazySignal(&s.transferMenuOpenSig, s.TransferMenuOpen)
}

// SetTransferMenuOpen 在主线程切换顶栏导入导出菜单展开态并同步子浮层信号。
func (s *SettingsModelsState) SetTransferMenuOpen(open bool) {
	s.setOverlayBool(&s.TransferMenuOpen, &s.transferMenuOpenSig, open)
}

func (s *SettingsModelsState) rowMenuKey() string {
	if s == nil || s.RowMenuProviderID == "" || s.RowMenuModelID == "" {
		return ""
	}
	return s.RowMenuProviderID + "/" + s.RowMenuModelID
}

// WatchRowMenuKey 响应式订阅模型行更多菜单当前打开的 "<providerID>/<modelID>" 键（空串表示关闭）。
func (s *SettingsModelsState) WatchRowMenuKey() string {
	if s == nil {
		return ""
	}
	return watchLazySignal(&s.rowMenuKeySig, s.rowMenuKey())
}

// SetRowMenu 在主线程打开或关闭单模型行更多菜单，仅通知行菜单与子浮层信号，绝不惊动页面列表与编辑器。
func (s *SettingsModelsState) SetRowMenu(providerID, modelID string) {
	if s == nil {
		return
	}
	prev := s.rowMenuKey()
	s.RowMenuProviderID = providerID
	s.RowMenuModelID = modelID
	next := s.rowMenuKey()
	if s.rowMenuKeySig != nil && s.rowMenuKeySig.Peek() != next {
		s.rowMenuKeySig.Set(next)
	}
	if prev != next {
		s.bumpOverlay()
	}
}

// WatchAddModal 响应式订阅添加供应商弹窗状态指针。
func (s *SettingsModelsState) WatchAddModal() *ProviderAddModalState {
	if s == nil {
		return nil
	}
	return watchLazySignal(&s.addModalSig, s.AddModal)
}

// SetAddModal 在主线程设置或关闭添加供应商弹窗并同步原生信号。
func (s *SettingsModelsState) SetAddModal(d *ProviderAddModalState) {
	if s != nil && setLazySignal(&s.AddModal, &s.addModalSig, d) {
		s.bumpOverlay()
	}
}

// WatchModelModal 响应式订阅新建/编辑模型弹窗状态指针。
func (s *SettingsModelsState) WatchModelModal() *ModelEditorModalState {
	if s == nil {
		return nil
	}
	return watchLazySignal(&s.modelModalSig, s.ModelModal)
}

// SetModelModal 在主线程设置或关闭新建/编辑模型弹窗并同步原生信号。
func (s *SettingsModelsState) SetModelModal(d *ModelEditorModalState) {
	if s != nil && setLazySignal(&s.ModelModal, &s.modelModalSig, d) {
		s.bumpOverlay()
	}
}

// WatchFetchModal 响应式订阅拉取远端模型弹窗状态指针。
func (s *SettingsModelsState) WatchFetchModal() *FetchModelsModalState {
	if s == nil {
		return nil
	}
	return watchLazySignal(&s.fetchModalSig, s.FetchModal)
}

// SetFetchModal 在主线程设置或关闭拉取远端模型弹窗并同步原生信号。
func (s *SettingsModelsState) SetFetchModal(d *FetchModelsModalState) {
	if s != nil && setLazySignal(&s.FetchModal, &s.fetchModalSig, d) {
		s.bumpOverlay()
	}
}

// WatchImportModal 响应式订阅供应商导入预览弹窗状态指针。
func (s *SettingsModelsState) WatchImportModal() *ProviderImportModalState {
	if s == nil {
		return nil
	}
	return watchLazySignal(&s.importModalSig, s.ImportModal)
}

// SetImportModal 在主线程设置或关闭供应商导入预览弹窗并同步原生信号。
func (s *SettingsModelsState) SetImportModal(d *ProviderImportModalState) {
	if s != nil && setLazySignal(&s.ImportModal, &s.importModalSig, d) {
		s.bumpOverlay()
	}
}

// WatchDeleteProviderConf 响应式订阅删除供应商确认弹窗状态指针。
func (s *SettingsModelsState) WatchDeleteProviderConf() *ProviderDeleteConfirmState {
	if s == nil {
		return nil
	}
	return watchLazySignal(&s.deleteProviderConfSig, s.DeleteProviderConf)
}

// SetDeleteProviderConf 在主线程设置或关闭删除供应商确认弹窗并同步原生信号。
func (s *SettingsModelsState) SetDeleteProviderConf(conf *ProviderDeleteConfirmState) {
	if s != nil && setLazySignal(&s.DeleteProviderConf, &s.deleteProviderConfSig, conf) {
		s.bumpOverlay()
	}
}

// WatchDeleteModelsConf 响应式订阅删除模型确认弹窗状态指针。
func (s *SettingsModelsState) WatchDeleteModelsConf() *ModelDeleteConfirmState {
	if s == nil {
		return nil
	}
	return watchLazySignal(&s.deleteModelsConfSig, s.DeleteModelsConf)
}

// SetDeleteModelsConf 在主线程设置或关闭删除模型确认弹窗并同步原生信号。
func (s *SettingsModelsState) SetDeleteModelsConf(conf *ModelDeleteConfirmState) {
	if s != nil && setLazySignal(&s.DeleteModelsConf, &s.deleteModelsConfSig, conf) {
		s.bumpOverlay()
	}
}

// WatchExportConfirm 响应式订阅导出供应商确认弹窗打开态。
func (s *SettingsModelsState) WatchExportConfirm() bool {
	if s == nil {
		return false
	}
	return watchLazySignal(&s.exportConfirmSig, s.ExportConfirm)
}

// SetExportConfirm 在主线程切换导出供应商确认弹窗打开态并同步原生信号。
func (s *SettingsModelsState) SetExportConfirm(open bool) {
	s.setOverlayBool(&s.ExportConfirm, &s.exportConfirmSig, open)
}
