// serp_sample.go 判断后台搜索页的一次取样能不能当成结果：识别人机验证、核对是不是这次搜索的结果页、处理空结果。
package search

import (
	"cmp"
	"encoding/json"
	"fmt"
	"net/url"
	"strings"

	webpage "plume/internal/app/desktop/bridge/web/page"
	"plume/internal/app/state/kit/browserdata"
	"plume/internal/core/agent/runtime/websearch"
)

type serpEvalPayload struct {
	Ready       bool                     `json:"ready"`
	ReadyState  string                   `json:"readyState"`
	Engine      string                   `json:"engine"`
	URL         string                   `json:"url"`
	Title       string                   `json:"title"`
	Answer      string                   `json:"answer"`
	Sources     []websearch.SearchSource `json:"sources"`
	WallSignals browserdata.WallSignals  `json:"wallSignals"`
}

// serpSampler 承载一次搜索的取样状态。槽位是复用的，只有确认停在这次搜索的结果页上才取内容。
type serpSampler struct {
	pol           *slotNavPolicy
	query         string
	onWall        func(rawURL string)
	last          websearch.SearchResult
	emptyComplete int
}

func (s *serpSampler) inspect(raw string, finishedOnce, loading bool) (websearch.SearchResult, bool, error) {
	var parsed serpEvalPayload
	if json.Unmarshal([]byte(raw), &parsed) != nil || webpage.IsBlankOrUncommittedURL(parsed.URL) {
		return websearch.SearchResult{}, false, nil
	}
	if wall := browserdata.DetectWall(parsed.WallSignals); wall.Wall != browserdata.WallNone {
		if s.onWall != nil {
			s.onWall(parsed.URL)
		}
		return websearch.SearchResult{}, true, &websearch.SearchError{
			Code:    websearch.ErrCodeRateLimited,
			Message: fmt.Sprintf("搜索引擎触发了人机验证（%s），请在右侧内置浏览器完成验证后重试。", cmp.Or(strings.TrimSpace(wall.Provider), "Verification")),
		}
	}
	if isExpectedSERP(s.pol, parsed.URL, s.query) {
		s.last = websearch.SearchResult{Content: strings.TrimSpace(parsed.Answer), Sources: parsed.Sources}
		if hasSearchContent(s.last) {
			return s.last, true, nil
		}
	}
	if finishedOnce && parsed.ReadyState == "complete" && !loading {
		s.emptyComplete++
		if s.emptyComplete >= 4 {
			return websearch.SearchResult{}, true, nil
		}
	}
	return websearch.SearchResult{}, false, nil
}

func (s *serpSampler) onTimeout() (websearch.SearchResult, bool) {
	return s.last, hasSearchContent(s.last)
}

func hasSearchContent(res websearch.SearchResult) bool {
	return len(res.Sources) > 0 || res.Content != ""
}

// isExpectedSERP 核对页面是不是这次搜索的结果页：主机属于当前搜索引擎，且网址里带着同一个查询词。
func isExpectedSERP(pol *slotNavPolicy, rawURL, query string) bool {
	_, _, host, ok := webpage.NormalizeOrigin(rawURL)
	if !ok || pol == nil || !webpage.IsAllowedEngineHost(pol.engineID, pol.origin, host) {
		return false
	}
	if !browserdata.IsBuiltinSearchEngine(pol.engineID) {
		// 因为用户自己添加的搜索引擎怎么改写网址无从得知，所以只核对主机。
		return true
	}
	u, err := url.Parse(rawURL)
	if err != nil {
		return false
	}
	want := foldSearchQuery(query)
	for _, values := range u.Query() {
		for _, v := range values {
			if foldSearchQuery(v) == want {
				return true
			}
		}
	}
	return false
}

func foldSearchQuery(s string) string {
	return strings.ToLower(strings.Join(strings.Fields(s), " "))
}
