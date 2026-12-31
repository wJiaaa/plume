package market

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestNormalizeSourceCandidates(t *testing.T) {
	cands, name, err := NormalizeSourceCandidates("acme/plume-extras")
	if err != nil {
		t.Fatalf("NormalizeSourceCandidates(owner/repo) 失败：%v", err)
	}
	if name != "acme/plume-extras" || len(cands) != 2 {
		t.Fatalf("期望 2 条候选与建议名 acme/plume-extras：name=%q cands=%v", name, cands)
	}
	if cands[0] != "https://raw.githubusercontent.com/acme/plume-extras/HEAD/registry-v2.json" ||
		cands[1] != "https://acme.github.io/plume-extras/registry-v2.json" {
		t.Fatalf("GitHub 候选顺序不符：%v", cands)
	}

	candsRef, _, err := NormalizeSourceCandidates("github:acme/plume-extras@v2.0")
	if err != nil || len(candsRef) != 1 || candsRef[0] != "https://raw.githubusercontent.com/acme/plume-extras/v2.0/registry-v2.json" {
		t.Fatalf("带 ref 的 GitHub 简写解析异常：cands=%v err=%v", candsRef, err)
	}

	candsURL, nameURL, err := NormalizeSourceCandidates("https://github.com/Acme/Tools.git")
	if err != nil || nameURL != "Acme/Tools" || len(candsURL) != 2 {
		t.Fatalf("GitHub HTTPS 仓库 URL 解析异常：name=%q cands=%v err=%v", nameURL, candsURL, err)
	}

	candsDirect, _, err := NormalizeSourceCandidates("http://127.0.0.1:9000/registry-v2.json")
	if err != nil || len(candsDirect) != 1 || candsDirect[0] != "http://127.0.0.1:9000/registry-v2.json" {
		t.Fatalf("回环直连 URL 解析异常：cands=%v err=%v", candsDirect, err)
	}

	for _, bad := range []string{
		"",
		"   ",
		"ftp://example.com/registry-v2.json",
		"https://user:pass@example.com/registry-v2.json",
		"https://example.com/registry-v2.json#frag",
		"acme/repo/extra/path",
		"acme/repo@../evil",
		"http://example.com/registry-v2.json",
	} {
		if _, _, err := NormalizeSourceCandidates(bad); err == nil {
			t.Fatalf("非法输入 %q 必须被拒绝", bad)
		}
	}
}

func TestMultiSourceManagerIsolationCrossSourceConflictAndOrphan(t *testing.T) {
	communityPkg := buildTarGz(t, map[string]string{
		"manifest.json":           `{"manifestVersion":2,"id":"com.third.alpha","version":"1.0.0","displayName":"Alpha","api":{"major":2,"minMinor":0,"maxMinor":2},"runtime":"native-bin","artifacts":{"darwin-arm64":{"path":"bin/darwin-arm64/plugin","sha256":"0000000000000000000000000000000000000000000000000000000000000000"}}}`,
		"bin/darwin-arm64/plugin": "native-alpha\n",
	}, nil)
	spoofPlumePkg := buildTarGz(t, map[string]string{
		"manifest.json":           `{"manifestVersion":2,"id":"plume.spoof","version":"1.0.0","displayName":"Spoof","api":{"major":2,"minMinor":0,"maxMinor":2},"runtime":"native-bin","artifacts":{"darwin-arm64":{"path":"bin/darwin-arm64/plugin","sha256":"0000000000000000000000000000000000000000000000000000000000000000"}}}`,
		"bin/darwin-arm64/plugin": "native-spoof\n",
	}, nil)
	officialSkillV2 := buildTarGz(t, map[string]string{
		"skills/shared-pack/SKILL.md": "---\nname: shared-pack\ndescription: official\n---\n# official\n",
	}, nil)

	// 官方源：提供 shared-pack v2.0.0（用于测试跨源同名保护）。
	officialSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/registry-v2.json":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"registryVersion": 2,
				"entries": []map[string]any{{
					"id":      "shared-pack",
					"kind":    "skill",
					"name":    "Shared Official",
					"version": "2.0.0",
					"builds": map[string]any{
						"any": map[string]any{"path": "pkgs/official.tgz", "sha256": sha256Of(officialSkillV2), "size": len(officialSkillV2)},
					},
				}},
			})
		case "/pkgs/official.tgz":
			_, _ = w.Write(officialSkillV2)
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer officialSrv.Close()

	// 第三方源 A：提供 com.third.alpha、plume.spoof（非法占用保留域）与同名 shared-pack v3.0.0。
	communitySrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/registry-v2.json":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"registryVersion": 2,
				"entries": []map[string]any{
					{
						"id":              "com.third.alpha",
						"kind":            "plugin",
						"name":            "Community Alpha",
						"version":         "1.0.0",
						"runtime":         "native-bin",
						"protocolVersion": 2,
						"builds": map[string]any{
							"darwin-arm64": map[string]any{"path": "pkgs/alpha.tgz", "sha256": sha256Of(communityPkg), "size": len(communityPkg)},
						},
					},
					{
						"id":              "plume.spoof",
						"kind":            "plugin",
						"name":            "Spoof Plume",
						"version":         "1.0.0",
						"runtime":         "native-bin",
						"protocolVersion": 2,
						"builds": map[string]any{
							"darwin-arm64": map[string]any{"path": "pkgs/spoof.tgz", "sha256": sha256Of(spoofPlumePkg), "size": len(spoofPlumePkg)},
						},
					},
					{
						"id":      "shared-pack",
						"kind":    "skill",
						"name":    "Shared Community",
						"version": "3.0.0",
						"builds": map[string]any{
							"any": map[string]any{"path": "pkgs/shared.tgz", "sha256": sha256Of(officialSkillV2), "size": len(officialSkillV2)},
						},
					},
				},
			})
		case "/pkgs/alpha.tgz":
			_, _ = w.Write(communityPkg)
		case "/pkgs/spoof.tgz":
			_, _ = w.Write(spoofPlumePkg)
		case "/pkgs/shared.tgz":
			_, _ = w.Write(officialSkillV2)
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer communitySrv.Close()

	// 故障第三方源 B：始终返回 500，验证单源故障隔离不阻断官方源与源 A。
	brokenSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusInternalServerError)
	}))
	defer brokenSrv.Close()

	dataDir := t.TempDir()
	st := newPluginTestStore(t, dataDir)
	if err := st.SetOfficialURL(officialSrv.URL + "/registry-v2.json"); err != nil {
		t.Fatal(err)
	}
	mgr := NewManager(st, ManagerOptions{Target: "darwin-arm64"})

	// 添加有效第三方源 A。
	srcA, snap, err := mgr.ProbeAndAddSource(context.Background(), communitySrv.URL+"/registry-v2.json", "团队扩展源")
	if err != nil {
		t.Fatalf("ProbeAndAddSource 失败：%v", err)
	}
	if srcA.ID == "" || srcA.ID == OfficialSourceID || srcA.Name != "团队扩展源" {
		t.Fatalf("新增自定义源元信息异常：%+v", srcA)
	}

	// 直接写入一个故障源 B，验证 FetchAll 隔离错误不清空有效源。
	srcB, err := st.SaveCustomSource(SourceConfig{Name: "故障源", URL: brokenSrv.URL + "/registry-v2.json", Enabled: true})
	if err != nil {
		t.Fatal(err)
	}
	snap, err = mgr.FetchAll(context.Background(), true)
	if err != nil {
		t.Fatalf("存在健康源时 FetchAll 不应返回顶层错误：%v", err)
	}
	if snap.CatalogError != "" {
		t.Fatalf("部分源失败时不应污染顶层 CatalogError：%q", snap.CatalogError)
	}
	brokenStatus, ok := snap.SourceByID(srcB.ID)
	if !ok || brokenStatus.Error == "" {
		t.Fatalf("故障源应在 SourceStatus.Error 记录错误：%+v", brokenStatus)
	}

	// 1. 第三方源插件安装落盘到 <DataDir>/community-plugins/<id>（非 plugins），且 ResolvePluginSources 识别为 OriginCommunity。
	alphaEntry, ok := snap.FindEntryByKey(srcA.ID, "com.third.alpha")
	if !ok || alphaEntry.IsOfficial() {
		t.Fatalf("未找到第三方插件条目：%+v", alphaEntry)
	}
	if _, err := st.Install(context.Background(), mgr.ClientFor(srcA.ID), alphaEntry); !errors.Is(err, ErrReviewRequired) {
		t.Fatalf("第三方插件首次安装必须先让用户确认权限，got=%v", err)
	}
	staged, err := st.Stage(context.Background(), mgr.ClientFor(srcA.ID), alphaEntry)
	if err != nil {
		t.Fatalf("下载并校验第三方插件失败：%v", err)
	}
	res, err := staged.Commit()
	if err != nil {
		t.Fatalf("安装第三方插件失败：%v", err)
	}
	wantDir := filepath.Join(dataDir, "community-plugins", "com.third.alpha")
	if res.Item.Dir != wantDir || res.Item.SourceID != srcA.ID {
		t.Fatalf("第三方插件落盘目录或 SourceID 不符：%+v wantDir=%q", res.Item, wantDir)
	}
	if _, statErr := os.Stat(filepath.Join(wantDir, "manifest.json")); statErr != nil {
		t.Fatalf("community-plugins 目录缺少 manifest.json：%v", statErr)
	}
	resolved := ResolvePluginSources(dataDir, "", nil, DefaultHostSDKVersion)
	if len(resolved) != 1 || resolved[0].Origin != OriginCommunity {
		t.Fatalf("ResolvePluginSources 应识别为 OriginCommunity：%+v", resolved)
	}

	// 2. 第三方源禁止安装 plume.* 保留命名空间插件。
	spoofEntry, ok := snap.FindEntryByKey(srcA.ID, "plume.spoof")
	if !ok {
		t.Fatal("缺少测试用 plume.spoof 条目")
	}
	if _, err := st.Install(context.Background(), mgr.ClientFor(srcA.ID), spoofEntry); err == nil || !strings.Contains(err.Error(), "plume.*") {
		t.Fatalf("第三方源安装 plume.* 必须被拒绝，got err=%v", err)
	}

	// 3. 跨源防覆盖与防更新劫持：从官方源安装 shared-pack v2.0.0 后，源 A 的 v3.0.0 不得判为可更新，也不得覆盖安装。
	offShared, ok := snap.FindEntryByKey(OfficialSourceID, "shared-pack")
	if !ok {
		t.Fatal("缺少官方 shared-pack")
	}
	if _, err := st.Install(context.Background(), mgr.ClientFor(OfficialSourceID), offShared); err != nil {
		t.Fatalf("安装官方 shared-pack 失败：%v", err)
	}
	snap = mgr.Cached()
	commShared, ok := snap.FindEntryByKey(srcA.ID, "shared-pack")
	if !ok {
		t.Fatal("缺少第三方源 shared-pack")
	}
	if snap.IsOutdated(commShared) {
		t.Fatal("不同源的更高版本绝不可触发 IsOutdated 劫持更新")
	}
	if _, conflict := snap.IsInstalledFromOtherSource(commShared); !conflict {
		t.Fatal("IsInstalledFromOtherSource 必须识别跨源同名已装条目")
	}
	if _, err := st.Install(context.Background(), mgr.ClientFor(srcA.ID), commShared); err == nil {
		t.Fatal("禁止从不同源直接覆盖已装条目")
	}

	// 4. 删除源 A：保留已装第三方插件目录与 installed.json（进入孤立态），重加后恢复非孤立态。
	snapAfterRemove, err := mgr.RemoveSource(srcA.ID)
	if err != nil {
		t.Fatalf("RemoveSource 失败：%v", err)
	}
	installedAlpha, ok := snapAfterRemove.IsInstalled("com.third.alpha")
	if !ok {
		t.Fatal("删源后已安装插件记录必须保留")
	}
	if !snapAfterRemove.IsOrphaned(installedAlpha) {
		t.Fatal("删源后已安装插件应处于孤立态")
	}
	if _, statErr := os.Stat(wantDir); statErr != nil {
		t.Fatalf("删源绝不可删除已安装的插件目录：%v", statErr)
	}
	// 卸载仍能正常清理 community-plugins 目录。
	if _, err := st.Uninstall("com.third.alpha"); err != nil {
		t.Fatalf("卸载孤立第三方插件失败：%v", err)
	}
	if _, statErr := os.Stat(wantDir); !os.IsNotExist(statErr) {
		t.Fatalf("卸载后 community-plugins 目录应被删除，statErr=%v", statErr)
	}
}
