// fake_media.go 实现 plugintest 纯内存假宿主的 media.rw 能力路由（save/read/list/list_meta/upsert_asset/query_assets/delete_asset）及作用域授权校验。
package plugintest

import (
	"cmp"
	"encoding/json"
	"fmt"
	"slices"
	"strings"

	"github.com/wJiaaa/plume/pkg/pluginapi"
	"github.com/wJiaaa/plume/pkg/pluginsdk"
)

const (
	fakeMediaNamespaceImageGen  = "_imagegen"
	fakeMediaNamespaceScreenCap = "_screencap"
)

func isSharedFakeMediaScope(scope string) bool {
	return scope == fakeMediaNamespaceImageGen || scope == fakeMediaNamespaceScreenCap
}

func isAllowedFakeMediaScope(callerSessionID, scope string) bool {
	s := strings.TrimSpace(scope)
	if s == "" {
		return false
	}
	if isSharedFakeMediaScope(s) {
		return true
	}
	caller := strings.TrimSpace(callerSessionID)
	return caller != "" && s == caller
}

func parseFakeMediaRef(rawRef, fallbackScope string) (scope, objectID, canonical string, err error) {
	ref := strings.TrimSpace(rawRef)
	if !pluginapi.IsSafeMediaRef(ref) {
		return "", "", "", pluginapi.NewError(pluginapi.CodeInvalidArgument, "mediaRef must be a valid media:// URI")
	}
	rest := strings.TrimPrefix(ref, "media://")
	first, second, hasSlash := strings.Cut(rest, "/")
	if hasSlash {
		if strings.Contains(second, "/") || first == "" || second == "" {
			return "", "", "", pluginapi.NewError(pluginapi.CodeInvalidArgument, "mediaRef must use media://<scope>/<objectId> format")
		}
		return first, second, "media://" + first + "/" + second, nil
	}
	scope = strings.TrimSpace(fallbackScope)
	if scope == "" {
		scope = fakeMediaNamespaceImageGen
	}
	return scope, first, "media://" + scope + "/" + first, nil
}

func (b *fakeBackend) seedMediaAsset(item pluginapi.MediaAssetItem) {
	scope, objectID, canonical, err := parseFakeMediaRef(item.MediaRef, item.Scope)
	if err != nil {
		return
	}
	if item.ObjectID == "" {
		item.ObjectID = objectID
	}
	if item.Scope == "" {
		item.Scope = scope
	}
	item.MediaRef = canonical
	if item.CreatedAtUnix == 0 {
		b.mediaAssetClock++
		item.CreatedAtUnix = b.mediaAssetClock
	}
	if item.UpdatedAtUnix == 0 {
		item.UpdatedAtUnix = item.CreatedAtUnix
	}
	b.mediaAssets[item.ObjectID] = cloneMediaAssetItem(item)
	if _, exists := b.media[canonical]; !exists {
		b.media[canonical] = pluginsdk.MediaObject{
			URI:      canonical,
			MimeType: item.MIME,
			Size:     item.Size,
		}
	}
}

func (b *fakeBackend) handleMedia(req pluginapi.CapabilityRequest) (pluginapi.CapabilityResult, error) {
	switch strings.ToLower(strings.TrimSpace(req.Action)) {
	case "save":
		return b.handleMediaSave(req)
	case "", "read":
		return b.handleMediaRead(req)
	case "list":
		return b.handleMediaList()
	case "list_meta":
		return b.handleMediaListMeta(req)
	case pluginapi.MediaAssetActionUpsert:
		return b.handleMediaUpsertAsset(req)
	case pluginapi.MediaAssetActionQuery:
		return b.handleMediaQueryAssets(req)
	case pluginapi.MediaAssetActionLineage:
		return b.handleMediaLineage(req)
	case pluginapi.MediaAssetActionDelete:
		return b.handleMediaDeleteAsset(req)
	default:
		return pluginapi.CapabilityResult{}, pluginapi.NewError(pluginapi.CodeInvalidArgument, fmt.Sprintf("unknown media.rw action %q", req.Action))
	}
}

func (b *fakeBackend) handleMediaSave(req pluginapi.CapabilityRequest) (pluginapi.CapabilityResult, error) {
	var in pluginsdk.MediaSaveRequest
	if err := json.Unmarshal(req.Payload, &in); err != nil {
		return pluginapi.CapabilityResult{}, pluginapi.NewError(pluginapi.CodeInvalidArgument, "invalid media.save payload")
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	b.mediaSeq++
	uri := fmt.Sprintf("media://m%d", b.mediaSeq)
	obj := pluginsdk.MediaObject{
		URI:        uri,
		MimeType:   in.MimeType,
		DataBase64: in.DataBase64,
		Size:       int64(len(in.DataBase64)),
	}
	b.media[uri] = obj
	return marshalCapData(obj)
}

func (b *fakeBackend) handleMediaRead(req pluginapi.CapabilityRequest) (pluginapi.CapabilityResult, error) {
	var in struct {
		URI      string `json:"uri"`
		MediaRef string `json:"mediaRef"`
	}
	if err := json.Unmarshal(req.Payload, &in); err != nil {
		return pluginapi.CapabilityResult{}, pluginapi.NewError(pluginapi.CodeInvalidArgument, "invalid media.read payload")
	}
	ref := cmp.Or(strings.TrimSpace(in.URI), strings.TrimSpace(in.MediaRef))
	if ref == "" {
		return pluginapi.CapabilityResult{}, pluginapi.NewError(pluginapi.CodeInvalidArgument, "media.read requires uri")
	}
	b.mu.Lock()
	obj, ok := b.media[ref]
	b.mu.Unlock()
	if !ok {
		return pluginapi.CapabilityResult{}, pluginapi.NewError(pluginapi.CodeNotFound, "media object not found")
	}
	return marshalCapData(obj)
}

func (b *fakeBackend) handleMediaList() (pluginapi.CapabilityResult, error) {
	b.mu.Lock()
	seen := make(map[string]struct{}, len(b.media)+len(b.mediaAssets))
	refs := make([]string, 0, len(b.media)+len(b.mediaAssets))
	for uri := range b.media {
		seen[uri] = struct{}{}
		refs = append(refs, uri)
	}
	for _, asset := range b.mediaAssets {
		if _, ok := seen[asset.MediaRef]; !ok {
			seen[asset.MediaRef] = struct{}{}
			refs = append(refs, asset.MediaRef)
		}
	}
	b.mu.Unlock()
	slices.Sort(refs)
	return marshalCapData(map[string]any{"items": refs, "mediaRefs": refs})
}

func (b *fakeBackend) handleMediaListMeta(req pluginapi.CapabilityRequest) (pluginapi.CapabilityResult, error) {
	var in pluginapi.MediaListMetaRequest
	if len(req.Payload) > 0 {
		if err := json.Unmarshal(req.Payload, &in); err != nil {
			return pluginapi.CapabilityResult{}, pluginapi.NewError(pluginapi.CodeInvalidArgument, "invalid list_meta payload")
		}
	}
	if err := in.Validate(); err != nil {
		return pluginapi.CapabilityResult{}, err
	}
	targetSID := cmp.Or(strings.TrimSpace(in.SessionID), strings.TrimSpace(req.SessionID))
	if targetSID != "" && !isAllowedFakeMediaScope(req.SessionID, targetSID) {
		return pluginapi.CapabilityResult{}, pluginapi.NewError(pluginapi.CodePermissionDenied, "cross-session media access is forbidden")
	}

	b.mu.Lock()
	items := make([]pluginapi.MediaMetaItem, 0, len(b.mediaAssets)+len(b.media))
	seen := make(map[string]struct{}, len(b.mediaAssets)+len(b.media))
	for _, a := range b.mediaAssets {
		if targetSID != "" && a.Scope != targetSID && a.SessionID != targetSID {
			continue
		}
		seen[a.MediaRef] = struct{}{}
		items = append(items, pluginapi.MediaMetaItem{
			MediaRef:      a.MediaRef,
			ThumbRef:      a.ThumbRef,
			SessionID:     cmp.Or(a.SessionID, a.Scope),
			MIME:          a.MIME,
			Size:          a.Size,
			Width:         a.Width,
			Height:        a.Height,
			UpdatedAtUnix: a.UpdatedAtUnix,
		})
	}
	for uri, obj := range b.media {
		if _, ok := seen[uri]; ok || !pluginapi.IsSafeMediaRef(uri) {
			continue
		}
		scope, _, _, err := parseFakeMediaRef(uri, req.SessionID)
		if err != nil {
			continue
		}
		if targetSID != "" && scope != targetSID {
			continue
		}
		items = append(items, pluginapi.MediaMetaItem{
			MediaRef:  uri,
			SessionID: scope,
			MIME:      obj.MimeType,
			Size:      obj.Size,
		})
	}
	b.mu.Unlock()

	slices.SortFunc(items, func(a, c pluginapi.MediaMetaItem) int {
		if a.UpdatedAtUnix != c.UpdatedAtUnix {
			return cmp.Compare(c.UpdatedAtUnix, a.UpdatedAtUnix)
		}
		return cmp.Compare(a.MediaRef, c.MediaRef)
	})
	limit := in.Limit
	if limit <= 0 {
		limit = pluginapi.DefaultViewListLimit
	}
	total := len(items)
	start := min(in.Offset, total)
	end := min(start+limit, total)
	page := items[start:end]
	if page == nil {
		page = []pluginapi.MediaMetaItem{}
	}
	return marshalCapData(pluginapi.MediaListMetaResponse{
		SessionID: targetSID,
		Items:     page,
		Total:     total,
		Offset:    in.Offset,
		Limit:     limit,
		HasMore:   end < total,
	})
}

func (b *fakeBackend) handleMediaUpsertAsset(req pluginapi.CapabilityRequest) (pluginapi.CapabilityResult, error) {
	var in pluginapi.MediaAssetUpsertRequest
	if err := json.Unmarshal(req.Payload, &in); err != nil {
		return pluginapi.CapabilityResult{}, pluginapi.NewError(pluginapi.CodeInvalidArgument, "invalid upsert_asset payload")
	}
	if err := in.Validate(); err != nil {
		return pluginapi.CapabilityResult{}, err
	}
	scope, objectID, canonical, err := parseFakeMediaRef(in.MediaRef, req.SessionID)
	if err != nil {
		return pluginapi.CapabilityResult{}, err
	}
	if !isAllowedFakeMediaScope(req.SessionID, scope) {
		return pluginapi.CapabilityResult{}, pluginapi.NewError(pluginapi.CodePermissionDenied, "cross-session media access is forbidden")
	}

	parentEdges := make([]pluginapi.MediaLineageEdge, 0, len(in.Parents))
	for _, p := range in.Parents {
		pScope, pObjID, _, pErr := parseFakeMediaRef(p.MediaRef, req.SessionID)
		if pErr != nil {
			return pluginapi.CapabilityResult{}, pErr
		}
		if !isAllowedFakeMediaScope(req.SessionID, pScope) {
			return pluginapi.CapabilityResult{}, pluginapi.NewError(pluginapi.CodePermissionDenied, "cross-session parent media access is forbidden")
		}
		if pObjID == objectID {
			continue
		}
		rel := cmp.Or(strings.TrimSpace(p.Relation), "edit")
		parentEdges = append(parentEdges, pluginapi.MediaLineageEdge{
			ParentID: pObjID,
			ChildID:  objectID,
			Relation: rel,
		})
	}

	b.mu.Lock()
	defer b.mu.Unlock()
	b.mediaAssetClock++
	now := b.mediaAssetClock

	item, existed := b.mediaAssets[objectID]
	if !existed {
		item = pluginapi.MediaAssetItem{
			ObjectID:      objectID,
			MediaRef:      canonical,
			Scope:         scope,
			CreatedAtUnix: now,
		}
	}
	item.MediaRef = canonical
	if item.Scope == "" || isSharedFakeMediaScope(scope) {
		item.Scope = scope
	}
	item.UpdatedAtUnix = now
	applyMediaAssetUpsertFields(&item, in, b.pluginID)

	if obj, ok := b.media[canonical]; ok {
		if item.MIME == "" {
			item.MIME = obj.MimeType
		}
		if item.Size == 0 {
			item.Size = obj.Size
		}
	} else {
		b.media[canonical] = pluginsdk.MediaObject{
			URI:      canonical,
			MimeType: item.MIME,
			Size:     item.Size,
		}
	}
	b.mediaAssets[objectID] = item

	for _, edge := range parentEdges {
		edge.CreatedAtUnix = now
		b.addLineageEdgeLocked(edge)
	}
	return marshalCapData(map[string]bool{"ok": true})
}

func applyMediaAssetUpsertFields(item *pluginapi.MediaAssetItem, in pluginapi.MediaAssetUpsertRequest, defaultSource string) {
	if in.Kind != "" {
		item.Kind = in.Kind
	}
	source := strings.TrimSpace(in.Source)
	if source == "" && item.Source == "" {
		source = defaultSource
	}
	if source != "" {
		item.Source = source
	}
	if in.Title != "" {
		item.Title = in.Title
	}
	if in.Prompt != "" {
		item.Prompt = in.Prompt
	}
	if in.Model != "" {
		item.Model = in.Model
	}
	if in.AspectRatio != "" {
		item.AspectRatio = in.AspectRatio
	}
	if in.SessionID != "" {
		item.SessionID = in.SessionID
	}
	if in.CallID != "" {
		item.CallID = in.CallID
	}
	if in.BatchIndex > 0 {
		item.BatchIndex = in.BatchIndex
	}
	if in.Width > 0 {
		item.Width = in.Width
	}
	if in.Height > 0 {
		item.Height = in.Height
	}
	if len(in.Extra) > 0 {
		cp := make(json.RawMessage, len(in.Extra))
		copy(cp, in.Extra)
		item.Extra = cp
	}
}

func (b *fakeBackend) handleMediaQueryAssets(req pluginapi.CapabilityRequest) (pluginapi.CapabilityResult, error) {
	var in pluginapi.MediaAssetQueryRequest
	if len(req.Payload) > 0 {
		if err := json.Unmarshal(req.Payload, &in); err != nil {
			return pluginapi.CapabilityResult{}, pluginapi.NewError(pluginapi.CodeInvalidArgument, "invalid query_assets payload")
		}
	}
	if err := in.Validate(); err != nil {
		return pluginapi.CapabilityResult{}, err
	}

	allowedScopes := make(map[string]bool)
	if len(in.Scopes) == 0 {
		allowedScopes[fakeMediaNamespaceImageGen] = true
		allowedScopes[fakeMediaNamespaceScreenCap] = true
	} else {
		for _, scope := range in.Scopes {
			if !isAllowedFakeMediaScope(req.SessionID, scope) {
				return pluginapi.CapabilityResult{}, pluginapi.NewError(pluginapi.CodePermissionDenied, "requested media scope is forbidden")
			}
			allowedScopes[scope] = true
		}
	}

	queryTokens := strings.Fields(strings.ToLower(strings.TrimSpace(in.Query)))

	b.mu.Lock()
	matched := make([]pluginapi.MediaAssetItem, 0, len(b.mediaAssets))
	for _, raw := range b.mediaAssets {
		if !allowedScopes[raw.Scope] {
			continue
		}
		if in.Kind != "" && raw.Kind != in.Kind {
			continue
		}
		if in.Source != "" && raw.Source != in.Source {
			continue
		}
		if in.SessionID != "" && raw.SessionID != in.SessionID {
			continue
		}
		if len(queryTokens) > 0 && !matchesMediaQueryTokens(raw, queryTokens) {
			continue
		}
		matched = append(matched, b.enrichMediaAssetLocked(raw, allowedScopes))
	}
	b.mu.Unlock()

	slices.SortFunc(matched, func(a, c pluginapi.MediaAssetItem) int {
		if a.CreatedAtUnix != c.CreatedAtUnix {
			return cmp.Compare(c.CreatedAtUnix, a.CreatedAtUnix)
		}
		return cmp.Compare(a.ObjectID, c.ObjectID)
	})

	limit := in.Limit
	if limit <= 0 {
		limit = pluginapi.DefaultViewListLimit
	}
	total := len(matched)
	start := min(in.Offset, total)
	end := min(start+limit, total)
	page := matched[start:end]
	if page == nil {
		page = []pluginapi.MediaAssetItem{}
	}
	return marshalCapData(pluginapi.MediaAssetQueryResponse{
		Items:   page,
		Total:   total,
		Offset:  in.Offset,
		Limit:   limit,
		HasMore: end < total,
	})
}

func (b *fakeBackend) handleMediaDeleteAsset(req pluginapi.CapabilityRequest) (pluginapi.CapabilityResult, error) {
	var in pluginapi.MediaAssetDeleteRequest
	if err := json.Unmarshal(req.Payload, &in); err != nil {
		return pluginapi.CapabilityResult{}, pluginapi.NewError(pluginapi.CodeInvalidArgument, "invalid delete_asset payload")
	}
	if err := in.Validate(); err != nil {
		return pluginapi.CapabilityResult{}, err
	}
	scope, objectID, canonical, err := parseFakeMediaRef(in.MediaRef, "")
	if err != nil {
		return pluginapi.CapabilityResult{}, err
	}
	if !isSharedFakeMediaScope(scope) {
		return pluginapi.CapabilityResult{}, pluginapi.NewError(pluginapi.CodePermissionDenied, "delete_asset only allows shared gallery scopes")
	}

	b.mu.Lock()
	defer b.mu.Unlock()
	if existing, ok := b.mediaAssets[objectID]; ok {
		if existing.Scope != "" && !isSharedFakeMediaScope(existing.Scope) {
			return pluginapi.CapabilityResult{}, pluginapi.NewError(pluginapi.CodePermissionDenied, "delete_asset cannot remove session-private media")
		}
		delete(b.mediaAssets, objectID)
	}
	delete(b.media, canonical)

	kept := b.mediaLineage[:0]
	for _, edge := range b.mediaLineage {
		if edge.ParentID == objectID || edge.ChildID == objectID {
			continue
		}
		kept = append(kept, edge)
	}
	b.mediaLineage = kept
	return marshalCapData(map[string]bool{"ok": true})
}

func matchesMediaQueryTokens(item pluginapi.MediaAssetItem, tokens []string) bool {
	haystack := strings.ToLower(item.Title + " " + item.Prompt + " " + item.Model)
	for _, tok := range tokens {
		if !strings.Contains(haystack, tok) {
			return false
		}
	}
	return true
}

func cloneMediaAssetItem(in pluginapi.MediaAssetItem) pluginapi.MediaAssetItem {
	out := in
	if len(in.Extra) > 0 {
		out.Extra = make(json.RawMessage, len(in.Extra))
		copy(out.Extra, in.Extra)
	}
	if len(in.ParentIDs) > 0 {
		out.ParentIDs = append([]string(nil), in.ParentIDs...)
	}
	if len(in.ChildIDs) > 0 {
		out.ChildIDs = append([]string(nil), in.ChildIDs...)
	}
	return out
}
