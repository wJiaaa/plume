// inproc_manifest_clone_test.go 校验 cloneManifest 对 Roles 与 AssistantPolicy（含嵌套切片）的深拷贝隔离性。
package pluginhost

import (
	"testing"

	"github.com/wJiaaa/plume/pkg/pluginapi"
)

func TestCloneManifestDeepCopiesRolesAndAssistantPolicy(t *testing.T) {
	allow := []string{"read", "grep"}
	emptyAllow := []string{}
	orig := pluginapi.Manifest{
		ManifestVersion: pluginapi.ManifestVersion,
		ID:              "com.example.roles",
		Version:         "1.0.0",
		DisplayName:     "Roles Demo",
		API:             pluginapi.V2_15Range,
		Runtime:         pluginapi.RuntimeNativeBin,
		Roles: []pluginapi.RoleDecl{
			{
				ID:           "reviewer",
				Duty:         "Inspect diffs",
				AllowTools:   &allow,
				DenyTools:    []string{"bash"},
				Interactions: []string{"choices"},
			},
			{
				ID:         "silent",
				Duty:       "No tools",
				AllowTools: &emptyAllow,
			},
		},
		AssistantPolicy: &pluginapi.AssistantPolicy{
			DenyBuiltinTools: []string{"write", "edit"},
		},
	}

	cloned := cloneManifest(orig)

	// 篡改源清单的全部切片与指针内容，确认克隆副本完全隔离。
	allow[0] = "mutated-allow"
	orig.Roles[0].DenyTools[0] = "mutated-deny"
	orig.Roles[0].Interactions[0] = "mutated-interaction"
	orig.Roles[0].Duty = "mutated-duty"
	orig.AssistantPolicy.DenyBuiltinTools[0] = "mutated-builtin"
	orig.AssistantPolicy.DenyBuiltinTools = append(orig.AssistantPolicy.DenyBuiltinTools, "extra")

	if len(cloned.Roles) != 2 {
		t.Fatalf("len(cloned.Roles) = %d, want 2", len(cloned.Roles))
	}
	if cloned.Roles[0].Duty != "Inspect diffs" {
		t.Fatalf("cloned.Roles[0].Duty mutated to %q", cloned.Roles[0].Duty)
	}
	if cloned.Roles[0].AllowTools == nil || len(*cloned.Roles[0].AllowTools) != 2 || (*cloned.Roles[0].AllowTools)[0] != "read" {
		t.Fatalf("cloned.Roles[0].AllowTools leaked mutation: %+v", cloned.Roles[0].AllowTools)
	}
	if len(cloned.Roles[0].DenyTools) != 1 || cloned.Roles[0].DenyTools[0] != "bash" {
		t.Fatalf("cloned.Roles[0].DenyTools leaked mutation: %+v", cloned.Roles[0].DenyTools)
	}
	if len(cloned.Roles[0].Interactions) != 1 || cloned.Roles[0].Interactions[0] != "choices" {
		t.Fatalf("cloned.Roles[0].Interactions leaked mutation: %+v", cloned.Roles[0].Interactions)
	}
	if cloned.Roles[1].AllowTools == nil || len(*cloned.Roles[1].AllowTools) != 0 {
		t.Fatalf("non-nil empty AllowTools must remain non-nil empty slice, got %+v", cloned.Roles[1].AllowTools)
	}
	if cloned.AssistantPolicy == nil ||
		len(cloned.AssistantPolicy.DenyBuiltinTools) != 2 ||
		cloned.AssistantPolicy.DenyBuiltinTools[0] != "write" ||
		cloned.AssistantPolicy.DenyBuiltinTools[1] != "edit" {
		t.Fatalf("cloned.AssistantPolicy leaked mutation: %+v", cloned.AssistantPolicy)
	}
}
