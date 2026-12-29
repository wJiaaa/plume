// views_device_browser.go 定义 web.browser 受控能力枚举与 5 项纯净自动化动作、脱敏 DTO
// 及视口、元素、交互动作边界校验（结构上绝不含明文 Cookie 值或原生页面句柄）。
package pluginapi

import (
	"encoding/json"
	"slices"

	"github.com/wJiaaa/plume/pkg/internal/manifestcheck"
)

// CapBrowser 与浏览器动作及配额常量定义受控浏览器能力位、5 项自动化动作名与列表上限。
const (
	CapBrowser                 Capability = "web.browser"
	WebBrowserActionOpen                  = "open"
	WebBrowserActionAct                   = "act"
	WebBrowserActionTabs                  = "tabs"
	WebBrowserActionViewport              = "viewport"
	WebBrowserActionScreenshot            = "screenshot"
	MaxWebBrowserElements                 = 120
	MaxWebBrowserSteps                    = 20
	MaxWebBrowserTabs                     = 20
	MaxWebBrowserDialogs                  = 32
)

type (
	// BrowserViewportSpec 描述单个浏览器标签页的视口预设、自定义尺寸与缩放倍率。
	BrowserViewportSpec struct {
		Preset string  `json:"preset,omitempty"`
		Width  int     `json:"width,omitempty"`
		Height int     `json:"height,omitempty"`
		Zoom   float64 `json:"zoom,omitempty"`
	}
	// BrowserPopupLoginView 描述登录弹窗关闭后自动回写并重新校验来源页登录墙的脱敏结果。
	BrowserPopupLoginView struct {
		PopupURL        string `json:"popupUrl,omitempty"`
		OpenerURL       string `json:"openerUrl,omitempty"`
		OpenerTitle     string `json:"openerTitle,omitempty"`
		Wall            string `json:"wall,omitempty"`
		WallCleared     bool   `json:"wallCleared,omitempty"`
		CompletedAtUnix int64  `json:"completedAtUnix,omitempty"`
	}
	// BrowserAgentLeaseView 描述单个 Agent 在浏览器标签页上的实时活动租约。
	BrowserAgentLeaseView struct {
		AgentID       string `json:"agentId"`
		AgentLabel    string `json:"agentLabel,omitempty"`
		ColorIndex    int    `json:"colorIndex,omitempty"`
		Phase         string `json:"phase,omitempty"`
		ActionLabel   string `json:"actionLabel,omitempty"`
		StepIndex     int    `json:"stepIndex,omitempty"`
		StepTotal     int    `json:"stepTotal,omitempty"`
		UpdatedAtUnix int64  `json:"updatedAtUnix,omitempty"`
	}
	// BrowserTabView 描述单个浏览器标签页的脱敏元信息快照（绝不含原生页面句柄或私有路径）。
	BrowserTabView struct {
		ID             string                  `json:"id"`
		SessionID      string                  `json:"sessionId,omitempty"`
		SurfaceID      string                  `json:"surfaceId,omitempty"`
		URL            string                  `json:"url,omitempty"`
		Title          string                  `json:"title,omitempty"`
		ActiveForUser  bool                    `json:"activeForUser,omitempty"`
		ActiveForAgent bool                    `json:"activeForAgent,omitempty"`
		ActiveAgents   []BrowserAgentLeaseView `json:"activeAgents,omitempty"`
		Loaded         bool                    `json:"loaded,omitempty"`
		Loading        bool                    `json:"loading,omitempty"`
		Audible        bool                    `json:"audible,omitempty"`
		AudioMuted     bool                    `json:"audioMuted,omitempty"`
		Creating       bool                    `json:"creating,omitempty"`
		IsCrashed      bool                    `json:"isCrashed,omitempty"`
		CanGoBack      bool                    `json:"canGoBack,omitempty"`
		CanGoForward   bool                    `json:"canGoForward,omitempty"`
		Viewport       BrowserViewportSpec     `json:"viewport,omitempty"`
		LastPopupLogin *BrowserPopupLoginView  `json:"lastPopupLogin,omitempty"`
	}
	// BrowserElementView 描述页面上可被自动化交互的单个 DOM 元素脱敏摘要。
	BrowserElementView struct {
		Index    int    `json:"index"`
		Ref      string `json:"ref,omitempty"`
		Tag      string `json:"tag"`
		Role     string `json:"role,omitempty"`
		Type     string `json:"type,omitempty"`
		Text     string `json:"text,omitempty"`
		Selector string `json:"selector"`
		Href     string `json:"href,omitempty"`
		Disabled bool   `json:"disabled,omitempty"`
	}
	// BrowserDialogRecord 描述自动化执行期间被自动拦截的页面弹窗记录。
	BrowserDialogRecord struct {
		Type    string `json:"type"`
		Message string `json:"message,omitempty"`
	}
	// BrowserWallInfo 描述页面检测到的登录墙或人机验证墙脱敏提示信息。
	BrowserWallInfo struct {
		Kind     string `json:"kind,omitempty"`
		Provider string `json:"provider,omitempty"`
		Reason   string `json:"reason,omitempty"`
		Hint     string `json:"hint,omitempty"`
	}
	// WebBrowserOpenRequest 描述在受控浏览器中打开链接或本机单 HTML 文件的请求载荷。
	WebBrowserOpenRequest struct {
		SessionID  string `json:"sessionId,omitempty"`
		SurfaceID  string `json:"surfaceId,omitempty"`
		URL        string `json:"url"`
		NewTab     bool   `json:"newTab,omitempty"`
		FromAgent  bool   `json:"fromAgent,omitempty"`
		AgentID    string `json:"agentId,omitempty"`
		AgentLabel string `json:"agentLabel,omitempty"`
		// Viewport 在采集首份快照前生效，省略时沿用标签页或宿主的默认视口。
		Viewport *BrowserViewportSpec `json:"viewport,omitempty"`
	}
	// WebBrowserOpenResponse 描述受控打开页面后的标签信息、正文快照、可交互元素与墙信号。
	WebBrowserOpenResponse struct {
		Tab              BrowserTabView        `json:"tab"`
		Text             string                `json:"text,omitempty"`
		TotalChars       int                   `json:"totalChars,omitempty"`
		Offset           int                   `json:"offset,omitempty"`
		NextOffset       int                   `json:"nextOffset,omitempty"`
		FallbackFullPage bool                  `json:"fallbackFullPage,omitempty"`
		ViewportWidth    int                   `json:"viewportWidth,omitempty"`
		ViewportHeight   int                   `json:"viewportHeight,omitempty"`
		Elements         []BrowserElementView  `json:"elements,omitempty"`
		Dialogs          []BrowserDialogRecord `json:"dialogs,omitempty"`
		Wall             *BrowserWallInfo      `json:"wall,omitempty"`
		Denied           bool                  `json:"denied,omitempty"`
		DenyReason       string                `json:"denyReason,omitempty"`
	}
	// WebBrowserActRequest 描述对指定浏览器标签页执行单步或批量动作流水线的请求载荷。
	WebBrowserActRequest struct {
		TabID         string                 `json:"tabId,omitempty"`
		AgentID       string                 `json:"agentId,omitempty"`
		AgentLabel    string                 `json:"agentLabel,omitempty"`
		Action        string                 `json:"action,omitempty"`
		Ref           string                 `json:"ref,omitempty"`
		Selector      string                 `json:"selector,omitempty"`
		Text          string                 `json:"text,omitempty"`
		X             int                    `json:"x,omitempty"`
		Y             int                    `json:"y,omitempty"`
		ToX           int                    `json:"toX,omitempty"`
		ToY           int                    `json:"toY,omitempty"`
		ToRef         string                 `json:"toRef,omitempty"`
		ToSelector    string                 `json:"toSelector,omitempty"`
		DX            int                    `json:"dx,omitempty"`
		DY            int                    `json:"dy,omitempty"`
		Key           string                 `json:"key,omitempty"`
		Script        string                 `json:"script,omitempty"`
		WaitMs        int                    `json:"waitMs,omitempty"`
		TimeoutMs     int                    `json:"timeoutMs,omitempty"`
		State         string                 `json:"state,omitempty"`
		Label         string                 `json:"label,omitempty"`
		Steps         []WebBrowserActRequest `json:"steps,omitempty"`
		Read          bool                   `json:"read,omitempty"`
		UserInitiated bool                   `json:"userInitiated,omitempty"`
		Offset        int                    `json:"offset,omitempty"`
		MaxChars      int                    `json:"maxChars,omitempty"`
	}
	// WebBrowserActResponse 描述浏览器单步或批量交互动作的执行回执与可选页快照。
	WebBrowserActResponse struct {
		TabID            string                  `json:"tabId"`
		URL              string                  `json:"url,omitempty"`
		Title            string                  `json:"title,omitempty"`
		Action           string                  `json:"action,omitempty"`
		OK               bool                    `json:"ok"`
		Message          string                  `json:"message,omitempty"`
		Value            json.RawMessage         `json:"value,omitempty"`
		TargetText       string                  `json:"targetText,omitempty"`
		Occluded         bool                    `json:"occluded,omitempty"`
		OccludedBy       string                  `json:"occludedBy,omitempty"`
		OccludedSelector string                  `json:"occludedSelector,omitempty"`
		CompletedSteps   int                     `json:"completedSteps,omitempty"`
		TotalSteps       int                     `json:"totalSteps,omitempty"`
		Dialogs          []BrowserDialogRecord   `json:"dialogs,omitempty"`
		Page             *WebBrowserOpenResponse `json:"page,omitempty"`
		Denied           bool                    `json:"denied,omitempty"`
	}
	// WebBrowserTabsRequest 描述列举、新建、切换、关闭或清理会话浏览器标签页的请求载荷。
	WebBrowserTabsRequest struct {
		SessionID  string `json:"sessionId,omitempty"`
		SurfaceID  string `json:"surfaceId,omitempty"`
		Op         string `json:"op"`
		TabID      string `json:"tabId,omitempty"`
		FromAgent  bool   `json:"fromAgent,omitempty"`
		AgentID    string `json:"agentId,omitempty"`
		AgentLabel string `json:"agentLabel,omitempty"`
	}
	// WebBrowserTabsResponse 描述会话标签页集合与当前活跃标签的响应载荷。
	WebBrowserTabsResponse struct {
		Tabs      []BrowserTabView `json:"tabs"`
		ActiveTab *BrowserTabView  `json:"activeTab,omitempty"`
		ClosedID  string           `json:"closedId,omitempty"`
		MaxTabs   int              `json:"maxTabs,omitempty"`
	}
	// WebBrowserViewportRequest 描述调整目标标签页视口预设、尺寸与缩放倍率的请求载荷。
	WebBrowserViewportRequest struct {
		TabID      string              `json:"tabId,omitempty"`
		AgentID    string              `json:"agentId,omitempty"`
		AgentLabel string              `json:"agentLabel,omitempty"`
		Viewport   BrowserViewportSpec `json:"viewport"`
		FromAgent  bool                `json:"fromAgent,omitempty"`
	}
	// WebBrowserScreenshotRequest 描述对指定或当前活跃浏览器标签页截屏的请求载荷。
	WebBrowserScreenshotRequest struct {
		TabID      string `json:"tabId,omitempty"`
		SavePath   string `json:"savePath,omitempty"`
		AgentID    string `json:"agentId,omitempty"`
		AgentLabel string `json:"agentLabel,omitempty"`
	}
	// WebBrowserScreenshotResponse 描述浏览器标签页截屏落盘后的媒体引用与页面信息响应载荷。
	WebBrowserScreenshotResponse struct {
		TabID     string `json:"tabId"`
		URL       string `json:"url,omitempty"`
		Title     string `json:"title,omitempty"`
		MediaRef  string `json:"mediaRef"`
		SavedPath string `json:"savedPath,omitempty"`
		MIME      string `json:"mime,omitempty"`
		Width     int    `json:"width"`
		Height    int    `json:"height"`
		Bytes     int64  `json:"bytes,omitempty"`
	}
)

func validateBrowserActStep(s WebBrowserActRequest) error {
	okAct := slices.Contains([]string{
		"read", "click", "type", "hover", "move", "drag", "scroll",
		"press", "eval", "wait", "wait_for", "back", "forward", "reload",
	}, s.Action)
	okState := slices.Contains([]string{"", "visible", "hidden", "attached", "detached"}, s.State)
	okRef := manifestcheck.IsOptDisplayText(s.Ref, 64) && manifestcheck.IsOptDisplayText(s.ToRef, 64) &&
		manifestcheck.IsOptDisplayText(s.Selector, 1024) && manifestcheck.IsOptDisplayText(s.ToSelector, 1024)
	okText := manifestcheck.IsOptDisplayText(s.Key, 64) && manifestcheck.IsOptDisplayText(s.Label, 128) &&
		isOptText(s.Text, MaxViewTextBytes) && isOptText(s.Script, MaxViewTextBytes)
	okTime := s.WaitMs >= 0 && s.WaitMs <= 10000 && s.TimeoutMs >= 0 && s.TimeoutMs <= 10000
	return viewOK(okAct && okState && okRef && okText && okTime, "bad browser act step")
}

// Validate 校验浏览器视口规格的预设、尺寸与缩放倍率范围。
func (v BrowserViewportSpec) Validate() error {
	okPreset := slices.Contains([]string{"", "responsive", "desktop", "tablet", "mobile", "custom"}, v.Preset)
	okSize := v.Width >= 0 && v.Width <= 3840 && v.Height >= 0 && v.Height <= 2160
	return viewOK(okPreset && okSize && isWebZoom(v.Zoom, 0.25, 3.0), "bad viewport")
}

// Validate 校验登录弹窗回写脱敏视图的地址、标题、墙类型与时间戳边界。
func (p BrowserPopupLoginView) Validate() error {
	okWall := slices.Contains([]string{"", "sign-in", "verification"}, p.Wall)
	okMeta := isWebURL(p.PopupURL, false) && isWebURL(p.OpenerURL, false) &&
		manifestcheck.IsOptDisplayText(p.OpenerTitle, MaxViewTitleRunes) &&
		okWall && manifestcheck.IsSafeNonNegInt64(p.CompletedAtUnix, MaxSafeInt)
	return viewOK(okMeta, "bad popup login")
}

// Validate 校验单个 Agent 浏览器标签页活动租约的阶段、步骤计数与时间戳。
func (l BrowserAgentLeaseView) Validate() error {
	okPhase := slices.Contains([]string{"", "acting", "thinking", "queued"}, l.Phase)
	okSteps := l.StepIndex >= 0 && l.StepTotal >= 0 && l.StepTotal <= 10000
	okMeta := manifestcheck.IsValidDisplayText(l.AgentID, 1, 128) &&
		manifestcheck.IsOptDisplayText(l.AgentLabel, 128) &&
		manifestcheck.IsOptDisplayText(l.ActionLabel, 256) &&
		manifestcheck.IsSafeNonNegInt64(l.UpdatedAtUnix, MaxSafeInt)
	return viewOK(okPhase && okSteps && okMeta, "bad agent lease")
}

// Validate 校验浏览器标签页脱敏视图的标识、安全地址、标题、视口规格与弹窗登录回写视图。
func (t BrowserTabView) Validate() error {
	okTab := manifestcheck.IsValidOpaqueRef(t.ID) && isOptID(t.SessionID) && isOptID(t.SurfaceID) &&
		isWebURL(t.URL, false) && manifestcheck.IsOptDisplayText(t.Title, MaxViewTitleRunes)
	var v viewCheck
	v.ok(okTab, "bad browser tab")
	v.sub(true, t.Viewport)
	v.sub(t.LastPopupLogin != nil, t.LastPopupLogin)
	checkViewSlice(&v, t.ActiveAgents, 16)
	return v.err
}

// Validate 校验页面可交互 DOM 元素摘要的索引、选择器与文本边界。
func (e BrowserElementView) Validate() error {
	okHead := e.Index >= 0 && manifestcheck.IsOptDisplayText(e.Ref, 64) &&
		manifestcheck.IsValidDisplayText(e.Tag, 1, 64) &&
		manifestcheck.IsOptDisplayText(e.Role, 64) && manifestcheck.IsOptDisplayText(e.Type, 64)
	okBody := isOptText(e.Text, 2048) &&
		manifestcheck.IsValidDisplayText(e.Selector, 1, 1024) &&
		manifestcheck.IsOptDisplayText(e.Href, MaxViewURLLen)
	return viewOK(okHead && okBody, "bad browser element")
}

// Validate 校验页面拦截弹窗记录的类型枚举与文案边界。
func (d BrowserDialogRecord) Validate() error {
	okType := slices.Contains([]string{"alert", "confirm", "prompt", "beforeunload"}, d.Type)
	return viewOK(okType && isOptText(d.Message, 4096), "bad browser dialog")
}

// Validate 校验登录墙/验证墙提示结构的类型与文案长度边界。
func (w BrowserWallInfo) Validate() error {
	okKind := slices.Contains([]string{"", "sign-in", "verification"}, w.Kind)
	okText := manifestcheck.IsOptDisplayText(w.Provider, 128) &&
		manifestcheck.IsOptDisplayText(w.Reason, 256) &&
		manifestcheck.IsOptDisplayText(w.Hint, 512)
	return viewOK(okKind && okText, "bad browser wall")
}

// Validate 校验受控打开页面请求的会话 ID 与目标安全地址。
func (r WebBrowserOpenRequest) Validate() error {
	ok := isOptID(r.SessionID) && isOptID(r.SurfaceID) && isWebURL(r.URL, true) &&
		manifestcheck.IsOptDisplayText(r.AgentID, 128) && manifestcheck.IsOptDisplayText(r.AgentLabel, 128)
	var v viewCheck
	v.ok(ok, "bad open request")
	v.sub(r.Viewport != nil, r.Viewport)
	return v.err
}

// Validate 校验打开页面响应的标签、正文、元素上限、弹窗与墙信息。
func (r WebBrowserOpenResponse) Validate() error {
	okMeta := isOptText(r.Text, MaxViewTextBytes) && r.TotalChars >= 0 &&
		r.Offset >= 0 && r.NextOffset >= 0 && r.ViewportWidth >= 0 && r.ViewportHeight >= 0 &&
		manifestcheck.IsOptDisplayText(r.DenyReason, 512)
	var v viewCheck
	v.sub(!r.Denied || r.Tab.ID != "", r.Tab)
	v.ok(okMeta, "bad open response")
	v.sub(r.Wall != nil, r.Wall)
	checkViewSlice(&v, r.Elements, MaxWebBrowserElements)
	checkViewSlice(&v, r.Dialogs, MaxWebBrowserDialogs)
	return v.err
}

// Validate 校验浏览器交互请求的标签 ID、单步或 1..20 步动作列表与读取分页边界。
func (r WebBrowserActRequest) Validate() error {
	hasAction := r.Action != ""
	hasSteps := len(r.Steps) > 0
	okHead := isOptID(r.TabID) && manifestcheck.IsOptDisplayText(r.AgentID, 128) &&
		manifestcheck.IsOptDisplayText(r.AgentLabel, 128) &&
		r.Offset >= 0 && r.MaxChars >= 0 && r.MaxChars <= MaxViewTextBytes && hasAction != hasSteps
	if err := viewOK(okHead, "bad act request"); err != nil {
		return err
	}
	if hasAction {
		if r.UserInitiated && !slices.Contains([]string{"back", "forward", "reload"}, r.Action) {
			return NewError(CodeInvalidArgument, "userInitiated only allows back/forward/reload")
		}
		return validateBrowserActStep(r)
	}
	if r.UserInitiated {
		return NewError(CodeInvalidArgument, "userInitiated does not allow batched steps")
	}
	if len(r.Steps) > MaxWebBrowserSteps {
		return NewError(CodeInvalidArgument, "steps exceeds max limit")
	}
	for _, step := range r.Steps {
		if len(step.Steps) > 0 || step.UserInitiated {
			return NewError(CodeInvalidArgument, "nested steps or userInitiated steps are not allowed")
		}
		if err := validateBrowserActStep(step); err != nil {
			return err
		}
	}
	return nil
}

// Validate 校验浏览器交互响应的标签、遮挡信息、执行步数、返回值与可选页快照。
func (r WebBrowserActResponse) Validate() error {
	okTab := (r.Denied && isOptID(r.TabID)) || manifestcheck.IsValidOpaqueRef(r.TabID)
	okHead := okTab && isWebURL(r.URL, false) &&
		manifestcheck.IsOptDisplayText(r.Title, MaxViewTitleRunes) && manifestcheck.IsOptDisplayText(r.Action, 64)
	okBody := isOptText(r.Message, 4096) && isWebState(r.Value, 32*1024) && isOptText(r.TargetText, 2048)
	okOcc := manifestcheck.IsOptDisplayText(r.OccludedBy, 256) && manifestcheck.IsOptDisplayText(r.OccludedSelector, 1024)
	okSteps := r.CompletedSteps >= 0 && r.TotalSteps >= 0 && r.TotalSteps <= MaxWebBrowserSteps
	var v viewCheck
	v.ok(okHead && okBody && okOcc && okSteps, "bad act response")
	v.sub(r.Page != nil, r.Page)
	checkViewSlice(&v, r.Dialogs, MaxWebBrowserDialogs)
	return v.err
}

// Validate 校验标签管理请求的操作枚举与必选 tabId 规则。
func (r WebBrowserTabsRequest) Validate() error {
	okOp := slices.Contains([]string{"list", "switch", "close", "new", "clear_session"}, r.Op)
	okTab := (r.Op != "switch" && r.Op != "close" && isOptID(r.TabID)) || manifestcheck.IsValidOpaqueRef(r.TabID)
	okAgent := manifestcheck.IsOptDisplayText(r.AgentID, 128) && manifestcheck.IsOptDisplayText(r.AgentLabel, 128)
	return viewOK(isOptID(r.SessionID) && isOptID(r.SurfaceID) && okOp && okTab && okAgent, "bad tabs request")
}

// Validate 校验标签管理响应的 20 标签上限与活跃标签状态。
func (r WebBrowserTabsResponse) Validate() error {
	var v viewCheck
	v.ok(isOptID(r.ClosedID) && r.MaxTabs >= 0 && r.MaxTabs <= MaxWebBrowserTabs, "bad tabs response")
	v.sub(r.ActiveTab != nil, r.ActiveTab)
	checkViewSlice(&v, r.Tabs, MaxWebBrowserTabs)
	return v.err
}

// Validate 校验视口调整请求的标签 ID 与视口规格。
func (r WebBrowserViewportRequest) Validate() error {
	var v viewCheck
	v.ok(isOptID(r.TabID) && manifestcheck.IsOptDisplayText(r.AgentID, 128) && manifestcheck.IsOptDisplayText(r.AgentLabel, 128), "bad tabId")
	v.sub(true, r.Viewport)
	return v.err
}

// Validate 校验截屏请求的可选 tabId、保存路径与 Agent 标识合法性。
func (r WebBrowserScreenshotRequest) Validate() error {
	ok := isOptID(r.TabID) && manifestcheck.IsOptDisplayText(r.SavePath, 1024) &&
		manifestcheck.IsOptDisplayText(r.AgentID, 128) && manifestcheck.IsOptDisplayText(r.AgentLabel, 128)
	return viewOK(ok, "bad screenshot request")
}

// Validate 校验浏览器截屏响应的标签、地址、media:// 引用与尺寸边界。
func (r WebBrowserScreenshotResponse) Validate() error {
	okMeta := manifestcheck.IsValidOpaqueRef(r.TabID) && isWebURL(r.URL, false) &&
		manifestcheck.IsOptDisplayText(r.Title, MaxViewTitleRunes) && manifestcheck.IsOptDisplayText(r.SavedPath, 1024)
	okMedia := IsSafeMediaRef(r.MediaRef) && manifestcheck.IsOptDisplayText(r.MIME, 128) &&
		isWebDims(r.Width, r.Height) && manifestcheck.IsSafeNonNegInt64(r.Bytes, MaxSafeInt)
	return viewOK(okMeta && okMedia, "bad screenshot response")
}
