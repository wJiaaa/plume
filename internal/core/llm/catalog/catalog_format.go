// catalog_format.go 定义模型目录的数据格式（与 Electron 版 schema 3 一致）、整份校验，以及把 pi 原始目录压成该格式。
package catalog

import (
	"encoding/json"
	"errors"
	"fmt"
	"plume/internal/core/llm"
	"sort"
	"strings"
	"time"
)

// ModelCatalogURL 是唯一的目录来源：pi 的公开模型目录。
const ModelCatalogURL = "https://pi.dev/api/models"

const catalogSchema = 3

// CatalogModel 是目录里的一个模型条目：上限、能力、端点与参考价格（美元/百万 token）。
type CatalogModel struct {
	ID               string            `json:"id"`
	Name             string            `json:"name"`
	BaseURL          string            `json:"baseUrl"`
	ContextWindow    int               `json:"contextWindow"`
	MaxOutputTokens  int               `json:"maxOutputTokens"`
	SupportsThinking bool              `json:"supportsThinking"`
	ThinkingLevels   []string          `json:"thinkingLevels,omitempty"`
	SupportsImages   bool              `json:"supportsImages"`
	InputPrice       *float64          `json:"inputPrice,omitempty"`
	OutputPrice      *float64          `json:"outputPrice,omitempty"`
	CacheReadPrice   *float64          `json:"cacheReadPrice,omitempty"`
	CacheWritePrice  *float64          `json:"cacheWritePrice,omitempty"`
	Tiers            []llm.PricingTier `json:"tiers,omitempty"`
}

// CatalogProvider 是目录里的一个上游供应商及其模型。
type CatalogProvider struct {
	ID     string         `json:"id"`
	Models []CatalogModel `json:"models"`
}

// CatalogSource 记录目录来源与版本；UpdatedAt 用于判断远程目录是否比当前的新。
type CatalogSource struct {
	Name      string `json:"name"`
	URL       string `json:"url"`
	Revision  string `json:"revision"`
	UpdatedAt string `json:"updatedAt"`
}

// CatalogDocument 是一整份模型目录。
type CatalogDocument struct {
	Schema    int               `json:"schema"`
	Source    CatalogSource     `json:"source"`
	Providers []CatalogProvider `json:"providers"`
}

// UpdatedTime 解析 Source.UpdatedAt；校验过的目录一定能解析。
func (d CatalogDocument) UpdatedTime() time.Time {
	t, _ := time.Parse(time.RFC3339Nano, d.Source.UpdatedAt) // ParseCatalog 已保证格式合法
	return t
}

// ModelCount 返回目录里的模型总数。
func (d CatalogDocument) ModelCount() int {
	n := 0
	for _, p := range d.Providers {
		n += len(p.Models)
	}
	return n
}

// ParseCatalog 解析并整份校验一份目录；任何条目不合法都整份拒绝，不会半套生效。
func ParseCatalog(raw []byte) (CatalogDocument, error) {
	var doc CatalogDocument
	if err := json.Unmarshal(raw, &doc); err != nil {
		return CatalogDocument{}, err
	}
	if err := validateCatalog(doc); err != nil {
		return CatalogDocument{}, err
	}
	return doc, nil
}

func validateCatalog(doc CatalogDocument) error {
	if doc.Schema != catalogSchema {
		return errors.New("unsupported model catalog schema")
	}
	if doc.Source.Revision == "" {
		return errors.New("model catalog has no revision")
	}
	if _, err := time.Parse(time.RFC3339Nano, doc.Source.UpdatedAt); err != nil {
		return errors.New("model catalog has no valid updatedAt")
	}
	if len(doc.Providers) == 0 {
		return errors.New("model catalog is empty")
	}
	for _, p := range doc.Providers {
		if p.ID == "" {
			return errors.New("model catalog provider has no id")
		}
		for _, m := range p.Models {
			if m.ID == "" || m.ContextWindow <= 0 || m.MaxOutputTokens <= 0 || !validPrices(m) {
				return fmt.Errorf("invalid model catalog entry %s/%s", p.ID, m.ID)
			}
		}
	}
	return nil
}

func validPrices(m CatalogModel) bool {
	for _, v := range []*float64{m.InputPrice, m.OutputPrice, m.CacheReadPrice, m.CacheWritePrice} {
		if v != nil && *v < 0 {
			return false
		}
	}
	return true
}

// piLevels 是 pi 认的思考档位，从浅到深。
var piLevels = []string{"off", "minimal", "low", "medium", "high", "xhigh", "max"}

// piThinkingLevels 按 pi 的 getSupportedThinkingLevels 规则折算 thinkingLevelMap：
// null 为不支持；缺省时 xhigh/max 不支持、其余支持；字符串只收与档位名一致的（off 例外）。
func piThinkingLevels(levelMap map[string]json.RawMessage) []string {
	out := make([]string, 0, len(piLevels))
	for _, level := range piLevels {
		mapped, ok := levelMap[level]
		if !ok {
			if level != "xhigh" && level != "max" {
				out = append(out, level)
			}
			continue
		}
		if string(mapped) == "null" {
			continue
		}
		var value string
		if level == "off" || (json.Unmarshal(mapped, &value) == nil && strings.EqualFold(value, level)) {
			out = append(out, level)
		}
	}
	return out
}

type piCost struct {
	Input      *float64 `json:"input"`
	Output     *float64 `json:"output"`
	CacheRead  *float64 `json:"cacheRead"`
	CacheWrite *float64 `json:"cacheWrite"`
	Tiers      []struct {
		InputTokensAbove *float64 `json:"inputTokensAbove"`
		Input            *float64 `json:"input"`
		Output           *float64 `json:"output"`
		CacheRead        *float64 `json:"cacheRead"`
		CacheWrite       *float64 `json:"cacheWrite"`
	} `json:"tiers"`
}

type piEntry struct {
	ID               string                     `json:"id"`
	Name             string                     `json:"name"`
	BaseURL          string                     `json:"baseUrl"`
	ContextWindow    float64                    `json:"contextWindow"`
	MaxTokens        float64                    `json:"maxTokens"`
	Reasoning        bool                       `json:"reasoning"`
	ThinkingLevelMap map[string]json.RawMessage `json:"thinkingLevelMap"`
	Input            []string                   `json:"input"`
	Cost             piCost                     `json:"cost"`
}

func nonNegative(v *float64) *float64 {
	if v == nil || *v < 0 {
		return nil
	}
	return v
}

func positiveInt(v float64) (int, bool) {
	if v <= 0 || v != float64(int(v)) {
		return 0, false
	}
	return int(v), true
}

func piTiers(cost piCost) []llm.PricingTier {
	var tiers []llm.PricingTier
	for _, t := range cost.Tiers {
		above, in, out := nonNegative(t.InputTokensAbove), nonNegative(t.Input), nonNegative(t.Output)
		if above == nil || in == nil || out == nil {
			continue
		}
		tiers = append(tiers, llm.PricingTier{AboveTokens: *above, Input: *in, Output: *out, CacheRead: nonNegative(t.CacheRead), CacheWrite: nonNegative(t.CacheWrite)})
	}
	sort.Slice(tiers, func(i, j int) bool { return tiers[i].AboveTokens < tiers[j].AboveTokens })
	return tiers
}

// CompactPiCatalog 把 pi 原始目录（{供应商 id: {模型 id: 条目}}）压成自己的目录格式；字段不全的条目跳过，不猜。
func CompactPiCatalog(raw []byte, source CatalogSource) (CatalogDocument, error) {
	var top map[string]map[string]json.RawMessage
	if err := json.Unmarshal(raw, &top); err != nil {
		return CatalogDocument{}, err
	}
	providerIDs := make([]string, 0, len(top))
	for id := range top {
		providerIDs = append(providerIDs, id)
	}
	sort.Strings(providerIDs)
	doc := CatalogDocument{Schema: catalogSchema, Source: source}
	for _, pid := range providerIDs {
		entries := top[pid]
		modelKeys := make([]string, 0, len(entries))
		for k := range entries {
			modelKeys = append(modelKeys, k)
		}
		sort.Strings(modelKeys)
		var models []CatalogModel
		for _, k := range modelKeys {
			var e piEntry
			if json.Unmarshal(entries[k], &e) != nil || e.ID == "" {
				continue
			}
			ctxWin, ok1 := positiveInt(e.ContextWindow)
			maxOut, ok2 := positiveInt(e.MaxTokens)
			if !ok1 || !ok2 {
				continue
			}
			name := e.Name
			if name == "" {
				name = e.ID
			}
			m := CatalogModel{
				ID: e.ID, Name: name, BaseURL: e.BaseURL, ContextWindow: ctxWin, MaxOutputTokens: maxOut,
				SupportsThinking: e.Reasoning,
				InputPrice:       nonNegative(e.Cost.Input), OutputPrice: nonNegative(e.Cost.Output),
				CacheReadPrice: nonNegative(e.Cost.CacheRead), CacheWritePrice: nonNegative(e.Cost.CacheWrite),
				Tiers: piTiers(e.Cost),
			}
			if e.Reasoning {
				m.ThinkingLevels = piThinkingLevels(e.ThinkingLevelMap)
			}
			for _, in := range e.Input {
				if in == "image" {
					m.SupportsImages = true
				}
			}
			models = append(models, m)
		}
		if len(models) > 0 {
			doc.Providers = append(doc.Providers, CatalogProvider{ID: pid, Models: models})
		}
	}
	if err := validateCatalog(doc); err != nil {
		return CatalogDocument{}, err
	}
	return doc, nil
}
