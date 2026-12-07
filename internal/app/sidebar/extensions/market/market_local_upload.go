// market_local_upload.go 实现本地 v2 插件上传审阅弹窗与防 TOCTOU 确认载荷（LocalUploadApproval）：
// 优先经宿主注入的异步回调 OnInspectLocalDir 在后台统一复用 pluginruntime 唯一真源解析并计算 SHA-256，
// 绝不在 UI 线程扫描 256MiB 产物或 32MiB UI 资产；未注入回调时仅保留 ≤128KiB manifest.json 轻量兜底。
package market

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"github.com/egoist/mygo/ui"

	stateext "plume/internal/app/state/extensions"
	coremarket "plume/internal/core/commands/market"
	"plume/internal/ui/atoms/display"
	"plume/internal/ui/atoms/feedback"
	"plume/internal/ui/molecules/overlay"
	"plume/internal/ui/tokens/icons"
	"plume/internal/ui/tokens/theme"
)

const maxLocalManifestBytes int64 = 128 * 1024

// LocalUploadApproval 携带用户审阅并确认信任时锁定的本地插件目录与预期摘要快照，
// 供宿主在落盘拷贝后严格比对一致再写入信任表，消除审阅-安装窗口的 TOCTOU 风险。
type LocalUploadApproval struct {
	Dir            string
	PluginID       string
	ManifestSHA256 string
	ArtifactSHA256 string
	UIAssetsDigest string
	DevMode        bool
}

// StartLocalPluginReview 启动本地插件审阅流程：
// 当宿主注入了异步检查回调 onInspect 时，立即以「校验中」状态打开弹窗并交由后台唯一真源解析（零 UI 线程磁盘阻塞）；
// 当 onInspect 为 nil（如轻量无头单测）时，退回 OpenLocalPluginDirForReview 仅读取 ≤128KiB manifest.json 兜底。
func StartLocalPluginReview(st *stateext.HubState, dir string, onInspect func(dir string)) {
	if st == nil {
		return
	}
	cleanDir := strings.TrimSpace(dir)
	if onInspect != nil {
		st.LocalUpload = stateext.LocalPluginUploadState{
			Open:    true,
			Preview: stateext.LocalPluginPreview{SrcDir: cleanDir},
		}
		onInspect(cleanDir)
		return
	}
	OpenLocalPluginDirForReview(st, cleanDir)
}

// OpenLocalPluginDirForReview 仅在未注入异步后台检查器时作为轻量兜底，
// 安全读取 ≤128KiB manifest.json 并打开审阅弹窗（不在 UI 线程扫描产物或 UI 资源文件）。
func OpenLocalPluginDirForReview(st *stateext.HubState, dir string) {
	if st == nil {
		return
	}
	preview, err := readLightweightLocalPreview(dir)
	if err != nil {
		st.OpenLocalUploadError(dir, err.Error())
		return
	}
	st.OpenLocalUploadReview(preview)
}

func readLightweightLocalPreview(srcDir string) (stateext.LocalPluginPreview, error) {
	cleanDir := filepath.Clean(strings.TrimSpace(srcDir))
	if cleanDir == "" || cleanDir == "." {
		return stateext.LocalPluginPreview{}, errors.New("未选择有效的本地插件目录")
	}
	info, err := os.Lstat(cleanDir)
	if err != nil || !info.IsDir() || info.Mode()&os.ModeSymlink != 0 {
		return stateext.LocalPluginPreview{}, errors.New("所选路径不是有效的真实目录（不允许符号链接）")
	}
	rawManifest, err := readBoundedManifestNoSymlink(cleanDir)
	if err != nil {
		return stateext.LocalPluginPreview{}, fmt.Errorf("读取 manifest.json 失败：%w", err)
	}
	var doc struct {
		ManifestVersion int    `json:"manifestVersion"`
		ID              string `json:"id"`
		Version         string `json:"version"`
		DisplayName     string `json:"displayName"`
		Description     string `json:"description"`
		Runtime         string `json:"runtime"`
		Observe         string `json:"observe"`
		Manage          string `json:"manage"`
		Engines         []struct {
			ID          string `json:"id"`
			DisplayName string `json:"displayName"`
		} `json:"engines"`
		Capabilities []struct {
			Name     string   `json:"name"`
			Scope    string   `json:"scope"`
			Domains  []string `json:"domains"`
			Binaries []string `json:"binaries"`
			Reason   string   `json:"reason"`
		} `json:"capabilities"`
	}
	if err := json.Unmarshal(rawManifest, &doc); err != nil {
		return stateext.LocalPluginPreview{}, fmt.Errorf("解析 manifest.json 失败：%w", err)
	}
	if doc.ManifestVersion != coremarket.ProtocolVersionV2 {
		return stateext.LocalPluginPreview{}, fmt.Errorf("仅支持 v2 插件清单（manifestVersion 须为 2，当前为 %d）", doc.ManifestVersion)
	}
	id := strings.TrimSpace(doc.ID)
	if id == "" {
		return stateext.LocalPluginPreview{}, errors.New("manifest.json 缺少合法插件 id")
	}
	rt := strings.TrimSpace(doc.Runtime)
	if rt != coremarket.RuntimeNode && rt != coremarket.RuntimeNativeBin {
		return stateext.LocalPluginPreview{}, fmt.Errorf("不支持的插件运行轨道：%q（仅支持 node 或 native-bin）", rt)
	}

	domainSet := map[string]struct{}{}
	binarySet := map[string]struct{}{}
	caps := make([]stateext.LocalPluginCapPreview, 0, len(doc.Capabilities))
	for _, capItem := range doc.Capabilities {
		name := strings.TrimSpace(capItem.Name)
		if name == "" {
			continue
		}
		var domains []string
		for _, d := range capItem.Domains {
			if clean := strings.TrimSpace(d); clean != "" {
				domains = append(domains, clean)
				domainSet[clean] = struct{}{}
			}
		}
		if name == "process.stdio" {
			for _, b := range capItem.Binaries {
				if clean := strings.TrimSpace(b); clean != "" {
					binarySet[clean] = struct{}{}
				}
			}
		}
		caps = append(caps, stateext.LocalPluginCapPreview{
			Name: name, Scope: strings.TrimSpace(capItem.Scope),
			Domains: domains, Reason: strings.TrimSpace(capItem.Reason),
		})
	}
	var engines []string
	engineSet := map[string]bool{}
	for _, eng := range doc.Engines {
		engID, disp := strings.TrimSpace(eng.ID), strings.TrimSpace(eng.DisplayName)
		label := engID
		if disp != "" && disp != engID {
			label = disp
			if engID != "" {
				label = disp + " (" + engID + ")"
			}
		}
		if label != "" && !engineSet[label] {
			engineSet[label] = true
			engines = append(engines, label)
		}
	}

	name := strings.TrimSpace(doc.DisplayName)
	if name == "" {
		name = id
	}
	sumManifest := sha256.Sum256(rawManifest)
	return stateext.LocalPluginPreview{
		SrcDir:          cleanDir,
		ID:              id,
		Version:         strings.TrimSpace(doc.Version),
		DisplayName:     name,
		Description:     strings.TrimSpace(doc.Description),
		Runtime:         rt,
		ProtocolVersion: doc.ManifestVersion,
		Capabilities:    caps,
		NetworkDomains:  sortedSetKeys(domainSet),
		Engines:         engines,
		ProcessBinaries: sortedSetKeys(binarySet),
		Observe:         strings.TrimSpace(doc.Observe),
		Manage:          strings.TrimSpace(doc.Manage),
		ManifestSHA256:  hex.EncodeToString(sumManifest[:]),
	}, nil
}

func sortedSetKeys(set map[string]struct{}) []string {
	if len(set) == 0 {
		return nil
	}
	out := make([]string, 0, len(set))
	for k := range set {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}

func readBoundedManifestNoSymlink(baseDir string) ([]byte, error) {
	full := filepath.Join(baseDir, "manifest.json")
	info, err := os.Lstat(full)
	if err != nil {
		return nil, err
	}
	if info.Mode()&os.ModeSymlink != 0 {
		return nil, errors.New("本地插件禁止包含符号链接")
	}
	if !info.Mode().IsRegular() {
		return nil, errors.New("manifest.json 不是普通文件")
	}
	f, err := os.Open(full)
	if err != nil {
		return nil, err
	}
	defer func() { _ = f.Close() }()
	raw, err := io.ReadAll(io.LimitReader(f, maxLocalManifestBytes+1))
	if err != nil {
		return nil, err
	}
	if int64(len(raw)) > maxLocalManifestBytes {
		return nil, fmt.Errorf("manifest.json 超出 %d 字节上限", maxLocalManifestBytes)
	}
	return raw, nil
}

// BuildLocalUploadReviewDialog 渲染本地插件上传前的权限审阅与 SHA-256 指纹确认模态弹窗（须在顶层 Overlay 调用）。
func BuildLocalUploadReviewDialog(
	c *ui.Context, p theme.Palette, st *stateext.HubState,
	onConfirm func(approval LocalUploadApproval) error,
) {
	if st == nil || !st.LocalUpload.Open {
		return
	}
	up := &st.LocalUpload
	pv := up.Preview
	inspecting := pv.ID == "" && up.Error == ""

	overlay.ModalDialog(c, p, overlay.ModalDialogSpec{
		BackdropKey: "market-local-upload-backdrop",
		DialogKey:   "market-local-upload-dialog",
		Label:       "审阅并信任本地插件",
		Width:       540,
		BlockClose:  up.Submitting,
		OnClose:     st.CloseLocalUploadReview,
		Body: func() {
			ui.Column(c.Key("market-local-upload-body")).FillWidth().Padding(theme.Space20).Gap(theme.Space12).Children(func() {
				ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(theme.Space8).Children(func() {
					ui.Icon(c, icons.ShieldAlert).Size(18, 18).TextColor(p.Warning).Shrink(0)
					ui.Text(c, "审阅并信任本地插件").FontSize(theme.FontH2).FontWeight(theme.WeightSemibold).TextColor(p.Ink)
				})
				if inspecting {
					ui.Column(c.Key("market-local-inspecting")).FillWidth().Padding(theme.Space10, theme.Space12).Gap(theme.Space6).
						Radius(p.RBtn).Background(p.Card).Border(1, p.LineSoft).Children(func() {
						ui.Text(c, "正在后台校验插件清单并计算 SHA-256 指纹…").FontSize(theme.FontControl).TextColor(p.InkMuted)
						if pv.SrcDir != "" {
							ui.Text(c, pv.SrcDir).Font("monospace").FontSize(theme.FontLabel).TextColor(p.InkFaint).SingleLine()
						}
					})
				} else if pv.ID != "" {
					buildLocalUploadMetaSummary(c, p, pv)
					buildLocalUploadPermissions(c, p, pv)
					buildLocalUploadFingerprints(c, p, pv)
					feedback.Banner(c, p, feedback.BannerSpec{
						Key: "market-local-upload-warn", Tone: feedback.BannerWarning, Icon: icons.TriangleAlert,
						Detail: "本地插件未经官方 Ed25519 签名；确认信任后将按上方指纹写入本地信任表，文件变动后需重新审阅。",
					})
				}
				if up.Error != "" {
					ui.Text(c, up.Error).FontSize(theme.FontCaption).LineHeight(1.45).TextColor(p.Danger)
				}
				ui.Row(c).FillWidth().Justify(ui.End).Gap(theme.Space8).Children(func() {
					overlay.DialogActionButton(c, p, "market-local-upload-cancel", "取消", overlay.DialogToneSecondary, up.Submitting, st.CloseLocalUploadReview)
					lbl := "确认信任并安装"
					if up.Submitting {
						lbl = "安装中…"
					}
					overlay.DialogActionButton(c, p, "market-local-upload-confirm", lbl, overlay.DialogTonePrimary, up.Submitting || pv.ID == "", func() {
						if onConfirm == nil {
							st.CloseLocalUploadReview()
							return
						}
						up.Error = ""
						approval := LocalUploadApproval{
							Dir:            pv.SrcDir,
							PluginID:       pv.ID,
							ManifestSHA256: pv.ManifestSHA256,
							ArtifactSHA256: pv.ArtifactSHA256,
							UIAssetsDigest: pv.UIAssetsDigest,
						}
						if err := onConfirm(approval); err != nil {
							up.Error = err.Error()
							return
						}
						if !up.Submitting {
							st.CloseLocalUploadReview()
						}
					})
				})
			})
		},
	})
}

func buildLocalUploadMetaSummary(c *ui.Context, p theme.Palette, pv stateext.LocalPluginPreview) {
	ui.Column(c.Key("market-local-meta")).FillWidth().Padding(theme.Space10, theme.Space12).Gap(theme.Space6).
		Radius(p.RBtn).Background(p.Card).Border(1, p.LineSoft).Children(func() {
		ui.Row(c).FillWidth().Wrap().AlignItems(ui.Center).Gap(theme.Space6).Children(func() {
			ui.Text(c, pv.DisplayName).FontSize(theme.FontTitle).FontWeight(theme.WeightSemibold).TextColor(p.Ink)
			ui.Text(c, pv.ID).Font("monospace").FontSize(theme.FontCaption).TextColor(p.InkMuted)
			if pv.Version != "" {
				display.Badge(c, p, display.BadgeSpec{Text: "v" + pv.Version, Tone: display.BadgeNeutral, Outlined: true})
			}
			display.Badge(c, p, display.BadgeSpec{Text: RuntimeDisplayLabel(pv.Runtime), Tone: display.BadgeInfo})
			display.Badge(c, p, display.BadgeSpec{Text: fmt.Sprintf("Protocol v%d", pv.ProtocolVersion), Tone: display.BadgeNeutral, Outlined: true})
		})
		if pv.SrcDir != "" {
			ui.Text(c, pv.SrcDir).Font("monospace").FontSize(theme.FontLabel).TextColor(p.InkFaint).SingleLine()
		}
	})
}

func buildLocalUploadPermissions(c *ui.Context, p theme.Palette, pv stateext.LocalPluginPreview) {
	ui.Column(c.Key("market-local-perms")).FillWidth().Gap(theme.Space6).Children(func() {
		ui.Text(c, "申请的权限与边界").FontSize(theme.FontSmall).FontWeight(theme.WeightMedium).TextColor(p.Ink)
		ui.Row(c).FillWidth().Wrap().Gap(theme.Space6).AlignItems(ui.Center).Children(func() {
			if len(pv.Capabilities) == 0 {
				display.Badge(c, p, display.BadgeSpec{Text: "未申请额外宿主能力", Tone: display.BadgeNeutral})
			} else {
				for idx, capItem := range pv.Capabilities {
					txt := capItem.Name
					if capItem.Scope != "" {
						txt += " (" + capItem.Scope + ")"
					}
					spec := display.BadgeSpec{Key: fmt.Sprintf("local-cap-%d", idx), Text: txt, Tone: display.BadgeNeutral, Outlined: true}
					if capItem.Name == "process.stdio" {
						spec = display.BadgeSpec{Key: spec.Key, Text: txt, Tone: display.BadgeWarning, Dot: true}
					}
					display.Badge(c, p, spec)
				}
			}
			if strings.EqualFold(pv.Observe, "all") {
				display.Badge(c, p, display.BadgeSpec{Key: "local-observe-all", Text: "observe: all（观察全部会话）", Tone: display.BadgeWarning, Dot: true})
			}
			if strings.EqualFold(pv.Manage, "sessions") {
				display.Badge(c, p, display.BadgeSpec{Key: "local-manage-sessions", Text: "manage: sessions（会话代管）", Tone: display.BadgeDanger, Dot: true})
			}
		})
		buildLocalBadgeRow(c, p, "网络域名白名单：", "local-dom", pv.NetworkDomains, display.BadgeInfo)
		buildLocalBadgeRow(c, p, "外部执行引擎：", "local-engine", pv.Engines, display.BadgeWarning)
		buildLocalBadgeRow(c, p, "宿主代管程序白名单：", "local-bin", pv.ProcessBinaries, display.BadgeDanger)
		if len(pv.ProcessBinaries) > 0 {
			feedback.Banner(c, p, feedback.BannerSpec{
				Key: "market-local-procstdio-warn", Tone: feedback.BannerDanger, Icon: icons.ShieldAlert,
				Detail: "高危权限提示：该插件声明了 process.stdio 能力，信任后可请求宿主启动并与上述白名单内的本机程序通信，请仅信任来源可靠的插件。",
			})
		}
	})
}

func buildLocalBadgeRow(c *ui.Context, p theme.Palette, label, keyPrefix string, items []string, tone display.BadgeTone) {
	if len(items) == 0 {
		return
	}
	ui.Row(c).FillWidth().Wrap().Gap(theme.Space6).AlignItems(ui.Center).Children(func() {
		ui.Text(c, label).FontSize(theme.FontCaption).TextColor(p.InkMuted)
		for idx, item := range items {
			display.Badge(c, p, display.BadgeSpec{Key: fmt.Sprintf("%s-%d", keyPrefix, idx), Text: item, Tone: tone, Outlined: true})
		}
	})
}

func buildLocalUploadFingerprints(c *ui.Context, p theme.Palette, pv stateext.LocalPluginPreview) {
	ui.Column(c.Key("market-local-sha")).FillWidth().Padding(theme.Space8, theme.Space10).Gap(theme.Space4).
		Radius(p.RBtn).Background(p.Input).Border(1, p.LineSoft).Children(func() {
		ui.Text(c, "SHA-256 指纹").FontSize(theme.FontLabel).FontWeight(theme.WeightMedium).TextColor(p.InkMuted)
		if pv.ManifestSHA256 != "" {
			ui.Text(c, "manifest.json: "+pv.ManifestSHA256).Font("monospace").FontSize(theme.FontMicro).TextColor(p.Ink)
		}
		if pv.ArtifactSHA256 != "" {
			artLabel := strings.TrimSpace(pv.ArtifactPath)
			if artLabel == "" {
				artLabel = "artifact"
			}
			ui.Text(c, artLabel+": "+pv.ArtifactSHA256).Font("monospace").FontSize(theme.FontMicro).TextColor(p.Ink)
		}
		if pv.UIAssetsDigest != "" {
			ui.Text(c, "uiAssets: "+pv.UIAssetsDigest).Font("monospace").FontSize(theme.FontMicro).TextColor(p.Ink)
		}
	})
}
