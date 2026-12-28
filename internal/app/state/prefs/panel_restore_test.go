// panel_restore_test.go 验证单轨 SavedPanelState / SavedPanelTab 的 RestoreBlob 解码、Key/Owner/ActiveKey 规范化与幂等性。
package prefs

import (
	"encoding/json"
	"reflect"
	"testing"
)

func TestDecodePanelRestoreBlob(t *testing.T) {
	type sample struct {
		Dir  string `json:"dir"`
		Wrap *bool  `json:"wrap"`
	}

	if err := DecodePanelRestoreBlob(json.RawMessage(`{"dir":"/repo"}`), nil); err == nil {
		t.Fatal("nil dst 必须返回错误")
	}

	dst := sample{Dir: "keep"}
	if err := DecodePanelRestoreBlob(nil, &dst); err != nil || dst.Dir != "keep" {
		t.Fatalf("空 raw 应返回 nil 并保持 dst 不变: err=%v dst=%+v", err, dst)
	}
	if err := DecodePanelRestoreBlob(json.RawMessage("  null \n"), &dst); err != nil || dst.Dir != "keep" {
		t.Fatalf("null raw 应返回 nil 并保持 dst 不变: err=%v dst=%+v", err, dst)
	}

	var decoded sample
	if err := DecodePanelRestoreBlob(json.RawMessage(`{"dir":"/repo/x","wrap":false}`), &decoded); err != nil {
		t.Fatalf("合法 blob 解码失败: %v", err)
	}
	if decoded.Dir != "/repo/x" || decoded.Wrap == nil || *decoded.Wrap {
		t.Fatalf("解码结果异常: %+v", decoded)
	}

	if err := DecodePanelRestoreBlob(json.RawMessage(`{invalid`), &decoded); err == nil {
		t.Fatal("非法 JSON 必须返回错误")
	}
}

func TestLoadPreferencesNormalizesPanelSessionsSingleTrack(t *testing.T) {
	dir := t.TempDir()
	rawJSON := `{
  "theme": "dark",
  "panelSessions": {
    "s-single-track": {
      "open": true,
      "width": 520,
      "activeKey": "preview:/repo/README.md",
      "tabs": [
        {
          "kind": "files",
          "restoreBlob": { "dir": "/repo/app" }
        },
        {
          "kind": "git",
          "restoreVersion": 1,
          "restoreBlob": null
        },
        {
          "kind": "terminal"
        },
        {
          "key": "terminal:1",
          "kind": "terminal",
          "owner": "builtin",
          "restoreVersion": 1,
          "restoreBlob": { "dir": "/repo/worker", "customTitle": "Worker" }
        },
        {
          "kind": "preview",
          "restoreVersion": 1,
          "restoreBlob": { "filePath": "/repo/README.md", "wrap": false }
        },
        {
          "kind": "preview",
          "restoreVersion": 1,
          "restoreBlob": { "filePath": "/repo/README.md" }
        },
        {
          "key": "files",
          "kind": "files",
          "owner": "custom-owner"
        },
        {
          "kind": "side-chat",
          "title": "侧边聊天"
        },
        {
          "kind": "subagents",
          "title": "子智能体"
        },
        {
          "kind": "ext:demo:board",
          "title": "主看板"
        },
        {
          "kind": "ext:demo:board",
          "title": "副看板"
        }
      ]
    },
    "s-dangling-active": {
      "open": true,
      "activeKey": "ghost",
      "tabs": [
        {"key": "tasks", "kind": "tasks", "owner": "builtin", "restoreVersion": 1},
        {"key": "files", "kind": "files", "owner": "builtin"}
      ]
    },
    "s-empty-tabs": {
      "open": false,
      "activeKey": "files",
      "tabs": []
    }
  }
}`
	if err := WritePreferences(dir, []byte(rawJSON)); err != nil {
		t.Fatalf("写入偏好失败: %v", err)
	}

	got, err := LoadPreferences(dir)
	if err != nil {
		t.Fatalf("LoadPreferences 失败: %v", err)
	}

	sess := got.PanelSessions["s-single-track"]
	if !sess.Open || sess.Width != 520 || sess.ActiveKey != "preview:/repo/README.md" {
		t.Fatalf("s-single-track 元数据或 ActiveKey 异常: %+v", sess)
	}

	wantTabs := []SavedPanelTab{
		{Key: "files:2", Kind: "files", Owner: BuiltinPanelOwner, RestoreVersion: PanelRestoreBlobVersionV1, RestoreBlob: json.RawMessage(`{"dir":"/repo/app"}`)},
		{Key: "git", Kind: "git", Owner: BuiltinPanelOwner},
		{Key: "terminal:2", Kind: "terminal", Owner: BuiltinPanelOwner},
		{Key: "terminal:1", Kind: "terminal", Owner: BuiltinPanelOwner, RestoreVersion: PanelRestoreBlobVersionV1, RestoreBlob: json.RawMessage(`{"dir":"/repo/worker","customTitle":"Worker"}`)},
		{Key: "preview:/repo/README.md", Kind: "preview", Owner: BuiltinPanelOwner, RestoreVersion: PanelRestoreBlobVersionV1, RestoreBlob: json.RawMessage(`{"filePath":"/repo/README.md","wrap":false}`)},
		{Key: "preview:/repo/README.md#2", Kind: "preview", Owner: BuiltinPanelOwner, RestoreVersion: PanelRestoreBlobVersionV1, RestoreBlob: json.RawMessage(`{"filePath":"/repo/README.md"}`)},
		{Key: "files", Kind: "files", Owner: "custom-owner"},
		{Key: "side-chat", Kind: "side-chat", Owner: BuiltinPanelOwner, Title: "侧边聊天"},
		{Key: "subagents", Kind: "subagents", Owner: BuiltinPanelOwner, Title: "子智能体"},
		{Key: "ext:demo:board", Kind: "ext:demo:board", Owner: "demo", Title: "主看板"},
		{Key: "ext:demo:board:2", Kind: "ext:demo:board", Owner: "demo", Title: "副看板"},
	}
	if !reflect.DeepEqual(sess.Tabs, wantTabs) {
		t.Fatalf("s-single-track 规范化结果不符:\ngot = %#v\nwant= %#v", sess.Tabs, wantTabs)
	}

	dangling := got.PanelSessions["s-dangling-active"]
	if dangling.ActiveKey != "tasks" || dangling.Tabs[0].RestoreVersion != 0 {
		t.Fatalf("悬空 ActiveKey 应回退 Tabs[0].Key 且空 blob 应归零 RestoreVersion: %+v", dangling)
	}

	empty := got.PanelSessions["s-empty-tabs"]
	if empty.ActiveKey != "" || empty.Tabs != nil {
		t.Fatalf("空 Tabs 会话应清空 ActiveKey 并将空切片规范化为 nil: %#v", empty)
	}

	if inferPanelTabOwner("unknown-kind") != "" {
		t.Fatalf("未知面板种类不应推断为 builtin owner: %q", inferPanelTabOwner("unknown-kind"))
	}

	// 验证落盘后二次加载与再次规范化保持严格幂等。
	body, err := json.MarshalIndent(got, "", "  ")
	if err != nil {
		t.Fatalf("序列化规范化偏好失败: %v", err)
	}
	if err := WritePreferences(dir, body); err != nil {
		t.Fatalf("回写偏好失败: %v", err)
	}
	reloaded, err := LoadPreferences(dir)
	if err != nil {
		t.Fatalf("二次 LoadPreferences 失败: %v", err)
	}
	if !reflect.DeepEqual(reloaded, got) {
		t.Fatalf("二次加载结果不一致:\ngot = %#v\nwant= %#v", reloaded, got)
	}
	normalizePanelSessions(&reloaded)
	if !reflect.DeepEqual(reloaded, got) {
		t.Fatalf("重复 normalizePanelSessions 不得改变状态")
	}
}
