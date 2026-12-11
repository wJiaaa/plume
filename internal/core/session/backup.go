// backup.go 导出源库覆写保护哨兵错误并封装 native_ui_states 原始行读取辅助（底层热备统一委托 L0 sqlitedb）。
package session

import (
	"context"

	"plume/internal/infra/storage/sqlitedb"
)

// ErrExportOverwriteSource 表示导出目标路径命中正在使用的源数据库或其 WAL/SHM/Journal 文件。
var ErrExportOverwriteSource = sqlitedb.ErrBackupOverwriteSource

type rawNativeUIStateRow struct {
	blockKey  string
	stateJSON string
	updatedAt int64
}

func readRawNativeUIStatesOn(ctx context.Context, db *sqlitedb.DB, sessionID string) ([]rawNativeUIStateRow, error) {
	rows, err := db.Query(
		ctx,
		"SELECT block_key, state_json, updated_at FROM native_ui_states WHERE session_id = ? ORDER BY updated_at DESC, rowid DESC",
		sessionID,
	)
	if err != nil {
		return nil, err
	}
	return scanRawNativeUIStateRows(rows.Values), nil
}

func scanRawNativeUIStateRows(values [][]any) []rawNativeUIStateRow {
	out := make([]rawNativeUIStateRow, 0, len(values))
	for _, r := range values {
		row := sqlitedb.RowOf(r)
		if row.Len() < 3 {
			continue
		}
		key := row.String(0)
		if key == "" {
			continue
		}
		out = append(out, rawNativeUIStateRow{
			blockKey:  key,
			stateJSON: row.String(1),
			updatedAt: row.Int64(2),
		})
	}
	return out
}
