// peer_letter_row.go 实现对话流内的跨会话来信可折叠行，以及 <session-report> 关联会话汇报信封的解析与拆分。
package cards

import (
	"cmp"
	"encoding/json"
	"fmt"
	"html"
	"strings"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	statetranscript "plume/internal/app/state/interaction/transcript"

	"plume/internal/core/agent/delivery"
	"plume/internal/core/session"
	"plume/internal/infra/locales"
	"plume/internal/ui/atoms/action"
	"plume/internal/ui/atoms/display"
	"plume/internal/ui/atoms/primitive"
	"plume/internal/ui/tokens/icons"
	"plume/internal/ui/tokens/theme"
)

const collabChevronAnimDur = 150 * time.Millisecond

// PeerLetterSpec 描述对话流中单条跨会话来信无框过程行的元信息、正文内容与来源跳转回调。
type PeerLetterSpec struct {
	Key           string
	FromSessionID string
	FromLabel     string
	Body          string
	SentAt        time.Time
	DefaultOpen   bool
	Reduced       bool
	OnOpenSource  func(sessionID string)
}

// BuildPeerLetterRow 渲染与 DeliveryRow 对齐的无框「来自 X」跨会话来信过程行，
// 默认仅显示紧凑来源行与折叠箭头，支持展开阅读纯文本来信全文与行尾 ArrowUpRight 跳转来源会话。
func BuildPeerLetterRow(spec PeerLetterSpec) {
	c, pal := ui.Current(), theme.Reader()
	readRed := reducedReader(nil, pal, spec.Reduced)
	rawFrom := strings.TrimSpace(spec.FromLabel)
	if rawFrom == "" {
		rawFrom = strings.TrimSpace(spec.FromSessionID)
	}
	headlineFn := func() string {
		m := locales.In(c.Locale())
		lbl := rawFrom
		if lbl == "" {
			lbl = m.PeerLetterLinkedSession()
		}
		return m.PeerLetterFrom(lbl)
	}
	openTipFn := func() string {
		return locales.In(c.Locale()).PeerLetterOpenSourceTip()
	}

	rowKey := strings.TrimSpace(spec.Key)
	if rowKey == "" {
		rowKey = "peer-letter-" + spec.FromSessionID + "-" + rawFrom
	}
	bodyText := strings.TrimSpace(spec.Body)
	hasBody := bodyText != ""

	openSig, hotSig := ui.NewSignal(spec.DefaultOpen), ui.NewSignal(false)
	fgAnim := faintToMutedHoverColor(pal, hotSig)
	chevDeg := theme.AnimateToOrJump(func() float32 {
		if openSig.Get() {
			return 90
		}
		return 0
	}, ui.Animation{Duration: collabChevronAnimDur, Ease: theme.EasePlumeOut}, readRed)

	ui.Column().Key(rowKey).Style(s.Width(s.Fill)).Children(func() {
		ui.Row().Key(rowKey+"-hdr").Style(
			s.AlignSelf(s.Start), s.MaxWidth(s.Percent(100)), s.Height(24), s.Align(s.Center), s.Gap(4),
		).Children(func() {
			toggleSpec := primitive.ClickableBoxSpec{
				Key:        rowKey + "-toggle",
				Label:      headlineFn,
				Tone:       primitive.ToneBare,
				Radius:     primitive.RadiusSM,
				Height:     24,
				Padding:    s.Padding(0),
				Expanded:   openSig.Get,
				Disabled:   func() bool { return !hasBody },
				ExtraStyle: []s.Attr{s.AlignSelf(s.Start), s.MaxWidth(s.Percent(100)), theme.HoverOf(pal)},
				Children: func(_ primitive.InteractiveState) {
					ui.Row().Style(s.Align(s.Center), s.Gap(6), s.MaxWidth(s.Percent(100))).Children(func() {
						ui.Icon(icons.MessagesSquare).Style(
							s.Width(13), s.Height(13), s.TextColor(fgAnim.Get), s.Shrink(0),
						)
						ui.Text(headlineFn).Style(
							s.FontSize(13),
							s.TextColor(func() s.Color {
								if openSig.Get() {
									return pal.Get().Ink
								}
								return fgAnim.Get()
							}),
							s.SingleLine(true), s.Ellipsis("…"), s.Shrink(1), s.MinWidth(0),
						)
						if hasBody {
							ui.Icon(icons.Chevron).Key(rowKey+"-chev").Style(
								s.Width(12), s.Height(12), s.Shrink(0),
								s.TextColor(func() s.Color { return fgAnim.Get().Alpha(0.80) }),
								ui.LivePose(func() s.Transform { return s.Transform{Rotate: chevDeg.Get()} }),
							)
						}
					})
				},
			}
			var onFocus func(bool)
			if hasBody {
				toggleSpec.OnHover, onFocus = makeHotStateHandlers(hotSig)
				toggleSpec.OnClick = func() { openSig.Set(!openSig.Peek()) }
			}
			toggle := primitive.ClickableBox(toggleSpec)
			if onFocus != nil {
				toggle.OnFocus(onFocus)
			}

			if spec.OnOpenSource != nil && strings.TrimSpace(spec.FromSessionID) != "" {
				targetID, curP := strings.TrimSpace(spec.FromSessionID), pal.Peek()
				action.IconButton(action.IconSpec{
					Key:      rowKey + "-jump",
					Icon:     icons.ArrowUpRight,
					Label:    openTipFn,
					Tooltip:  openTipFn,
					Size:     20,
					IconSize: 12,
					Radius:   curP.RSM,
					OnClick:  func() { spec.OnOpenSource(targetID) },
				})
			}
		})

		if hasBody {
			display.CollapseDynamic(rowKey+"-body", openSig, readRed, func() {
				ui.Box().Key(rowKey+"-body-inner").Style(
					s.Width(s.Fill), s.Margin(6, 0, 0, 0),
					s.BorderWidth(0, 0, 0, 2), s.BorderColor(s.Palette.Border), s.Padding(0, 0, 0, 12),
				).Children(func() {
					ui.Text(bodyText).Style(s.FontSize(13), s.LineHeight(1.5), s.TextColor(s.Palette.TextMuted)).Selectable()
				})
			})
		}
	})
}

// ExtractPeerLetterSpecs 将单封或多封跨会话来信记录拆分为可逐行渲染的 PeerLetterSpec 列表，
// 自动剥离 PeerLetterLead 抬头与每封信的 "From ...:" 信头以还原纯净正文。
func ExtractPeerLetterSpecs(
	baseKey string,
	peer *session.RecordPeerMeta,
	rawBody string,
	sentAt time.Time,
	reduced bool,
	onOpenSource func(string),
) []PeerLetterSpec {
	if peer == nil || len(peer.Letters) == 0 {
		return nil
	}
	bodies := parsePeerLetterBodies(rawBody, peer.Letters)
	out := make([]PeerLetterSpec, 0, len(peer.Letters))
	for i, ltr := range peer.Letters {
		rowKey := baseKey
		if len(peer.Letters) > 1 {
			rowKey = fmt.Sprintf("%s-l%d", baseKey, i)
		}
		out = append(out, PeerLetterSpec{
			Key:           rowKey,
			FromSessionID: strings.TrimSpace(ltr.FromSessionID),
			FromLabel:     strings.TrimSpace(ltr.FromLabel),
			Body:          bodies[i],
			SentAt:        sentAt,
			Reduced:       reduced,
			OnOpenSource:  onOpenSource,
		})
	}
	return out
}

// BuildPeerLetterGroup 渲染单封或同批多封跨会话来信折叠行。
func BuildPeerLetterGroup(baseKey string, specs []PeerLetterSpec) {
	if len(specs) == 0 {
		return
	}
	if len(specs) == 1 {
		BuildPeerLetterRow(specs[0])
		return
	}
	ui.Column().Key(baseKey+"-multi").Style(s.Width(s.Fill), s.Gap(4)).Children(func() {
		for _, sp := range specs {
			BuildPeerLetterRow(sp)
		}
	})
}

func parsePeerLetterBodies(rawBody string, letters []session.RecordPeerLetter) []string {
	bodies := make([]string, len(letters))
	section := strings.TrimSpace(rawBody)
	if idx := strings.Index(section, delivery.PeerLetterLead); idx >= 0 {
		section = strings.TrimSpace(section[idx+len(delivery.PeerLetterLead):])
	}
	if section == "" {
		return bodies
	}

	type headerMatch struct {
		start     int
		bodyStart int
		found     bool
	}
	matches := make([]headerMatch, len(letters))
	searchFrom := 0
	foundCount := 0
	for i, ltr := range letters {
		sender := cmp.Or(strings.TrimSpace(ltr.FromLabel), strings.TrimSpace(ltr.FromSessionID), "peer")
		if st, bs, ok := findPeerLetterHeader(section, searchFrom, sender, strings.TrimSpace(ltr.FromSessionID)); ok {
			matches[i] = headerMatch{start: st, bodyStart: bs, found: true}
			searchFrom = bs
			foundCount++
		}
	}
	if foundCount == 0 {
		bodies[0] = section
		return bodies
	}
	for i := range matches {
		if !matches[i].found {
			continue
		}
		end := len(section)
		for j := i + 1; j < len(matches); j++ {
			if matches[j].found {
				end = matches[j].start
				break
			}
		}
		if matches[i].bodyStart <= end {
			bodies[i] = strings.TrimSpace(section[matches[i].bodyStart:end])
		}
	}
	return bodies
}

func findPeerLetterHeader(section string, from int, sender, fromSessionID string) (start, bodyStart int, ok bool) {
	prefix := "From " + sender
	pos := from
	for pos <= len(section) {
		lineEnd := strings.IndexByte(section[pos:], '\n')
		var line string
		nextPos := len(section) + 1
		if lineEnd >= 0 {
			line = section[pos : pos+lineEnd]
			nextPos = pos + lineEnd + 1
		} else {
			line = section[pos:]
		}
		trimmed := strings.TrimSpace(line)
		if strings.HasPrefix(trimmed, prefix) && strings.HasSuffix(trimmed, ":") {
			rest := strings.TrimSuffix(strings.TrimPrefix(trimmed, prefix), ":")
			sessionTag := ""
			if fromSessionID != "" && fromSessionID != sender {
				sessionTag = " (session " + fromSessionID + ")"
			}
			if rest == "" || (sessionTag != "" && strings.HasPrefix(rest, sessionTag)) || strings.HasPrefix(rest, " [cwd:") {
				bs := nextPos
				if bs > len(section) {
					bs = len(section)
				}
				return pos, bs, true
			}
		}
		if lineEnd < 0 {
			break
		}
		pos = nextPos
	}
	return 0, 0, false
}

// IsSpawnedReportDelivery 报告无 Delivery 元数据的历史消息是否为包装成 <session-report> 的关联会话后台汇报，
// 防止因旧版队列丢失元数据而在消息流右侧误绘成用户气泡。
func IsSpawnedReportDelivery(m *statetranscript.ChatMessage) bool {
	if m == nil || !m.Mine || m.Peer != nil || len(m.Images) > 0 || len(m.FileRefs) > 0 {
		return false
	}
	_, _, ok := StripSpawnedReportEnvelope(m.Text)
	return ok
}

// ParsedSpawnedReport 表示从 <session-report> 包装中解析出的单条独立会话汇报。
type ParsedSpawnedReport struct {
	SessionID string
	Name      string
	Title     string
	Status    string
	Body      string
}

const spawnedReportEmptyBody = "（它没有留下回复。）"

func normalizeSpawnedReportStatus(status string) string {
	switch strings.ToLower(strings.TrimSpace(status)) {
	case "failed", "error", "max_turns", "stalled", "incomplete":
		return "failed"
	default:
		return "done"
	}
}

// ParseSpawnedReportEnvelope 剥离安全边界头、汇报抬头与尾注，逐条解析全部 <session-report> 块。
func ParseSpawnedReportEnvelope(raw string) ([]ParsedSpawnedReport, bool) {
	rest := strings.TrimSpace(raw)
	if rest == "" {
		return nil, false
	}
	if strings.HasPrefix(rest, delivery.DeliveredHeader) {
		rest = strings.TrimSpace(strings.TrimPrefix(rest, delivery.DeliveredHeader))
	}
	if strings.HasPrefix(rest, delivery.SpawnedReportHead) {
		rest = strings.TrimSpace(strings.TrimPrefix(rest, delivery.SpawnedReportHead))
	}
	if !strings.HasPrefix(rest, "<session-report") {
		return nil, false
	}
	var out []ParsedSpawnedReport
	for strings.HasPrefix(rest, "<session-report") {
		gt := strings.IndexByte(rest, '>')
		if gt < 0 {
			return nil, false
		}
		attrs := rest[len("<session-report"):gt]
		afterOpen := rest[gt+1:]
		closeIdx := strings.Index(afterOpen, "</session-report>")
		if closeIdx < 0 {
			return nil, false
		}
		inner := strings.TrimSpace(afterOpen[:closeIdx])
		if inner == spawnedReportEmptyBody {
			inner = ""
		}
		out = append(out, ParsedSpawnedReport{
			SessionID: html.UnescapeString(delivery.ExtractQuotedAttr(attrs, "id")),
			Name:      html.UnescapeString(delivery.ExtractQuotedAttr(attrs, "name")),
			Title:     html.UnescapeString(delivery.ExtractQuotedAttr(attrs, "title")),
			Status:    strings.TrimSpace(delivery.ExtractQuotedAttr(attrs, "status")),
			Body:      inner,
		})
		rest = strings.TrimSpace(afterOpen[closeIdx+len("</session-report>"):])
	}
	return out, len(out) > 0
}

// StripSpawnedReportEnvelope 剥离后台投递安全边界头与 <session-report> 包装，返回首条标题与合并正文。
func StripSpawnedReportEnvelope(raw string) (title, body string, ok bool) {
	items, ok := ParseSpawnedReportEnvelope(raw)
	if !ok {
		return "", "", false
	}
	var parts []string
	for _, it := range items {
		if title == "" && it.Title != "" {
			title = it.Title
		}
		if it.Body != "" {
			parts = append(parts, it.Body)
		}
	}
	return title, strings.Join(parts, "\n\n"), true
}

type spawnedReportEntry struct {
	SessionID  string `json:"sessionId"`
	Name       string `json:"name"`
	Title      string `json:"title"`
	Status     string `json:"status"`
	Incomplete bool   `json:"incomplete"`
	Body       string `json:"body"`
}

func spawnedRowsFromEntries(base DeliveryRowSpec, entries []spawnedReportEntry) []DeliveryRowSpec {
	out := make([]DeliveryRowSpec, 0, len(entries))
	for i, r := range entries {
		sp := base
		sp.Key = fmt.Sprintf("%s-r%d", base.Key, i)
		sp.DeliveryKind = "spawned_report"
		sp.SourceSession = strings.TrimSpace(r.SessionID)
		sp.Title = strings.TrimSpace(r.Title)
		if sp.Title == "" {
			sp.Title = strings.TrimSpace(r.Name)
		}
		sp.Summary = sp.Title
		sp.Status = normalizeSpawnedReportStatus(r.Status)
		sp.Body = strings.TrimSpace(r.Body)
		if r.Incomplete {
			sp.Status = "failed"
		}
		out = append(out, sp)
	}
	return out
}

type offerAnswerEntry struct {
	OfferID string `json:"offerId"`
	Title   string `json:"title"`
	Status  string `json:"status"`
}

func answerRowsFromEntries(base DeliveryRowSpec, entries []offerAnswerEntry) []DeliveryRowSpec {
	out := make([]DeliveryRowSpec, 0, len(entries))
	for i, r := range entries {
		sp := base
		sp.Key = fmt.Sprintf("%s-a%d", base.Key, i)
		sp.DeliveryKind = delivery.OfferAnswerKind
		sp.ToolCallID = strings.TrimSpace(r.OfferID)
		sp.Status = strings.TrimSpace(r.Status)
		sp.Title = strings.TrimSpace(r.Title)
		sp.Summary = sp.Title
		sp.SourceSession, sp.Body, sp.Details = "", "", nil
		out = append(out, sp)
	}
	return out
}

// ExtractSpawnedReportSpecs 将含多条回报的投递拆分为独立 DeliveryRowSpec 列表：独立会话汇报和询问答复每条一行；
// 几种来源同批送达时，先列子智能体结果，再列答复，最后逐行列出汇报。
func ExtractSpawnedReportSpecs(base DeliveryRowSpec, rawBody string) []DeliveryRowSpec {
	var det struct {
		Reports []spawnedReportEntry `json:"reports"`
		Spawned []spawnedReportEntry `json:"spawned"`
		Answers []offerAnswerEntry   `json:"answers"`
	}
	if len(base.Details) > 0 && json.Unmarshal(base.Details, &det) != nil {
		det.Reports, det.Spawned, det.Answers = nil, nil, nil
	}
	if base.DeliveryKind != "" && base.DeliveryKind != "spawned_report" {
		var out []DeliveryRowSpec
		if base.DeliveryKind != delivery.OfferAnswerKind || len(det.Answers) == 0 {
			out = append(out, base)
		}
		out = append(out, answerRowsFromEntries(base, det.Answers)...)
		return append(out, spawnedRowsFromEntries(base, det.Spawned)...)
	}
	if len(det.Reports) > 0 {
		return spawnedRowsFromEntries(base, det.Reports)
	}
	if parsed, ok := ParseSpawnedReportEnvelope(rawBody); ok {
		out := make([]DeliveryRowSpec, 0, len(parsed))
		for i, r := range parsed {
			sp := base
			if len(parsed) > 1 {
				sp.Key = fmt.Sprintf("%s-r%d", base.Key, i)
			}
			sp.DeliveryKind, sp.Body = "spawned_report", r.Body
			if sp.SourceSession == "" || len(parsed) > 1 {
				sp.SourceSession = strings.TrimSpace(r.SessionID)
			}
			if t := strings.TrimSpace(r.Title); t != "" {
				sp.Title = t
			} else if n := strings.TrimSpace(r.Name); n != "" {
				sp.Title = n
			}
			if sp.Title != "" && (sp.Summary == "" || len(parsed) > 1) {
				sp.Summary = sp.Title
			}
			if r.Status != "" {
				sp.Status = normalizeSpawnedReportStatus(r.Status)
			} else if sp.Status == "" {
				sp.Status = "done"
			}
			out = append(out, sp)
		}
		return out
	}
	return []DeliveryRowSpec{base}
}

// WatchIntervalTicker 在 activeFn 为 true 时按固定间隔触发 onTick，activeFn 变 false 或作用域卸载时自动停表。
func WatchIntervalTicker(c *ui.Context, interval time.Duration, activeFn, keepGoing func() bool, onTick func(time.Time)) {
	var cancel, arm func()
	stop := func() { cancelFn(&cancel) }
	arm = func() {
		if cancel != nil {
			return
		}
		cancel = c.After(interval, func() {
			cancel = nil
			if keepGoing == nil || keepGoing() {
				onTick(c.Now())
				if keepGoing == nil || keepGoing() {
					arm()
				}
			}
		})
	}
	ui.OnCleanup(stop)
	ui.Watch(activeFn, func(active, _ bool) {
		if active {
			arm()
		} else {
			stop()
		}
	})
}
