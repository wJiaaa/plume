// compat_bridge_chat_test.go 供 shell 整合回归测试直接访问 chat 垂直原子域入口（仅测试编译，不进入生产包）。
package shell

import (
	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/editor"
	"github.com/egoist/mygo/ui/markdown/parser"
	subchatcomposer "plume/internal/app/chat/composer"
	subchatfilelink "plume/internal/app/chat/filelink"
	subchatmarkdown "plume/internal/app/chat/markdown"
	subchatmodelmenu "plume/internal/app/chat/modelmenu"
	subchatrunning "plume/internal/app/chat/running"
	subchattools "plume/internal/app/chat/tools"
	subchattranscript "plume/internal/app/chat/transcript"
	"plume/internal/app/state"
	"plume/internal/core/agent"
	"plume/internal/core/commands"
	"plume/internal/core/llm"
	"plume/internal/infra/locales"
	"plume/internal/ui/engines/markdown"
	"plume/internal/ui/tokens/theme"
	"time"
)

func (a *app) applyScannedLocalExtensions(extKey string, cmds []commands.DiskCommand, skills []state.LocalSkill) {
	a.ensureBus()
	subchatcomposer.ApplyScannedLocalExtensions(&a.App, extKey, cmds, skills)
}
func (a *app) activeCommandArgHint(m locales.Messages) (string, string, bool) {
	a.ensureBus()
	return subchatcomposer.ActiveCommandArgHint(&a.App, m)
}
func (a *app) applyAutocompleteFromClick(c *ui.Context, item state.AcItem) {
	a.ensureBus()
	subchatcomposer.ApplyAutocompleteFromClick(&a.App, c, item)
}
func (a *app) buildAutocompleteItems(m locales.Messages, trig state.ComposerTrigger, now time.Time) []state.AcItem {
	a.ensureBus()
	return subchatcomposer.BuildAutocompleteItems(&a.App, m, trig, now)
}
func (a *app) clearComposerDraft(setText func(string)) {
	a.ensureBus()
	subchatcomposer.ClearComposerDraft(&a.App, setText)
}
func (a *app) handleAutocompleteTextKey(key ui.TextKey) bool {
	a.ensureBus()
	return subchatcomposer.HandleAutocompleteTextKey(&a.App, key)
}
func (a *app) refreshLocalExtensions(force bool) {
	a.ensureBus()
	subchatcomposer.RefreshLocalExtensions(&a.App, force)
}
func (a *app) buildComposer(c *ui.Context, p theme.Palette, centered bool) {
	a.ensureBus()
	subchatcomposer.BuildComposer(&a.App, c, p, centered)
}
func (a *app) buildComposerAutocompletePopover(c *ui.Context, p theme.Palette) {
	a.ensureBus()
	subchatcomposer.BuildComposerAutocompletePopover(&a.App, c, p)
}
func (a *app) captureComposerExpandSnapshot(raw string) (subchatcomposer.ComposerExpandSnapshot, bool) {
	a.ensureBus()
	return subchatcomposer.CaptureComposerExpandSnapshot(&a.App, raw)
}
func (a *app) currentContextUsage() (state.ContextUsageInfo, bool) {
	a.ensureBus()
	return subchatcomposer.CurrentContextUsage(&a.App)
}
func (a *app) ensureLocalExtensionsLoaded() {
	a.ensureBus()
	subchatcomposer.EnsureLocalExtensionsLoaded(&a.App)
}
func (a *app) ensureWorkspaceFilesLoaded() {
	a.ensureBus()
	subchatcomposer.EnsureWorkspaceFilesLoaded(&a.App)
}
func (a *app) expandComposerText(raw string) (expanded string, handled bool) {
	a.ensureBus()
	return subchatcomposer.ExpandComposerText(&a.App, raw)
}
func (a *app) invalidateAutocompleteCaches() {
	a.ensureBus()
	subchatcomposer.InvalidateAutocompleteCaches(&a.App)
}

const composerBarButtonSize = subchatcomposer.ComposerBarButtonSize
const composerFitAll = subchatcomposer.ComposerFitAll

type composerFitMetrics = subchatcomposer.ComposerFitMetrics

const composerFitNoMeter = subchatcomposer.ComposerFitNoMeter
const composerFitNoPermLabel = subchatcomposer.ComposerFitNoPermLabel
const composerFitNoThinkLabel = subchatcomposer.ComposerFitNoThinkLabel

var composerFitSettle = subchatcomposer.ComposerFitSettle

const composerMinModelNameWidth = subchatcomposer.ComposerMinModelNameWidth
const composerModelChromeWidth = subchatcomposer.ComposerModelChromeWidth
const composerModelCompactChromeWidth = subchatcomposer.ComposerModelCompactChromeWidth

var applyCompletionInsert = subchatcomposer.ApplyCompletionInsert
var expandComposerTextWithSnapshot = subchatcomposer.ExpandComposerTextWithSnapshot
var parseComposerTrigger = subchatcomposer.ParseComposerTrigger

func (a *app) buildFileCandidatesPopover(c *ui.Context, p theme.Palette) {
	a.ensureBus()
	subchatfilelink.BuildFileCandidatesPopover(&a.App, c, p)
}
func (a *app) buildFileRefPreviewTooltip(c *ui.Context, p theme.Palette, dest, cwd string) func(tip ui.Element) {
	a.ensureBus()
	return subchatfilelink.BuildFileRefPreviewTooltip(&a.App, c, p, dest, cwd)
}
func (a *app) buildMarkdownLinkContextMenu(c *ui.Context, m *ui.Menu, dest, cwd string) {
	a.ensureBus()
	subchatfilelink.BuildMarkdownLinkContextMenu(&a.App, c, m, dest, cwd)
}
func (a *app) filterSafeCandidatePaths(cands []string) []string {
	a.ensureBus()
	return subchatfilelink.FilterSafeCandidatePaths(&a.App, cands)
}
func (a *app) handleMarkdownLinkClick(c *ui.Context, dest, cwd string) {
	a.ensureBus()
	subchatfilelink.HandleMarkdownLinkClick(&a.App, c, dest, cwd)
}
func (a *app) invalidateFileExistCache() {
	a.ensureBus()
	subchatfilelink.InvalidateFileExistCache(&a.App)
}
func (a *app) isMessageQuietForFuzzyFileRef(msgID int, now time.Time) bool {
	a.ensureBus()
	return subchatfilelink.IsMessageQuietForFuzzyFileRef(&a.App, msgID, now)
}
func (a *app) parseWorkspaceFileRef(cwd, raw string) state.WorkspaceFileRef {
	a.ensureBus()
	return subchatfilelink.ParseWorkspaceFileRef(&a.App, cwd, raw)
}
func (a *app) parseWorkspaceFileRefFor(cwd, raw string, allowFuzzy bool) state.WorkspaceFileRef {
	a.ensureBus()
	return subchatfilelink.ParseWorkspaceFileRefFor(&a.App, cwd, raw, allowFuzzy)
}
func (a *app) resolveAbsoluteLocalFileRef(rawPath string, line, endLine int) state.WorkspaceFileRef {
	a.ensureBus()
	return subchatfilelink.ResolveAbsoluteLocalFileRef(&a.App, rawPath, line, endLine)
}
func (a *app) resolveWorkspaceFileRef(cwd, raw string, services ui.Services) state.WorkspaceFileRef {
	a.ensureBus()
	return subchatfilelink.ResolveWorkspaceFileRef(&a.App, cwd, raw, services)
}
func (a *app) workspaceResolveRevision() uint64 {
	a.ensureBus()
	return subchatfilelink.WorkspaceResolveRevision(&a.App)
}

var buildWorkspacePathIndex = subchatfilelink.BuildWorkspacePathIndex
var decodeCandidatesLinkDest = subchatfilelink.DecodeCandidatesLinkDest
var encodeCandidatesLinkDest = subchatfilelink.EncodeCandidatesLinkDest
var encodeFileLinkDest = subchatfilelink.EncodeFileLinkDest
var encodeLocalFileLinkDest = subchatfilelink.EncodeLocalFileLinkDest
var encodeWorkspaceFileQuery = subchatfilelink.EncodeWorkspaceFileQuery
var escapeFileURLPath = subchatfilelink.EscapeFileURLPath
var fileKindSVGAndColor = subchatfilelink.FileKindSVGAndColor
var isAppBundlePath = subchatfilelink.IsAppBundlePath

const localLinkScheme = subchatfilelink.LocalLinkScheme

var locateWorkspaceQuery = subchatfilelink.LocateWorkspaceQuery
var markdownDefaultAppName = subchatfilelink.MarkdownDefaultAppName
var markdownFileActionBar = subchatfilelink.MarkdownFileActionBar
var markdownFileLinkCaption = subchatfilelink.MarkdownFileLinkCaption
var markdownFileRefTooltip = subchatfilelink.MarkdownFileRefTooltip
var markdownWorkspaceIndexes = &subchatfilelink.MarkdownWorkspaceIndexes

type workspaceIndexEntry = subchatfilelink.WorkspaceIndexEntry
type workspaceIndexStore = subchatfilelink.WorkspaceIndexStore

var workspacePathAllowed = subchatfilelink.WorkspacePathAllowed
var workspacePathHasSymlink = subchatfilelink.WorkspacePathHasSymlink

type workspacePathSnapshot = subchatfilelink.WorkspacePathSnapshot

const workspaceScanConcurrency = subchatfilelink.WorkspaceScanConcurrency

func (a *app) bubbleMarkdownTheme(p theme.Palette) *markdown.Theme {
	a.ensureBus()
	return subchatmarkdown.BubbleMarkdownTheme(&a.App, p)
}
func (a *app) configureDocumentMarkdownOptions(c *ui.Context, opts *markdown.Options, p theme.Palette, docDir string) {
	a.ensureBus()
	subchatmarkdown.ConfigureDocumentMarkdownOptions(&a.App, c, opts, p, docDir)
}
func (a *app) configureMarkdownOptions(c *ui.Context, opts *markdown.Options, p theme.Palette, cwd string, msgID int) {
	a.ensureBus()
	subchatmarkdown.ConfigureMarkdownOptions(&a.App, c, opts, p, cwd, msgID)
}
func (a *app) measureMarkdownTable(c *ui.Context, wrapBox ui.Element, d *parser.Document, tableIdx int, th *markdown.Theme, padX, minCellW float32, cwd string, imageRev uint64) *subchatmarkdown.TableMeasureCache {
	a.ensureBus()
	return subchatmarkdown.MeasureMarkdownTable(&a.App, c, wrapBox, d, tableIdx, th, padX, minCellW, cwd, imageRev)
}
func (a *app) plumeEditorTheme(p theme.Palette, bg ui.Color) *editor.Theme {
	a.ensureBus()
	return subchatmarkdown.PlumeEditorTheme(&a.App, p, bg)
}
func (a *app) replyMarkdownTheme(p theme.Palette) *markdown.Theme {
	a.ensureBus()
	return subchatmarkdown.ReplyMarkdownTheme(&a.App, p)
}
func (a *app) thinkingMarkdownTheme(p theme.Palette) *markdown.Theme {
	a.ensureBus()
	return subchatmarkdown.ThinkingMarkdownTheme(&a.App, p)
}

var parseDetailsHTML = subchatmarkdown.ParseDetailsHTML

func (a *app) activeThinkingEffort() llm.ThinkingEffort {
	a.ensureBus()
	return subchatmodelmenu.ActiveThinkingEffort(&a.App)
}
func (a *app) buildModelMenu(c *ui.Context, p theme.Palette) {
	a.ensureBus()
	subchatmodelmenu.BuildModelMenu(&a.App, c, p)
}
func (a *app) buildModelSwitchConfirmDialog(c *ui.Context, p theme.Palette) {
	a.ensureBus()
	subchatmodelmenu.BuildModelSwitchConfirmDialog(&a.App, c, p)
}
func (a *app) buildModelTrigger(c *ui.Context, p theme.Palette, compact bool) {
	a.ensureBus()
	subchatmodelmenu.BuildModelTrigger(&a.App, c, p, compact)
}
func (a *app) chooseModel(index int) { a.ensureBus(); subchatmodelmenu.ChooseModel(&a.App, index) }
func (a *app) chooseThinkingEffortForCurrent(nextEffort llm.ThinkingEffort) {
	a.ensureBus()
	subchatmodelmenu.ChooseThinkingEffortForCurrent(&a.App, nextEffort)
}
func (a *app) composerModelTriggerLabel() (state.ComposerModel, string) {
	a.ensureBus()
	return subchatmodelmenu.ComposerModelTriggerLabel(&a.App)
}
func (a *app) confirmModelSwitchAndResend() {
	a.ensureBus()
	subchatmodelmenu.ConfirmModelSwitchAndResend(&a.App)
}
func (a *app) ensureModelMenuCache() *state.ModelMenuCache {
	a.ensureBus()
	return subchatmodelmenu.EnsureModelMenuCache(&a.App)
}
func (a *app) executeModelResend(view *state.SessionView, req *state.PendingModelResend) {
	a.ensureBus()
	subchatmodelmenu.ExecuteModelResend(&a.App, view, req)
}
func (a *app) modelForSession(sessionID string) (state.ComposerModel, bool) {
	a.ensureBus()
	return subchatmodelmenu.ModelForSession(&a.App, sessionID)
}
func (a *app) sessionDescendants(rootID string) []string {
	a.ensureBus()
	return subchatmodelmenu.SessionDescendants(&a.App, rootID)
}
func (a *app) syncSessionModelAndEffortOnSwitch() {
	a.ensureBus()
	subchatmodelmenu.SyncSessionModelAndEffortOnSwitch(&a.App)
}
func (a *app) thinkingEffortForSession(sessionID string) llm.ThinkingEffort {
	a.ensureBus()
	return subchatmodelmenu.ThinkingEffortForSession(&a.App, sessionID)
}
func (a *app) toggleModelStar(id string) { a.ensureBus(); subchatmodelmenu.ToggleModelStar(&a.App, id) }
func (a *app) buildRunningIndicator(c *ui.Context, view *state.SessionView, turnMsgs []*state.ChatMessage, m *state.ChatMessage, p theme.Palette) {
	a.ensureBus()
	subchatrunning.BuildRunningIndicator(&a.App, c, view, turnMsgs, m, p)
}
func (a *app) buildThinkingMenu(c *ui.Context, p theme.Palette) {
	a.ensureBus()
	subchatrunning.BuildThinkingMenu(&a.App, c, p)
}
func (a *app) buildThinkingTrigger(c *ui.Context, p theme.Palette, iconOnly bool) {
	a.ensureBus()
	subchatrunning.BuildThinkingTrigger(&a.App, c, p, iconOnly)
}
func (a *app) buildWelcome(c *ui.Context, p theme.Palette) {
	a.ensureBus()
	subchatrunning.BuildWelcome(&a.App, c, p)
}
func (a *app) buildWelcomePeek(c *ui.Context, p theme.Palette) {
	a.ensureBus()
	subchatrunning.BuildWelcomePeek(&a.App, c, p)
}

var estimateTokens = subchatrunning.EstimateTokens
var greeting = subchatrunning.Greeting
var moodPhrases = subchatrunning.MoodPhrases
var pushRateSample = subchatrunning.PushRateSample
var runningMood = subchatrunning.RunningMood
var runningRowShouldHide = subchatrunning.RunningRowShouldHide
var turnRunningCalls = subchatrunning.TurnRunningCalls
var welcomePrompts = subchatrunning.WelcomePrompts

func (a *app) buildApprovalBanner(c *ui.Context, p theme.Palette) {
	a.ensureBus()
	subchattools.BuildApprovalBanner(&a.App, c, p)
}
func (a *app) buildFullAccessConfirmDialog(c *ui.Context, p theme.Palette) {
	a.ensureBus()
	subchattools.BuildFullAccessConfirmDialog(&a.App, c, p)
}
func (a *app) buildPermissionMenu(c *ui.Context, p theme.Palette) {
	a.ensureBus()
	subchattools.BuildPermissionMenu(&a.App, c, p)
}
func (a *app) buildPermissionTrigger(c *ui.Context, p theme.Palette, iconOnly bool) {
	a.ensureBus()
	subchattools.BuildPermissionTrigger(&a.App, c, p, iconOnly)
}
func (a *app) buildToolGroup(c *ui.Context, view *state.SessionView, groupKey string, members []state.ToolGroupMember, tailLive bool, p theme.Palette) {
	a.ensureBus()
	subchattools.BuildToolGroup(&a.App, c, view, groupKey, members, tailLive, p)
}
func (a *app) cancelApproval(id string) { a.ensureBus(); subchattools.CancelApproval(&a.App, id) }
func (a *app) enqueueApproval(req agent.ApprovalRequest, respCh chan agent.ApprovalDecision, expiresAt time.Time) {
	a.ensureBus()
	subchattools.EnqueueApproval(&a.App, req, respCh, expiresAt)
}
func (a *app) hasPendingApprovalForCall(callID string) bool {
	a.ensureBus()
	return subchattools.HasPendingApprovalForCall(&a.App, callID)
}
func (a *app) hasPendingApprovalForCurrent() bool {
	a.ensureBus()
	return subchattools.HasPendingApprovalForCurrent(&a.App)
}
func (a *app) hasPendingApprovalForSession(sessionID string) bool {
	a.ensureBus()
	return subchattools.HasPendingApprovalForSession(&a.App, sessionID)
}
func (a *app) requestPermissionModeChange(mode agent.PermissionMode) {
	a.ensureBus()
	subchattools.RequestPermissionModeChange(&a.App, mode)
}
func (a *app) resolveApproval(id string, dec agent.ApprovalDecision) {
	a.ensureBus()
	subchattools.ResolveApproval(&a.App, id, dec)
}

var computeDiffCounts = subchattools.ComputeDiffCounts
var countStreamedContentLines = subchattools.CountStreamedContentLines
var describeRunningCalls = subchattools.DescribeRunningCalls
var describeRunningCallsFor = subchattools.DescribeRunningCallsFor
var extractToolJSONString = subchattools.ExtractToolJSONString
var formatToolCallLabel = subchattools.FormatToolCallLabel
var formatToolCallLabelFor = subchattools.FormatToolCallLabelFor
var isUnclassifiedPendingTool = subchattools.IsUnclassifiedPendingTool
var parseReadToolOutput = subchattools.ParseReadToolOutput
var permissionModeLabelFor = subchattools.PermissionModeLabelFor
var summarizeToolInput = subchattools.SummarizeToolInput

type toolCallLabel = subchattools.ToolCallLabel

var toolCategoryMerges = subchattools.ToolCategoryMerges
var toolGroupHeadlineWithThoughtsFor = subchattools.ToolGroupHeadlineWithThoughtsFor
var toolSemanticIcon = subchattools.ToolSemanticIcon

func (a *app) buildChatPane(c *ui.Context, p theme.Palette) {
	a.ensureBus()
	subchattranscript.BuildChatPane(&a.App, c, p)
}
func (a *app) buildThinkingBlock(c *ui.Context, view *state.SessionView, m *state.ChatMessage, live bool, p theme.Palette) {
	a.ensureBus()
	subchattranscript.BuildThinkingBlock(&a.App, c, view, m, live, p)
}
func (a *app) buildTranscript(c *ui.Context, view *state.SessionView, p theme.Palette) {
	a.ensureBus()
	subchattranscript.BuildTranscript(&a.App, c, view, p)
}
func (a *app) observeSelectionQuoteRootInput(ev ui.InputEvent) {
	a.ensureBus()
	subchattranscript.ObserveSelectionQuoteRootInput(&a.App, ev)
}

var buildTranscriptItems = subchattranscript.BuildTranscriptItems

const followDurMax = subchattranscript.FollowDurMax
const followDurMin = subchattranscript.FollowDurMin
const followReleaseMs = subchattranscript.FollowReleaseMs

var followReleaseSpeed = subchattranscript.FollowReleaseSpeed
var formatConversationTimeFor = subchattranscript.FormatConversationTimeFor

const selectionDoubleClickWait = subchattranscript.SelectionDoubleClickWait

var sessionTranscriptItemsCached = subchattranscript.SessionTranscriptItemsCached

const transcriptHoldDuration = subchattranscript.TranscriptHoldDuration
