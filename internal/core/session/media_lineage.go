// media_lineage.go 负责 sessions.db v8 media_lineage 血缘边规范化、受控作用域连通谱系 BFS 提取、
// 分页查询直接父子与连通家族规模回填及分批只读查询辅助。
package session

import (
	"cmp"
	"context"
	"fmt"
	"slices"
	"strings"

	"plume/internal/core/llm"
	"plume/internal/infra/storage/sqlitedb"
)

// MediaLineageEdge 映射 sessions.db media_lineage 表中的单条父子衍生血缘有向边。
type MediaLineageEdge struct {
	ParentID  string
	ChildID   string
	Relation  string
	CreatedAt int64
}

type lineageEdgeKey struct {
	parentID string
	childID  string
	relation string
}

// MediaAssetLineage 经无锁只读 WAL 句柄以 objectID 为起点做 BFS，提取受 allowedScopes 约束且节点数不超过
// maxNodes 的连通衍生家族成员（按创建时间升序）与导出子图有向边，自动过滤并阻断穿越未授权作用域节点。
func (s *Store) MediaAssetLineage(
	ctx context.Context,
	objectID string,
	allowedScopes []string,
	maxNodes int,
) ([]MediaAsset, []MediaLineageEdge, error) {
	if s == nil || s.eng == nil {
		return nil, nil, sqlitedb.ErrClosed
	}
	rootID := strings.TrimSpace(objectID)
	if !llm.IsSafeMediaObjectID(rootID) {
		return nil, nil, fmt.Errorf("%w: invalid object_id", ErrInvalidMediaAsset)
	}
	scopes := normalizeMediaScopes(allowedScopes)
	if len(scopes) == 0 {
		return nil, nil, nil
	}
	if maxNodes <= 0 {
		maxNodes = DefaultMediaLineageMaxNodes
	} else if maxNodes > MaxMediaLineageNodes {
		maxNodes = MaxMediaLineageNodes
	}

	var (
		assets []MediaAsset
		edges  []MediaLineageEdge
	)
	err := s.eng.QueryRO(ctx, func(ro *sqlitedb.DB) error {
		var qerr error
		assets, edges, qerr = loadMediaLineageOn(ctx, ro, rootID, scopes, maxNodes)
		return qerr
	})
	if err != nil {
		return nil, nil, err
	}
	return assets, edges, nil
}

func normalizeParentEdges(childObjectID string, defaultCreatedAt int64, parents []MediaLineageEdge) ([]MediaLineageEdge, error) {
	if len(parents) == 0 {
		return nil, nil
	}
	out := make([]MediaLineageEdge, 0, len(parents))
	seen := make(map[lineageEdgeKey]bool, len(parents))
	for _, edge := range parents {
		parentID := strings.TrimSpace(edge.ParentID)
		childID := strings.TrimSpace(edge.ChildID)
		if childID == "" {
			childID = childObjectID
		}
		if !llm.IsSafeMediaObjectID(parentID) || !llm.IsSafeMediaObjectID(childID) || childID != childObjectID {
			return nil, fmt.Errorf("%w: invalid lineage edge %q -> %q", ErrInvalidMediaAsset, parentID, childID)
		}
		if parentID == childID {
			continue
		}
		relation := cmp.Or(strings.TrimSpace(edge.Relation), "edit")
		key := lineageEdgeKey{parentID: parentID, childID: childID, relation: relation}
		if seen[key] {
			continue
		}
		seen[key] = true
		createdAt := edge.CreatedAt
		if createdAt <= 0 {
			createdAt = defaultCreatedAt
		}
		out = append(out, MediaLineageEdge{
			ParentID:  parentID,
			ChildID:   childID,
			Relation:  relation,
			CreatedAt: createdAt,
		})
	}
	return out, nil
}

func attachQueryLineageOn(ctx context.Context, ro *sqlitedb.DB, items []MediaAsset, scopes []string) error {
	pageIDs := make([]string, len(items))
	pageSet := make(map[string]bool, len(items))
	for i, item := range items {
		pageIDs[i] = item.ObjectID
		pageSet[item.ObjectID] = true
	}

	rawEdges, err := queryIncidentEdgesOn(ctx, ro, pageIDs)
	if err != nil {
		return err
	}
	candidateNeighbors := make([]string, 0, len(rawEdges))
	neighborSeen := make(map[string]bool, len(rawEdges))
	addCandidate := func(id string) {
		if id == "" || pageSet[id] || neighborSeen[id] {
			return
		}
		neighborSeen[id] = true
		candidateNeighbors = append(candidateNeighbors, id)
	}
	for _, edge := range rawEdges {
		addCandidate(edge.ParentID)
		addCandidate(edge.ChildID)
	}

	authorized := make(map[string]bool, len(pageIDs)+len(candidateNeighbors))
	for id := range pageSet {
		authorized[id] = true
	}
	if len(candidateNeighbors) > 0 {
		extraAuth, aerr := filterAuthorizedAssetIDsOn(ctx, ro, candidateNeighbors, scopes)
		if aerr != nil {
			return aerr
		}
		for id := range extraAuth {
			authorized[id] = true
		}
	}

	parentsByChild := make(map[string][]string)
	childrenByParent := make(map[string][]string)
	for _, edge := range rawEdges {
		if !authorized[edge.ParentID] || !authorized[edge.ChildID] {
			continue
		}
		if pageSet[edge.ChildID] {
			parentsByChild[edge.ChildID] = appendUniqueString(parentsByChild[edge.ChildID], edge.ParentID)
		}
		if pageSet[edge.ParentID] {
			childrenByParent[edge.ParentID] = appendUniqueString(childrenByParent[edge.ParentID], edge.ChildID)
		}
	}

	familySizes := make(map[string]int, len(items))
	for i := range items {
		id := items[i].ObjectID
		parents := parentsByChild[id]
		children := childrenByParent[id]
		slices.Sort(parents)
		slices.Sort(children)
		items[i].ParentIDs = parents
		items[i].ChildIDs = children
		if len(parents) == 0 && len(children) == 0 {
			items[i].FamilySize = 1
			continue
		}
		if sz, cached := familySizes[id]; cached {
			items[i].FamilySize = sz
			continue
		}
		members, ferr := collectAuthorizedComponentIDsOn(ctx, ro, id, scopes, MaxMediaLineageNodes)
		if ferr != nil {
			return ferr
		}
		sz := max(len(members), 1)
		for memberID := range members {
			familySizes[memberID] = sz
		}
		items[i].FamilySize = sz
	}
	return nil
}

func loadMediaLineageOn(
	ctx context.Context,
	ro *sqlitedb.DB,
	rootID string,
	scopes []string,
	maxNodes int,
) ([]MediaAsset, []MediaLineageEdge, error) {
	initial, err := loadAuthorizedAssetsByIDsOn(ctx, ro, []string{rootID}, scopes)
	if err != nil {
		return nil, nil, err
	}
	rootAsset, ok := initial[rootID]
	if !ok {
		return nil, nil, nil
	}

	assetsByID := map[string]MediaAsset{rootID: rootAsset}
	rejected := make(map[string]bool)
	frontier := []string{rootID}
	edgeMap := make(map[lineageEdgeKey]MediaLineageEdge)

	for len(frontier) > 0 {
		hopEdges, qerr := queryIncidentEdgesOn(ctx, ro, frontier)
		if qerr != nil {
			return nil, nil, qerr
		}
		candidates := make([]string, 0, len(hopEdges))
		candSeen := make(map[string]bool, len(hopEdges))
		for _, edge := range hopEdges {
			edgeMap[lineageEdgeKey{parentID: edge.ParentID, childID: edge.ChildID, relation: edge.Relation}] = edge
			for _, endpoint := range [2]string{edge.ParentID, edge.ChildID} {
				if endpoint == "" || candSeen[endpoint] || rejected[endpoint] {
					continue
				}
				if _, visited := assetsByID[endpoint]; visited {
					continue
				}
				candSeen[endpoint] = true
				candidates = append(candidates, endpoint)
			}
		}
		if len(candidates) == 0 || len(assetsByID) >= maxNodes {
			break
		}

		loaded, lerr := loadAuthorizedAssetsByIDsOn(ctx, ro, candidates, scopes)
		if lerr != nil {
			return nil, nil, lerr
		}
		var nextFrontier []string
		for _, cid := range candidates {
			asset, allowed := loaded[cid]
			if !allowed {
				rejected[cid] = true
				continue
			}
			if len(assetsByID) >= maxNodes {
				break
			}
			assetsByID[cid] = asset
			nextFrontier = append(nextFrontier, cid)
		}
		// 若本轮刚触达 maxNodes 上限，仍补充查一次边界节点之间的内部连边，确保返回完整导出子图。
		if len(assetsByID) >= maxNodes && len(nextFrontier) > 0 {
			finalEdges, ferr := queryIncidentEdgesOn(ctx, ro, nextFrontier)
			if ferr != nil {
				return nil, nil, ferr
			}
			for _, edge := range finalEdges {
				edgeMap[lineageEdgeKey{parentID: edge.ParentID, childID: edge.ChildID, relation: edge.Relation}] = edge
			}
			break
		}
		frontier = nextFrontier
	}

	edges := make([]MediaLineageEdge, 0, len(edgeMap))
	parentsByChild := make(map[string][]string, len(assetsByID))
	childrenByParent := make(map[string][]string, len(assetsByID))
	for _, edge := range edgeMap {
		if _, okP := assetsByID[edge.ParentID]; !okP {
			continue
		}
		if _, okC := assetsByID[edge.ChildID]; !okC {
			continue
		}
		edges = append(edges, edge)
		parentsByChild[edge.ChildID] = appendUniqueString(parentsByChild[edge.ChildID], edge.ParentID)
		childrenByParent[edge.ParentID] = appendUniqueString(childrenByParent[edge.ParentID], edge.ChildID)
	}
	slices.SortFunc(edges, compareLineageEdge)

	familySize := len(assetsByID)
	assets := make([]MediaAsset, 0, familySize)
	for id, asset := range assetsByID {
		parents := parentsByChild[id]
		children := childrenByParent[id]
		slices.Sort(parents)
		slices.Sort(children)
		asset.ParentIDs = parents
		asset.ChildIDs = children
		asset.FamilySize = familySize
		assets = append(assets, asset)
	}
	slices.SortFunc(assets, compareMediaAssetAsc)
	return assets, edges, nil
}

func collectAuthorizedComponentIDsOn(
	ctx context.Context,
	ro *sqlitedb.DB,
	rootID string,
	scopes []string,
	maxNodes int,
) (map[string]bool, error) {
	visited := map[string]bool{rootID: true}
	rejected := make(map[string]bool)
	frontier := []string{rootID}

	for len(frontier) > 0 && len(visited) < maxNodes {
		hopEdges, err := queryIncidentEdgesOn(ctx, ro, frontier)
		if err != nil {
			return nil, err
		}
		candidates := make([]string, 0, len(hopEdges))
		candSeen := make(map[string]bool, len(hopEdges))
		for _, edge := range hopEdges {
			for _, endpoint := range [2]string{edge.ParentID, edge.ChildID} {
				if endpoint == "" || visited[endpoint] || rejected[endpoint] || candSeen[endpoint] {
					continue
				}
				candSeen[endpoint] = true
				candidates = append(candidates, endpoint)
			}
		}
		if len(candidates) == 0 {
			break
		}
		authorized, err := filterAuthorizedAssetIDsOn(ctx, ro, candidates, scopes)
		if err != nil {
			return nil, err
		}
		var nextFrontier []string
		for _, cid := range candidates {
			if !authorized[cid] {
				rejected[cid] = true
				continue
			}
			if len(visited) >= maxNodes {
				break
			}
			visited[cid] = true
			nextFrontier = append(nextFrontier, cid)
		}
		frontier = nextFrontier
	}
	return visited, nil
}

func queryIncidentEdgesOn(ctx context.Context, ro *sqlitedb.DB, ids []string) ([]MediaLineageEdge, error) {
	if len(ids) == 0 {
		return nil, nil
	}
	seen := make(map[lineageEdgeKey]bool)
	var out []MediaLineageEdge
	for start := 0; start < len(ids); start += mediaQueryBatchSize {
		batch := ids[start:min(start+mediaQueryBatchSize, len(ids))]
		ph := sqlPlaceholders(len(batch))
		args := make([]any, 0, len(batch)*2)
		args = appendStringArgs(args, batch)
		args = appendStringArgs(args, batch)
		rows, err := ro.Query(
			ctx,
			"SELECT parent_id, child_id, relation, created_at FROM media_lineage WHERE parent_id IN ("+ph+") "+
				"UNION "+
				"SELECT parent_id, child_id, relation, created_at FROM media_lineage WHERE child_id IN ("+ph+") "+
				"ORDER BY created_at ASC, parent_id ASC, child_id ASC, relation ASC",
			args...,
		)
		if err != nil {
			return nil, err
		}
		for _, r := range rows.Values {
			row := sqlitedb.RowOf(r)
			parentID := row.String(0)
			childID := row.String(1)
			if parentID == "" || childID == "" || parentID == childID {
				continue
			}
			relation := cmp.Or(row.String(2), "edit")
			key := lineageEdgeKey{parentID: parentID, childID: childID, relation: relation}
			if seen[key] {
				continue
			}
			seen[key] = true
			out = append(out, MediaLineageEdge{
				ParentID:  parentID,
				ChildID:   childID,
				Relation:  relation,
				CreatedAt: row.Int64(3),
			})
		}
	}
	return out, nil
}

func filterAuthorizedAssetIDsOn(
	ctx context.Context,
	ro *sqlitedb.DB,
	ids []string,
	scopes []string,
) (map[string]bool, error) {
	authorized := make(map[string]bool, len(ids))
	if len(ids) == 0 || len(scopes) == 0 {
		return authorized, nil
	}
	scopePH := sqlPlaceholders(len(scopes))
	for start := 0; start < len(ids); start += mediaQueryBatchSize {
		batch := ids[start:min(start+mediaQueryBatchSize, len(ids))]
		idPH := sqlPlaceholders(len(batch))
		args := make([]any, 0, len(batch)+len(scopes))
		args = appendStringArgs(args, batch)
		args = appendStringArgs(args, scopes)
		rows, err := ro.Query(
			ctx,
			"SELECT a.object_id FROM media_assets a WHERE a.object_id IN ("+idPH+") "+
				"AND EXISTS (SELECT 1 FROM media_refs r WHERE r.object_id = a.object_id AND r.scope IN ("+scopePH+"))",
			args...,
		)
		if err != nil {
			return nil, err
		}
		for _, r := range rows.Values {
			if id := sqlitedb.RowOf(r).String(0); id != "" {
				authorized[id] = true
			}
		}
	}
	return authorized, nil
}

func loadAuthorizedAssetsByIDsOn(
	ctx context.Context,
	ro *sqlitedb.DB,
	ids []string,
	scopes []string,
) (map[string]MediaAsset, error) {
	out := make(map[string]MediaAsset, len(ids))
	if len(ids) == 0 || len(scopes) == 0 {
		return out, nil
	}
	selectSQL, selectArgs := mediaAssetSelectPrefix(scopes)
	scopePH := sqlPlaceholders(len(scopes))
	for start := 0; start < len(ids); start += mediaQueryBatchSize {
		batch := ids[start:min(start+mediaQueryBatchSize, len(ids))]
		idPH := sqlPlaceholders(len(batch))
		args := make([]any, 0, len(selectArgs)+len(batch)+len(scopes))
		args = append(args, selectArgs...)
		args = appendStringArgs(args, batch)
		args = appendStringArgs(args, scopes)
		rows, err := ro.Query(
			ctx,
			selectSQL+" WHERE a.object_id IN ("+idPH+") "+
				"AND EXISTS (SELECT 1 FROM media_refs r WHERE r.object_id = a.object_id AND r.scope IN ("+scopePH+"))",
			args...,
		)
		if err != nil {
			return nil, err
		}
		for _, item := range scanMediaAssetRows(rows.Values) {
			out[item.ObjectID] = item
		}
	}
	return out, nil
}

func sqlPlaceholders(n int) string {
	if n <= 0 {
		return ""
	}
	return strings.Repeat("?,", n-1) + "?"
}

func appendStringArgs(dst []any, items []string) []any {
	for _, item := range items {
		dst = append(dst, item)
	}
	return dst
}

func appendUniqueString(dst []string, val string) []string {
	if slices.Contains(dst, val) {
		return dst
	}
	return append(dst, val)
}

func compareMediaAssetAsc(a, b MediaAsset) int {
	if a.CreatedAt != b.CreatedAt {
		return cmp.Compare(a.CreatedAt, b.CreatedAt)
	}
	if a.BatchIndex != b.BatchIndex {
		return cmp.Compare(a.BatchIndex, b.BatchIndex)
	}
	return strings.Compare(a.ObjectID, b.ObjectID)
}

func compareLineageEdge(a, b MediaLineageEdge) int {
	if a.CreatedAt != b.CreatedAt {
		return cmp.Compare(a.CreatedAt, b.CreatedAt)
	}
	if a.ParentID != b.ParentID {
		return strings.Compare(a.ParentID, b.ParentID)
	}
	if a.ChildID != b.ChildID {
		return strings.Compare(a.ChildID, b.ChildID)
	}
	return strings.Compare(a.Relation, b.Relation)
}
