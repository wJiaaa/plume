// sidebar_tree_test.go 为 rail 包内无头测试提供静态会话树渲染辅助入口。
package rail

import (
	"time"

	sidebarsess "plume/internal/app/sidebar/sessions"
	"plume/internal/app/state"
)

func buildStaticSessionTreeNodes(
	a *state.App,
	h *Host,
	keyPrefix, projectID string,
	nodes []sidebarsess.SessionTreeNode,
	draggable bool,
	now time.Time,
) {
	newView(a, h).buildLiveSessionTree(keyPrefix, "project", projectID, func() []sidebarsess.SessionTreeNode {
		return nodes
	}, draggable, now)
}
