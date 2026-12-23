// plugin_media_assets.go 为 PluginMediaStore 实现 media.MediaAssetOps（UpsertAsset、QueryAssets、Lineage、DeleteSharedAsset），
// 衔接 sessions.db v8 通用媒体元数据/血缘表与图像尺寸探测、会话标题及工作区项目名补齐。
package sessionops

import (
	"bytes"
	"cmp"
	"context"
	"encoding/json"
	"mime"
	"os"
	"path/filepath"
	"strings"

	"github.com/wJiaaa/plume/pkg/pluginapi"

	"plume/internal/core/llm"
	"plume/internal/core/session"
	"plume/internal/core/workspace/project"
	"plume/internal/plugin/runtime/capext/media"
)

// UpsertAsset 校验 media:// 引用与全部父级引用的跨会话授权和物理归属后，自动探测缺失图片宽高，
// 并将元数据与血缘边原子写入 sessions.db v8 media_assets / media_lineage。
func (m PluginMediaStore) UpsertAsset(ctx context.Context, callerSessionID string, req pluginapi.MediaAssetUpsertRequest) error {
	if err := req.Validate(); err != nil {
		return err
	}
	targetSID, objectID, err := media.ValidateAuthorizedMediaRef(callerSessionID, req.MediaRef)
	if err != nil {
		return err
	}
	absPath, mimeType, size, _, err := m.resolveScopedBlob(ctx, targetSID, objectID)
	if err != nil {
		return err
	}
	store, err := m.requireStore()
	if err != nil {
		return err
	}

	width, height := req.Width, req.Height
	if width == 0 || height == 0 {
		pw, ph := probeBlobImageDims(absPath, mimeType)
		if width == 0 {
			width = pw
		}
		if height == 0 {
			height = ph
		}
	}

	childShared := media.IsSharedMediaNamespace(targetSID)
	edges := make([]session.MediaLineageEdge, 0, len(req.Parents))
	for _, parent := range req.Parents {
		pSID, pObjID, pErr := media.ValidateAuthorizedMediaRef(callerSessionID, parent.MediaRef)
		if pErr != nil {
			return pErr
		}
		if pObjID == objectID {
			continue
		}
		if childShared {
			if err := m.ensureSharedLineageParent(ctx, store, targetSID, pSID, pObjID); err != nil {
				return err
			}
		} else {
			hasParent, hErr := store.HasMediaRef(ctx, pSID, pObjID)
			if hErr != nil {
				return hErr
			}
			if !hasParent {
				return os.ErrNotExist
			}
		}
		edges = append(edges, session.MediaLineageEdge{
			ParentID: pObjID,
			ChildID:  objectID,
			Relation: cmp.Or(strings.TrimSpace(parent.Relation), "edit"),
		})
	}

	extraJSON := ""
	if trimmedExtra := bytes.TrimSpace(req.Extra); len(trimmedExtra) > 0 {
		var buf bytes.Buffer
		if err := json.Compact(&buf, trimmedExtra); err != nil || buf.Len() > pluginapi.MaxMediaAssetExtraBytes {
			return pluginapi.NewError(pluginapi.CodeInvalidArgument, "extra must be a valid JSON object <= 16 KiB")
		}
		extraJSON = buf.String()
	}

	sessionID := strings.TrimSpace(req.SessionID)
	if sessionID == "" {
		if cleanCaller := strings.TrimSpace(callerSessionID); cleanCaller != "" && !media.IsSharedMediaNamespace(cleanCaller) {
			sessionID = cleanCaller
		}
	}

	return store.UpsertMediaAsset(ctx, session.MediaAsset{
		ObjectID:    objectID,
		Scope:       targetSID,
		Kind:        strings.TrimSpace(req.Kind),
		Source:      strings.TrimSpace(req.Source),
		MIME:        mimeType,
		Width:       width,
		Height:      height,
		Size:        size,
		SessionID:   sessionID,
		CallID:      strings.TrimSpace(req.CallID),
		Title:       strings.TrimSpace(req.Title),
		Prompt:      strings.TrimSpace(req.Prompt),
		Model:       strings.TrimSpace(req.Model),
		AspectRatio: strings.TrimSpace(req.AspectRatio),
		BatchIndex:  req.BatchIndex,
		ExtraJSON:   extraJSON,
	}, edges)
}

// ensureSharedLineageParent 在共享画廊子图登记父级血缘时，把已授权的会话私有父参考图提升至同一共享命名空间，
// 并以非破坏 upsert 补齐最小 reference 资产元数据，防止跨会话或全局画廊查看谱系时父节点丢失或无法预览。
func (m PluginMediaStore) ensureSharedLineageParent(
	ctx context.Context,
	store *session.Store,
	childSharedScope string,
	parentScope string,
	parentObjectID string,
) error {
	pAbs, pMIME, pSize, _, err := m.resolveScopedBlob(ctx, parentScope, parentObjectID)
	if err != nil {
		return err
	}
	assetScope := parentScope
	parentSessionID := ""
	if !media.IsSharedMediaNamespace(parentScope) {
		if err := store.RecordMediaRef(ctx, childSharedScope, parentObjectID, pMIME); err != nil {
			return err
		}
		assetScope = childSharedScope
		parentSessionID = parentScope
	}
	pw, ph := probeBlobImageDims(pAbs, pMIME)
	return store.UpsertMediaAsset(ctx, session.MediaAsset{
		ObjectID:  parentObjectID,
		Scope:     assetScope,
		Kind:      "reference",
		MIME:      pMIME,
		Width:     pw,
		Height:    ph,
		Size:      pSize,
		SessionID: parentSessionID,
	}, nil)
}

// QueryAssets 在受控作用域白名单（callerSessionID + _imagegen/_screencap）内分页检索活跃媒体资产，
// 自动补齐缺失尺寸、会话标题与工作区项目名（不覆盖已有 extra.projectName）。
func (m PluginMediaStore) QueryAssets(
	ctx context.Context,
	callerSessionID string,
	req pluginapi.MediaAssetQueryRequest,
) (pluginapi.MediaAssetQueryResponse, error) {
	if err := req.Validate(); err != nil {
		return pluginapi.MediaAssetQueryResponse{}, err
	}
	scopes, err := media.AuthorizeMediaAssetScopes(callerSessionID, req.Scopes)
	if err != nil {
		return pluginapi.MediaAssetQueryResponse{}, err
	}
	store, err := m.requireStore()
	if err != nil {
		return pluginapi.MediaAssetQueryResponse{}, err
	}
	root, err := m.mediaRoot()
	if err != nil {
		return pluginapi.MediaAssetQueryResponse{}, err
	}

	offset := max(req.Offset, 0)
	limit := req.Limit
	if limit <= 0 {
		limit = pluginapi.DefaultViewListLimit
	} else if limit > pluginapi.MaxViewListLimit {
		limit = pluginapi.MaxViewListLimit
	}

	assets, total, err := store.QueryMediaAssets(ctx, session.MediaAssetQuery{
		Scopes:    scopes,
		Kind:      strings.TrimSpace(req.Kind),
		Source:    strings.TrimSpace(req.Source),
		SessionID: strings.TrimSpace(req.SessionID),
		Query:     strings.TrimSpace(req.Query),
		Offset:    offset,
		Limit:     limit,
	})
	if err != nil {
		return pluginapi.MediaAssetQueryResponse{}, err
	}

	enricher := newAssetSessionEnricher(m.DataDir, store)
	items := make([]pluginapi.MediaAssetItem, 0, len(assets))
	for _, asset := range assets {
		items = append(items, m.toMediaAssetItem(ctx, root, asset, enricher))
	}
	return pluginapi.MediaAssetQueryResponse{
		Items:   items,
		Total:   total,
		Offset:  offset,
		Limit:   limit,
		HasMore: offset+len(items) < total,
	}, nil
}

// Lineage 在受控作用域白名单（callerSessionID + _imagegen/_screencap）内提取目标媒体的连通衍生家族，
// 严格遵守 MaxMediaAssetLineageNodes（200）与 MaxMediaAssetLineageEdges（400）契约上限。
func (m PluginMediaStore) Lineage(
	ctx context.Context,
	callerSessionID string,
	mediaRef string,
) (pluginapi.MediaAssetLineageResponse, error) {
	_, objectID, err := media.ValidateAuthorizedMediaRef(callerSessionID, mediaRef)
	if err != nil {
		return pluginapi.MediaAssetLineageResponse{}, err
	}
	store, err := m.requireStore()
	if err != nil {
		return pluginapi.MediaAssetLineageResponse{}, err
	}
	root, err := m.mediaRoot()
	if err != nil {
		return pluginapi.MediaAssetLineageResponse{}, err
	}

	allowedScopes := []string{ImageGenMediaSessionID, ScreenCaptureMediaSessionID}
	if cleanCaller := strings.TrimSpace(callerSessionID); cleanCaller != "" && !media.IsSharedMediaNamespace(cleanCaller) {
		allowedScopes = append(allowedScopes, cleanCaller)
	}

	assets, rawEdges, err := store.MediaAssetLineage(ctx, objectID, allowedScopes, pluginapi.MaxMediaAssetLineageNodes)
	if err != nil {
		return pluginapi.MediaAssetLineageResponse{}, err
	}
	if len(assets) == 0 {
		return pluginapi.MediaAssetLineageResponse{}, os.ErrNotExist
	}

	enricher := newAssetSessionEnricher(m.DataDir, store)
	items := make([]pluginapi.MediaAssetItem, 0, len(assets))
	var rootItem pluginapi.MediaAssetItem
	foundRoot := false
	for _, asset := range assets {
		item := m.toMediaAssetItem(ctx, root, asset, enricher)
		if item.ObjectID == objectID {
			rootItem = item
			foundRoot = true
		}
		items = append(items, item)
	}
	if !foundRoot {
		return pluginapi.MediaAssetLineageResponse{}, os.ErrNotExist
	}

	if len(rawEdges) > pluginapi.MaxMediaAssetLineageEdges {
		rawEdges = rawEdges[:pluginapi.MaxMediaAssetLineageEdges]
	}
	edges := make([]pluginapi.MediaLineageEdge, 0, len(rawEdges))
	for _, e := range rawEdges {
		edges = append(edges, pluginapi.MediaLineageEdge{
			ParentID:      e.ParentID,
			ChildID:       e.ChildID,
			Relation:      e.Relation,
			CreatedAtUnix: e.CreatedAt / 1000,
		})
	}
	return pluginapi.MediaAssetLineageResponse{
		Root:  rootItem,
		Items: items,
		Edges: edges,
	}, nil
}

// DeleteSharedAsset 仅允许从共享画廊作用域（_imagegen / _screencap）摘除引用与资产元数据，
// 若仍有会话私有引用则保留对话内图片显示，直到所有引用移除后由孤儿 GC 回收物理文件。
func (m PluginMediaStore) DeleteSharedAsset(ctx context.Context, callerSessionID, mediaRef string) error {
	targetSID, objectID, err := media.ValidateAuthorizedMediaRef(callerSessionID, mediaRef)
	if err != nil {
		return err
	}
	if !media.IsSharedMediaNamespace(targetSID) {
		return pluginapi.NewError(pluginapi.CodePermissionDenied, "delete_asset only permits shared media namespaces")
	}
	store, err := m.requireStore()
	if err != nil {
		return err
	}
	return store.DeleteSharedMediaAsset(ctx, targetSID, objectID)
}

func (m PluginMediaStore) toMediaAssetItem(
	ctx context.Context,
	mediaRoot string,
	asset session.MediaAsset,
	enricher *assetSessionEnricher,
) pluginapi.MediaAssetItem {
	scope := cmp.Or(strings.TrimSpace(asset.Scope), ImageGenMediaSessionID)
	ref := "media://" + scope + "/" + asset.ObjectID
	mt := cmp.Or(strings.TrimSpace(asset.MIME), mime.TypeByExtension(filepath.Ext(asset.ObjectID)), "application/octet-stream")
	w, h, size := asset.Width, asset.Height, asset.Size
	createdUnix := asset.CreatedAt / 1000
	updatedUnix := asset.UpdatedAt / 1000

	if absPath, info, rerr := llm.ResolveMediaBlobPath(mediaRoot, asset.ObjectID); rerr == nil {
		if size <= 0 {
			size = info.Size()
		}
		if w <= 0 || h <= 0 {
			pw, ph := probeBlobImageDims(absPath, mt)
			if w <= 0 {
				w = pw
			}
			if h <= 0 {
				h = ph
			}
		}
		if createdUnix <= 0 {
			createdUnix = info.ModTime().Unix()
		}
		if updatedUnix <= 0 {
			updatedUnix = cmp.Or(createdUnix, info.ModTime().Unix())
		}
	}

	thumbRef := ""
	lowerMT := strings.ToLower(strings.TrimSpace(mt))
	if strings.HasPrefix(lowerMT, "image/") && lowerMT != "image/svg+xml" {
		thumbRef = ref
	}

	sessTitle, projName := enricher.lookup(ctx, asset.SessionID)
	parentIDs := clampLineageRefs(asset.ParentIDs)
	childIDs := clampLineageRefs(asset.ChildIDs)
	familySize := asset.FamilySize
	if familySize <= 0 {
		familySize = 1
	}
	return pluginapi.MediaAssetItem{
		ObjectID:      asset.ObjectID,
		MediaRef:      ref,
		ThumbRef:      thumbRef,
		Scope:         scope,
		Kind:          asset.Kind,
		Source:        asset.Source,
		MIME:          mt,
		Title:         asset.Title,
		Prompt:        asset.Prompt,
		Model:         asset.Model,
		AspectRatio:   asset.AspectRatio,
		SessionID:     asset.SessionID,
		SessionTitle:  sessTitle,
		CallID:        asset.CallID,
		Width:         w,
		Height:        h,
		Size:          size,
		BatchIndex:    asset.BatchIndex,
		FamilySize:    familySize,
		Extra:         enrichAssetExtraJSON(asset.ExtraJSON, projName),
		CreatedAtUnix: createdUnix,
		UpdatedAtUnix: updatedUnix,
		ParentIDs:     parentIDs,
		ChildIDs:      childIDs,
	}
}

type assetSessionMeta struct {
	title       string
	projectName string
}

type assetSessionEnricher struct {
	dataDir        string
	store          *session.Store
	sessions       map[string]assetSessionMeta
	projectsLoaded bool
	projectsByID   map[string]string
	projectsByDir  map[string]string
}

func newAssetSessionEnricher(dataDir string, store *session.Store) *assetSessionEnricher {
	return &assetSessionEnricher{
		dataDir:  strings.TrimSpace(dataDir),
		store:    store,
		sessions: make(map[string]assetSessionMeta),
	}
}

func (e *assetSessionEnricher) lookup(ctx context.Context, sessionID string) (title, projectName string) {
	sid := strings.TrimSpace(sessionID)
	if sid == "" || e == nil || e.store == nil {
		return "", ""
	}
	if cached, ok := e.sessions[sid]; ok {
		return cached.title, cached.projectName
	}
	sum, err := e.store.Get(ctx, sid)
	if err != nil {
		e.sessions[sid] = assetSessionMeta{}
		return "", ""
	}
	meta := assetSessionMeta{
		title:       sanitizeShortDisplayLine(sum.Title),
		projectName: sanitizeShortDisplayLine(e.resolveProjectName(sum)),
	}
	e.sessions[sid] = meta
	return meta.title, meta.projectName
}

func (e *assetSessionEnricher) resolveProjectName(sum session.Summary) string {
	pid := strings.TrimSpace(sum.ProjectID)
	cwd := strings.TrimSpace(sum.CWD)
	if pid == "" && cwd == "" {
		return ""
	}
	e.ensureProjectsLoaded()
	if pid != "" {
		if name := e.projectsByID[pid]; name != "" {
			return name
		}
	}
	if cwd != "" {
		clean := filepath.Clean(cwd)
		if name := e.projectsByDir[clean]; name != "" {
			return name
		}
		if base := strings.TrimSpace(filepath.Base(clean)); base != "" && base != "." && base != string(filepath.Separator) {
			return base
		}
	}
	return ""
}

func (e *assetSessionEnricher) ensureProjectsLoaded() {
	if e.projectsLoaded {
		return
	}
	e.projectsLoaded = true
	if e.dataDir == "" {
		return
	}
	list, err := project.Load(e.dataDir)
	if err != nil || len(list) == 0 {
		return
	}
	e.projectsByID = make(map[string]string, len(list))
	e.projectsByDir = make(map[string]string, len(list))
	for _, p := range list {
		name := strings.TrimSpace(p.Name)
		if name == "" {
			continue
		}
		if p.ID != "" {
			e.projectsByID[p.ID] = name
		}
		if p.Path != "" {
			e.projectsByDir[filepath.Clean(p.Path)] = name
		}
		for _, folder := range p.Folders {
			if strings.TrimSpace(folder) != "" {
				e.projectsByDir[filepath.Clean(folder)] = name
			}
		}
	}
}

func enrichAssetExtraJSON(rawJSON, projectName string) json.RawMessage {
	trimmed := strings.TrimSpace(rawJSON)
	if projectName == "" {
		if trimmed == "" {
			return nil
		}
		return json.RawMessage(trimmed)
	}
	obj := make(map[string]any)
	if trimmed != "" {
		if err := json.Unmarshal([]byte(trimmed), &obj); err != nil || obj == nil {
			return json.RawMessage(trimmed)
		}
	}
	if existing, ok := obj["projectName"].(string); ok && strings.TrimSpace(existing) != "" {
		return json.RawMessage(trimmed)
	}
	obj["projectName"] = projectName
	encoded, err := json.Marshal(obj)
	if err != nil || len(encoded) > pluginapi.MaxMediaAssetExtraBytes {
		if trimmed == "" {
			return nil
		}
		return json.RawMessage(trimmed)
	}
	return json.RawMessage(encoded)
}

func clampLineageRefs(ids []string) []string {
	if len(ids) == 0 {
		return nil
	}
	if len(ids) > pluginapi.MaxMediaAssetLineageRefs {
		return append([]string(nil), ids[:pluginapi.MaxMediaAssetLineageRefs]...)
	}
	return append([]string(nil), ids...)
}

func sanitizeShortDisplayLine(raw string) string {
	var b strings.Builder
	count := 0
	for _, r := range strings.TrimSpace(raw) {
		if r < 0x20 || r == 0x7f || (r >= 0x80 && r <= 0x9f) {
			continue
		}
		if count >= pluginapi.MaxViewShortTextRunes {
			break
		}
		b.WriteRune(r)
		count++
	}
	return strings.TrimSpace(b.String())
}
