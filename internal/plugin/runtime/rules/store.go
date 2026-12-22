// store.go 定义主线程独占、零值可用的插件零 IPC 规则存储 Store 及插件所有权顺序维护辅助函数。
package rules

import (
	"slices"

	"github.com/wJiaaa/plume/pkg/uischema"
)

// Store 维护主线程独占的插件零 IPC 工具行摘要规则与回复改写规则索引。
// 零值即可安全读写（写路径按需延迟初始化内部映射，nil 与零值读路径均安全返回）；
// 后注册插件覆盖同名工具或追加规则，移除或置空规则时自动恢复被遮蔽的前序插件规则并递增 replyRuleVersion 驱动缓存失效。
// 本类型零互斥锁，所有读写必须在主 UI 线程串行执行。
type Store struct {
	toolRulesByOwner  map[string][]uischema.ToolLineRule
	toolRuleOwners    []string
	toolRuleIndex     map[string]uischema.ToolLineRule
	replyRulesByOwner map[string][]compiledReplyRule
	replyRuleOwners   []string
	replyRules        []compiledReplyRule
	replyRuleVersion  uint64
}

func moveOwnerToTail(owners []string, owner string) []string {
	owners = removeOwner(owners, owner)
	return append(owners, owner)
}

func removeOwner(owners []string, owner string) []string {
	for i, cur := range owners {
		if cur == owner {
			return slices.Delete(owners, i, i+1)
		}
	}
	return owners
}
