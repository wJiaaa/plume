// sidebar_tree_test.go 为 rail 包内无头测试提供静态会话树渲染辅助入口。
package rail

import (
	"time"

	"plume/internal/app/state"
)

func buildStaticSessionTreeNodes(
	a *state.App,
	h *Host,
	keyPrefix, projectID string,
	nodes []state.SessionTreeNode,
	draggable bool,
	now time.Time,
) {
	newView(a, h).buildLiveSessionTree(keyPrefix, "project", projectID, func() []state.SessionTreeNode {
		return nodes
	}, draggable, now)
}
