// app_types.go 定义聊天消息、草稿引用、重试记录、图片灯箱、会话视图与模型工厂等核心视图模型。
package app

import (
	"context"
	"fmt"
	"path/filepath"
	"strings"
	"time"

	"github.com/egoist/mygo/ui"

	"plume/internal/agent"
	"plume/internal/llm"
	"plume/internal/magpie"
	"plume/internal/markdown"
	"plume/internal/session"
	envview "plume/internal/view/environment"
)

// chatMessage 是对话里画出来的一条消息。
type chatMessage struct {
	id   int
	seq  int
	mine bool
	text string
	// thinking 存模型的思考过程；thinkingOpen 控制展开/折叠，默认收起（对齐旧 Plume ThinkingBlock）。
	thinking           string
	thinkingOpen       bool
	thinkingStartedAt  time.Time
	thinkingDurationMs int64
	thinkingScroll     ui.ScrollState
	thinkingPinned     bool
	// bubbleExpanded 控制超长用户消息（>14 行）折叠展开状态；以下字段缓存测字高度避免每帧重测。
	bubbleExpanded     bool
	bubbleMeasureText  string
	bubbleMeasureWidth float32
	bubbleMeasureSize  float32
	bubbleMeasuredH    float32
	// inlineEditing 与 inlineEditDraft 承载用户气泡原地编辑状态（对齐旧 Plume MessageEditor）。
	inlineEditing    bool
	inlineEditDraft  string
	inlineEditHandle ui.Handle
	inlineEditFocus  bool
	// images 存用户消息附带的图片块；fileRefs 存本地文件附件来源路径。
	images   []llm.Content
	fileRefs []llm.FileAttachment
	// toolCalls 存这一步助手调用的工具和配对结果；toolImages 存配对工具结果返回的图片块；toolsExpanded 保留向后兼容。
	toolCalls     []*toolCallEntry
	toolImages    []llm.Content
	toolsExpanded bool
	// done 为假时回复还在流，用 markdown.Stream 画。
	done bool
	// pace 是这条回复每个字的放出时间线（对齐旧 Plume stream-pace.ts），换会话、重挂后接着原时间线演。
	pace *streamPace
	// streamed 标记回复经历过流式输出；replyRevealedOnce 在末尾完全淡入后置真，
	// 随后长回复自动切为块级虚拟化行，不影响流式释字与追高动效。
	streamed          bool
	replyRevealedOnce bool
	replyChunksText   string
	replyChunks       *markdown.PreparedDocument
	// stopped、failed 说明回复怎么结束的，画在回复下面。
	stopped        bool
	failed         string
	failedHint     string
	failedExpanded bool

	// retry 在请求重试等待期间非空，retries 保留本步完整重试留痕（对齐旧 Plume HiccupRow）。
	retry         *llm.RetryNotice
	retryExpanded bool
	retries       []*retryEntry

	createdAt time.Time
	// sentAt 非零时是刚发出的气泡，播一次入场动效；从会话库读出来的没有。
	sentAt time.Time
	// 这一轮的计时，驱动运行行和回复下面的耗时；写入会话库后重启依然保留。
	startedAt    time.Time
	firstWordAt  time.Time
	finishedAt   time.Time
	outputTokens int
	usage        *llm.Usage
	copiedUntil  time.Time

	// runStartedAt 供运行行按视图时钟 c.Now 计本轮耗时（历史与单测可直接预设）。
	runStartedAt time.Time
	// progressAt 记录本条流式消息最近一次收到文本或思考增量的时间，供文件签 300ms 停等窗使用。
	progressAt time.Time
}

// turnRunMetrics 追踪整轮对话的运行行状态（跨多步工具调用保持连续，对齐旧 Plume RunningIndicator）。
type turnRunMetrics struct {
	turnKey      int
	startedAt    time.Time
	progressStep int
	progressLen  int
	progressAt   time.Time
	seenProgress bool
	proseMsgID   int
	proseLen     int
	proseAt      time.Time
	rateSamples  []rateSample
	liveRate     float64
	arrivals     []textArrival
	traceMsgID   int
	traceChars   int
}

// draftQuote 是输入框上方挂着的一条对话引用（对齐旧 Plume DraftQuote）。
type draftQuote struct {
	id     string
	text   string
	from   string // "user" | "assistant"
	handle ui.Handle
}

// retryEntry 记录一次请求波动的完整生命周期（对齐旧 Plume HiccupRow）。
type retryEntry struct {
	outcome  string // "waiting" | "recovered" | "stopped" | "gave_up"
	attempt  int
	maxTries int
	reason   string
	detail   string
	hint     string // "check-key" | "check-model" | ""
	repeated int
	deadline time.Time
	expanded bool
}

// lightboxImage 是全屏看图器中的一张图片。
type lightboxImage struct {
	title string
	path  string
	// Markdown 图片非空时保存 workspace 根目录，每次读取前重新校验。
	root string
	// data 为可选的 base64 内联图片数据（如仅携带 Data 的工具结果图片）。
	data string
}

type imageLightboxState struct {
	images      []lightboxImage
	index       int
	scale       float32
	offsetX     float32
	offsetY     float32
	copiedUntil time.Time
}

// sessionDraft 保存某个会话输入框里未发出的草稿状态，切换会话不丢。
type sessionDraft struct {
	text        string
	attachments []pendingAttachment
	quotes      []draftQuote
}

// pendingModelResend 保存连接中/重试期间确认切换模型后的原位截断重发载荷，避免误入队列或丢失图片附件。
type pendingModelResend struct {
	msgID   int
	seq     int
	text    string
	images  []llm.Content
	modelID string
}

// sessionView 是一个打开过的会话：消息、队列、在不在跑、滚到哪里。
type sessionView struct {
	// id 为空时是还没存进会话库的新对话。
	id string
	// viewKey 是稳定的界面节点 key，避免新对话 adoptDraft 拿到正式 id 时重建整棵转录树。
	viewKey    string
	messages   []*chatMessage
	queue      []session.QueueItem
	loading    bool
	truncating bool
	// disposed 为真表示该会话视图已被删除或被切项目弃置，禁止在途回调再次重启新轮或复活会话。
	disposed bool
	// cancel 不为 nil 时有一轮在跑，调用它停下这一轮。
	cancel context.CancelFunc
	// titleCancel 在删除或弃置会话时取消后台自动标题请求，正常首轮收尾时不取消它。
	titleCancel context.CancelFunc
	// pendingSendNow 在用户点「现在就发」打断当前轮后立刻接着发出。
	pendingSendNow *session.QueueItem
	// pendingResend 在连接/等重试期间确认切换模型后，等待旧轮收尾并原位截断重发。
	pendingResend *pendingModelResend

	listState   ui.ListState
	scrollState ui.ScrollState
	// followFlow 跟踪流式长高速率并驱动速率自适应临界阻尼跟底弹簧（对齐 Electron useFollowBottom.ts）。
	followFlow transcriptFollowFlow
	// returning 为真时正在执行点「回到底部」后的 420ms 平滑滑行。
	returning   bool
	returnEndAt time.Time
	returnGoal  float32
	// holdUntil 之前转录不跟随底部：读者刚点开、收起了里面的一段，眼前这块留在原处（对齐旧 Plume useFollowBottom HOLD_MS）。
	holdUntil time.Time
	// slack 是贴底收起时垫在转录末尾的空白：内容变短、下面又没东西往上补时，整页不跟着往下掉。
	// 往上滚、新内容进来都让它缩，回到底部时撤掉（对齐旧 Plume useFollowBottom slackRef）。
	slack float32
	// unreadWhileAway 记录用户滚离底部后新到的回复片段/消息，用于回到底部按钮右上角提示点。
	unreadWhileAway int
	// groupExpanded 按工具组/思考块稳定 key 记住开合状态（对齐旧 Plume useTranscriptDisclosure）。
	groupExpanded map[string]bool
	// 左侧放大镜式问题导航状态（对齐旧 Plume QuestionNav）。
	qnavHovered   int
	qnavCenter    int
	qnavEngaged   bool
	qnavDismissed bool
	qnavKeyboard  bool
	qnavLastCount int
	// 排队条拖拽换位状态。
	queueDragID     string
	queueDragFrom   int
	queueDragTo     int
	queueDragStartY float32
	queueDragDeltaY float32
	queueDragging   bool
	// 最近完成的工具名与完成时间（供运行行在 2s 内延续语境，对齐 TOOL_HOLD_MS）。
	lastToolName       string
	lastToolSummary    string
	lastToolFinishedAt time.Time
	// turnRun 承载当前活跃回合的运行行速率、心电图与静默计时状态。
	turnRun turnRunMetrics
	// touchedFiles 记录本会话工具访问过的文件路径，供 Markdown 文件芯片快路径判定。
	touchedFiles map[string]bool
	// selQuote 跟踪消息流划词「引用到输入框」浮条的指针锚点与显隐状态。
	selQuote selectionQuoteState
	// transcriptCache 按轻量签名缓存 buildTranscriptItems 结果，避免每帧全量扫描历史消息与重算回合统计。
	transcriptCacheValid bool
	transcriptCacheSig   uint64
	transcriptCacheCount int
	transcriptCacheItems []transcriptItem
}

// uiKey 返回当前 sessionView 在转录列表与滚动条上的稳定 key：
// 同一新对话从草稿落盘拿到正式 id 时保持不变，切换不同 sessionView 时变化。
func (v *sessionView) uiKey() string {
	if v == nil {
		return ""
	}
	if v.viewKey == "" {
		if v.id != "" {
			v.viewKey = v.id
		} else {
			v.viewKey = fmt.Sprintf("draft-%p", v)
		}
	}
	return v.viewKey
}

type revertConfirmState struct {
	sessionID string
	seq       int
	preview   string
	restore   string
}

// modelFactory 按网关和模型 id 给出一轮用的模型，测试里换成假的。
type modelFactory func(gateway magpie.Gateway, modelID string) agent.Model

func anthropicModel(gateway magpie.Gateway, modelID string) agent.Model {
	api := llm.APIFormat(gateway.API)
	if api == llm.APIOpenAIResponses || api == llm.APIOpenAIChat {
		return llm.NewProviderClient(llm.ProviderConfig{
			ID:      "magpie",
			Name:    "Magpie",
			API:     api,
			BaseURL: gateway.BaseURL,
			APIKey:  gateway.APIKey,
			Enabled: true,
		}, modelID, llm.DefaultMaxOutputTokens, nil)
	}
	// Magpie 的网关替 Chat Completions、Responses、Anthropic Messages 都做翻译，默认走 Messages 协议。
	return llm.NewAnthropic(llm.AnthropicConfig{BaseURL: gateway.BaseURL, APIKey: gateway.APIKey, Model: modelID, Provider: "magpie"})
}

func closeThinkingTimer(msg *chatMessage) {
	if msg != nil && !msg.thinkingStartedAt.IsZero() && msg.thinkingDurationMs == 0 {
		msg.thinkingDurationMs = max(int64(1), time.Since(msg.thinkingStartedAt).Milliseconds())
	}
}

// extractFileAttachmentRefs 从待发送附件列表中提取去重后的本地文件来源路径，用于随用户消息落盘与环境卡片引用展示。
func extractFileAttachmentRefs(atts []pendingAttachment) []llm.FileAttachment {
	if len(atts) == 0 {
		return nil
	}
	seen := make(map[string]struct{}, len(atts))
	var refs []llm.FileAttachment
	for _, att := range atts {
		if att.isImage {
			continue
		}
		p := strings.TrimSpace(att.sourcePath)
		if p == "" {
			continue
		}
		p = filepath.Clean(p)
		if _, dup := seen[p]; dup {
			continue
		}
		seen[p] = struct{}{}
		name := strings.TrimSpace(att.name)
		if name == "" {
			name = filepath.Base(p)
		}
		refs = append(refs, llm.FileAttachment{Name: name, Path: p})
	}
	return refs
}

// populateEnvironmentRefHost 从当前会话消息流按序去重采集文件引用与图片缩略图（零同步磁盘 I/O）并挂接预览/灯箱回调。
func (a *app) populateEnvironmentRefHost(c *ui.Context, host *envview.Host, view *sessionView) {
	if host == nil || view == nil || len(view.messages) == 0 {
		return
	}
	seenFiles := make(map[string]struct{})
	seenImages := make(map[string]struct{})
	var refFiles []envview.ReferenceFile
	var refImages []envview.ReferenceImage
	var dedupedImages []llm.Content

	addImage := func(img llm.Content) {
		path, data := strings.TrimSpace(img.Path), strings.TrimSpace(img.Data)
		key := path
		if key == "" {
			key = data
		}
		if key == "" {
			return
		}
		if _, dup := seenImages[key]; dup {
			return
		}
		seenImages[key] = struct{}{}
		var bmp *ui.Bitmap
		if path != "" {
			bmp, _ = a.mediaThumbBitmapState(path, mediaThumbSmallMax)
		} else {
			bmp, _ = a.inlineImageBitmapState(data)
		}
		refImages = append(refImages, envview.ReferenceImage{Key: key, Bitmap: bmp})
		dedupedImages = append(dedupedImages, img)
	}

	for _, msg := range view.messages {
		if msg == nil {
			continue
		}
		if msg.mine {
			for _, f := range msg.fileRefs {
				p := strings.TrimSpace(f.Path)
				if p == "" {
					continue
				}
				if _, dup := seenFiles[p]; dup {
					continue
				}
				seenFiles[p] = struct{}{}
				name := strings.TrimSpace(f.Name)
				if name == "" {
					name = filepath.Base(p)
				}
				refFiles = append(refFiles, envview.ReferenceFile{Name: name, Path: p})
			}
			for _, img := range msg.images {
				addImage(img)
			}
		}
		for _, img := range msg.toolImages {
			addImage(img)
		}
	}

	host.RefFiles = refFiles
	host.RefImages = refImages
	if len(refFiles) > 0 {
		host.OnOpenFile = func(path string) { a.openFilePreview(c, path) }
	}
	if len(dedupedImages) > 0 {
		host.OnOpenImage = func(index int) { a.openContentImagesLightbox(c, dedupedImages, index) }
	}
}
