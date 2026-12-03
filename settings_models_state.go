// settings_models_state.go 定义模型设置页的状态结构、弹窗草稿初始化与确定性色相供应商头像控件。
package main

import (
	"math"
	"strconv"
	"strings"
	"unicode"

	"github.com/egoist/mygo/ui"

	"plume/internal/llm"
	"plume/internal/providers"
	"plume/internal/ui/theme"
)

var providerAPIFormats = []llm.APIFormat{
	llm.APIOpenAIResponses,
	llm.APIOpenAIChat,
	llm.APIAnthropicMessages,
}

var providerAPIFormatLabels = []string{
	"Responses",
	"Chat Completions",
	"Messages",
}

type providerAddModalState struct {
	name      string
	api       llm.APIFormat
	baseURL   string
	apiKey    string
	showKey   bool
	autoFetch bool
	errText   string
	nameH     ui.Handle
	urlH      ui.Handle
	keyH      ui.Handle
}

// modelEditorModalState 是新建/编辑模型弹窗的草稿。base 是被编辑的原模型：表单不展示的字段（思考档位、生图标记）原样带回。
// storedPricing 是表单这组价格对应的完整价格记录（目录填入的带阶梯和来源，或已保存的）；
// 价格框与 pricesAtStore 不再一致时它作废，保存时按表单数字存成手动价格。
type modelEditorModalState struct {
	providerID       string
	baseURL          string
	origModelID      string // 空表示新建
	base             llm.ProviderModel
	modelID          string
	lastModelID      string
	name             string
	contextWindow    string
	maxOutputTokens  string
	supportsThinking bool
	thinkingOptions  []llm.ThinkingOption
	supportsImages   bool
	supportsTools    bool
	imageOutput      bool
	imageTouched     bool
	prices           [4]string // 输入、输出、缓存命中、缓存写入
	pricesAtStore    [4]string
	storedPricing    *llm.ModelPricing
	catalogQuery     string
	catalogScroll    ui.ScrollState
	bodyScroll       ui.ScrollState
	errText          string
	idH              ui.Handle
	nameH            ui.Handle
	ctxH             ui.Handle
	outH             ui.Handle
	catalogH         ui.Handle
}

type fetchModelsModalState struct {
	providerID string
	listed     []string
	custom     []string
	search     string
	unchecked  map[string]bool
	scroll     ui.ScrollState
	searchH    ui.Handle
}

type providerImportModalState struct {
	preview  llm.ProviderImportPreview
	selected map[string]bool
	scroll   ui.ScrollState
}

type legacyImportModalState struct {
	scan              providers.LegacyScanResult
	overwriteExisting bool
	importing         bool
	errText           string
}

type providerDeleteConfirmState struct {
	providerID   string
	providerName string
	modelCount   int
}

type modelDeleteConfirmState struct {
	providerID string
	modelIDs   []string
}

// settingsModelsState 保存模型设置页选中供应商、表单草稿、异步测速/拉取态与子弹窗状态。
type settingsModelsState struct {
	selectedID string

	draftForID   string
	draftName    string
	draftBaseURL string
	draftAPIKey  string
	showAPIKey   bool
	renaming     bool
	renameH      ui.Handle
	urlH         ui.Handle
	keyH         ui.Handle
	saveError    string

	providerListScroll ui.ScrollState
	editorScroll       ui.ScrollState

	selectingModels bool
	selectedModels  map[string]bool

	testingProviders    map[string]bool
	providerTestResults map[string]llm.ProviderTestResult
	testingModels       map[string]bool
	modelTestResults    map[string]llm.ProviderTestResult
	fetchingProviders   map[string]bool
	fetchError          string

	setupExpanded bool

	updatingCatalog bool
	catalogResult   *llm.CatalogSyncResult

	transferMenuOpen   bool
	transferBtnH       ui.Handle
	chatgptAuthorizing bool
	chatgptDeleting    bool
	rowMenuModelID     string
	rowMenuProviderID  string
	rowMenuHandles     map[string]*ui.Handle
	addModal           *providerAddModalState
	modelModal         *modelEditorModalState
	fetchModal         *fetchModelsModalState
	importModal        *providerImportModalState
	legacyImportModal  *legacyImportModalState
	deleteProviderConf *providerDeleteConfirmState
	deleteModelsConf   *modelDeleteConfirmState
	exportConfirm      bool
}

func (s *settingsModelsState) syncEditorDraft(p *llm.ProviderConfig) {
	if s.rowMenuHandles != nil {
		clear(s.rowMenuHandles)
	}
	if p == nil {
		s.draftForID, s.draftName, s.draftBaseURL, s.draftAPIKey, s.showAPIKey = "", "", "", "", false
		return
	}
	s.draftForID = p.ID
	s.draftName = p.Name
	s.draftBaseURL = p.BaseURL
	s.draftAPIKey = ""
	s.showAPIKey = false
}

func (s *settingsModelsState) openAddModal() {
	s.addModal = &providerAddModalState{api: llm.APIOpenAIChat, autoFetch: true}
}

func (s *settingsModelsState) openModelModal(provider llm.ProviderConfig, m *llm.ProviderModel) {
	base := llm.DefaultModelLimits
	if m != nil {
		base = *m
	}
	d := &modelEditorModalState{
		providerID:       provider.ID,
		baseURL:          provider.BaseURL,
		base:             base,
		modelID:          base.ModelID,
		lastModelID:      base.ModelID,
		name:             base.Name,
		contextWindow:    formatInt(base.ContextWindow),
		maxOutputTokens:  formatInt(base.MaxOutputTokens),
		supportsThinking: base.SupportsThinking,
		thinkingOptions:  llm.DecodeThinkingOptions(base.ThinkingOptions),
		supportsImages:   base.SupportsImages,
		supportsTools:    base.SupportsTools,
		imageOutput:      llm.IsImageModel(base),
		imageTouched:     base.ImageOutput != nil,
	}
	if m != nil {
		d.origModelID = m.ModelID
	}
	d.setStoredPricing(base.Pricing)
	s.modelModal = d
}

// setStoredPricing 把一份完整价格记录填进价格框，并记下此刻的框值用来判断之后有没有被改过。
func (d *modelEditorModalState) setStoredPricing(pricing *llm.ModelPricing) {
	d.storedPricing = pricing
	d.prices = [4]string{}
	if pricing != nil {
		d.prices = [4]string{formatPrice(&pricing.Input), formatPrice(&pricing.Output), formatPrice(pricing.CacheRead), formatPrice(pricing.CacheWrite)}
	}
	d.pricesAtStore = d.prices
}

func formatPrice(v *float64) string {
	if v == nil {
		return ""
	}
	return strconv.FormatFloat(*v, 'f', -1, 64)
}

func (s *settingsModelsState) openFetchModal(providerID string, listed []string) {
	s.fetchModal = &fetchModelsModalState{
		providerID: providerID,
		listed:     append([]string(nil), listed...),
		unchecked:  map[string]bool{},
	}
}

func (s *settingsModelsState) openImportModal(preview llm.ProviderImportPreview) {
	sel := make(map[string]bool, len(preview.Entries))
	for _, e := range preview.Entries {
		sel[e.Provider.ID] = true
	}
	s.importModal = &providerImportModalState{preview: preview, selected: sel}
}

func (s *settingsModelsState) rowMenuHandleFor(providerID, modelID string) *ui.Handle {
	if s.rowMenuHandles == nil {
		s.rowMenuHandles = map[string]*ui.Handle{}
	}
	key := providerID + "/" + modelID
	h, ok := s.rowMenuHandles[key]
	if !ok {
		h = &ui.Handle{}
		s.rowMenuHandles[key] = h
	}
	return h
}

func (a *app) hasSettingsModelsOverlay() bool {
	st := &a.settingsModels
	return st.transferMenuOpen || st.rowMenuModelID != "" || st.addModal != nil ||
		st.modelModal != nil || st.fetchModal != nil || st.importModal != nil ||
		st.legacyImportModal != nil || st.deleteProviderConf != nil ||
		st.deleteModelsConf != nil || st.exportConfirm
}

// buildProviderAvatar 对齐 Electron ProviderAvatar：按名称稳定哈希生成色相，在浅/深色下自动与 ink 混合保证可读性。
func buildProviderAvatar(c *ui.Context, name string, size float32, dimmed bool, p palette) {
	hue := 7
	for _, r := range name {
		hue = (hue*31 + int(r)) % 360
	}
	if hue < 0 {
		hue += 360
	}
	initial := "?"
	for _, r := range strings.TrimSpace(name) {
		initial = string(unicode.ToUpper(r))
		break
	}
	base := hslColor(float64(hue), 0.65, 0.52)
	bg := base.Alpha(0.15)
	fg := base.MixOklab(p.ink, 0.28)
	radius, fontSize := p.rSM, theme.FontCaption
	if size >= 32 {
		radius, fontSize = p.rBtn, theme.FontH3
	}
	box := ui.Box(c).Size(size, size).Radius(radius).Background(bg).Center().Shrink(0)
	if dimmed {
		box.Opacity(0.5)
	}
	box.Children(func() {
		ui.Text(c, initial).FontSize(fontSize).FontWeight(theme.WeightSemibold).TextColor(fg).SingleLine()
	})
}

func hslColor(h, s, l float64) ui.Color {
	c := (1 - math.Abs(2*l-1)) * s
	x := c * (1 - math.Abs(math.Mod(h/60.0, 2)-1))
	m := l - c/2
	var r, g, b float64
	switch {
	case h < 60:
		r, g, b = c, x, 0
	case h < 120:
		r, g, b = x, c, 0
	case h < 180:
		r, g, b = 0, c, x
	case h < 240:
		r, g, b = 0, x, c
	case h < 300:
		r, g, b = x, 0, c
	default:
		r, g, b = c, 0, x
	}
	toByte := func(v float64) uint8 {
		n := math.Round((v + m) * 255)
		if n < 0 {
			return 0
		}
		if n > 255 {
			return 255
		}
		return uint8(n)
	}
	return ui.RGB(toByte(r), toByte(g), toByte(b))
}

func formatInt(n int) string {
	if n <= 0 {
		return ""
	}
	var buf [20]byte
	i := len(buf)
	for n > 0 {
		i--
		buf[i] = byte('0' + n%10)
		n /= 10
	}
	return string(buf[i:])
}
