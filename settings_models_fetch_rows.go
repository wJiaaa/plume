// settings_models_fetch_rows.go 是拉取模型弹窗的纯数据规则（对齐 Electron model-sync.ts）：哪些行已配置、哪些可加、应用会做什么。
//
// 勾选框表示「应用之后在不在列表里」：已配置的和端点新列出的一开始都勾着，所以状态只记取消了哪些；
// 取消已配置的是移除，取消可加的是跳过，手动输入的名字照写的加进来。
package main

import (
	"strings"

	"plume/internal/llm"
)

type fetchSyncRow struct {
	modelID  string
	existing *llm.ProviderModel // 已配置时才有
	listed   bool               // 端点这一次列出了它
	custom   bool               // 在弹窗里手动输入的
}

type fetchSyncRows struct {
	configured []fetchSyncRow // 按供应商自己的顺序
	available  []fetchSyncRow // 手动输入的在前（新的在上），然后是端点列出的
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

func buildFetchSyncRows(listed []string, configured []llm.ProviderModel, custom []string) fetchSyncRows {
	listedIDs := cleanModelIDs(listed)
	listedSet := map[string]bool{}
	for _, id := range listedIDs {
		listedSet[id] = true
	}
	configuredSet := map[string]bool{}
	var rows fetchSyncRows
	for i := range configured {
		model := configured[i]
		configuredSet[model.ModelID] = true
		rows.configured = append(rows.configured, fetchSyncRow{modelID: model.ModelID, existing: &model, listed: listedSet[model.ModelID]})
	}
	customIDs := cleanModelIDs(custom)
	for i := len(customIDs) - 1; i >= 0; i-- {
		id := customIDs[i]
		if !configuredSet[id] && !listedSet[id] {
			rows.available = append(rows.available, fetchSyncRow{modelID: id, custom: true})
		}
	}
	for _, id := range listedIDs {
		if !configuredSet[id] {
			rows.available = append(rows.available, fetchSyncRow{modelID: id, listed: true})
		}
	}
	return rows
}

// fetchChangeOf 算出应用会做什么；弹窗开着时冒出来的新行按「勾着」算，而不是读成「移除」。
func fetchChangeOf(rows fetchSyncRows, unchecked map[string]bool) (add, remove []string) {
	for _, row := range rows.available {
		if !unchecked[row.modelID] {
			add = append(add, row.modelID)
		}
	}
	for _, row := range rows.configured {
		if unchecked[row.modelID] {
			remove = append(remove, row.modelID)
		}
	}
	return add, remove
}

// fetchRowMatches 判断一行是否对得上搜索：模型 ID、起的名字，或出品它的厂商名（搜「claude」能找到 ID 只写着 opus 的模型）。
func fetchRowMatches(row fetchSyncRow, query string) bool {
	wanted := strings.ToLower(strings.TrimSpace(query))
	if wanted == "" {
		return true
	}
	name := ""
	if row.existing != nil {
		name = row.existing.Name
	}
	words := []string{row.modelID, name}
	if brand := brandOfModel(row.modelID, name); brand != brandOther {
		words = append(words, string(brand), brandMarks[brand].name)
	}
	for _, word := range words {
		if strings.Contains(strings.ToLower(word), wanted) {
			return true
		}
	}
	return false
}

// isNewFetchModelName 判断敲进来的名字在弹窗里是不是新的；不分大小写，只差大小写的第二行几乎一定是误输入。
func isNewFetchModelName(name string, rows fetchSyncRows) bool {
	wanted := strings.ToLower(strings.TrimSpace(name))
	if wanted == "" {
		return false
	}
	for _, group := range [][]fetchSyncRow{rows.configured, rows.available} {
		for _, row := range group {
			if strings.ToLower(row.modelID) == wanted {
				return false
			}
		}
	}
	return true
}
