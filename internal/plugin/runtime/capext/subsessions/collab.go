// collab.go 定义 sessions.subsession 能力网关的强类型协作子会话接口（CollabSubsessionOps）。
package subsessions

import (
	"context"

	"github.com/wJiaaa/plume/pkg/pluginapi"
)

// CollabSubsessionOps 抽象宿主侧 sessions.subsession 能力网关的全部 10 个强类型协作子会话与任务账本动作。
type CollabSubsessionOps interface {
	Launch(ctx context.Context, req pluginapi.SubsessionLaunchRequest) (pluginapi.SubsessionLaunchResponse, error)
	Start(ctx context.Context, req pluginapi.SubsessionStartRequest) (pluginapi.SubsessionStartResponse, error)
	Wait(ctx context.Context, req pluginapi.SubsessionWaitRequest) (pluginapi.SubsessionWaitResponse, error)
	Report(ctx context.Context, req pluginapi.SubsessionReportRequest) (pluginapi.SubsessionReportResponse, error)
	RegisterTask(ctx context.Context, req pluginapi.SubsessionRegisterTaskRequest) (pluginapi.SubsessionRegisterTaskResponse, error)
	UpdateTask(ctx context.Context, req pluginapi.SubsessionUpdateTaskRequest) (pluginapi.SubsessionUpdateTaskResponse, error)
	GetTask(ctx context.Context, req pluginapi.SubsessionGetTaskRequest) (pluginapi.SubsessionGetTaskResponse, error)
	ListTasks(ctx context.Context, req pluginapi.SubsessionListTasksRequest) (pluginapi.SubsessionListTasksResponse, error)
	CancelTask(ctx context.Context, req pluginapi.SubsessionCancelTaskRequest) (pluginapi.SubsessionCancelTaskResponse, error)
	ListTools(ctx context.Context, req pluginapi.SubsessionListToolsRequest) (pluginapi.SubsessionListToolsResponse, error)
}
