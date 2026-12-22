// title_refresh.go 实现对话聊深后的过期标题触发判定、净对话采样、多语言重合度过滤与不落盘标题试算。
package workflow

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"
	"unicode"

	"plume/internal/core/llm"
	"plume/internal/core/session"
)

const (
	// TitleRefreshMaxChecks 限制单个会话生命周期内最多执行 2 次过期标题检测。
	TitleRefreshMaxChecks = 2
	// TitleRefreshFirstMinTurns 要求第 1 次检测距基准标题轮次至少再完成 3 轮对话。
	TitleRefreshFirstMinTurns = 3
	// TitleRefreshSecondMinTurns 要求第 2 次检测距第 1 次检测至少再完成 5 轮对话。
	TitleRefreshSecondMinTurns = 5
	// TitleRefreshSecondCooldown 要求第 2 次检测距第 1 次检测至少间隔 10 分钟。
	TitleRefreshSecondCooldown = 10 * time.Minute
	// TitleRefreshSnippetMaxRunes 限制送入标题试算的最近净对话文本长度（按 Unicode 码点计）。
	TitleRefreshSnippetMaxRunes = 1500
	// TitleRefreshSnippetMinRunes 限制最短有效对话文本长度，避免极短寒暄触发误判。
	TitleRefreshSnippetMinRunes = 10
	// TitleRefreshOverlapThreshold 规定仅当新旧标题词元重合度严格低于 1/3 时才判定旧标题过期。
	TitleRefreshOverlapThreshold = 1.0 / 3.0
)

var titleStopWords = map[string]bool{
	"a": true, "an": true, "and": true, "for": true, "from": true,
	"in": true, "of": true, "on": true, "the": true, "to": true, "with": true,
}

// TitleTurnSample 表示用于过期标题检测的单条人机净消息样本。
type TitleTurnSample struct {
	Mine bool
	Text string
}

// NextTitleRefreshOrdinal 根据会话标题检测状态、已完成轮数与当前时间，返回本次应执行的检查序号（1 或 2）；
// 不满足触发条件或已静音/达上限时返回 0。
func NextTitleRefreshOrdinal(st *session.TitleRefreshState, completedTurns int, now time.Time) int {
	if st != nil && st.SuggestionsOff {
		return 0
	}
	count := 0
	titleTurn := 0
	if st != nil {
		count = st.CheckCount
		titleTurn = st.TitleTurn
	}
	if count >= TitleRefreshMaxChecks {
		return 0
	}
	if completedTurns-titleTurn < TitleRefreshFirstMinTurns {
		return 0
	}
	if count == 0 {
		return 1
	}
	if completedTurns-st.LastCheckTurn < TitleRefreshSecondMinTurns {
		return 0
	}
	if now.UnixMilli()-st.LastCheckAt < TitleRefreshSecondCooldown.Milliseconds() {
		return 0
	}
	return 2
}

// BuildTitleRefreshSnippet 倒序采集最近的人机对话净文本（剥离系统提醒标签），总长截尾保留最新 maxRunes 个字符。
func BuildTitleRefreshSnippet(samples []TitleTurnSample, maxRunes int) string {
	if maxRunes <= 0 {
		maxRunes = TitleRefreshSnippetMaxRunes
	}
	var lines []string
	totalRunes := 0
	for i := len(samples) - 1; i >= 0 && totalRunes < maxRunes; i-- {
		clean := stripTitleRefreshNoise(samples[i].Text)
		if clean == "" {
			continue
		}
		prefix := "Assistant: "
		if samples[i].Mine {
			prefix = "User: "
		}
		line := prefix + clean
		lineRunes := len([]rune(line))
		lines = append(lines, line)
		totalRunes += lineRunes + 1
	}
	if len(lines) == 0 {
		return ""
	}
	for i, j := 0, len(lines)-1; i < j; i, j = i+1, j-1 {
		lines[i], lines[j] = lines[j], lines[i]
	}
	joined := strings.Join(lines, "\n")
	runes := []rune(joined)
	if len(runes) <= maxRunes {
		return joined
	}
	return strings.TrimSpace(string(runes[len(runes)-maxRunes:]))
}

func stripTitleRefreshNoise(raw string) string {
	out := stripTagBlock(raw, "<system-reminder>", "</system-reminder>")
	out = stripTagBlock(out, "<env>", "</env>")
	out = stripTagBlock(out, "<system-update>", "</system-update>")
	out = stripThinkBlocks(out)
	out = strings.TrimSpace(out)
	if out == "" {
		return ""
	}
	if strings.HasPrefix(out, "[Request interrupted") {
		return ""
	}
	return collapseSpaces(out)
}

func stripTagBlock(s, openTag, closeTag string) string {
	out := s
	for {
		lower := strings.ToLower(out)
		start := strings.Index(lower, openTag)
		if start < 0 {
			break
		}
		end := strings.Index(lower[start+len(openTag):], closeTag)
		if end < 0 {
			out = out[:start]
			break
		}
		out = out[:start] + " " + out[start+len(openTag)+end+len(closeTag):]
	}
	return out
}

// EvaluateTitleStaleness 计算当前标题与提议新标题的词元重合度，并在严格低于 1/3 时判定旧标题过期。
// 同时支持英文去停用词分词与中日韩双字 bigram 切分，互为规范子串时重合度记为 1.0。
func EvaluateTitleStaleness(currentTitle, proposedTitle string) (float64, bool) {
	if isNormalizedTitleSubstring(currentTitle, proposedTitle) {
		return 1.0, false
	}
	a := tokenizeTitle(currentTitle)
	b := tokenizeTitle(proposedTitle)
	if len(a) == 0 || len(b) == 0 {
		return 0, true
	}
	inter := 0
	for tok := range a {
		if b[tok] {
			inter++
		}
	}
	denom := min(len(a), len(b))
	overlap := float64(inter) / float64(denom)
	return overlap, overlap < TitleRefreshOverlapThreshold
}

func isNormalizedTitleSubstring(a, b string) bool {
	na := normalizeTitlePhrase(a)
	nb := normalizeTitlePhrase(b)
	if na == "" || nb == "" {
		return false
	}
	pa := " " + na + " "
	pb := " " + nb + " "
	return strings.Contains(pa, pb) || strings.Contains(pb, pa)
}

func normalizeTitlePhrase(s string) string {
	var b strings.Builder
	inSpace := false
	for _, r := range foldTitleRuneString(s) {
		if unicode.IsLetter(r) || unicode.IsDigit(r) {
			b.WriteRune(r)
			inSpace = false
			continue
		}
		if !inSpace && b.Len() > 0 {
			b.WriteByte(' ')
			inSpace = true
		}
	}
	return strings.TrimSpace(b.String())
}

func tokenizeTitle(s string) map[string]bool {
	tokens := map[string]bool{}
	var latinBuf []rune
	var cjkBuf []rune

	flushLatin := func() {
		if len(latinBuf) == 0 {
			return
		}
		word := string(latinBuf)
		latinBuf = latinBuf[:0]
		if len([]rune(word)) > 1 && !titleStopWords[word] {
			tokens[word] = true
		}
	}
	flushCJK := func() {
		if len(cjkBuf) == 0 {
			return
		}
		if len(cjkBuf) == 1 {
			tokens[string(cjkBuf)] = true
		} else {
			for i := 0; i+1 < len(cjkBuf); i++ {
				tokens[string(cjkBuf[i:i+2])] = true
			}
		}
		cjkBuf = cjkBuf[:0]
	}

	for _, r := range foldTitleRuneString(s) {
		switch {
		case isCJKTitleRune(r):
			flushLatin()
			cjkBuf = append(cjkBuf, r)
		case unicode.IsLetter(r) || unicode.IsDigit(r):
			flushCJK()
			latinBuf = append(latinBuf, r)
		default:
			flushLatin()
			flushCJK()
		}
	}
	flushLatin()
	flushCJK()
	return tokens
}

func foldTitleRuneString(s string) string {
	var b strings.Builder
	b.Grow(len(s))
	for _, r := range s {
		// 将全角 ASCII 折叠为半角，保持与 NFKC 一致的大小写与词元比对结果。
		if r >= 0xFF01 && r <= 0xFF5E {
			r -= 0xFEE0
		} else if r == 0x3000 {
			r = ' '
		}
		b.WriteRune(unicode.ToLower(r))
	}
	return b.String()
}

func isCJKTitleRune(r rune) bool {
	return unicode.In(r, unicode.Han, unicode.Hiragana, unicode.Katakana, unicode.Hangul)
}

// ProposeRefreshedTitle 基于近期对话净片段试算更贴合当前主题的会话标题（仅返回清洗后的候选标题，不落盘）。
func ProposeRefreshedTitle(
	ctx context.Context,
	model TitleModel,
	sessionID, snippet, providerID, modelID string,
	pricing *llm.ModelPricing,
	recordSpend TitleSpendRecorder,
) (string, error) {
	trimmed := strings.TrimSpace(snippet)
	if len([]rune(trimmed)) < TitleRefreshSnippetMinRunes {
		return "", nil
	}
	if model == nil {
		return "", errors.New("title refresh proposal requires a model")
	}
	if runes := []rune(trimmed); len(runes) > TitleRefreshSnippetMaxRunes {
		trimmed = string(runes[len(runes)-TitleRefreshSnippetMaxRunes:])
	}

	reqCtx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()

	promptText := "请用与下面对话相同的语言，根据最近的对话内容概括当前真正正在处理的核心主题，生成一个简短的新对话标题（6 到 18 个字，若为英文 3 到 7 个词）。只输出标题本身，不要引号、句号、前缀或任何解释。\n\n最近对话：\n" + trimmed
	history := []llm.Message{{
		Role:      llm.RoleUser,
		Content:   []llm.Content{{Type: "text", Text: promptText}},
		Timestamp: time.Now().UnixMilli(),
	}}

	var reply llm.Message
	var err error
	if rich, ok := model.(RichTitleModel); ok {
		noRetry := llm.NoRetryPolicy()
		reply, err = rich.StreamWithOptions(reqCtx, history, llm.StreamOptions{
			Thinking:  llm.ThinkingOff,
			MaxTokens: 2000,
			Retry:     &noRetry,
			SessionID: sessionID,
		}, llm.StreamCallbacks{})
	} else {
		reply, err = model.Stream(reqCtx, history, func(string) {})
	}
	if recordSpend != nil {
		spendProvider := strings.TrimSpace(providerID)
		if spendProvider == "" {
			spendProvider = reply.Provider
		}
		spendModel := strings.TrimSpace(modelID)
		if spendModel == "" {
			spendModel = reply.Model
		}
		recordSpend(ctx, sessionID, spendProvider, spendModel, pricing, reply)
	}
	if err != nil {
		return "", err
	}
	if reply.StopReason != "" && reply.StopReason != llm.StopDone {
		return "", fmt.Errorf("title refresh stopped with reason %q", reply.StopReason)
	}
	return CleanGeneratedTitle(reply.Text()), nil
}
