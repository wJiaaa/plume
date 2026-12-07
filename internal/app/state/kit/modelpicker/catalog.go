// catalog.go 实现共享模型选择器的品牌识别、供应商归类、厂商分桶与搜索词过滤。
package modelpicker

import (
	"strings"

	"plume/internal/app/state/kit"
)

func optionBrand(opt Option) kit.ModelBrand {
	mid := strings.TrimSpace(opt.ModelID)
	if mid == "" {
		mid = strings.TrimSpace(opt.ID)
	}
	return kit.BrandOfModel(mid, opt.Name)
}

func optionTitle(opt Option) string {
	if name := strings.TrimSpace(opt.Name); name != "" {
		return name
	}
	return strings.TrimSpace(opt.ID)
}

func normalizeSearch(str string) string {
	str = strings.ToLower(strings.TrimSpace(str))
	var b strings.Builder
	b.Grow(len(str))
	for _, r := range str {
		if r == ' ' || r == '\t' || r == '\n' || r == '\r' || r == '_' || r == '-' {
			continue
		}
		b.WriteRune(r)
	}
	return b.String()
}

type pickerGroup struct {
	provider     string
	normProvider string
	indices      []int
}

type pickerCatalog struct {
	options      []Option
	groups       []pickerGroup
	clashes      map[string]bool
	houses       []kit.ModelBrand
	byHouse      map[kit.ModelBrand][]pickerGroup
	brands       []kit.ModelBrand
	matchedSaved bool
}

func buildCatalog(options []Option, selectedID string) pickerCatalog {
	n := len(options)
	groups := make([]pickerGroup, 0, 8)
	byProvider := make(map[string]int, 8)
	seenName := make(map[string]string, n)
	clashes := make(map[string]bool)
	seenHouse := make(map[kit.ModelBrand]bool, 8)
	houses := make([]kit.ModelBrand, 0, 8)
	hasOther := false
	brands := make([]kit.ModelBrand, n)
	sel := strings.TrimSpace(selectedID)
	matchedSaved := sel == ""

	for i, opt := range options {
		id := strings.TrimSpace(opt.ID)
		if id == "" {
			continue
		}
		if id == sel {
			matchedSaved = true
		}
		brand := optionBrand(opt)
		brands[i] = brand
		prov := strings.TrimSpace(opt.Provider)
		if gi, ok := byProvider[prov]; ok {
			groups[gi].indices = append(groups[gi].indices, i)
		} else {
			byProvider[prov] = len(groups)
			groups = append(groups, pickerGroup{
				provider:     prov,
				normProvider: normalizeSearch(prov),
				indices:      []int{i},
			})
		}

		lower := strings.ToLower(optionTitle(opt))
		if owner, ok := seenName[lower]; !ok {
			seenName[lower] = prov
		} else if owner != prov {
			clashes[lower] = true
		}

		if !seenHouse[brand] {
			seenHouse[brand] = true
			if brand == kit.BrandOther {
				hasOther = true
			} else {
				houses = append(houses, brand)
			}
		}
	}
	if hasOther {
		houses = append(houses, kit.BrandOther)
	}

	byHouse := make(map[kit.ModelBrand][]pickerGroup, len(houses))
	for _, h := range houses {
		var filtered []pickerGroup
		for _, g := range groups {
			var matched []int
			for _, idx := range g.indices {
				if brands[idx] == h {
					matched = append(matched, idx)
				}
			}
			if len(matched) > 0 {
				filtered = append(filtered, pickerGroup{
					provider:     g.provider,
					normProvider: g.normProvider,
					indices:      matched,
				})
			}
		}
		byHouse[h] = filtered
	}

	return pickerCatalog{
		options:      options,
		groups:       groups,
		clashes:      clashes,
		houses:       houses,
		byHouse:      byHouse,
		brands:       brands,
		matchedSaved: matchedSaved,
	}
}

func effectivePick(raw string, railed bool, houses []kit.ModelBrand) string {
	if raw == "" || !railed || raw == railPickAll {
		return railPickAll
	}
	for _, h := range houses {
		if string(h) == raw {
			return raw
		}
	}
	return railPickAll
}

func filterGroups(options []Option, groups []pickerGroup, query string) []pickerGroup {
	needle := normalizeSearch(query)
	if needle == "" {
		return groups
	}
	var out []pickerGroup
	for _, g := range groups {
		if g.normProvider != "" && strings.Contains(g.normProvider, needle) {
			out = append(out, g)
			continue
		}
		var matched []int
		for _, idx := range g.indices {
			opt := options[idx]
			if strings.Contains(normalizeSearch(optionTitle(opt)), needle) ||
				strings.Contains(normalizeSearch(opt.ModelID), needle) ||
				strings.Contains(normalizeSearch(opt.ID), needle) {
				matched = append(matched, idx)
			}
		}
		if len(matched) > 0 {
			out = append(out, pickerGroup{
				provider:     g.provider,
				normProvider: g.normProvider,
				indices:      matched,
			})
		}
	}
	return out
}
