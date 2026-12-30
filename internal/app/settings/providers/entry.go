// entry.go 定义 providers 原子业务包的控制器视图壳、最小 Host 契约与对外公开入口。
package providers

import (
	"context"
	"fmt"
	"log"

	"plume/internal/app/state"
	"plume/internal/app/state/kit/pane"
	"plume/internal/core/agent"
	"plume/internal/core/llm"
	"plume/internal/core/providers"
)

// Host 定义供应商管理包所需的最小跨大域回调契约，并持有本域长生命周期私有状态指针。
type Host struct {
	EffectiveProjectImageModel func(cwd string) string
	ExternalEngines            *ExternalEngineSource `wire:"optional"`

	// models、providerStore 与 activeTests 仅在主线程读写，私有持有避免 shell 反射接线误检并支持重接线保留。
	models        *SettingsModelsState
	providerStore *providers.Store
	activeTests   *providerTestStore
}

// ModelsState 返回宿主独占的模型设置页状态指针（首次访问时惰性初始化）。
func (h *Host) ModelsState() *SettingsModelsState {
	if h == nil {
		return &SettingsModelsState{}
	}
	if h.models == nil {
		h.models = &SettingsModelsState{}
	}
	return h.models
}

// EnsureStore 返回绑定到指定数据目录的加密供应商存储（目录变更时自动重建并缓存在 Host 上）。
func (h *Host) EnsureStore(dataDir string) *providers.Store {
	if dataDir == "" {
		return nil
	}
	if h == nil {
		return providers.NewStore(dataDir)
	}
	if h.providerStore == nil || h.providerStore.DataDir() != dataDir {
		h.providerStore = providers.NewStore(dataDir)
	}
	return h.providerStore
}

// WatchHasOverlay 响应式订阅模型设置页子菜单与全部子弹窗打开态。
func (h *Host) WatchHasOverlay() bool {
	if h == nil {
		return false
	}
	return h.ModelsState().WatchHasOverlay()
}

// HasOverlay 非追踪报告模型设置页是否存在展开中的菜单或子弹窗。
func (h *Host) HasOverlay() bool {
	if h == nil || h.models == nil {
		return false
	}
	return h.models.HasOverlay()
}

// CloseOverlays 在主线程关闭模型设置页的全部子菜单与模态子弹窗。
func (h *Host) CloseOverlays() {
	if h != nil && h.models != nil {
		h.models.CloseOverlays()
	}
}

// PreserveRuntimeStateFrom 在壳层重接线重建 Host 结构体时保留模型设置状态、加密存储与进行中探测表。
func (h *Host) PreserveRuntimeStateFrom(prev *Host) {
	if h == nil || prev == nil {
		return
	}
	h.models = prev.models
	h.providerStore = prev.providerStore
	h.activeTests = prev.activeTests
}

func (h *Host) orEmpty() *Host {
	if h == nil {
		return &Host{}
	}
	return h
}

type view struct {
	app  *state.App
	host *Host
}

func newView(a *state.App, h *Host) *view {
	return &view{app: a, host: h.orEmpty()}
}

func (a *view) modelsState() *SettingsModelsState {
	return a.host.ModelsState()
}

func (a *view) notifyPopoutWindows() {
	a.app.NotifyPopoutWindows()
}

func AddProvider(a *state.App, h *Host, name, baseURL string, api llm.APIFormat, apiKey string, autoFetch bool) error {
	return newView(a, h).addProvider(name, baseURL, api, apiKey, autoFetch)
}

func AllDisplayProviders(a *state.App) []llm.ProviderConfig {
	return newView(a, nil).allDisplayProviders()
}

func ApplyFetchedModels(a *state.App, h *Host, providerID string, addIDs, removeIDs []string) {
	newView(a, h).applyFetchedModels(providerID, addIDs, removeIDs)
}

// BuildProviderTestButton 渲染供应商连通性测试按钮，并透传 Host 以便托管供应商状态重建后通知独立窗刷新。
func BuildProviderTestButton(a *state.App, h *Host, providerID string, testing, hasRes bool, res llm.ProviderTestResult, beforeTest func()) {
	newView(a, h).buildProviderTestButton(providerID, testing, hasRes, res, beforeTest)
}

func BuildProviderTestFeedback(a *state.App, providerID string, testing, hasRes bool, res llm.ProviderTestResult) {
	newView(a, nil).buildProviderTestFeedback(providerID, testing, hasRes, res)
}

func BuildFetchModelsButton(a *state.App, key string, fetching, disabled bool, onClick func()) {
	newView(a, nil).buildFetchModelsButton(key, fetching, disabled, onClick)
}

// BuildModelTestButton 渲染单模型测速按钮，并透传 Host 以便令牌失效重建模型后通知独立窗刷新。
func BuildModelTestButton(a *state.App, h *Host, key, providerID, modelID string, isImage, testing bool) {
	newView(a, h).buildModelTestButton(key, providerID, modelID, isImage, testing)
}

func BuildReadOnlyProviderConnectionCard(a *state.App, h *Host, prov llm.ProviderConfig, testing, hasTestRes bool, testRes llm.ProviderTestResult) {
	newView(a, h).buildReadOnlyProviderConnectionCard(prov, testing, hasTestRes, testRes)
}

// CancelProviderTest 在主线程取消指定供应商或单模型的进行中连接探测，并清理测试态标记。
func CancelProviderTest(a *state.App, h *Host, providerID, targetModelID string) {
	newView(a, h).cancelProviderTest(providerID, targetModelID)
}

// ClearProviderTestResult 在连接参数变更、清密钥或删除/断开供应商时取消进行中探测并清理过期结果。
func ClearProviderTestResult(a *state.App, h *Host, providerID string) {
	newView(a, h).clearProviderTestResult(providerID)
}

func ClearProviderAPIKey(a *state.App, h *Host, providerID string) {
	newView(a, h).clearProviderAPIKey(providerID)
}

func ConfirmProviderImport(a *state.App, h *Host, chosen []llm.ProviderConfig) {
	newView(a, h).confirmProviderImport(chosen)
}

func CreateTurnModel(a *state.App, model pane.ComposerModel) agent.Model {
	return newView(a, nil).createTurnModel(model)
}

func DeleteProvider(a *state.App, h *Host, id string) {
	newView(a, h).deleteProvider(id)
}

func DeleteProviderModels(a *state.App, h *Host, providerID string, modelIDs []string) {
	newView(a, h).deleteProviderModels(providerID, modelIDs)
}

func EffectiveImageModelID(a *state.App, h *Host) string {
	return newView(a, h).effectiveImageModelID()
}

// EnsureProviderStore 返回绑定到当前数据目录的加密供应商存储实例（缓存在 Host 中）。
func EnsureProviderStore(a *state.App, h *Host) *providers.Store {
	if a == nil {
		return nil
	}
	return h.EnsureStore(a.DataDir)
}

func ExportProvidersFile(a *state.App) {
	newView(a, nil).exportProvidersFile()
}

func FindDisplayProvider(a *state.App, id string) *llm.ProviderConfig {
	return newView(a, nil).findDisplayProvider(id)
}

// HandleTurnProviderFailure 在主线程处理轮次结束后的托管供应商终局故障。
// 调用方必须传入宿主独占的非空 *Host，以保留外部引擎模型目录并刷新真实 SettingsModelsState。
func HandleTurnProviderFailure(a *state.App, h *Host, providerID string, err error) {
	if a == nil || h == nil {
		log.Printf("plume: HandleTurnProviderFailure skipped due to nil app or host (provider=%q)", providerID)
		return
	}
	newView(a, h).handleTurnProviderFailure(providerID, err)
}

func ImageModels(a *state.App) []pane.ComposerModel {
	return newView(a, nil).imageModels()
}

func LoadProviders(a *state.App, h *Host) error {
	return newView(a, h).loadProviders()
}

// ManagedProviderBusy 报告指定外部插件托管供应商是否正在执行异步保存或移除操作。
func ManagedProviderBusy(a *state.App, h *Host, providerID string) bool {
	return newView(a, h).managedProviderBusy(providerID)
}

// OpenProviderImportPicker 打开系统文件选择器并异步预览待导入的供应商 JSON 文件。
func OpenProviderImportPicker(a *state.App, h *Host) {
	newView(a, h).openProviderImportPicker()
}

func RebuildModels(a *state.App, h *Host) {
	newView(a, h).rebuildModels()
}

// ResolveComposerModelPricing 根据当前展示供应商与内置目录解析输入框模型的计价信息；
// ChatGPT 订阅模型固定零费率，未命中直配时按裸模型 ID 与目录兜底。
func ResolveComposerModelPricing(a *state.App, h *Host, model pane.ComposerModel) *llm.ModelPricing {
	if a == nil {
		return nil
	}
	return newView(a, h).resolveComposerModelPricing(model)
}

// RunProviderFetchModels 异步拉取指定供应商端点提供的模型列表并展示同步弹窗。
func RunProviderFetchModels(a *state.App, h *Host, providerID string) {
	newView(a, h).runProviderFetchModels(providerID)
}

// RunProviderTest 启动指定供应商或单模型的连接探测，并将运行句柄与世代序号登记在共享 Host 中。
func RunProviderTest(a *state.App, h *Host, providerID, targetModelID string) {
	newView(a, h).runProviderTest(providerID, targetModelID)
}

func SaveProviderModel(a *state.App, h *Host, providerID string, next llm.ProviderModel, origModelID string) string {
	return newView(a, h).saveProviderModel(providerID, next, origModelID)
}

// SelectSettingsProvider 切换模型设置页当前选中的供应商并同步右侧编辑器表单草稿。
func SelectSettingsProvider(a *state.App, h *Host, id string) {
	newView(a, h).selectSettingsProvider(id)
}

func SetDefaultModelID(a *state.App, h *Host, fullID string) {
	newView(a, h).setDefaultModelID(fullID)
}

// SetDefaultModelChecked 校验 fullID 属于当前可用模型目录后切换全局默认模型，不可用时返回错误。
func SetDefaultModelChecked(a *state.App, h *Host, fullID string) error {
	if a == nil {
		return fmt.Errorf("app state unavailable")
	}
	return newView(a, h).setDefaultModelIDChecked(fullID)
}

// SetImageModelID 校验并持久化当前默认生图模型 ID。
func SetImageModelID(a *state.App, h *Host, id string) {
	newView(a, h).setImageModelID(id)
}

func StartModelCatalogSync(a *state.App, h *Host, ctx context.Context) {
	newView(a, h).startModelCatalogSync(ctx)
}

func UpdateModelCatalogNow(a *state.App, h *Host) {
	newView(a, h).updateModelCatalogNow()
}

func UpdateProvider(a *state.App, h *Host, id string, mutate func(*llm.ProviderConfig)) {
	newView(a, h).updateProvider(id, mutate)
}
