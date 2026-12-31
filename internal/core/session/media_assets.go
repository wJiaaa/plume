// media_assets.go 实现 sessions.db v8 通用媒体元数据（media_assets）的原子写入、
// 无锁只读分页与多词检索、共享画廊作用域安全删除及孤儿死元数据清理。
package session

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"
	"unicode"

	"plume/internal/core/llm"
	"plume/internal/infra/storage/sqlitedb"
)

const (
	// MediaScopeImageGen 是模型生图与画廊批注结果归属的持久化共享媒体作用域。
	MediaScopeImageGen = "_imagegen"
	// MediaScopeScreenCap 是屏幕采集结果归属的持久化共享媒体作用域。
	MediaScopeScreenCap = "_screencap"

	// MaxMediaAssetExtraJSONBytes 是 media_assets.extra_json 的字节硬上限（16 KiB）。
	MaxMediaAssetExtraJSONBytes = 16 * 1024
	// DefaultMediaAssetQueryLimit 是 QueryMediaAssets 未指定 Limit 时的默认单页条目数。
	DefaultMediaAssetQueryLimit = 50
	// MaxMediaAssetQueryLimit 是 QueryMediaAssets 单页允许的最大条目数。
	MaxMediaAssetQueryLimit = 200
	// DefaultMediaLineageMaxNodes 是 MediaAssetLineage 未指定 maxNodes 时的默认家族节点上限。
	DefaultMediaLineageMaxNodes = 200
	// MaxMediaLineageNodes 是 MediaAssetLineage 允许遍历的家族节点硬上限。
	MaxMediaLineageNodes = 500

	mediaQueryBatchSize = 400
)

var (
	// ErrInvalidMediaAsset 表示媒体资产对象 ID、血缘边、扩展 JSON 或数值边界非法。
	ErrInvalidMediaAsset = errors.New("session: invalid media asset")
	// ErrMediaAssetExtraTooLarge 表示 media_assets.extra_json 超过 16 KiB 上限。
	ErrMediaAssetExtraTooLarge = errors.New("session: media asset extra_json exceeds 16 KiB limit")
	// ErrMediaScopeForbidden 表示尝试对非受控共享画廊作用域执行共享资产删除。
	ErrMediaScopeForbidden = errors.New("session: media scope is not an allowed shared scope")
)

// MediaAsset 映射 sessions.db media_assets 表中的单条受管媒体元数据记录。
// CreatedAt 与 UpdatedAt 均为 Unix 毫秒时间戳；ParentIDs、ChildIDs 与 FamilySize
// 仅在查询结果中由当前允许作用域内的活跃血缘图谱填充，UpsertMediaAsset 不读取这三项。
type MediaAsset struct {
	ObjectID    string
	Scope       string
	Kind        string
	Source      string
	MIME        string
	Width       int
	Height      int
	Size        int64
	SessionID   string
	CallID      string
	Title       string
	Prompt      string
	Model       string
	AspectRatio string
	BatchIndex  int
	ExtraJSON   string
	CreatedAt   int64
	UpdatedAt   int64
	ParentIDs   []string
	ChildIDs    []string
	FamilySize  int
}

// MediaAssetQuery 定义 QueryMediaAssets 的作用域白名单、过滤条件与分页参数。
type MediaAssetQuery struct {
	Scopes    []string
	Kind      string
	Source    string
	SessionID string
	Query     string
	Offset    int
	Limit     int
}

// IsSharedMediaScope 报告 scope 是否属于宿主受控的持久化共享媒体作用域（_imagegen 或 _screencap）。
func IsSharedMediaScope(scope string) bool {
	switch strings.TrimSpace(scope) {
	case MediaScopeImageGen, MediaScopeScreenCap:
		return true
	default:
		return false
	}
}

// UpsertMediaAsset 在单事务内原子写入或补全资产元数据，并批量登记父子血缘边（自动跳过自环）。
// 冲突更新时保留首次 created_at，常规元数据字段仅在原有值为空/零时以非空新值补全，
// extra_json 非空时更新且 updated_at 单调推进。
func (s *Store) UpsertMediaAsset(ctx context.Context, asset MediaAsset, parents []MediaLineageEdge) error {
	if s == nil || s.eng == nil {
		return sqlitedb.ErrClosed
	}
	clean, err := normalizeMediaAssetForUpsert(asset, time.Now().UnixMilli())
	if err != nil {
		return err
	}
	edges, err := normalizeParentEdges(clean.ObjectID, clean.CreatedAt, parents)
	if err != nil {
		return err
	}

	stmts := make([]sqlitedb.Statement, 0, 1+len(edges))
	stmts = append(stmts, sqlitedb.Statement{
		SQL: `INSERT INTO media_assets (
			object_id, scope, kind, source, mime, width, height, size,
			session_id, call_id, title, prompt, model, aspect_ratio,
			batch_index, extra_json, created_at, updated_at
		) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
		ON CONFLICT(object_id) DO UPDATE SET
			scope        = CASE WHEN media_assets.scope != '' THEN media_assets.scope ELSE excluded.scope END,
			kind         = CASE WHEN media_assets.kind != '' THEN media_assets.kind ELSE excluded.kind END,
			source       = CASE WHEN media_assets.source != '' THEN media_assets.source ELSE excluded.source END,
			mime         = CASE WHEN media_assets.mime != '' THEN media_assets.mime ELSE excluded.mime END,
			width        = CASE WHEN media_assets.width > 0 THEN media_assets.width ELSE excluded.width END,
			height       = CASE WHEN media_assets.height > 0 THEN media_assets.height ELSE excluded.height END,
			size         = CASE WHEN media_assets.size > 0 THEN media_assets.size ELSE excluded.size END,
			session_id   = CASE WHEN media_assets.session_id != '' THEN media_assets.session_id ELSE excluded.session_id END,
			call_id      = CASE WHEN media_assets.call_id != '' THEN media_assets.call_id ELSE excluded.call_id END,
			title        = CASE WHEN media_assets.title != '' THEN media_assets.title ELSE excluded.title END,
			prompt       = CASE WHEN media_assets.prompt != '' THEN media_assets.prompt ELSE excluded.prompt END,
			model        = CASE WHEN media_assets.model != '' THEN media_assets.model ELSE excluded.model END,
			aspect_ratio = CASE WHEN media_assets.aspect_ratio != '' THEN media_assets.aspect_ratio ELSE excluded.aspect_ratio END,
			batch_index  = CASE WHEN media_assets.batch_index > 0 THEN media_assets.batch_index ELSE excluded.batch_index END,
			extra_json   = CASE WHEN excluded.extra_json != '' THEN excluded.extra_json ELSE media_assets.extra_json END,
			created_at   = CASE WHEN media_assets.created_at > 0 THEN media_assets.created_at ELSE excluded.created_at END,
			updated_at   = MAX(media_assets.updated_at, excluded.updated_at)`,
		Args: []any{
			clean.ObjectID, clean.Scope, clean.Kind, clean.Source, clean.MIME,
			clean.Width, clean.Height, clean.Size, clean.SessionID, clean.CallID,
			clean.Title, clean.Prompt, clean.Model, clean.AspectRatio,
			clean.BatchIndex, clean.ExtraJSON, clean.CreatedAt, clean.UpdatedAt,
		},
	})
	for _, edge := range edges {
		stmts = append(stmts, sqlitedb.Statement{
			SQL: `INSERT OR IGNORE INTO media_lineage (parent_id, child_id, relation, created_at)
			      VALUES (?, ?, ?, ?)`,
			Args: []any{edge.ParentID, edge.ChildID, edge.Relation, edge.CreatedAt},
		})
	}

	return s.eng.ExecWrite(ctx, func(rw *sqlitedb.DB) error {
		_, txErr := rw.Transaction(ctx, stmts)
		return txErr
	})
}

// QueryMediaAssets 经无锁只读 WAL 句柄按 Scopes 白名单检索仍存在于 media_refs 中的活跃资产，
// 支持 kind/source/session_id 精确过滤与按空白分词的多词大小写不敏感检索（title/prompt/model），
// 按 (created_at DESC, object_id ASC) 分页返回当前页资产（附带直接父子与连通家族规模）及匹配总数。
func (s *Store) QueryMediaAssets(ctx context.Context, q MediaAssetQuery) ([]MediaAsset, int, error) {
	if s == nil || s.eng == nil {
		return nil, 0, sqlitedb.ErrClosed
	}
	scopes := normalizeMediaScopes(q.Scopes)
	// Scopes 为空时默认拒绝放行，避免意外越权扫描全库私有会话媒体。
	if len(scopes) == 0 {
		return []MediaAsset{}, 0, nil
	}

	offset := max(q.Offset, 0)
	limit := q.Limit
	if limit <= 0 {
		limit = DefaultMediaAssetQueryLimit
	} else if limit > MaxMediaAssetQueryLimit {
		limit = MaxMediaAssetQueryLimit
	}

	tokens := strings.Fields(strings.ToLower(strings.TrimSpace(q.Query)))
	useGoUnicodeSearch := len(tokens) > 0 && hasNonASCIICasedRune(q.Query)

	var (
		items []MediaAsset
		total int
	)
	err := s.eng.QueryRO(ctx, func(ro *sqlitedb.DB) error {
		var qerr error
		if useGoUnicodeSearch {
			items, total, qerr = queryMediaAssetsUnicodeOn(ctx, ro, scopes, q, tokens, offset, limit)
		} else {
			items, total, qerr = queryMediaAssetsSQLOn(ctx, ro, scopes, q, tokens, offset, limit)
		}
		if qerr != nil || len(items) == 0 {
			return qerr
		}
		return attachQueryLineageOn(ctx, ro, items, scopes)
	})
	if err != nil {
		return nil, 0, err
	}
	if items == nil {
		items = []MediaAsset{}
	}
	return items, total, nil
}

// DeleteSharedMediaAsset 在受控共享作用域（_imagegen / _screencap）内原子摘除 media_refs(scope, object_id)。
// 若该对象仍归属其他共享作用域，仅迁移可能指向已摘除作用域的 media_assets.scope 而不删元数据与血缘；
// 若已无任何共享作用域引用，则同步清理 media_assets 与关联 media_lineage，但不触碰任何会话私有 media_refs。
func (s *Store) DeleteSharedMediaAsset(ctx context.Context, scope, objectID string) error {
	if s == nil || s.eng == nil {
		return sqlitedb.ErrClosed
	}
	cleanScope := strings.TrimSpace(scope)
	if !IsSharedMediaScope(cleanScope) {
		return fmt.Errorf("%w: %q", ErrMediaScopeForbidden, cleanScope)
	}
	cleanID := strings.TrimSpace(objectID)
	if !llm.IsSafeMediaObjectID(cleanID) {
		return fmt.Errorf("%w: invalid object_id", ErrInvalidMediaAsset)
	}

	return s.eng.ExecWrite(ctx, func(rw *sqlitedb.DB) error {
		rows, err := rw.Query(
			ctx,
			`SELECT scope FROM media_refs
			 WHERE object_id = ? AND scope IN (?, ?)
			 ORDER BY created_at DESC, scope ASC`,
			cleanID, MediaScopeImageGen, MediaScopeScreenCap,
		)
		if err != nil {
			return err
		}
		hadTarget := false
		remainingShared := ""
		for _, r := range rows.Values {
			sc := sqlitedb.RowOf(r).String(0)
			if sc == cleanScope {
				hadTarget = true
				continue
			}
			if remainingShared == "" && IsSharedMediaScope(sc) {
				remainingShared = sc
			}
		}
		// 目标共享作用域未持有该对象时幂等返回，绝不误删仅属于会话私有的资产元数据。
		if !hadTarget {
			return nil
		}

		stmts := []sqlitedb.Statement{
			{SQL: "DELETE FROM media_refs WHERE scope = ? AND object_id = ?", Args: []any{cleanScope, cleanID}},
		}
		if remainingShared != "" {
			stmts = append(stmts, sqlitedb.Statement{
				SQL:  "UPDATE media_assets SET scope = ? WHERE object_id = ? AND scope = ?",
				Args: []any{remainingShared, cleanID, cleanScope},
			})
		} else {
			stmts = append(stmts,
				sqlitedb.Statement{SQL: "DELETE FROM media_assets WHERE object_id = ?", Args: []any{cleanID}},
				sqlitedb.Statement{SQL: "DELETE FROM media_lineage WHERE parent_id = ? OR child_id = ?", Args: []any{cleanID, cleanID}},
			)
		}
		_, txErr := rw.Transaction(ctx, stmts)
		return txErr
	})
}

func (s *Store) pruneOrphanMediaMetadata(ctx context.Context, protected map[string]bool) error {
	if s == nil || s.eng == nil {
		return sqlitedb.ErrClosed
	}
	return s.eng.ExecWrite(ctx, func(rw *sqlitedb.DB) error {
		if len(protected) == 0 {
			stmts := []sqlitedb.Statement{
				{SQL: `DELETE FROM media_assets
				       WHERE NOT EXISTS (SELECT 1 FROM media_refs r WHERE r.object_id = media_assets.object_id)`},
				{SQL: `DELETE FROM media_lineage
				       WHERE NOT EXISTS (SELECT 1 FROM media_refs r WHERE r.object_id = media_lineage.parent_id)
				          OR NOT EXISTS (SELECT 1 FROM media_refs r WHERE r.object_id = media_lineage.child_id)`},
			}
			_, err := rw.Transaction(ctx, stmts)
			return err
		}

		assetRows, err := rw.Query(
			ctx,
			`SELECT object_id FROM media_assets
			 WHERE NOT EXISTS (SELECT 1 FROM media_refs r WHERE r.object_id = media_assets.object_id)`,
		)
		if err != nil {
			return err
		}
		edgeRows, err := rw.Query(
			ctx,
			`SELECT l.parent_id, l.child_id, l.relation,
			        EXISTS (SELECT 1 FROM media_refs r WHERE r.object_id = l.parent_id),
			        EXISTS (SELECT 1 FROM media_refs r WHERE r.object_id = l.child_id)
			 FROM media_lineage l
			 WHERE NOT EXISTS (SELECT 1 FROM media_refs r WHERE r.object_id = l.parent_id)
			    OR NOT EXISTS (SELECT 1 FROM media_refs r WHERE r.object_id = l.child_id)`,
		)
		if err != nil {
			return err
		}

		var stmts []sqlitedb.Statement
		for _, r := range assetRows.Values {
			id := sqlitedb.RowOf(r).String(0)
			if id != "" && !protected[id] {
				stmts = append(stmts, sqlitedb.Statement{
					SQL:  "DELETE FROM media_assets WHERE object_id = ?",
					Args: []any{id},
				})
			}
		}
		for _, r := range edgeRows.Values {
			row := sqlitedb.RowOf(r)
			parentID := row.String(0)
			childID := row.String(1)
			relation := row.String(2)
			parentAlive := row.Int(3) != 0 || protected[parentID]
			childAlive := row.Int(4) != 0 || protected[childID]
			if !parentAlive || !childAlive {
				stmts = append(stmts, sqlitedb.Statement{
					SQL:  "DELETE FROM media_lineage WHERE parent_id = ? AND child_id = ? AND relation = ?",
					Args: []any{parentID, childID, relation},
				})
			}
		}
		if len(stmts) == 0 {
			return nil
		}
		_, txErr := rw.Transaction(ctx, stmts)
		return txErr
	})
}

func normalizeMediaAssetForUpsert(asset MediaAsset, nowMs int64) (MediaAsset, error) {
	objectID := strings.TrimSpace(asset.ObjectID)
	if !llm.IsSafeMediaObjectID(objectID) {
		return MediaAsset{}, fmt.Errorf("%w: invalid object_id", ErrInvalidMediaAsset)
	}
	if asset.Width < 0 || asset.Height < 0 || asset.Size < 0 || asset.BatchIndex < 0 {
		return MediaAsset{}, fmt.Errorf("%w: negative numeric metadata", ErrInvalidMediaAsset)
	}
	if len(asset.ExtraJSON) > MaxMediaAssetExtraJSONBytes {
		return MediaAsset{}, ErrMediaAssetExtraTooLarge
	}
	extra := strings.TrimSpace(asset.ExtraJSON)
	if extra != "" && (extra[0] != '{' || !json.Valid([]byte(extra))) {
		return MediaAsset{}, fmt.Errorf("%w: extra_json must be a valid JSON object", ErrInvalidMediaAsset)
	}
	createdAt := asset.CreatedAt
	if createdAt <= 0 {
		createdAt = nowMs
	}
	updatedAt := asset.UpdatedAt
	if updatedAt <= 0 {
		updatedAt = nowMs
	}
	return MediaAsset{
		ObjectID:    objectID,
		Scope:       ensureValidUTF8(strings.TrimSpace(asset.Scope)),
		Kind:        ensureValidUTF8(strings.TrimSpace(asset.Kind)),
		Source:      ensureValidUTF8(strings.TrimSpace(asset.Source)),
		MIME:        ensureValidUTF8(strings.TrimSpace(asset.MIME)),
		Width:       asset.Width,
		Height:      asset.Height,
		Size:        asset.Size,
		SessionID:   ensureValidUTF8(strings.TrimSpace(asset.SessionID)),
		CallID:      ensureValidUTF8(strings.TrimSpace(asset.CallID)),
		Title:       ensureValidUTF8(strings.TrimSpace(asset.Title)),
		Prompt:      ensureValidUTF8(strings.TrimSpace(asset.Prompt)),
		Model:       ensureValidUTF8(strings.TrimSpace(asset.Model)),
		AspectRatio: ensureValidUTF8(strings.TrimSpace(asset.AspectRatio)),
		BatchIndex:  asset.BatchIndex,
		ExtraJSON:   extra,
		CreatedAt:   createdAt,
		UpdatedAt:   updatedAt,
	}, nil
}

func normalizeMediaScopes(raw []string) []string {
	if len(raw) == 0 {
		return nil
	}
	out := make([]string, 0, len(raw))
	seen := make(map[string]bool, len(raw))
	for _, s := range raw {
		trimmed := strings.TrimSpace(s)
		if trimmed == "" || seen[trimmed] {
			continue
		}
		seen[trimmed] = true
		out = append(out, trimmed)
	}
	return out
}

func buildMediaAssetWhere(scopes []string, q MediaAssetQuery, sqlTokens []string) (string, []any) {
	scopePlaceholders := sqlPlaceholders(len(scopes))
	clauses := make([]string, 0, 4+len(sqlTokens))
	args := make([]any, 0, len(scopes)+3+len(sqlTokens)*3)

	clauses = append(clauses, "EXISTS (SELECT 1 FROM media_refs r WHERE r.object_id = a.object_id AND r.scope IN ("+scopePlaceholders+"))")
	args = appendStringArgs(args, scopes)

	if kind := ensureValidUTF8(strings.TrimSpace(q.Kind)); kind != "" {
		clauses = append(clauses, "a.kind = ?")
		args = append(args, kind)
	}
	if source := ensureValidUTF8(strings.TrimSpace(q.Source)); source != "" {
		clauses = append(clauses, "a.source = ?")
		args = append(args, source)
	}
	if sid := ensureValidUTF8(strings.TrimSpace(q.SessionID)); sid != "" {
		clauses = append(clauses, `(a.session_id = ? OR (a.session_id = '' AND EXISTS (
			SELECT 1 FROM media_refs rs
			JOIN sessions ss ON ss.id = rs.scope
			WHERE rs.object_id = a.object_id AND rs.scope = ? AND rs.scope NOT IN (?, ?)
		)))`)
		args = append(args, sid, sid, MediaScopeImageGen, MediaScopeScreenCap)
	}
	for _, token := range sqlTokens {
		pattern := escapeLikePattern(ensureValidUTF8(token))
		clauses = append(clauses, `(LOWER(a.title) LIKE ? ESCAPE '\' OR LOWER(a.prompt) LIKE ? ESCAPE '\' OR LOWER(a.model) LIKE ? ESCAPE '\')`)
		args = append(args, pattern, pattern, pattern)
	}
	return strings.Join(clauses, " AND "), args
}

func queryMediaAssetsSQLOn(
	ctx context.Context,
	ro *sqlitedb.DB,
	scopes []string,
	q MediaAssetQuery,
	tokens []string,
	offset int,
	limit int,
) ([]MediaAsset, int, error) {
	whereSQL, whereArgs := buildMediaAssetWhere(scopes, q, tokens)
	countRows, err := ro.Query(ctx, "SELECT COUNT(*) FROM media_assets a WHERE "+whereSQL, whereArgs...)
	if err != nil {
		return nil, 0, err
	}
	total := 0
	if len(countRows.Values) > 0 {
		total = sqlitedb.RowOf(countRows.Values[0]).Int(0)
	}
	if total == 0 || offset >= total {
		return []MediaAsset{}, total, nil
	}

	selectSQL, selectArgs := mediaAssetSelectPrefix(scopes)
	args := make([]any, 0, len(selectArgs)+len(whereArgs)+2)
	args = append(args, selectArgs...)
	args = append(args, whereArgs...)
	args = append(args, limit, offset)

	rows, err := ro.Query(
		ctx,
		selectSQL+" WHERE "+whereSQL+" ORDER BY a.created_at DESC, a.object_id ASC LIMIT ? OFFSET ?",
		args...,
	)
	if err != nil {
		return nil, 0, err
	}
	return scanMediaAssetRows(rows.Values), total, nil
}

func queryMediaAssetsUnicodeOn(
	ctx context.Context,
	ro *sqlitedb.DB,
	scopes []string,
	q MediaAssetQuery,
	tokens []string,
	offset int,
	limit int,
) ([]MediaAsset, int, error) {
	whereSQL, whereArgs := buildMediaAssetWhere(scopes, q, nil)
	selectSQL, selectArgs := mediaAssetSelectPrefix(scopes)
	args := make([]any, 0, len(selectArgs)+len(whereArgs))
	args = append(args, selectArgs...)
	args = append(args, whereArgs...)

	rows, err := ro.Query(
		ctx,
		selectSQL+" WHERE "+whereSQL+" ORDER BY a.created_at DESC, a.object_id ASC",
		args...,
	)
	if err != nil {
		return nil, 0, err
	}
	candidates := scanMediaAssetRows(rows.Values)
	matched := make([]MediaAsset, 0, len(candidates))
	for _, item := range candidates {
		if matchesMediaAssetTokens(item, tokens) {
			matched = append(matched, item)
		}
	}
	total := len(matched)
	if total == 0 || offset >= total {
		return []MediaAsset{}, total, nil
	}
	end := min(offset+limit, total)
	return matched[offset:end], total, nil
}

func mediaAssetSelectPrefix(scopes []string) (string, []any) {
	ph := sqlPlaceholders(len(scopes))
	// 当资产未在创建期绑定 session_id（如全局截屏）时，直接以 media_refs + sessions 为单一事实源派生其首次进入的真实会话。
	sql := `SELECT a.object_id,
		CASE
			WHEN a.scope != '' AND EXISTS (
				SELECT 1 FROM media_refs r0
				WHERE r0.object_id = a.object_id AND r0.scope = a.scope AND r0.scope IN (` + ph + `)
			) THEN a.scope
			ELSE COALESCE((
				SELECT r1.scope FROM media_refs r1
				WHERE r1.object_id = a.object_id AND r1.scope IN (` + ph + `)
				ORDER BY r1.created_at DESC, r1.scope ASC
				LIMIT 1
			), '')
		END,
		a.kind, a.source, a.mime, a.width, a.height, a.size,
		CASE
			WHEN a.session_id != '' THEN a.session_id
			ELSE COALESCE((
				SELECT r2.scope FROM media_refs r2
				JOIN sessions s2 ON s2.id = r2.scope
				WHERE r2.object_id = a.object_id
				  AND r2.scope NOT IN (?, ?)
				ORDER BY r2.created_at ASC, r2.scope ASC
				LIMIT 1
			), '')
		END,
		a.call_id, a.title, a.prompt, a.model, a.aspect_ratio,
		a.batch_index, a.extra_json, a.created_at, a.updated_at
		FROM media_assets a`
	args := make([]any, 0, len(scopes)*2+2)
	args = appendStringArgs(args, scopes)
	args = appendStringArgs(args, scopes)
	args = append(args, MediaScopeImageGen, MediaScopeScreenCap)
	return sql, args
}

func scanMediaAssetRows(values [][]any) []MediaAsset {
	out := make([]MediaAsset, 0, len(values))
	for _, r := range values {
		row := sqlitedb.RowOf(r)
		if row.Len() < 18 {
			continue
		}
		id := row.String(0)
		if !llm.IsSafeMediaObjectID(id) {
			continue
		}
		out = append(out, MediaAsset{
			ObjectID:    id,
			Scope:       row.String(1),
			Kind:        row.String(2),
			Source:      row.String(3),
			MIME:        row.String(4),
			Width:       row.Int(5),
			Height:      row.Int(6),
			Size:        row.Int64(7),
			SessionID:   row.String(8),
			CallID:      row.String(9),
			Title:       row.String(10),
			Prompt:      row.String(11),
			Model:       row.String(12),
			AspectRatio: row.String(13),
			BatchIndex:  row.Int(14),
			ExtraJSON:   row.String(15),
			CreatedAt:   row.Int64(16),
			UpdatedAt:   row.Int64(17),
		})
	}
	return out
}

func matchesMediaAssetTokens(asset MediaAsset, tokens []string) bool {
	if len(tokens) == 0 {
		return true
	}
	title := strings.ToLower(asset.Title)
	prompt := strings.ToLower(asset.Prompt)
	model := strings.ToLower(asset.Model)
	for _, token := range tokens {
		if !strings.Contains(title, token) && !strings.Contains(prompt, token) && !strings.Contains(model, token) {
			return false
		}
	}
	return true
}

func hasNonASCIICasedRune(s string) bool {
	for _, r := range s {
		if r > unicode.MaxASCII && unicode.ToLower(r) != unicode.ToUpper(r) {
			return true
		}
	}
	return false
}

func escapeLikePattern(token string) string {
	replacer := strings.NewReplacer(`\`, `\\`, `%`, `\%`, `_`, `\_`)
	return "%" + replacer.Replace(token) + "%"
}
