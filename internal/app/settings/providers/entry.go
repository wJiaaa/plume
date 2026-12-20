// entry.go 定义 providers 原子业务包的控制器视图壳、最小 Host 契约与对外公开入口。
package providers

import (
	"context"
	"fmt"

	"plume/internal/app/state"
	"plume/internal/core/agent"
	"plume/internal/core/llm"
	"plume/internal/core/providers"
	"plume/internal/infra/locales"
)

// Host 定义供应商管理包所需的最小跨大域回调契约，并持有本域运行态连接探测句柄。
type Host struct {
	EffectiveProjectImageModel        func(cwd string) string
	NotifyPopoutWindows               func()
	SyncSessionModelAndEffortOnSwitch func()
	ExternalEngines                   *ExternalEngineSource

	// activeTests 仅在主线程读写，持有运行态连接探测的取消句柄与防竞态世代序号。
	activeTests *providerTestStore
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

func (a *view) notifyPopoutWindows() {
	if a.host != nil && a.host.NotifyPopoutWindows != nil {
		a.host.NotifyPopoutWindows()
	}
}

func (a *view) syncSessionModelAndEffort() {
	if a.host != nil && a.host.SyncSessionModelAndEffortOnSwitch != nil {
		a.host.SyncSessionModelAndEffortOnSwitch()
		return
	}
	a.app.SyncSessionModelAndEffortOnSwitch()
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
func BuildProviderTestButton(a *state.App, h *Host, providerID string, testing, hasRes bool, res llm.ProviderTestResult, m locales.Messages, beforeTest func()) {
	newView(a, h).buildProviderTestButton(providerID, testing, hasRes, res, m, beforeTest)
}

func BuildProviderTestFeedback(a *state.App, providerID string, testing, hasRes bool, res llm.ProviderTestResult, m locales.Messages) {
	newView(a, nil).buildProviderTestFeedback(providerID, testing, hasRes, res, m)
}

func BuildFetchModelsButton(a *state.App, key string, fetching, disabled bool, m locales.Messages, onClick func()) {
	newView(a, nil).buildFetchModelsButton(key, fetching, disabled, m, onClick)
}

// BuildModelTestButton 渲染单模型测速按钮，并透传 Host 以便令牌失效重建模型后通知独立窗刷新。
func BuildModelTestButton(a *state.App, h *Host, key, providerID, modelID string, isImage, testing bool, m locales.Messages) {
	newView(a, h).buildModelTestButton(key, providerID, modelID, isImage, testing, m)
}

func BuildReadOnlyProviderConnectionCard(a *state.App, h *Host, prov llm.ProviderConfig, testing, hasTestRes bool, testRes llm.ProviderTestResult, m locales.Messages) {
	newView(a, h).buildReadOnlyProviderConnectionCard(prov, testing, hasTestRes, testRes, m)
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

func CreateTurnModel(a *state.App, model state.ComposerModel) agent.Model {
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

func EnsureProviderStore(a *state.App) *providers.Store {
	return newView(a, nil).ensureProviderStore()
}

func ExportProvidersFile(a *state.App) {
	newView(a, nil).exportProvidersFile()
}

func FindDisplayProvider(a *state.App, id string) *llm.ProviderConfig {
	return newView(a, nil).findDisplayProvider(id)
}

func HandleTurnProviderFailure(a *state.App, providerID string, err error) {
	newView(a, nil).handleTurnProviderFailure(providerID, err)
}

func ImageModels(a *state.App) []state.ComposerModel {
	return newView(a, nil).imageModels()
}

func LoadProviders(a *state.App, h *Host) error {
	return newView(a, h).loadProviders()
}

// ManagedProviderBusy 报告指定外部插件托管供应商是否正在执行异步保存或移除操作。
func ManagedProviderBusy(a *state.App, providerID string) bool {
	return newView(a, nil).managedProviderBusy(providerID)
}

func OpenProviderImportPicker(a *state.App) {
	newView(a, nil).openProviderImportPicker()
}

func RebuildModels(a *state.App, h *Host) {
	newView(a, h).rebuildModels()
}

// ResolveComposerModelPricing 根据当前展示供应商与内置目录解析输入框模型的计价信息；
// ChatGPT 订阅模型固定零费率，未命中直配时按裸模型 ID 与目录兜底。
func ResolveComposerModelPricing(a *state.App, h *Host, model state.ComposerModel) *llm.ModelPricing {
	if a == nil {
		return nil
	}
	return newView(a, h).resolveComposerModelPricing(model)
}

func RunProviderFetchModels(a *state.App, providerID string) {
	newView(a, nil).runProviderFetchModels(providerID)
}

// RunProviderTest 启动指定供应商或单模型的连接探测，并将运行句柄与世代序号登记在共享 Host 中。
func RunProviderTest(a *state.App, h *Host, providerID, targetModelID string) {
	newView(a, h).runProviderTest(providerID, targetModelID)
}

func SaveProviderModel(a *state.App, h *Host, providerID string, next llm.ProviderModel, origModelID string) string {
	return newView(a, h).saveProviderModel(providerID, next, origModelID)
}

func SelectSettingsProvider(a *state.App, id string) {
	newView(a, nil).selectSettingsProvider(id)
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

func SetImageModelID(a *state.App, id string) {
	newView(a, nil).setImageModelID(id)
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
