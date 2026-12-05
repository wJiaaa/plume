// entry.go 定义 providers 原子业务包的控制器视图壳与对外公开入口。
package providers

import (
	"context"
	"github.com/egoist/mygo/ui"
	"plume/internal/app/state"
	"plume/internal/core/agent"
	"plume/internal/core/llm"
	"plume/internal/core/providers"
	"plume/internal/infra/locales"
	"plume/internal/ui/tokens/theme"
)

type view struct {
	*state.App
}

func AddProvider(a *state.App, name, baseURL string, api llm.APIFormat, apiKey string, autoFetch bool) error {
	return (&view{App: a}).addProvider(name, baseURL, api, apiKey, autoFetch)
}

func AllDisplayProviders(a *state.App) []llm.ProviderConfig {
	return (&view{App: a}).allDisplayProviders()
}

func ApplyFetchedModels(a *state.App, providerID string, addIDs, removeIDs []string) {
	(&view{App: a}).applyFetchedModels(providerID, addIDs, removeIDs)
}

func BootstrapProvidersAndGateway(a *state.App) error {
	return (&view{App: a}).bootstrapProvidersAndGateway()
}

func BuildImageModelPreference(a *state.App, c *ui.Context, p theme.Palette) {
	(&view{App: a}).buildImageModelPreference(c, p)
}

func BuildLegacyPlumeImportDialog(a *state.App, c *ui.Context, p theme.Palette, m locales.Messages) {
	(&view{App: a}).buildLegacyPlumeImportDialog(c, p, m)
}

func BuildProviderTestButton(a *state.App, c *ui.Context, providerID string, testing, hasRes bool, res llm.ProviderTestResult, p theme.Palette, m locales.Messages, beforeTest func()) {
	(&view{App: a}).buildProviderTestButton(c, providerID, testing, hasRes, res, p, m, beforeTest)
}

func BuildProviderTestFeedback(a *state.App, c *ui.Context, providerID string, testing, hasRes bool, res llm.ProviderTestResult, p theme.Palette, m locales.Messages) {
	(&view{App: a}).buildProviderTestFeedback(c, providerID, testing, hasRes, res, p, m)
}

func BuildFetchModelsButton(a *state.App, c *ui.Context, key string, fetching, disabled bool, p theme.Palette, m locales.Messages, onClick func()) {
	(&view{App: a}).buildFetchModelsButton(c, key, fetching, disabled, p, m, onClick)
}

func BuildModelTestButton(a *state.App, c *ui.Context, key, providerID, modelID string, isImage, testing bool, p theme.Palette, m locales.Messages) {
	(&view{App: a}).buildModelTestButton(c, key, providerID, modelID, isImage, testing, p, m)
}

func BuildReadOnlyProviderConnectionCard(a *state.App, c *ui.Context, prov llm.ProviderConfig, testing, hasTestRes bool, testRes llm.ProviderTestResult, p theme.Palette, m locales.Messages) {
	(&view{App: a}).buildReadOnlyProviderConnectionCard(c, prov, testing, hasTestRes, testRes, p, m)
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

func ClearProviderAPIKey(a *state.App, providerID string) {
	(&view{App: a}).clearProviderAPIKey(providerID)
}

func ConfirmLegacyPlumeImport(a *state.App) {
	(&view{App: a}).confirmLegacyPlumeImport()
}

func ConfirmProviderImport(a *state.App, chosen []llm.ProviderConfig) {
	(&view{App: a}).confirmProviderImport(chosen)
}

func CreateTurnModel(a *state.App, model state.ComposerModel) agent.Model {
	return (&view{App: a}).createTurnModel(model)
}

func DeleteProvider(a *state.App, id string) {
	(&view{App: a}).deleteProvider(id)
}

func DeleteProviderModels(a *state.App, providerID string, modelIDs []string) {
	(&view{App: a}).deleteProviderModels(providerID, modelIDs)
}

func DisconnectMagpie(a *state.App) {
	(&view{App: a}).disconnectMagpie()
}

func EffectiveImageModelID(a *state.App) string {
	return (&view{App: a}).effectiveImageModelID()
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

func LoadProviders(a *state.App) error {
	return (&view{App: a}).loadProviders()
}

func OpenLegacyPlumeImportPreview(a *state.App) {
	(&view{App: a}).openLegacyPlumeImportPreview()
}

func OpenProviderImportPicker(a *state.App) {
	(&view{App: a}).openProviderImportPicker()
}

func RebuildModels(a *state.App) {
	(&view{App: a}).rebuildModels()
}

func RefreshChatGPTProviders(a *state.App) {
	(&view{App: a}).refreshChatGPTProviders()
}

func RestorePreMagpieModel(a *state.App) {
	(&view{App: a}).restorePreMagpieModel()
}

func RunProviderFetchModels(a *state.App, providerID string) {
	(&view{App: a}).runProviderFetchModels(providerID)
}

func RunProviderTest(a *state.App, providerID, targetModelID string) {
	(&view{App: a}).runProviderTest(providerID, targetModelID)
}

func SaveProviderModel(a *state.App, providerID string, next llm.ProviderModel, origModelID string) string {
	return (&view{App: a}).saveProviderModel(providerID, next, origModelID)
}

func SelectSettingsProvider(a *state.App, id string) {
	(&view{App: a}).selectSettingsProvider(id)
}

func SetDefaultModelID(a *state.App, fullID string) {
	(&view{App: a}).setDefaultModelID(fullID)
}

func SetImageModelID(a *state.App, id string) {
	(&view{App: a}).setImageModelID(id)
}

func StartChatGPTOAuth(a *state.App) {
	(&view{App: a}).startChatGPTOAuth()
}

func StartModelCatalogSync(a *state.App, ctx context.Context) {
	(&view{App: a}).startModelCatalogSync(ctx)
}

func ToggleMagpieEnabled(a *state.App, enabled bool) {
	(&view{App: a}).toggleMagpieEnabled(enabled)
}

func UpdateModelCatalogNow(a *state.App) {
	(&view{App: a}).updateModelCatalogNow()
}

func UpdateProvider(a *state.App, id string, mutate func(*llm.ProviderConfig)) {
	(&view{App: a}).updateProvider(id, mutate)
}
