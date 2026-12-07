package market

import (
	"testing"

	stateext "plume/internal/app/state/extensions"
	coremarket "plume/internal/core/commands/market"
)

func TestResolveCatalogItemStateAndOutdatedCount(t *testing.T) {
	snap := coremarket.CatalogSnapshot{
		Loaded: true,
		Entries: []coremarket.Entry{
			{ID: "com.plumeai.acp", Kind: coremarket.KindPlugin, Name: "ACP", Version: "0.2.0"},
			{ID: "com.plumeai.codex", Kind: coremarket.KindPlugin, Name: "Codex", Version: "0.2.0"},
			{ID: "vendor.market", Kind: coremarket.KindPlugin, Name: "Market", Version: "2.0.0"},
			{ID: "vendor.env", Kind: coremarket.KindPlugin, Name: "EnvDev", Version: "2.0.0"},
			{ID: "vendor.builtin", Kind: coremarket.KindPlugin, Name: "Builtin", Version: "2.0.0"},
			{ID: "skill.pack", Kind: coremarket.KindSkill, Name: "Skill Pack", Version: "1.2.0"},
		},
		Installed: map[string]coremarket.InstalledItem{
			"com.plumeai.codex": {ID: "com.plumeai.codex", Kind: coremarket.KindPlugin, Version: "0.1.0"},
			"vendor.market":     {ID: "vendor.market", Kind: coremarket.KindPlugin, Version: "1.0.0"},
			"vendor.env":        {ID: "vendor.env", Kind: coremarket.KindPlugin, Version: "1.0.0"},
			"skill.pack":        {ID: "skill.pack", Kind: coremarket.KindSkill, Version: "1.0.0"},
		},
	}
	sources := []coremarket.ResolvedPluginSource{
		{ID: "com.plumeai.acp", Origin: coremarket.OriginLocal, Dir: "/tmp/local/com.plumeai.acp"},
		{ID: "com.plumeai.codex", Origin: coremarket.OriginLocal, Dir: "/tmp/local/com.plumeai.codex", Shadows: []string{"market:/tmp/market/com.plumeai.codex"}},
		{ID: "vendor.market", Origin: coremarket.OriginMarket, Dir: "/tmp/market/vendor.market"},
		{ID: "vendor.env", Origin: coremarket.OriginEnvPath, Dir: "/tmp/dev/vendor.env"},
		{ID: "vendor.builtin", Origin: coremarket.OriginBuiltin},
	}
	meta := map[string]stateext.InstalledPluginMeta{
		"com.plumeai.acp":   {ID: "com.plumeai.acp", Origin: "local", Dir: "/tmp/local/com.plumeai.acp", Status: "enabled"},
		"com.plumeai.codex": {ID: "com.plumeai.codex", Origin: "local", Dir: "/tmp/local/com.plumeai.codex", Status: "disabled"},
		"vendor.env":        {ID: "vendor.env", Origin: "env", Dir: "/tmp/dev/vendor.env", Status: "unavailable", LocalTrustPending: true},
		"vendor.builtin":    {ID: "vendor.builtin", Origin: "builtin", Status: "unavailable", Reason: "crash"},
	}

	acp := ResolveCatalogItemState(snap, snap.Entries[0], sources, meta)
	if !acp.Installed || acp.Origin != coremarket.OriginLocal || acp.CanUpdate || acp.Disabled || acp.Failed || acp.PendingTrust {
		t.Fatalf("纯本地已启用插件状态异常：%+v", acp)
	}

	codex := ResolveCatalogItemState(snap, snap.Entries[1], sources, meta)
	if !codex.Installed || codex.Origin != coremarket.OriginLocal || codex.CanUpdate || !codex.Disabled {
		t.Fatalf("本地覆盖市场且停用时应禁止市场更新并标记已停用：%+v", codex)
	}

	mkt := ResolveCatalogItemState(snap, snap.Entries[2], sources, meta)
	if !mkt.Installed || mkt.Origin != coremarket.OriginMarket || !mkt.CanUpdate {
		t.Fatalf("市场生效且有新版时应允许更新：%+v", mkt)
	}

	envDev := ResolveCatalogItemState(snap, snap.Entries[3], sources, meta)
	if !envDev.Installed || envDev.Origin != coremarket.OriginEnvPath || envDev.CanUpdate || !envDev.PendingTrust || envDev.Failed {
		t.Fatalf("PLUME_PLUGIN_PATHS 待授权插件应抑制更新并标记待授权：%+v", envDev)
	}

	builtin := ResolveCatalogItemState(snap, snap.Entries[4], sources, meta)
	if !builtin.Installed || builtin.Origin != coremarket.OriginBuiltin || builtin.CanUpdate || !builtin.Failed {
		t.Fatalf("内置失败插件应抑制更新并标记加载失败：%+v", builtin)
	}

	skill := ResolveCatalogItemState(snap, snap.Entries[5], sources, meta)
	if !skill.Installed || !skill.CanUpdate {
		t.Fatalf("市场技能合集应保持基于 installed.json 的安装与过期判断：%+v", skill)
	}

	// CountOutdatedEntriesForSources 应仅计入 vendor.market 与 skill.pack（排除被 local/env 覆盖的 codex 与 env）。
	if got := CountOutdatedEntriesForSources(snap, sources); got != 2 {
		t.Fatalf("期望有效过期条目数为 2，got=%d", got)
	}
	// 无 sources 兼容调用保持原有统计行为（4 条）。
	if got := CountOutdatedEntries(snap); got != 4 {
		t.Fatalf("CountOutdatedEntries(snap) 兼容计数期望 4，got=%d", got)
	}

	if CatalogOriginLabel(coremarket.OriginLocal) != "本地版" ||
		CatalogOriginLabel(coremarket.OriginEnvPath) != "开发版" ||
		CatalogOriginLabel(coremarket.OriginBuiltin) != "内置" ||
		CatalogOriginLabel(coremarket.OriginMarket) != "" {
		t.Fatalf("CatalogOriginLabel 映射不符合预期")
	}
	if DetailInstalledBannerText(coremarket.OriginLocal) != "本地版本" ||
		DetailInstalledBannerText(coremarket.OriginEnvPath) != "开发路径版本" ||
		DetailInstalledBannerText(coremarket.OriginMarket) != "已安装到本地" {
		t.Fatalf("DetailInstalledBannerText 文案不符合预期")
	}
}
