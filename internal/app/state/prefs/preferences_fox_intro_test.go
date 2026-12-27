// preferences_fox_intro_test.go 验证 FoxIntroCompleted 偏好字段的 JSON 持久化及老版本数据升级兼容性。
package prefs

import (
	"encoding/json"
	"testing"
)

func TestPreferencesFoxIntroCompletedJSONAndUpgradeCompat(t *testing.T) {
	// 1. 老用户 preferences.json 只有 onboardingCompleted=true 而无 foxIntroCompleted 时，反序列化后 FoxIntroCompleted 为 false。
	legacy := []byte(`{"theme":"system","onboardingCompleted":true}`)
	var p Preferences
	if err := json.Unmarshal(legacy, &p); err != nil {
		t.Fatalf("反序列化旧偏好失败: %v", err)
	}
	if !p.OnboardingCompleted || p.FoxIntroCompleted {
		t.Fatalf("老数据升级解析异常: onboarding=%v foxIntro=%v", p.OnboardingCompleted, p.FoxIntroCompleted)
	}

	// 2. 标记完成后双字段均落盘并能正确回读。
	p.FoxIntroCompleted = true
	raw, err := json.Marshal(p)
	if err != nil {
		t.Fatalf("序列化偏好失败: %v", err)
	}
	var reloaded Preferences
	if err := json.Unmarshal(raw, &reloaded); err != nil {
		t.Fatalf("回读偏好失败: %v", err)
	}
	if !reloaded.FoxIntroCompleted || !reloaded.OnboardingCompleted {
		t.Fatalf("回读后标记缺失: onboarding=%v foxIntro=%v", reloaded.OnboardingCompleted, reloaded.FoxIntroCompleted)
	}
}
