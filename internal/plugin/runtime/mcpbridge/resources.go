// resources.go 实现本地 HTTP MCP 桥的 resources/list、resources/templates/list 与 resources/read 协议，
// 将活跃回合的 resources.Router（agent://、skill://、scratch://、artifact:// 等）只读暴露给外部执行引擎。
package mcpbridge

import (
	"bytes"
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"time"
	"unicode/utf8"

	"plume/internal/core/agent"
	"plume/internal/core/workspace/resources"
)

const (
	rpcCodeResourceNotFound  = -32002
	mcpListRemoteSchemeLimit = 2 * time.Second
)

type mcpResourcesCapability struct {
	Subscribe   bool `json:"subscribe"`
	ListChanged bool `json:"listChanged"`
}

type mcpResource struct {
	URI         string `json:"uri"`
	Name        string `json:"name"`
	Description string `json:"description,omitempty"`
	MimeType    string `json:"mimeType,omitempty"`
}

type mcpResourcesListResult struct {
	Resources []mcpResource `json:"resources"`
}

type mcpResourceTemplate struct {
	URITemplate string `json:"uriTemplate"`
	Name        string `json:"name"`
	Description string `json:"description,omitempty"`
	MimeType    string `json:"mimeType,omitempty"`
}

type mcpResourceTemplatesListResult struct {
	ResourceTemplates []mcpResourceTemplate `json:"resourceTemplates"`
}

type mcpResourceContent struct {
	URI      string `json:"uri"`
	MimeType string `json:"mimeType,omitempty"`
	Text     string `json:"text"`
}

type mcpReadResourceResult struct {
	Contents []mcpResourceContent `json:"contents"`
}

func activeResourceRouter(rc requestContext) *resources.Router {
	if rc.active == nil || rc.active.toolCtx == nil {
		return nil
	}
	return rc.active.toolCtx.Resources
}

func hasReadableResources(tc *agent.ToolContext) bool {
	return tc != nil && tc.Resources != nil && len(tc.Resources.Schemes()) > 0
}

func activeResourceSchemes(rc requestContext) []string {
	router := activeResourceRouter(rc)
	if router == nil {
		return nil
	}
	infos := router.Schemes()
	if len(infos) == 0 {
		return nil
	}
	out := make([]string, 0, len(infos))
	for _, info := range infos {
		if sch := strings.TrimSpace(info.Scheme); sch != "" {
			out = append(out, sch+"://")
		}
	}
	return out
}

func (s *Server) handleResourcesList(w http.ResponseWriter, r *http.Request, rc requestContext, req rpcRequest) {
	router := activeResourceRouter(rc)
	if router == nil {
		writeRPCResult(w, rc.routeID, req.ID, mcpResourcesListResult{Resources: []mcpResource{}})
		return
	}
	execCtx, execCancel := deriveTurnExecContext(r.Context(), rc.active.turnCtx)
	defer execCancel()

	scope := resources.Scope{SessionID: rc.sessionID}
	items := make([]mcpResource, 0)
	for _, info := range router.Schemes() {
		listCtx := execCtx
		var cancel context.CancelFunc
		if info.Scheme == resources.SchemeMCP {
			listCtx, cancel = context.WithTimeout(execCtx, mcpListRemoteSchemeLimit)
		}
		entries, err := router.ListScheme(listCtx, info.Scheme, scope)
		if cancel != nil {
			cancel()
		}
		if err != nil {
			continue
		}
		for _, e := range entries {
			uri := strings.TrimSpace(e.Value)
			if uri == "" {
				continue
			}
			items = append(items, mcpResource{
				URI:         uri,
				Name:        uri,
				Description: strings.TrimSpace(e.Description),
			})
		}
	}
	writeRPCResult(w, rc.routeID, req.ID, mcpResourcesListResult{Resources: items})
}

func (s *Server) handleResourceTemplatesList(w http.ResponseWriter, rc requestContext, req rpcRequest) {
	router := activeResourceRouter(rc)
	if router == nil {
		writeRPCResult(w, rc.routeID, req.ID, mcpResourceTemplatesListResult{ResourceTemplates: []mcpResourceTemplate{}})
		return
	}
	templates := make([]mcpResourceTemplate, 0)
	for _, info := range router.Schemes() {
		desc := strings.TrimSpace(info.Description)
		if info.Scheme == resources.SchemeAgent {
			templates = append(templates,
				mcpResourceTemplate{
					URITemplate: "agent://{id}",
					Name:        "agent",
					Description: desc,
				},
				mcpResourceTemplate{
					URITemplate: "agent://{id}/{field}",
					Name:        "agent-field",
					Description: desc,
				},
			)
			continue
		}
		templates = append(templates, mcpResourceTemplate{
			URITemplate: info.Scheme + "://{path}",
			Name:        info.Scheme,
			Description: desc,
		})
	}
	writeRPCResult(w, rc.routeID, req.ID, mcpResourceTemplatesListResult{ResourceTemplates: templates})
}

func (s *Server) handleResourcesRead(w http.ResponseWriter, r *http.Request, rc requestContext, req rpcRequest) {
	if rc.active == nil {
		writeRPCError(w, rc.routeID, req.ID, rpcCodeNoActiveTurn, "no active turn for session")
		return
	}
	var params struct {
		URI string `json:"uri"`
	}
	if len(bytes.TrimSpace(req.Params)) == 0 || json.Unmarshal(req.Params, &params) != nil {
		writeRPCError(w, rc.routeID, req.ID, rpcCodeInvalidParams, "invalid resources/read params")
		return
	}
	uri := strings.TrimSpace(params.URI)
	if uri == "" {
		writeRPCError(w, rc.routeID, req.ID, rpcCodeInvalidParams, "resource uri is required")
		return
	}
	router := activeResourceRouter(rc)
	if router == nil {
		writeRPCError(w, rc.routeID, req.ID, rpcCodeResourceNotFound, "resource router unavailable")
		return
	}
	if !router.CanResolve(uri) {
		writeRPCError(w, rc.routeID, req.ID, rpcCodeInvalidParams, fmt.Sprintf("unsupported resource uri: %s", uri))
		return
	}

	execCtx, execCancel := deriveTurnExecContext(r.Context(), rc.active.turnCtx)
	defer execCancel()

	res, err := router.Resolve(execCtx, uri, resources.Scope{SessionID: rc.sessionID})
	if err != nil {
		writeRPCError(w, rc.routeID, req.ID, resourceErrorToRPCCode(err), err.Error())
		return
	}
	writeRPCResult(w, rc.routeID, req.ID, mcpReadResourceResult{
		Contents: []mcpResourceContent{{
			URI:      cmp.Or(strings.TrimSpace(res.URL), uri),
			MimeType: cmp.Or(strings.TrimSpace(res.ContentType), "text/plain"),
			Text:     formatMCPResourceText(res),
		}},
	})
}

func resourceErrorToRPCCode(err error) int {
	switch {
	case errors.Is(err, resources.ErrNotFound):
		return rpcCodeResourceNotFound
	case errors.Is(err, resources.ErrInvalidURL),
		errors.Is(err, resources.ErrUnknownScheme),
		errors.Is(err, resources.ErrInvalidRange),
		errors.Is(err, resources.ErrOffsetOutOfRange):
		return rpcCodeInvalidParams
	default:
		return rpcCodeNoActiveTurn
	}
}

func formatMCPResourceText(res resources.Resource) string {
	text := res.Content
	if utf8.RuneCountInString(text) > resources.OutputBudget {
		runes := []rune(text)
		text = fmt.Sprintf("%s\n[truncated to %d chars]", string(runes[:resources.OutputBudget]), resources.OutputBudget)
	}
	if res.Origin != "" {
		return fmt.Sprintf("<resource url=%q origin=%q>\n%s\n</resource>", res.URL, res.Origin, text)
	}
	return text
}
