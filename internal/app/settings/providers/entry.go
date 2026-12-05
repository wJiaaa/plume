// entry.go 定义 providers 原子业务包的控制器视图壳、最小 Host 契约与对外公开入口。
package providers

import (
	"context"

	"github.com/egoist/mygo/ui"
	"plume/internal/app/state"
	"plume/internal/core/agent"
	"plume/internal/core/llm"
	"plume/internal/core/providers"
	"plume/internal/core/providers/magpie"
	"plume/internal/infra/locales"
	"plume/internal/ui/tokens/theme"
)

// Host 定义供应商管理包所需的最小跨大域回调契约。
type Host struct {
	EffectiveProjectImageModel        func(cwd string) string
	NotifyPopoutWindows               func()
	SetGateway                        func(gateway magpie.Gateway)
	SyncSessionModelAndEffortOnSwitch func()
}

func (h *Host) orEmpty() *Host {
	if h == nil {
		return &Host{}
	}
	return h
}

type view struct {
	*state.App
	host *Host
}

func (a *view) notifyPopoutWindows() {
	if a.host != nil && a.host.NotifyPopoutWindows != nil {
		a.host.NotifyPopoutWindows()
	}
}

func (a *view) syncSessionModelAndEffort() {
	if a.host != nil && a.host.SyncSessionModelAndEffortOnSwitch != nil {
		a.host.SyncSessionModelAndEffortOnSwitch()
	}
}

func AddProvider(a *state.App, h *Host, name, baseURL string, api llm.APIFormat, apiKey string, autoFetch bool) error {
	return (&view{App: a, host: h.orEmpty()}).addProvider(name, baseURL, api, apiKey, autoFetch)
}

func AllDisplayProviders(a *state.App) []llm.ProviderConfig {
	return (&view{App: a}).allDisplayProviders()
}

func ApplyFetchedModels(a *state.App, h *Host, providerID string, addIDs, removeIDs []string) {
	(&view{App: a, host: h.orEmpty()}).applyFetchedModels(providerID, addIDs, removeIDs)
}

func BootstrapProvidersAndGateway(a *state.App, h *Host) error {
	return (&view{App: a, host: h.orEmpty()}).bootstrapProvidersAndGateway()
}

func BuildImageModelPreference(a *state.App, h *Host, c *ui.Context, p theme.Palette) {
	(&view{App: a, host: h.orEmpty()}).buildImageModelPreference(c, p)
}

func BuildLegacyPlumeImportDialog(a *state.App, h *Host, c *ui.Context, p theme.Palette, m locales.Messages) {
	(&view{App: a, host: h.orEmpty()}).buildLegacyPlumeImportDialog(c, p, m)
}

// BuildProviderTestButton 渲染供应商连通性测试按钮，并透传 Host 以便 ChatGPT 失效重建后通知独立窗刷新。
func BuildProviderTestButton(a *state.App, h *Host, c *ui.Context, providerID string, testing, hasRes bool, res llm.ProviderTestResult, p theme.Palette, m locales.Messages, beforeTest func()) {
	(&view{App: a, host: h.orEmpty()}).buildProviderTestButton(c, providerID, testing, hasRes, res, p, m, beforeTest)
}

func BuildProviderTestFeedback(a *state.App, c *ui.Context, providerID string, testing, hasRes bool, res llm.ProviderTestResult, p theme.Palette, m locales.Messages) {
	(&view{App: a}).buildProviderTestFeedback(c, providerID, testing, hasRes, res, p, m)
}

func BuildFetchModelsButton(a *state.App, c *ui.Context, key string, fetching, disabled bool, p theme.Palette, m locales.Messages, onClick func()) {
	(&view{App: a}).buildFetchModelsButton(c, key, fetching, disabled, p, m, onClick)
}

// BuildModelTestButton 渲染单模型测速按钮，并透传 Host 以便令牌失效重建模型后通知独立窗刷新。
func BuildModelTestButton(a *state.App, h *Host, c *ui.Context, key, providerID, modelID string, isImage, testing bool, p theme.Palette, m locales.Messages) {
	(&view{App: a, host: h.orEmpty()}).buildModelTestButton(c, key, providerID, modelID, isImage, testing, p, m)
}

func BuildReadOnlyProviderConnectionCard(a *state.App, h *Host, c *ui.Context, prov llm.ProviderConfig, testing, hasTestRes bool, testRes llm.ProviderTestResult, p theme.Palette, m locales.Messages) {
	(&view{App: a, host: h.orEmpty()}).buildReadOnlyProviderConnectionCard(c, prov, testing, hasTestRes, testRes, p, m)
}

func CancelProviderTest(a *state.App, providerID, targetModelID string) {
	(&view{App: a}).cancelProviderTest(providerID, targetModelID)
}

func ClearProviderTestResult(a *state.App, providerID string) {
	(&view{App: a}).clearProviderTestResult(providerID)
}

func ChatGPTBusy(a *state.App) bool {
	return (&view{App: a}).chatGPTBusy()
}

func ChatgptDisplayProviders(a *state.App) []llm.ProviderConfig {
	return (&view{App: a}).chatgptDisplayProviders()
}

func ClearProviderAPIKey(a *state.App, h *Host, providerID string) {
	(&view{App: a, host: h.orEmpty()}).clearProviderAPIKey(providerID)
}

func ConfirmLegacyPlumeImport(a *state.App, h *Host) {
	(&view{App: a, host: h.orEmpty()}).confirmLegacyPlumeImport()
}

func ConfirmProviderImport(a *state.App, h *Host, chosen []llm.ProviderConfig) {
	(&view{App: a, host: h.orEmpty()}).confirmProviderImport(chosen)
}

func CreateTurnModel(a *state.App, model state.ComposerModel) agent.Model {
	return (&view{App: a}).createTurnModel(model)
}

func DeleteProvider(a *state.App, h *Host, id string) {
	(&view{App: a, host: h.orEmpty()}).deleteProvider(id)
}

func DeleteProviderModels(a *state.App, h *Host, providerID string, modelIDs []string) {
	(&view{App: a, host: h.orEmpty()}).deleteProviderModels(providerID, modelIDs)
}

func DisconnectMagpie(a *state.App, h *Host) {
	(&view{App: a, host: h.orEmpty()}).disconnectMagpie()
}

func EffectiveImageModelID(a *state.App, h *Host) string {
	return (&view{App: a, host: h.orEmpty()}).effectiveImageModelID()
}

func EnsureChatGPTSource(a *state.App) *providers.ChatGPTSource {
	return (&view{App: a}).ensureChatGPTSource()
}

func EnsureProviderStore(a *state.App) *providers.Store {
	return (&view{App: a}).ensureProviderStore()
}

func ExportProvidersFile(a *state.App) {
	(&view{App: a}).exportProvidersFile()
}

func FindDisplayProvider(a *state.App, id string) *llm.ProviderConfig {
	return (&view{App: a}).findDisplayProvider(id)
}

func HandleTurnProviderFailure(a *state.App, providerID string, err error) {
	(&view{App: a}).handleTurnProviderFailure(providerID, err)
}

func ImageModels(a *state.App) []state.ComposerModel {
	return (&view{App: a}).imageModels()
}

func LoadProviders(a *state.App, h *Host) error {
	return (&view{App: a, host: h.orEmpty()}).loadProviders()
}

func OpenLegacyPlumeImportPreview(a *state.App) {
	(&view{App: a}).openLegacyPlumeImportPreview()
}

func OpenProviderImportPicker(a *state.App) {
	(&view{App: a}).openProviderImportPicker()
}

func RebuildModels(a *state.App, h *Host) {
	(&view{App: a, host: h.orEmpty()}).rebuildModels()
}

func RefreshChatGPTProviders(a *state.App, h *Host) {
	(&view{App: a, host: h.orEmpty()}).refreshChatGPTProviders()
}

func RestorePreMagpieModel(a *state.App, h *Host) {
	(&view{App: a, host: h.orEmpty()}).restorePreMagpieModel()
}

func RunProviderFetchModels(a *state.App, providerID string) {
	(&view{App: a}).runProviderFetchModels(providerID)
}

func RunProviderTest(a *state.App, providerID, targetModelID string) {
	(&view{App: a}).runProviderTest(providerID, targetModelID)
}

func SaveProviderModel(a *state.App, h *Host, providerID string, next llm.ProviderModel, origModelID string) string {
	return (&view{App: a, host: h.orEmpty()}).saveProviderModel(providerID, next, origModelID)
}

func SelectSettingsProvider(a *state.App, id string) {
	(&view{App: a}).selectSettingsProvider(id)
}

func SetDefaultModelID(a *state.App, h *Host, fullID string) {
	(&view{App: a, host: h.orEmpty()}).setDefaultModelID(fullID)
}

func SetImageModelID(a *state.App, id string) {
	(&view{App: a}).setImageModelID(id)
}

func StartChatGPTOAuth(a *state.App, h *Host) {
	(&view{App: a, host: h.orEmpty()}).startChatGPTOAuth()
}

func StartModelCatalogSync(a *state.App, h *Host, ctx context.Context) {
	(&view{App: a, host: h.orEmpty()}).startModelCatalogSync(ctx)
}

func ToggleMagpieEnabled(a *state.App, h *Host, enabled bool) {
	(&view{App: a, host: h.orEmpty()}).toggleMagpieEnabled(enabled)
}

func UpdateModelCatalogNow(a *state.App, h *Host) {
	(&view{App: a, host: h.orEmpty()}).updateModelCatalogNow()
}

func UpdateProvider(a *state.App, h *Host, id string, mutate func(*llm.ProviderConfig)) {
	(&view{App: a, host: h.orEmpty()}).updateProvider(id, mutate)
}
