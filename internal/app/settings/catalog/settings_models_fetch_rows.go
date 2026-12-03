// settings_models_fetch_rows.go 是拉取模型弹窗的纯数据规则（对齐 Electron model-sync.ts）：哪些行已配置、哪些可加、应用会做什么。
//
// 勾选框表示「应用之后在不在列表里」：已配置的和端点新列出的一开始都勾着，所以状态只记取消了哪些；
// 取消已配置的是移除，取消可加的是跳过，手动输入的名字照写的加进来。
package catalog

import (
	"strings"

	"plume/internal/app/state/kit"
	"plume/internal/core/llm"
)

type FetchSyncRow struct {
	ModelID  string
	Existing *llm.ProviderModel // 已配置时才有
	Listed   bool               // 端点这一次列出了它
	Custom   bool               // 在弹窗里手动输入的
}

type FetchSyncRows struct {
	Configured []FetchSyncRow // 按供应商自己的顺序
	Available  []FetchSyncRow // 手动输入的在前（新的在上），然后是端点列出的
}

// cleanModelIDs 去空白、去空、保留第一次出现的：端点把一个模型列两次也不该有两行。
func cleanModelIDs(ids []string) []string {
	seen := map[string]bool{}
	out := make([]string, 0, len(ids))
	for _, raw := range ids {
		id := strings.TrimSpace(raw)
		if id == "" || seen[id] {
			continue
		}
		seen[id] = true
		out = append(out, id)
	}
	return out
}

func BuildFetchSyncRows(listed []string, configured []llm.ProviderModel, custom []string) FetchSyncRows {
	listedIDs := cleanModelIDs(listed)
	listedSet := map[string]bool{}
	for _, id := range listedIDs {
		listedSet[id] = true
	}
	configuredSet := map[string]bool{}
	var rows FetchSyncRows
	for i := range configured {
		model := configured[i]
		configuredSet[model.ModelID] = true
		rows.Configured = append(rows.Configured, FetchSyncRow{ModelID: model.ModelID, Existing: &model, Listed: listedSet[model.ModelID]})
	}
	customIDs := cleanModelIDs(custom)
	for i := len(customIDs) - 1; i >= 0; i-- {
		id := customIDs[i]
		if !configuredSet[id] && !listedSet[id] {
			rows.Available = append(rows.Available, FetchSyncRow{ModelID: id, Custom: true})
		}
	}
	for _, id := range listedIDs {
		if !configuredSet[id] {
			rows.Available = append(rows.Available, FetchSyncRow{ModelID: id, Listed: true})
		}
	}
	return rows
}

// fetchChangeOf 算出应用会做什么；弹窗开着时冒出来的新行按「勾着」算，而不是读成「移除」。
func FetchChangeOf(rows FetchSyncRows, unchecked map[string]bool) (add, remove []string) {
	for _, row := range rows.Available {
		if !unchecked[row.ModelID] {
			add = append(add, row.ModelID)
		}
	}
	for _, row := range rows.Configured {
		if unchecked[row.ModelID] {
			remove = append(remove, row.ModelID)
		}
	}
	return add, remove
}

// fetchRowMatches 判断一行是否对得上搜索：模型 ID、起的名字，或出品它的厂商名（搜「claude」能找到 ID 只写着 opus 的模型）。
func FetchRowMatches(row FetchSyncRow, query string) bool {
	wanted := strings.ToLower(strings.TrimSpace(query))
	if wanted == "" {
		return true
	}
	name := ""
	if row.Existing != nil {
		name = row.Existing.Name
	}
	words := []string{row.ModelID, name}
	if brand := kit.BrandOfModel(row.ModelID, name); brand != kit.BrandOther {
		words = append(words, string(brand), kit.BrandMarks[brand].Name)
	}
	for _, word := range words {
		if strings.Contains(strings.ToLower(word), wanted) {
			return true
		}
	}
	return false
}

// isNewFetchModelName 判断敲进来的名字在弹窗里是不是新的；不分大小写，只差大小写的第二行几乎一定是误输入。
func IsNewFetchModelName(name string, rows FetchSyncRows) bool {
	wanted := strings.ToLower(strings.TrimSpace(name))
	if wanted == "" {
		return false
	}
	for _, group := range [][]FetchSyncRow{rows.Configured, rows.Available} {
		for _, row := range group {
			if strings.ToLower(row.ModelID) == wanted {
				return false
			}
		}
	}
	return true
}
