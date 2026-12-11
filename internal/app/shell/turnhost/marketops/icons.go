// icons.go 实现市场远程图标流式下载解码与本地技能/原生插件目录 icon.png 异步加载。
package marketops

import (
	"os"
	"path/filepath"
	"strings"

	"github.com/egoist/mygo/ui"

	"plume/internal/app/state"
	stateext "plume/internal/app/state/extensions"
	coremarket "plume/internal/core/commands/market"
	"plume/internal/core/commands/skills"
)

func commitDecodedIcons(s *state.App, attempted []string, decoded map[string]*ui.Bitmap) {
	if s == nil || s.RT == nil || !s.RT.HasDispatch() || len(attempted) == 0 {
		return
	}
	postUI(s, func() {
		mkt := &s.AgentRuntime.ExtensionsHub.Market
		mkt.EnsureInit()
		for _, k := range attempted {
			delete(mkt.IconsLoading, k)
			if bmp, ok := decoded[k]; ok && bmp != nil {
				mkt.Icons[k] = bmp
				delete(mkt.IconsFailed, k)
			} else {
				mkt.IconsFailed[k] = true
			}
		}
		notifyAppSignals(s)
	})
}

type decodedIconItem struct {
	url string
	bmp *ui.Bitmap
}

// EnsureMissingIconsAsync 按当前标签优先流式拉取并解码缺失的市场远程图标。
func EnsureMissingIconsAsync(s *state.App, entries []coremarket.Entry) {
	if s == nil || s.RT == nil || !s.RT.HasDispatch() || s.RT.Ext.MarketClient == nil || len(entries) == 0 {
		return
	}
	mkt := &s.AgentRuntime.ExtensionsHub.Market
	mkt.EnsureInit()
	wantKind := coremarket.KindPlugin
	switch s.AgentRuntime.ExtensionsHub.ActiveTab {
	case stateext.TabSkills:
		wantKind = coremarket.KindSkill
	case stateext.TabConnectors:
		wantKind = coremarket.KindConnector
	}
	var primary, rest []coremarket.Entry
	for _, e := range entries {
		u := strings.TrimSpace(e.IconURL)
		if u == "" || mkt.Icons[u] != nil || mkt.IconsLoading[u] || mkt.IconsFailed[u] {
			continue
		}
		mkt.IconsLoading[u] = true
		if e.Kind == wantKind {
			primary = append(primary, e)
		} else {
			rest = append(rest, e)
		}
	}
	missing := append(primary, rest...)
	if len(missing) == 0 {
		return
	}
	client, pctx := s.RT.Ext.MarketClient, lifeCtxOrBg(s)
	ch := make(chan decodedIconItem, 16)
	spawnBG(s, func() {
		defer close(ch)
		client.FetchIconsStream(pctx, missing, func(u string, raw []byte) {
			bmp, err := ui.DecodeBitmap(raw)
			if err != nil || bmp == nil {
				return
			}
			ch <- decodedIconItem{url: u, bmp: bmp}
		})
	})
	spawnBG(s, func() {
		batch := make(map[string]*ui.Bitmap, 8)
		succeeded := make(map[string]bool, len(missing))
		flush := func() {
			if len(batch) == 0 {
				return
			}
			out := batch
			batch = make(map[string]*ui.Bitmap, 8)
			keys := make([]string, 0, len(out))
			for k := range out {
				keys = append(keys, k)
			}
			commitDecodedIcons(s, keys, out)
		}
		for item := range ch {
			batch[item.url] = item.bmp
			succeeded[item.url] = true
			if len(batch) >= 6 {
				flush()
			}
		}
		flush()
		var failed []string
		for _, e := range missing {
			u := strings.TrimSpace(e.IconURL)
			if !succeeded[u] {
				failed = append(failed, u)
			}
		}
		commitDecodedIcons(s, failed, nil)
	})
}

// LoadLocalBundleIconsAsync 异步读取本地技能与原生插件目录下的 icon.png 位图。
func LoadLocalBundleIconsAsync(s *state.App, skillRes skills.SkillLoadResult, pluginSources []coremarket.ResolvedPluginSource) {
	if s == nil || s.RT == nil || !s.RT.HasDispatch() {
		return
	}
	mkt := &s.AgentRuntime.ExtensionsHub.Market
	mkt.EnsureInit()
	var missing []string
	seen := map[string]bool{}
	collect := func(root string) {
		if strings.TrimSpace(root) == "" {
			return
		}
		clean := filepath.Clean(root)
		key := "file:" + clean
		if seen[clean] || mkt.Icons[key] != nil || mkt.IconsLoading[key] || mkt.IconsFailed[key] {
			return
		}
		seen[clean] = true
		mkt.IconsLoading[key] = true
		missing = append(missing, clean)
	}
	for _, sk := range skillRes.Skills {
		if sk.Plugin != nil {
			collect(sk.Plugin.Root)
		}
		if strings.TrimSpace(sk.Path) != "" {
			collect(filepath.Dir(sk.Path))
		}
	}
	for _, src := range pluginSources {
		collect(src.Dir)
	}
	if len(missing) == 0 {
		return
	}
	spawnBG(s, func() {
		decoded := make(map[string]*ui.Bitmap, len(missing))
		keys := make([]string, 0, len(missing))
		for _, root := range missing {
			key := "file:" + root
			keys = append(keys, key)
			raw, err := os.ReadFile(filepath.Join(root, "icon.png"))
			if err != nil || len(raw) == 0 {
				continue
			}
			if bmp, err := ui.DecodeBitmap(raw); err == nil && bmp != nil {
				decoded[key] = bmp
			}
		}
		commitDecodedIcons(s, keys, decoded)
	})
}
