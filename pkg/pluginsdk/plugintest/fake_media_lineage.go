// fake_media_lineage.go 实现 plugintest 纯内存假宿主的媒体血缘谱系查询（media.rw/lineage）、
// 连通家族 BFS 裁剪与单条资产的 ParentIDs/ChildIDs/FamilySize 补全逻辑。
package plugintest

import (
	"cmp"
	"encoding/json"
	"slices"
	"strings"

	"github.com/wJiaaa/plume/pkg/pluginapi"
)

func (b *fakeBackend) seedMediaLineage(edge pluginapi.MediaLineageEdge) {
	if err := edge.Validate(); err != nil {
		return
	}
	if edge.Relation == "" {
		edge.Relation = "edit"
	}
	if edge.CreatedAtUnix == 0 {
		b.mediaAssetClock++
		edge.CreatedAtUnix = b.mediaAssetClock
	}
	b.addLineageEdgeLocked(edge)
}

func (b *fakeBackend) addLineageEdgeLocked(edge pluginapi.MediaLineageEdge) {
	if edge.ParentID == "" || edge.ChildID == "" || edge.ParentID == edge.ChildID {
		return
	}
	if edge.Relation == "" {
		edge.Relation = "edit"
	}
	for _, existing := range b.mediaLineage {
		if existing.ParentID == edge.ParentID && existing.ChildID == edge.ChildID && existing.Relation == edge.Relation {
			return
		}
	}
	b.mediaLineage = append(b.mediaLineage, edge)
}

func (b *fakeBackend) handleMediaLineage(req pluginapi.CapabilityRequest) (pluginapi.CapabilityResult, error) {
	var in pluginapi.MediaAssetLineageRequest
	if err := json.Unmarshal(req.Payload, &in); err != nil {
		return pluginapi.CapabilityResult{}, pluginapi.NewError(pluginapi.CodeInvalidArgument, "invalid lineage payload")
	}
	if err := in.Validate(); err != nil {
		return pluginapi.CapabilityResult{}, err
	}
	scope, objectID, _, err := parseFakeMediaRef(in.MediaRef, req.SessionID)
	if err != nil {
		return pluginapi.CapabilityResult{}, err
	}
	if !isAllowedFakeMediaScope(req.SessionID, scope) {
		return pluginapi.CapabilityResult{}, pluginapi.NewError(pluginapi.CodePermissionDenied, "cross-session media access is forbidden")
	}

	allowedScopes := map[string]bool{
		fakeMediaNamespaceImageGen:  true,
		fakeMediaNamespaceScreenCap: true,
	}
	if caller := strings.TrimSpace(req.SessionID); caller != "" {
		allowedScopes[caller] = true
	}

	b.mu.Lock()
	defer b.mu.Unlock()

	rootRaw, ok := b.mediaAssets[objectID]
	if !ok {
		return pluginapi.CapabilityResult{}, pluginapi.NewError(pluginapi.CodeNotFound, "media asset not found")
	}
	if !allowedScopes[rootRaw.Scope] {
		return pluginapi.CapabilityResult{}, pluginapi.NewError(pluginapi.CodePermissionDenied, "cross-session media access is forbidden")
	}

	visited := b.collectLineageComponentLocked(objectID, allowedScopes, pluginapi.MaxMediaAssetLineageNodes)
	items := make([]pluginapi.MediaAssetItem, 0, len(visited))
	for id := range visited {
		raw := b.mediaAssets[id]
		enriched := b.enrichMediaAssetLocked(raw, allowedScopes)
		enriched.FamilySize = len(visited)
		items = append(items, enriched)
	}
	slices.SortFunc(items, func(a, c pluginapi.MediaAssetItem) int {
		if a.CreatedAtUnix != c.CreatedAtUnix {
			return cmp.Compare(a.CreatedAtUnix, c.CreatedAtUnix)
		}
		return cmp.Compare(a.ObjectID, c.ObjectID)
	})

	edges := make([]pluginapi.MediaLineageEdge, 0)
	for _, e := range b.mediaLineage {
		if visited[e.ParentID] && visited[e.ChildID] {
			edges = append(edges, e)
		}
	}
	slices.SortFunc(edges, func(a, c pluginapi.MediaLineageEdge) int {
		if a.CreatedAtUnix != c.CreatedAtUnix {
			return cmp.Compare(a.CreatedAtUnix, c.CreatedAtUnix)
		}
		if a.ParentID != c.ParentID {
			return cmp.Compare(a.ParentID, c.ParentID)
		}
		if a.ChildID != c.ChildID {
			return cmp.Compare(a.ChildID, c.ChildID)
		}
		return cmp.Compare(a.Relation, c.Relation)
	})

	root := b.enrichMediaAssetLocked(rootRaw, allowedScopes)
	root.FamilySize = len(visited)
	return marshalCapData(pluginapi.MediaAssetLineageResponse{
		Root:  root,
		Items: items,
		Edges: edges,
	})
}

func (b *fakeBackend) enrichMediaAssetLocked(raw pluginapi.MediaAssetItem, allowedScopes map[string]bool) pluginapi.MediaAssetItem {
	item := cloneMediaAssetItem(raw)
	if item.SessionTitle == "" && item.SessionID != "" {
		if sess, ok := b.sessions[item.SessionID]; ok {
			item.SessionTitle = sess.Title
		}
	}
	parentSet := make(map[string]struct{})
	childSet := make(map[string]struct{})
	for _, e := range b.mediaLineage {
		if e.ChildID == item.ObjectID {
			if p, ok := b.mediaAssets[e.ParentID]; ok && (allowedScopes == nil || allowedScopes[p.Scope]) {
				parentSet[e.ParentID] = struct{}{}
			}
		}
		if e.ParentID == item.ObjectID {
			if c, ok := b.mediaAssets[e.ChildID]; ok && (allowedScopes == nil || allowedScopes[c.Scope]) {
				childSet[e.ChildID] = struct{}{}
			}
		}
	}
	if len(parentSet) > 0 {
		item.ParentIDs = make([]string, 0, len(parentSet))
		for id := range parentSet {
			item.ParentIDs = append(item.ParentIDs, id)
		}
		slices.Sort(item.ParentIDs)
	} else {
		item.ParentIDs = nil
	}
	if len(childSet) > 0 {
		item.ChildIDs = make([]string, 0, len(childSet))
		for id := range childSet {
			item.ChildIDs = append(item.ChildIDs, id)
		}
		slices.Sort(item.ChildIDs)
	} else {
		item.ChildIDs = nil
	}
	comp := b.collectLineageComponentLocked(item.ObjectID, allowedScopes, pluginapi.MaxMediaAssetLineageNodes)
	item.FamilySize = max(1, len(comp))
	return item
}

func (b *fakeBackend) collectLineageComponentLocked(rootID string, allowedScopes map[string]bool, maxNodes int) map[string]bool {
	visited := map[string]bool{}
	root, ok := b.mediaAssets[rootID]
	if !ok || (allowedScopes != nil && !allowedScopes[root.Scope]) {
		return visited
	}
	visited[rootID] = true
	queue := []string{rootID}
	for len(queue) > 0 && len(visited) < maxNodes {
		cur := queue[0]
		queue = queue[1:]
		for _, e := range b.mediaLineage {
			var next string
			switch {
			case e.ParentID == cur:
				next = e.ChildID
			case e.ChildID == cur:
				next = e.ParentID
			default:
				continue
			}
			if visited[next] {
				continue
			}
			asset, exists := b.mediaAssets[next]
			if !exists || (allowedScopes != nil && !allowedScopes[asset.Scope]) {
				continue
			}
			visited[next] = true
			queue = append(queue, next)
			if len(visited) >= maxNodes {
				break
			}
		}
	}
	return visited
}
