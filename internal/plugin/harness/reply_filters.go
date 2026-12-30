// reply_filters.go 让钩子提供的过滤器先改写一步回复的正文，再交给显示、草稿与存盘。
package harness

import (
	"plume/internal/core/agent"
	"plume/internal/core/llm"
)

// onRawText 接收模型原文，经过滤器后再交给显示、草稿与复读检测。
func (c *stepStreamCollector) onRawText(delta string) {
	for _, f := range c.filters {
		delta = f.Feed(delta)
	}
	if delta != "" {
		c.onText(delta)
	}
}

// closeFilters 放行过滤器暂留的文字，并让存盘的回复与显示一致。
func (c *stepStreamCollector) closeFilters(reply *llm.Message) {
	if len(c.filters) == 0 {
		return
	}
	tail := ""
	for _, f := range c.filters {
		if tail != "" {
			tail = f.Feed(tail)
		}
		tail += f.Close()
	}
	if tail != "" {
		c.onText(tail)
	}
	for i := range reply.Content {
		if part := &reply.Content[i]; part.Type == "text" {
			for _, f := range c.newFilters() {
				part.Text = f.Feed(part.Text) + f.Close()
			}
		}
	}
}

// replyFilters 为一步回复新建各钩子提供的正文过滤器。
func (h *DefaultHarness) replyFilters() []agent.ReplyFilter {
	var out []agent.ReplyFilter
	for _, hook := range h.kernel.EnabledHooks() {
		if hook.NewReplyFilter == nil {
			continue
		}
		if f := hook.NewReplyFilter(); f != nil {
			out = append(out, f)
		}
	}
	return out
}
