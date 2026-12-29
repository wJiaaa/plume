// resources.go 实现 agent:// 只读自定义资源处理器（agent://models、agent://roles/<name>、agent://<taskId>[/<field.path>]）。
package subagents

import (
	"bytes"
	"cmp"
	"context"
	"encoding/json"
	"fmt"
	"strings"

	"plume/internal/app/shell/turnctl/collab"
	"plume/internal/core/agent/delivery"
	"plume/internal/core/agent/delivery/subagent"
	"plume/internal/core/workspace/resources"
)

type resourceHandler struct{ mod *Module }

var _ resources.Handler = (*resourceHandler)(nil)

func (h *resourceHandler) Scheme() string { return resources.SchemeAgent }

func (h *resourceHandler) Description() string {
	return "Read available models/external engines (agent://models), subagent role definitions (agent://roles/<name>), and structured task outputs (agent://<taskId>[/<field.path>])."
}

func (h *resourceHandler) Writable() bool { return false }

func (h *resourceHandler) Locate(_ context.Context, _ resources.ParsedURL, _ resources.Scope) (string, error) {
	return "", resources.ErrReadOnly
}

func (h *resourceHandler) Write(_ context.Context, _ resources.ParsedURL, _ string, _ resources.Scope) error {
	return resources.ErrReadOnly
}

func (h *resourceHandler) List(ctx context.Context, scope resources.Scope) ([]resources.Entry, error) {
	cwd := cmp.Or(strings.TrimSpace(scope.ProjectCWD), h.mod.lookupSessionCWD(scope.SessionID))
	entries := []resources.Entry{{
		Value:       "agent://models",
		Description: "Available chat models and external CLI engines usable for subagent model overrides.",
	}}
	for _, r := range h.mod.roles.EnabledRoles(cwd) {
		entries = append(entries, resources.Entry{
			Value:       "agent://roles/" + r.Name,
			Description: cmp.Or(r.Description, r.Label),
		})
	}
	if h.mod.svc != nil && strings.TrimSpace(scope.SessionID) != "" {
		if tasks, _, err := h.mod.svc.ListTasks(ctx, collab.ListTasksRequest{ParentSessionID: scope.SessionID, Owner: subagent.ModuleID}); err == nil {
			for _, t := range tasks {
				entries = append(entries, resources.Entry{
					Value:       "agent://" + t.ID,
					Description: fmt.Sprintf("@%s (%s)", t.Agent, t.State),
				})
			}
		}
	}
	return entries, nil
}

func (h *resourceHandler) Resolve(ctx context.Context, parsed resources.ParsedURL, scope resources.Scope) (resources.Resource, error) {
	rest := strings.Trim(strings.TrimSpace(parsed.Path), "/")
	cwd := cmp.Or(strings.TrimSpace(scope.ProjectCWD), h.mod.lookupSessionCWD(scope.SessionID))
	if rest == "models" {
		raw, _ := json.MarshalIndent(map[string]any{"models": h.mod.listModelsSnapshot()}, "", "  ")
		return resources.Resource{URL: parsed.Raw, Content: string(raw), ContentType: "application/json", Label: "models"}, nil
	}
	if rest == "" || rest == "roles" {
		raw, _ := json.MarshalIndent(h.mod.roles.AllRoles(cwd), "", "  ")
		return resources.Resource{URL: parsed.Raw, Content: string(raw), ContentType: "application/json", Label: "roles"}, nil
	}
	if roleName, ok := strings.CutPrefix(rest, "roles/"); ok {
		role, found := h.mod.roles.ResolveRole(cwd, roleName)
		if !found {
			return resources.Resource{}, resources.ErrNotFound
		}
		raw, _ := json.MarshalIndent(role, "", "  ")
		return resources.Resource{URL: parsed.Raw, Content: string(raw), ContentType: "application/json", Label: "@" + role.Name}, nil
	}
	head, subPath, _ := strings.Cut(rest, "/")
	if h.mod.svc != nil {
		if task, found, err := h.mod.svc.GetTask(ctx, collab.GetTaskRequest{ParentSessionID: scope.SessionID, Query: head}); err == nil && found {
			return formatTaskResource(parsed.Raw, task, subPath)
		}
	}
	if subPath == "" {
		if role, found := h.mod.roles.ResolveRole(cwd, head); found {
			raw, _ := json.MarshalIndent(role, "", "  ")
			return resources.Resource{URL: parsed.Raw, Content: string(raw), ContentType: "application/json", Label: "@" + role.Name}, nil
		}
	}
	return resources.Resource{}, resources.ErrNotFound
}

func formatTaskResource(rawURL string, task delivery.TaskRecord, subPath string) (resources.Resource, error) {
	if strings.TrimSpace(subPath) != "" {
		if len(bytes.TrimSpace(task.Yielded)) == 0 {
			return resources.Resource{}, resources.ErrNotFound
		}
		val, ok, err := subagent.LookupDotPath(task.Yielded, subPath)
		if err != nil {
			return resources.Resource{}, err
		}
		if !ok {
			return resources.Resource{}, resources.ErrNotFound
		}
		return resources.Resource{URL: rawURL, Content: string(val), ContentType: "application/json", Label: task.ID}, nil
	}
	if len(bytes.TrimSpace(task.Yielded)) > 0 {
		var pretty bytes.Buffer
		if json.Indent(&pretty, task.Yielded, "", "  ") == nil {
			return resources.Resource{URL: rawURL, Content: pretty.String(), ContentType: "application/json", Label: task.ID}, nil
		}
	}
	if text := strings.TrimSpace(task.ResultText); text != "" {
		return resources.Resource{URL: rawURL, Content: text, ContentType: "text/plain", Label: task.ID}, nil
	}
	raw, _ := json.MarshalIndent(task, "", "  ")
	return resources.Resource{URL: rawURL, Content: string(raw), ContentType: "application/json", Label: task.ID}, nil
}
