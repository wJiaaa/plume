// overlays_context_manifest.go 在上下文用量弹层内渲染「实际请求上下文清单」只读透明视图，
// 展示人格与角色来源、四类只读约束原因、直连/延迟工具数、S0–S3/H1–H2 分层 Token 占用、裁剪警告与最近缓存归因。
package overlays

import (
	"slices"
	"strings"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"plume/internal/app/state"
	"plume/internal/app/state/kit"
	"plume/internal/core/session"
	"plume/internal/infra/locales"
	"plume/internal/ui/tokens/theme"
)

type ctxManifestSnap struct {
	info state.ContextManifestInfo
	ok   bool
}

type manifestLayerSpec struct {
	id    string
	label func(locales.Messages) string
}

var canonicalManifestLayers = []manifestLayerSpec{
	{id: "S0_charter", label: locales.Messages.ContextManifestLayerCharter},
	{id: "S1_persona_role", label: locales.Messages.ContextManifestLayerPersonaRole},
	{id: "S2_workspace_project", label: locales.Messages.ContextManifestLayerWorkspace},
	{id: "S3_knowledge_index", label: locales.Messages.ContextManifestLayerKnowledge},
	{id: "H1_history", label: locales.Messages.ContextManifestLayerHistory},
	{id: "H2_event", label: locales.Messages.ContextManifestLayerEvents},
}

type manifestReadOnlySpec struct {
	reason string
	label  func(locales.Messages) string
}

var canonicalReadOnlyReasons = []manifestReadOnlySpec{
	{reason: "plan", label: locales.Messages.ContextManifestReadOnlyPlan},
	{reason: "policy", label: locales.Messages.ContextManifestReadOnlyPolicy},
	{reason: "isolation", label: locales.Messages.ContextManifestReadOnlyIsolation},
	{reason: "inherited", label: locales.Messages.ContextManifestReadOnlyInherited},
}

func (v *ctxPopoverView) renderManifestSection() {
	inkCol := theme.ColorOf(v.r, func(cur theme.Palette) s.Color { return cur.Ink })
	inkMutedCol := theme.ColorOf(v.r, func(cur theme.Palette) s.Color { return cur.InkMuted })
	inkFaintCol := theme.ColorOf(v.r, func(cur theme.Palette) s.Color { return cur.InkFaint })
	warnCol := theme.ColorOf(v.r, func(cur theme.Palette) s.Color { return cur.Warning })

	ui.Column().Key("ctx-manifest-section").Style(
		s.Width(s.Fill), s.Padding(theme.Space10, 8, 0, 8), s.Gap(theme.Space6),
		s.BorderWidth(1, 0, 0, 0),
		s.BorderColor(theme.ColorOf(v.r, func(cur theme.Palette) s.Color { return cur.LineSoft })),
	).Children(func() {
		ui.Text(locales.ContextManifestTitle).Style(
			s.FontSize(theme.FontCaption), s.FontWeight(theme.WeightMedium),
			s.TextColor(inkMutedCol), s.SingleLine(true),
		)

		// 1. 身份与角色来源（含 PersonaPolicy）
		v.renderManifestKVRow("ctx-manifest-identity",
			locales.Messages.ContextManifestIdentity,
			func(m locales.Messages, info state.ContextManifestInfo) string {
				return formatManifestIdentity(m, info)
			}, false)

		// 2. 精确只读原因（按 plan / policy / isolation / inherited 分项展示）
		ui.Show(func() bool {
			info := v.manifest.Get().info
			return info.EffectiveReadOnly && len(info.ReadOnlyReasons) > 0
		}, func() {
			ui.Row().Key("ctx-manifest-readonly").Style(s.Width(s.Fill), s.Align(s.Center), s.Gap(theme.Space6)).Children(func() {
				ui.Text(locales.ContextManifestReadOnly).Style(
					s.FontSize(theme.FontCaption), s.TextColor(inkMutedCol), s.SingleLine(true), s.NoShrink(true),
				)
				ui.Spacer()
				ui.Row().Style(s.Wrap(true), s.Justify(s.End), s.Gap(theme.Space4), s.MinWidth(0), s.Shrink(1)).Children(func() {
					for _, spec := range canonicalReadOnlyReasons {
						reason := spec.reason
						labelFn := spec.label
						ui.Show(func() bool {
							return slices.Contains(v.manifest.Get().info.ReadOnlyReasons, reason)
						}, func() {
							ui.Box().Key("ctx-manifest-ro-"+reason).Style(
								s.Padding(1, 6),
								theme.StyleOf(v.r, func(cur theme.Palette) s.Attr {
									return s.Of(
										s.Radius(cur.RSM),
										s.Background(cur.Warning.Alpha(theme.Lerp(0.12, 0.16, cur.DarkMix))),
									)
								}),
							).Children(func() {
								ui.Text(func() string { return labelFn(locales.In(v.c.Locale())) }).Style(
									s.FontSize(theme.FontMicro), s.TextColor(warnCol), s.SingleLine(true),
								)
							})
						})
					}
				})
			})
		})

		// 3. 直连与延迟发现工具数
		v.renderManifestKVRow("ctx-manifest-tools",
			locales.Messages.ContextManifestTools,
			func(m locales.Messages, info state.ContextManifestInfo) string {
				return m.ContextManifestToolsSummary(info.DirectToolCount, info.DeferredToolCount)
			}, true)

		// 4. 分层段 Token 占用（S0–S3 / H1 / H2）
		ui.Show(func() bool { return len(v.manifest.Get().info.Segments) > 0 }, func() {
			ui.Column().Key("ctx-manifest-layers").Style(s.Width(s.Fill), s.Padding(theme.Space4, 0, 0, 0), s.Gap(2)).Children(func() {
				ui.Text(locales.ContextManifestLayers).Style(
					s.FontSize(theme.FontMicro), s.TextColor(inkFaintCol), s.SingleLine(true),
				)
				for _, spec := range canonicalManifestLayers {
					layerID := spec.id
					labelFn := spec.label
					ui.Show(func() bool {
						return manifestLayerTokens(v.manifest.Get().info.Segments, layerID) > 0
					}, func() {
						ui.Row().Key("ctx-manifest-layer-"+layerID).Style(s.Width(s.Fill), s.Align(s.Center), s.Gap(theme.Space6)).Children(func() {
							ui.Text(func() string { return labelFn(locales.In(v.c.Locale())) }).Style(
								s.FontSize(theme.FontSmall), s.TextColor(inkMutedCol), s.SingleLine(true),
							)
							ui.Spacer()
							ui.Text(func() string {
								return kit.FormatTokens(manifestLayerTokens(v.manifest.Get().info.Segments, layerID))
							}).Style(
								s.FontSize(theme.FontSmall), s.TextColor(inkCol),
								s.FontFeatures("tnum"), s.SingleLine(true), s.NoShrink(true),
							)
						})
					})
				}
			})
		})

		// 5. 预算裁剪提示
		ui.Show(func() bool { return len(v.manifest.Get().info.TrimmedSegmentIDs) > 0 }, func() {
			ui.Box().Key("ctx-manifest-trimmed").Style(
				s.Width(s.Fill), s.Padding(6, 8),
				theme.StyleOf(v.r, func(cur theme.Palette) s.Attr {
					return s.Of(
						s.Radius(cur.RSM),
						s.Background(cur.Warning.Alpha(theme.Lerp(0.10, 0.14, cur.DarkMix))),
					)
				}),
			).Children(func() {
				ui.Text(func() string {
					ids := v.manifest.Get().info.TrimmedSegmentIDs
					return locales.In(v.c.Locale()).ContextManifestTrimmedWarn(len(ids), strings.Join(ids, ", "))
				}).Style(s.FontSize(theme.FontMicro), s.TextColor(warnCol), s.LineHeight(1.4))
			})
		})

		// 6. 最近一次缓存失效/复用归因
		ui.Show(func() bool {
			info := v.manifest.Get().info
			return info.LastRebuildCause != "" || info.LastCacheMetricsAvail || info.TurnID != ""
		}, func() {
			v.renderManifestKVRow("ctx-manifest-cache-cause",
				locales.Messages.ContextManifestRebuildLabel,
				func(m locales.Messages, info state.ContextManifestInfo) string {
					return formatManifestRebuildCause(m, info)
				}, false)
		})
	})
}

func (v *ctxPopoverView) renderManifestKVRow(
	key string,
	labelFn func(locales.Messages) string,
	valueFn func(locales.Messages, state.ContextManifestInfo) string,
	tabular bool,
) {
	inkCol := theme.ColorOf(v.r, func(cur theme.Palette) s.Color { return cur.Ink })
	inkMutedCol := theme.ColorOf(v.r, func(cur theme.Palette) s.Color { return cur.InkMuted })
	valStyle := []s.Attr{
		s.FontSize(theme.FontSmall), s.TextColor(inkCol),
		s.TextAlign(s.End), s.Grow(1), s.MinWidth(0), s.SingleLine(true),
	}
	if tabular {
		valStyle = append(valStyle, s.FontFeatures("tnum"))
	}
	ui.Row().Key(key).Style(s.Width(s.Fill), s.Align(s.Center), s.Gap(theme.Space8)).Children(func() {
		ui.Text(func() string { return labelFn(locales.In(v.c.Locale())) }).Style(
			s.FontSize(theme.FontCaption), s.TextColor(inkMutedCol), s.SingleLine(true), s.NoShrink(true),
		)
		ui.Text(func() string {
			return valueFn(locales.In(v.c.Locale()), v.manifest.Get().info)
		}).Style(valStyle...)
	})
}

func manifestLayerTokens(segs []state.ContextManifestSegment, layerID string) int {
	total := 0
	for _, seg := range segs {
		if seg.Layer == layerID {
			total += seg.Tokens
		}
	}
	return total
}

func formatManifestIdentity(m locales.Messages, info state.ContextManifestInfo) string {
	persona := formatManifestPersona(m, info.PersonaPresetID, info.PersonaCustom)
	roleID := strings.TrimSpace(info.RoleID)
	if roleID == "" {
		return persona
	}
	policy := formatManifestRolePolicy(m, info.PersonaPolicy)
	if policy == "" {
		return persona + " · " + roleID
	}
	return persona + " · " + roleID + " (" + policy + ")"
}

func formatManifestPersona(m locales.Messages, presetID string, custom bool) string {
	if custom {
		return m.ContextManifestCustomPersona()
	}
	switch strings.ToLower(strings.TrimSpace(presetID)) {
	case "", "default":
		return m.ContextManifestDefaultPersona()
	case "general":
		return m.PromptPresetGeneral()
	case "coding":
		return m.PromptPresetCoding()
	default:
		return strings.TrimSpace(presetID)
	}
}

func formatManifestRolePolicy(m locales.Messages, policy string) string {
	switch strings.ToLower(strings.TrimSpace(policy)) {
	case "inherit":
		return m.ContextManifestRolePolicyInherit()
	case "replace":
		return m.ContextManifestRolePolicyReplace()
	case "none":
		return m.ContextManifestRolePolicyNone()
	default:
		return ""
	}
}

func formatManifestRebuildCause(m locales.Messages, info state.ContextManifestInfo) string {
	cause := info.LastRebuildCause
	switch strings.TrimSpace(string(cause)) {
	case "":
		if !info.LastCacheMetricsAvail {
			return m.ContextManifestRebuildUnknown()
		}
		return m.ContextManifestRebuildHit()
	case "cache_hit":
		return m.ContextManifestRebuildHit()
	case "first_request":
		return m.ContextManifestRebuildFirst()
	case string(session.AttrCausePersonaChanged):
		return m.ContextManifestRebuildPersona()
	case string(session.AttrCauseRoleChanged):
		return m.ContextManifestRebuildRole()
	case string(session.AttrCauseWorkspaceChanged):
		return m.ContextManifestRebuildWorkspace()
	case string(session.AttrCausePrivacyRevoked):
		return m.ContextManifestRebuildPrivacy()
	case string(session.AttrCauseToolCatalogChanged), "tools_changed":
		return m.ContextManifestRebuildTools()
	case string(session.AttrCausePromptChanged), "content_changed":
		if segID := strings.TrimSpace(info.LastDivergedSegmentID); segID != "" {
			return m.ContextManifestRebuildContent(segID)
		}
		return m.ContextManifestRebuildContentPlain()
	case string(session.AttrCauseHistoryRewritten):
		return m.ContextManifestRebuildHistory()
	case string(session.AttrCauseCompaction):
		return m.ContextManifestRebuildCompaction()
	case string(session.AttrCauseModelChanged):
		return m.ContextManifestRebuildModel()
	case string(session.AttrCauseRewind):
		return m.ContextManifestRebuildRewind()
	case "session_changed":
		return m.ContextManifestRebuildSession()
	case string(session.AttrCauseProviderEviction), "ttl_expired":
		return m.ContextManifestRebuildTTL()
	case string(session.AttrCauseProviderUnknown):
		return m.ContextManifestRebuildUnknown()
	default:
		if segID := strings.TrimSpace(info.LastDivergedSegmentID); segID != "" {
			return m.ContextManifestRebuildContent(segID)
		}
		return m.ContextManifestRebuildContentPlain()
	}
}
