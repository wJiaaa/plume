// todo_cycle.go 提供跨回合待办清单周期重叠检测与重置判定纯函数，用于隔离新旧计划目标与步态。
package workflow

import (
	"strings"

	corewf "plume/internal/core/agent/workflow"
)

// TodoCycleOverlaps 判断前后两轮 todo_write 清单是否存在同 ID 的延续步骤（同标题或均已终态）。
func TodoCycleOverlaps(prev, next []corewf.TodoItem) bool {
	if len(prev) == 0 || len(next) == 0 {
		return false
	}
	prevByID := make(map[string]corewf.TodoItem, len(prev))
	for _, it := range prev {
		prevByID[it.ID] = it
	}
	for _, it := range next {
		old, ok := prevByID[it.ID]
		if ok && (strings.TrimSpace(old.Content) == strings.TrimSpace(it.Content) ||
			(corewf.IsTodoSettled(old.Status) && corewf.IsTodoSettled(it.Status))) {
			return true
		}
	}
	return false
}

// ShouldResetTodoCycle 判断在新的 todo_write 到达时是否应开启全新的计划周期（清空上一轮 Goal 与 initialIDs）。
func ShouldResetTodoCycle(prev, next []corewf.TodoItem, prevGoal, nextGoal string, sawNewUserTurn bool) bool {
	if len(prev) == 0 || len(next) == 0 {
		return false
	}
	prevSettled := !corewf.HasOpenTodos(prev)
	if sawNewUserTurn {
		ng := strings.TrimSpace(nextGoal)
		return prevSettled || (ng != "" && ng != strings.TrimSpace(prevGoal)) || !TodoCycleOverlaps(prev, next)
	}
	return prevSettled && !TodoCycleOverlaps(prev, next)
}
