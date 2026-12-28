// manifest.go 定义 plume.festival 的内置发行标识与 v2 清单。
package festival

import (
	"strings"

	"github.com/wJiaaa/plume/pkg/pluginapi"
)

const (
	// PluginID 是节日氛围插件的内置发行标识。
	PluginID = "plume.festival"

	defaultPluginVersion = "1.0.0"
	backdropSlotID       = "festival"
)

func normalizeIdentity(id pluginapi.Identity) pluginapi.Identity {
	if id.ID = strings.TrimSpace(id.ID); id.ID == "" {
		id.ID = PluginID
	}
	if id.Version = strings.TrimSpace(id.Version); id.Version == "" {
		id.Version = defaultPluginVersion
	}
	if id.API == (pluginapi.VersionRange{}) {
		id.API = pluginapi.V2_14Range
	}
	return id
}

func buildManifest(id pluginapi.Identity) pluginapi.Manifest {
	return pluginapi.Manifest{
		ManifestVersion: pluginapi.ManifestVersion,
		ID:              id.ID,
		Version:         id.Version,
		DisplayName:     "节日氛围",
		Description:     "冬日、新年和春节时，在首页画上一点应景的像素小景；平常日子不出现。",
		Category:        pluginapi.CategoryAppearance,
		Icon:            "calendar",
		API:             id.API,
		Runtime:         pluginapi.RuntimeNativeBin,
		Activation: pluginapi.ActivationSpec{
			Mode:   pluginapi.ActivationOnStartup,
			Reason: "Publish the home backdrop for the current local date",
		},
		Capabilities: []pluginapi.CapabilityGrant{
			{Name: pluginapi.CapUIPublish, Reason: "Publish the festive home backdrop"},
		},
		UISlots: []pluginapi.UISlotDecl{{
			Kind:        pluginapi.UISlotHomeBackdrop,
			ID:          backdropSlotID,
			Title:       "节日氛围",
			Description: "冬日、新年和春节时，在首页画上一点应景的像素小景；平常日子不出现。",
			Icon:        "calendar",
			Locales: map[string]pluginapi.UISlotText{
				"en": {Title: "Festive touches", Description: "Small pixel scenes on the home page in winter, at New Year and over the Spring Festival. Nothing on ordinary days."},
			},
		}},
	}
}
