package pluginapi

import "testing"

func TestV1_1NegotiationAndStewardCapabilities(t *testing.T) {
	// v1.1 宿主必须无缝兼容旧 v1.0 插件（协商得 1.0）。
	v10, err := Negotiate(V1_1Range, V1Range)
	if err != nil || v10.Major != 1 || v10.Minor != 0 {
		t.Fatalf("v1.1 宿主应与 v1.0 插件协商为 1.0，got=%v err=%v", v10, err)
	}
	// v1.1 宿主与 v1.1 插件应协商为 1.1。
	v11, err := Negotiate(V1_1Range, V1_1Range)
	if err != nil || v11.Major != 1 || v11.Minor != 1 {
		t.Fatalf("v1.1 宿主应与 v1.1 插件协商为 1.1，got=%v err=%v", v11, err)
	}
	if !ValidCapability(CapSessionObserveAll) || !ValidCapability(CapSessionManage) {
		t.Fatal("v1.1 Steward 能力常量应被 ValidCapability 识别")
	}

	notice := StewardTurnNotice{
		SessionRef:  "sess-1",
		PluginID:    "com.plume.steward",
		DisplayName: "Steward Probe",
		Unverified:  true,
	}
	if err := notice.Validate(); err != nil {
		t.Fatalf("合法 StewardTurnNotice 校验失败：%v", err)
	}
	notice.Unverified = false
	if err := notice.Validate(); err == nil {
		t.Fatal("尝试把代管转话伪装成已核实（Unverified=false）必须被拒绝")
	}
	// 含控制字符的 DisplayName / RelayOrigin 必须被拒。
	badNotice := StewardTurnNotice{SessionRef: "s1", PluginID: "com.plume.steward", DisplayName: "bad\nname", Unverified: true}
	if err := badNotice.Validate(); err == nil {
		t.Fatal("包含换行控制字符的 DisplayName 必须被拒绝")
	}
	// 声明 v1.0 的清单禁止使用 v1.1 Steward 能力。
	m10 := Manifest{
		ManifestVersion: ManifestVersion,
		ID:              "com.example.old",
		Version:         "1.0.0",
		DisplayName:     "Old",
		API:             V1Range,
		Artifacts:       map[string]Artifact{"darwin-arm64": {Path: "bin/darwin-arm64/plugin", SHA256: "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"}},
		Capabilities:    []Capability{CapSessionManage},
	}
	if err := m10.Validate(); err == nil {
		t.Fatal("api.maxMinor=0 的清单不得声明 v1.1 session.manage 能力")
	}
}
