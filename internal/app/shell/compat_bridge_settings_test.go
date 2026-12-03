// compat_bridge_settings_test.go 供 shell 整合回归测试直接访问 settings 垂直原子域入口（仅测试编译，不进入生产包）。
package shell

import (
	"context"
	"github.com/egoist/mygo/ui"
	subsettingsappearance "plume/internal/app/settings/appearance"
	subsettingscatalog "plume/internal/app/settings/catalog"
	subsettingscommands "plume/internal/app/settings/commands"
	subsettingsdialog "plume/internal/app/settings/dialog"
	subsettingsmodels "plume/internal/app/settings/models"
	subsettingsproviders "plume/internal/app/settings/providers"
	subsettingsstorage "plume/internal/app/settings/storage"
	"plume/internal/app/state"
	"plume/internal/core/agent"
	"plume/internal/core/commands"
	"plume/internal/core/llm"
	"plume/internal/core/providers"
	"plume/internal/infra/locales"
	"plume/internal/ui/tokens/theme"
)

func (a *app) buildAppearancePage(c *ui.Context, p theme.Palette, m locales.Messages) {
	a.ensureBus()
	subsettingsappearance.BuildAppearancePage(&a.App, c, p, m)
}
func (a *app) buildFetchModelsDialog(c *ui.Context, p theme.Palette, m locales.Messages) {
	a.ensureBus()
	subsettingscatalog.BuildFetchModelsDialog(&a.App, c, p, m)
}
func (a *app) buildModelCatalogFill(c *ui.Context, d *state.ModelEditorModalState, trimmedID string, p theme.Palette, m locales.Messages) {
	a.ensureBus()
	subsettingscatalog.BuildModelCatalogFill(&a.App, c, d, trimmedID, p, m)
}
func (a *app) buildProviderImportDialog(c *ui.Context, p theme.Palette, m locales.Messages) {
	a.ensureBus()
	subsettingscatalog.BuildProviderImportDialog(&a.App, c, p, m)
}
func (a *app) buildProviderModelRow(c *ui.Context, prov llm.ProviderConfig, mod llm.ProviderModel, topDivider, managed bool, p theme.Palette, m locales.Messages) {
	a.ensureBus()
	subsettingscatalog.BuildProviderModelRow(&a.App, c, prov, mod, topDivider, managed, p, m)
}
func (a *app) buildProviderModelsSection(c *ui.Context, prov llm.ProviderConfig, p theme.Palette, m locales.Messages) {
	a.ensureBus()
	subsettingscatalog.BuildProviderModelsSection(&a.App, c, prov, p, m)
}

var buildFetchSyncRows = subsettingscatalog.BuildFetchSyncRows
var fetchChangeOf = subsettingscatalog.FetchChangeOf
var fetchRowMatches = subsettingscatalog.FetchRowMatches
var isNewFetchModelName = subsettingscatalog.IsNewFetchModelName

func (a *app) buildSettingsOverlay(c *ui.Context, p theme.Palette) {
	a.ensureBus()
	subsettingsdialog.BuildSettingsOverlay(&a.App, c, p)
}
func (a *app) hasSettingsChildOverlay() bool {
	a.ensureBus()
	return subsettingsdialog.HasSettingsChildOverlay(&a.App)
}
func (a *app) openCommandsSettings() {
	a.ensureBus()
	subsettingsdialog.OpenCommandsSettings(&a.App)
}
func (a *app) switchSettingsSection(id state.SettingsSectionID) {
	a.ensureBus()
	subsettingsdialog.SwitchSettingsSection(&a.App, id)
}
func (a *app) commandsState() *subsettingscommands.State {
	a.ensureBus()
	return subsettingsdialog.CommandsState(&a.App)
}
func (a *app) refreshSettingsCommands(force bool) {
	a.ensureBus()
	subsettingsdialog.RefreshSettingsCommands(&a.App, force)
}
func (a *app) commandsSettingsProjects() []subsettingscommands.ProjectChoice {
	a.ensureBus()
	return subsettingsdialog.CommandsSettingsProjects(&a.App)
}
func (a *app) commandsSettingsActiveCWD() string {
	a.ensureBus()
	return subsettingsdialog.CommandsSettingsActiveCWD(&a.App)
}
func (a *app) removeCommandFromSettings(cmd commands.DiskCommand, cwd string, m locales.Messages) {
	a.ensureBus()
	subsettingsdialog.RemoveCommandFromSettings(&a.App, cmd, cwd, m)
}

var accentPresets = subsettingsdialog.AccentPresets
var settingsNavGroups = subsettingsdialog.SettingsNavGroups

func (a *app) buildModelsPage(c *ui.Context, p theme.Palette, m locales.Messages) {
	a.ensureBus()
	subsettingsmodels.BuildModelsPage(&a.App, c, p, m)
}
func (a *app) buildSettingsModelsOverlays(c *ui.Context, p theme.Palette) {
	a.ensureBus()
	subsettingsmodels.BuildSettingsModelsOverlays(&a.App, c, p)
}
func (a *app) addProvider(name, baseURL string, api llm.APIFormat, apiKey string, autoFetch bool) error {
	a.ensureBus()
	return subsettingsproviders.AddProvider(&a.App, name, baseURL, api, apiKey, autoFetch)
}
func (a *app) allDisplayProviders() []llm.ProviderConfig {
	a.ensureBus()
	return subsettingsproviders.AllDisplayProviders(&a.App)
}
func (a *app) applyFetchedModels(providerID string, addIDs, removeIDs []string) {
	a.ensureBus()
	subsettingsproviders.ApplyFetchedModels(&a.App, providerID, addIDs, removeIDs)
}
func (a *app) bootstrapProvidersAndGateway() error {
	a.ensureBus()
	return subsettingsproviders.BootstrapProvidersAndGateway(&a.App)
}
func (a *app) buildImageModelPreference(c *ui.Context, p theme.Palette) {
	a.ensureBus()
	subsettingsproviders.BuildImageModelPreference(&a.App, c, p)
}
func (a *app) buildLegacyPlumeImportDialog(c *ui.Context, p theme.Palette, m locales.Messages) {
	a.ensureBus()
	subsettingsproviders.BuildLegacyPlumeImportDialog(&a.App, c, p, m)
}
func (a *app) buildProviderTestButton(c *ui.Context, providerID string, testing, hasRes bool, res llm.ProviderTestResult, p theme.Palette, m locales.Messages, beforeTest func()) {
	a.ensureBus()
	subsettingsproviders.BuildProviderTestButton(&a.App, c, providerID, testing, hasRes, res, p, m, beforeTest)
}
func (a *app) buildReadOnlyProviderConnectionCard(c *ui.Context, prov llm.ProviderConfig, testing, hasTestRes bool, testRes llm.ProviderTestResult, p theme.Palette, m locales.Messages) {
	a.ensureBus()
	subsettingsproviders.BuildReadOnlyProviderConnectionCard(&a.App, c, prov, testing, hasTestRes, testRes, p, m)
}
func (a *app) chatGPTBusy() bool { a.ensureBus(); return subsettingsproviders.ChatGPTBusy(&a.App) }
func (a *app) chatgptDisplayProviders() []llm.ProviderConfig {
	a.ensureBus()
	return subsettingsproviders.ChatgptDisplayProviders(&a.App)
}
func (a *app) clearProviderAPIKey(providerID string) {
	a.ensureBus()
	subsettingsproviders.ClearProviderAPIKey(&a.App, providerID)
}
func (a *app) confirmLegacyPlumeImport() {
	a.ensureBus()
	subsettingsproviders.ConfirmLegacyPlumeImport(&a.App)
}
func (a *app) confirmProviderImport(chosen []llm.ProviderConfig) {
	a.ensureBus()
	subsettingsproviders.ConfirmProviderImport(&a.App, chosen)
}
func (a *app) createTurnModel(model state.ComposerModel) agent.Model {
	a.ensureBus()
	return subsettingsproviders.CreateTurnModel(&a.App, model)
}
func (a *app) deleteProvider(id string) {
	a.ensureBus()
	subsettingsproviders.DeleteProvider(&a.App, id)
}
func (a *app) deleteProviderModels(providerID string, modelIDs []string) {
	a.ensureBus()
	subsettingsproviders.DeleteProviderModels(&a.App, providerID, modelIDs)
}
func (a *app) disconnectMagpie() { a.ensureBus(); subsettingsproviders.DisconnectMagpie(&a.App) }
func (a *app) effectiveImageModelID() string {
	a.ensureBus()
	return subsettingsproviders.EffectiveImageModelID(&a.App)
}
func (a *app) ensureChatGPTSource() *providers.ChatGPTSource {
	a.ensureBus()
	return subsettingsproviders.EnsureChatGPTSource(&a.App)
}
func (a *app) ensureProviderStore() *providers.Store {
	a.ensureBus()
	return subsettingsproviders.EnsureProviderStore(&a.App)
}
func (a *app) exportProvidersFile() { a.ensureBus(); subsettingsproviders.ExportProvidersFile(&a.App) }
func (a *app) findDisplayProvider(id string) *llm.ProviderConfig {
	a.ensureBus()
	return subsettingsproviders.FindDisplayProvider(&a.App, id)
}
func (a *app) handleTurnProviderFailure(providerID string, err error) {
	a.ensureBus()
	subsettingsproviders.HandleTurnProviderFailure(&a.App, providerID, err)
}
func (a *app) imageModels() []state.ComposerModel {
	a.ensureBus()
	return subsettingsproviders.ImageModels(&a.App)
}
func (a *app) loadProviders() error { a.ensureBus(); return subsettingsproviders.LoadProviders(&a.App) }
func (a *app) openLegacyPlumeImportPreview() {
	a.ensureBus()
	subsettingsproviders.OpenLegacyPlumeImportPreview(&a.App)
}
func (a *app) openProviderImportPicker() {
	a.ensureBus()
	subsettingsproviders.OpenProviderImportPicker(&a.App)
}
func (a *app) rebuildModels() { a.ensureBus(); subsettingsproviders.RebuildModels(&a.App) }
func (a *app) refreshChatGPTProviders() {
	a.ensureBus()
	subsettingsproviders.RefreshChatGPTProviders(&a.App)
}
func (a *app) restorePreMagpieModel() {
	a.ensureBus()
	subsettingsproviders.RestorePreMagpieModel(&a.App)
}
func (a *app) runProviderFetchModels(providerID string) {
	a.ensureBus()
	subsettingsproviders.RunProviderFetchModels(&a.App, providerID)
}
func (a *app) runProviderTest(providerID, targetModelID string) {
	a.ensureBus()
	subsettingsproviders.RunProviderTest(&a.App, providerID, targetModelID)
}
func (a *app) saveProviderModel(providerID string, next llm.ProviderModel, origModelID string) string {
	a.ensureBus()
	return subsettingsproviders.SaveProviderModel(&a.App, providerID, next, origModelID)
}
func (a *app) selectSettingsProvider(id string) {
	a.ensureBus()
	subsettingsproviders.SelectSettingsProvider(&a.App, id)
}
func (a *app) setDefaultModelID(fullID string) {
	a.ensureBus()
	subsettingsproviders.SetDefaultModelID(&a.App, fullID)
}
func (a *app) setImageModelID(id string) {
	a.ensureBus()
	subsettingsproviders.SetImageModelID(&a.App, id)
}
func (a *app) startChatGPTOAuth() { a.ensureBus(); subsettingsproviders.StartChatGPTOAuth(&a.App) }
func (a *app) startModelCatalogSync(ctx context.Context) {
	a.ensureBus()
	subsettingsproviders.StartModelCatalogSync(&a.App, ctx)
}
func (a *app) toggleMagpieEnabled(enabled bool) {
	a.ensureBus()
	subsettingsproviders.ToggleMagpieEnabled(&a.App, enabled)
}
func (a *app) updateModelCatalogNow() {
	a.ensureBus()
	subsettingsproviders.UpdateModelCatalogNow(&a.App)
}
func (a *app) updateProvider(id string, mutate func(*llm.ProviderConfig)) {
	a.ensureBus()
	subsettingsproviders.UpdateProvider(&a.App, id, mutate)
}

const magpieVirtualProviderID = subsettingsproviders.MagpieVirtualProviderID

var parseModelRefString = subsettingsproviders.ParseModelRefString
var providerImportProblemText = subsettingsproviders.ProviderImportProblemText

func (a *app) buildAboutPage(c *ui.Context, p theme.Palette, m locales.Messages) {
	a.ensureBus()
	subsettingsstorage.BuildAboutPage(&a.App, c, p, m)
}
func (a *app) buildStorageAndArchiveConfirmDialogs(c *ui.Context, p theme.Palette) {
	a.ensureBus()
	subsettingsstorage.BuildStorageAndArchiveConfirmDialogs(&a.App, c, p)
}
func (a *app) buildStoragePage(c *ui.Context, p theme.Palette, m locales.Messages) {
	a.ensureBus()
	subsettingsstorage.BuildStoragePage(&a.App, c, p, m)
}
func (a *app) deleteAllArchivedSessions() {
	a.ensureBus()
	subsettingsstorage.DeleteAllArchivedSessions(&a.App)
}
func (a *app) purgeSessionsInDateRange() {
	a.ensureBus()
	subsettingsstorage.PurgeSessionsInDateRange(&a.App)
}
func (a *app) refreshStorageInfo() { a.ensureBus(); subsettingsstorage.RefreshStorageInfo(&a.App) }
func (a *app) requestPurgeSessionsInDateRange() {
	a.ensureBus()
	subsettingsstorage.RequestPurgeSessionsInDateRange(&a.App)
}
func (a *app) requestPurgeSessionsOlderThan(days int) {
	a.ensureBus()
	subsettingsstorage.RequestPurgeSessionsOlderThan(&a.App, days)
}

var aboutBrandLogoBitmap = subsettingsstorage.AboutBrandLogoBitmap
