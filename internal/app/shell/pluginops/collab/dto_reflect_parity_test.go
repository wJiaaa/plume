// dto_reflect_parity_test.go 通过反射校验 pluginops/collab 跨边界适配器（subsessions.go 与 peer_adapter.go）
// 的成对结构体字段集同步对齐与非零值转换保真，防止 pkg/pluginapi 与内部领域结构体新增字段时静默漂移。
package collab

import (
	"encoding/json"
	"reflect"
	"slices"
	"testing"

	"github.com/wJiaaa/plume/pkg/pluginapi"

	turncollab "plume/internal/app/shell/turnctl/collab"
	"plume/internal/core/agent/delivery"
)

type structFieldParitySpec struct {
	name    string
	left    reflect.Type
	right   reflect.Type
	rename  map[string]string // left 字段名 -> right 字段名
	leftEx  map[string]bool   // 仅存在于 left 的显式豁免字段
	rightEx map[string]bool   // 仅存在于 right 的显式豁免字段
	typeEx  map[string]bool   // 显式跨层类型转换字段（以 left 字段名为键，如结构体 JSON 编码为 json.RawMessage）
}

func compatibleFieldType(lt, rt reflect.Type) bool {
	if lt == rt {
		return true
	}
	if lt.Kind() != rt.Kind() {
		return false
	}
	switch lt.Kind() {
	case reflect.Ptr, reflect.Slice:
		return compatibleFieldType(lt.Elem(), rt.Elem())
	case reflect.Map:
		return compatibleFieldType(lt.Key(), rt.Key()) && compatibleFieldType(lt.Elem(), rt.Elem())
	case reflect.Struct:
		// 嵌套结构体跨边界映射由各自的 structFieldParitySpec 覆盖。
		return true
	default:
		return true
	}
}

func assertStructFieldSetParity(t *testing.T, spec structFieldParitySpec) {
	t.Helper()
	if spec.left.Kind() == reflect.Ptr {
		spec.left = spec.left.Elem()
	}
	if spec.right.Kind() == reflect.Ptr {
		spec.right = spec.right.Elem()
	}
	matchedRight := make(map[string]bool, spec.right.NumField())
	seenLeftEx := 0
	for i := range spec.left.NumField() {
		lf := spec.left.Field(i)
		if spec.leftEx[lf.Name] {
			seenLeftEx++
			continue
		}
		target := lf.Name
		if mapped, ok := spec.rename[lf.Name]; ok {
			target = mapped
		}
		rf, ok := spec.right.FieldByName(target)
		if !ok {
			t.Errorf("%s: 左侧 %s.%s 在右侧 %s 中缺少对应字段 %s",
				spec.name, spec.left.Name(), lf.Name, spec.right.Name(), target)
			continue
		}
		if spec.rightEx[target] {
			t.Errorf("%s: 字段 %s 不能同时参与映射又列入右侧豁免集", spec.name, target)
			continue
		}
		if !spec.typeEx[lf.Name] && !compatibleFieldType(lf.Type, rf.Type) {
			t.Errorf("%s: 字段类型不兼容 %s.%s(%v) <-> %s.%s(%v)",
				spec.name, spec.left.Name(), lf.Name, lf.Type, spec.right.Name(), rf.Name, rf.Type)
		}
		matchedRight[target] = true
	}
	if seenLeftEx != len(spec.leftEx) {
		t.Errorf("%s: 左侧豁免集存在失效项（matched=%d want=%d）", spec.name, seenLeftEx, len(spec.leftEx))
	}
	seenRightEx := 0
	for i := range spec.right.NumField() {
		rf := spec.right.Field(i)
		if matchedRight[rf.Name] {
			continue
		}
		if spec.rightEx[rf.Name] {
			seenRightEx++
			continue
		}
		t.Errorf("%s: 右侧 %s.%s 在左侧 %s 中缺少来源字段",
			spec.name, spec.right.Name(), rf.Name, spec.left.Name())
	}
	if seenRightEx != len(spec.rightEx) {
		t.Errorf("%s: 右侧豁免集存在失效项（matched=%d want=%d）", spec.name, seenRightEx, len(spec.rightEx))
	}
}

func TestSubsessionAdapterDTOFieldParityAndTaskRoundTrip(t *testing.T) {
	specs := []structFieldParitySpec{
		{
			name:  "TaskRecord<->CollabTaskSnapshot",
			left:  reflect.TypeOf(delivery.TaskRecord{}),
			right: reflect.TypeOf(pluginapi.CollabTaskSnapshot{}),
			// PendingReportID 只供宿主重启后补送结果，不对外输出。
			leftEx: map[string]bool{"Stopping": true, "PendingReportID": true},
		},
		{
			name:   "SubsessionLaunchRequest<->LaunchRequest",
			left:   reflect.TypeOf(pluginapi.SubsessionLaunchRequest{}),
			right:  reflect.TypeOf(turncollab.LaunchRequest{}),
			leftEx: map[string]bool{"AutoArchive": true},
			// CallerOwner/TaskOrigin/ScopeFlags 由宿主上下文注入；DeliveryTools 为原生 subagents 显式交付工具（外部插件从 ToolAllowlist 提取）。
			rightEx: map[string]bool{"CallerOwner": true, "TaskOrigin": true, "ScopeFlags": true, "DeliveryTools": true},
		},
		{
			name:    "LaunchResult<->SubsessionLaunchResponse",
			left:    reflect.TypeOf(turncollab.LaunchResult{}),
			right:   reflect.TypeOf(pluginapi.SubsessionLaunchResponse{}),
			rightEx: map[string]bool{"OK": true},
		},
		{
			name:    "SubsessionStartRequest<->StartRequest",
			left:    reflect.TypeOf(pluginapi.SubsessionStartRequest{}),
			right:   reflect.TypeOf(turncollab.StartRequest{}),
			rightEx: map[string]bool{"CallerOwner": true},
		},
		{
			name:  "StartResult<->SubsessionStartResponse",
			left:  reflect.TypeOf(turncollab.StartResult{}),
			right: reflect.TypeOf(pluginapi.SubsessionStartResponse{}),
			// OK 由适配器固定置 true；Result 为 v2 协议可选预留字段，异步 Start 不同步回传。
			rightEx: map[string]bool{"OK": true, "Result": true},
		},
		{
			name:  "SubsessionWaitRequest<->WaitRequest",
			left:  reflect.TypeOf(pluginapi.SubsessionWaitRequest{}),
			right: reflect.TypeOf(turncollab.WaitRequest{}),
		},
		{
			name:   "WaitResult<->SubsessionWaitResponse",
			left:   reflect.TypeOf(turncollab.WaitResult{}),
			right:  reflect.TypeOf(pluginapi.SubsessionWaitResponse{}),
			rename: map[string]string{"SessionReport": "Result"},
			// SessionReport 经 json.Marshal 编码为线协议 json.RawMessage。
			typeEx: map[string]bool{"SessionReport": true},
		},
		{
			name:  "SubsessionReportRequest<->ReportRequest",
			left:  reflect.TypeOf(pluginapi.SubsessionReportRequest{}),
			right: reflect.TypeOf(turncollab.ReportRequest{}),
		},
		{
			name:   "ReportResult<->SubsessionReportResponse",
			left:   reflect.TypeOf(turncollab.ReportResult{}),
			right:  reflect.TypeOf(pluginapi.SubsessionReportResponse{}),
			rename: map[string]string{"SessionReport": "Report"},
			// SessionReport 经 json.Marshal 编码为线协议 json.RawMessage。
			typeEx: map[string]bool{"SessionReport": true},
		},
		{
			name:  "SubsessionUpdateTaskRequest<->UpdateTaskRequest",
			left:  reflect.TypeOf(pluginapi.SubsessionUpdateTaskRequest{}),
			right: reflect.TypeOf(turncollab.UpdateTaskRequest{}),
			// 结果待送只由原生子智能体登记，插件不能替宿主登记。
			rightEx: map[string]bool{"ReportPending": true},
		},
		{
			name:  "SubsessionGetTaskRequest<->GetTaskRequest",
			left:  reflect.TypeOf(pluginapi.SubsessionGetTaskRequest{}),
			right: reflect.TypeOf(turncollab.GetTaskRequest{}),
		},
		{
			name:  "SubsessionListTasksRequest<->ListTasksRequest",
			left:  reflect.TypeOf(pluginapi.SubsessionListTasksRequest{}),
			right: reflect.TypeOf(turncollab.ListTasksRequest{}),
		},
		{
			name:  "SubsessionCancelTaskRequest<->CancelTaskRequest",
			left:  reflect.TypeOf(pluginapi.SubsessionCancelTaskRequest{}),
			right: reflect.TypeOf(turncollab.CancelTaskRequest{}),
		},
		{
			name:    "CancelTaskResult<->SubsessionCancelTaskResponse",
			left:    reflect.TypeOf(turncollab.CancelTaskResult{}),
			right:   reflect.TypeOf(pluginapi.SubsessionCancelTaskResponse{}),
			rightEx: map[string]bool{"OK": true},
		},
		{
			name:  "SubsessionListToolsRequest<->ListToolsRequest",
			left:  reflect.TypeOf(pluginapi.SubsessionListToolsRequest{}),
			right: reflect.TypeOf(turncollab.ListToolsRequest{}),
		},
		{
			name:  "ToolInfo<->SubsessionToolInfo",
			left:  reflect.TypeOf(turncollab.ToolInfo{}),
			right: reflect.TypeOf(pluginapi.SubsessionToolInfo{}),
			// Description 为 v2 协议可选展示字段，ToolInfo 仅聚合安全分类元数据。
			rightEx: map[string]bool{"Description": true},
		},
	}
	for _, spec := range specs {
		assertStructFieldSetParity(t, spec)
	}

	// 验证全非零 delivery.TaskRecord 经 taskRecordToAPI -> apiToTaskRecord 往返无字段丢失且深拷贝隔离。
	reported := true
	orig := delivery.TaskRecord{
		ID:              "task-1",
		ParentSessionID: "parent-1",
		ChildSessionID:  "child-1",
		ToolCallID:      "tc-1",
		Owner:           "com.example.collab",
		Origin:          delivery.TaskOriginProviderNative,
		Agent:           "reviewer",
		Description:     "review patch",
		Prompt:          "check all edges",
		CWD:             "/workspace/demo",
		Model:           "openai/gpt-5",
		Thinking:        "high",
		PinModel:        true,
		State:           delivery.TaskRunning,
		Stopping:        true,
		StopReason:      "done",
		Error:           "transient",
		ResultText:      "looks good",
		Yielded:         json.RawMessage(`{"ok":true}`),
		YieldWarnings:   []string{"warn-1"},
		Resumable:       true,
		Reported:        &reported,
		ResumedCount:    2,
		Provider:        "codex",
		NativeID:        "native-1",
		NativeTurnID:    "nturn-1",
		CurrentActivity: "reading diff",
		ToolCallCount:   5,
		ActivityLog:     []string{"step-1", "step-2"},
		CreatedAt:       1000,
		StartedAt:       1010,
		UpdatedAt:       1020,
		FinishedAt:      1030,
	}

	apiSnap := taskRecordToAPI(orig)
	apiVal := reflect.ValueOf(apiSnap)
	apiType := apiVal.Type()
	for i := range apiType.NumField() {
		if apiVal.Field(i).IsZero() {
			t.Fatalf("taskRecordToAPI 漏拷贝非零字段 %s", apiType.Field(i).Name)
		}
	}

	roundTrip := apiToTaskRecord(apiSnap)
	wantRoundTrip := orig
	wantRoundTrip.Stopping = false
	if !reflect.DeepEqual(roundTrip, wantRoundTrip) {
		t.Fatalf("taskRecordToAPI <-> apiToTaskRecord 往返失真:\n got=%+v\nwant=%+v", roundTrip, wantRoundTrip)
	}

	// 验证切片与指针深拷贝隔离。
	apiSnap.Yielded[0] = 'X'
	apiSnap.YieldWarnings[0] = "mutated"
	apiSnap.ActivityLog[0] = "mutated"
	*apiSnap.Reported = false
	if string(roundTrip.Yielded) != `{"ok":true}` || !slices.Equal(roundTrip.YieldWarnings, []string{"warn-1"}) ||
		!slices.Equal(roundTrip.ActivityLog, []string{"step-1", "step-2"}) || roundTrip.Reported == nil || !*roundTrip.Reported {
		t.Fatalf("apiToTaskRecord 未深拷贝切片或指针字段: %+v", roundTrip)
	}
}

func TestPeerAdapterDTOFieldParity(t *testing.T) {
	selfField, ok := reflect.TypeOf(turncollab.PeerListResult{}).FieldByName("Self")
	if !ok {
		t.Fatal("PeerListResult 缺少 Self 字段")
	}
	readPageType := reflect.TypeOf((*turncollab.Service).PeerRead).Out(0)
	msgsField, ok := readPageType.FieldByName("Messages")
	if !ok {
		t.Fatal("PeerRead 返回类型缺少 Messages 字段")
	}

	specs := []structFieldParitySpec{
		{
			name:    "PeerListRequest<->PeerListRequest",
			left:    reflect.TypeOf(pluginapi.PeerListRequest{}),
			right:   reflect.TypeOf(turncollab.PeerListRequest{}),
			rightEx: map[string]bool{"SkipLiveStatus": true},
		},
		{
			name:  "PeerSessionItem<->PeerSessionInfo",
			left:  reflect.TypeOf(turncollab.PeerSessionItem{}),
			right: reflect.TypeOf(pluginapi.PeerSessionInfo{}),
			// SpawnedByCaller 只供宿主组提示词时去重，不对外输出。
			leftEx: map[string]bool{"SpawnedByCaller": true},
		},
		{
			name:  "SelfContext<->PeerSelfContext",
			left:  selfField.Type,
			right: reflect.TypeOf(pluginapi.PeerSelfContext{}),
		},
		{
			name:  "PeerListResult<->PeerListResponse",
			left:  reflect.TypeOf(turncollab.PeerListResult{}),
			right: reflect.TypeOf(pluginapi.PeerListResponse{}),
		},
		{
			name:  "PeerReadRequest<->PeerReadRequest",
			left:  reflect.TypeOf(pluginapi.PeerReadRequest{}),
			right: reflect.TypeOf(turncollab.PeerReadRequest{}),
		},
		{
			name:  "ReadMessage<->PeerReadMessage",
			left:  msgsField.Type.Elem(),
			right: reflect.TypeOf(pluginapi.PeerReadMessage{}),
		},
		{
			name:  "ReadPage<->PeerReadResponse",
			left:  readPageType,
			right: reflect.TypeOf(pluginapi.PeerReadResponse{}),
			// CharsUsed/MaxChars 已汇总入 Formatted 文本，不单独暴露至 v2 线协议。
			leftEx: map[string]bool{"CharsUsed": true, "MaxChars": true},
		},
		{
			name:    "PeerSendRequest<->PeerSendRequest",
			left:    reflect.TypeOf(pluginapi.PeerSendRequest{}),
			right:   reflect.TypeOf(turncollab.PeerSendRequest{}),
			rightEx: map[string]bool{"FromLabelSuffix": true},
		},
		{
			name:  "PeerSendResult<->PeerSendResponse",
			left:  reflect.TypeOf(turncollab.PeerSendResult{}),
			right: reflect.TypeOf(pluginapi.PeerSendResponse{}),
		},
		{
			name:  "PeerReceiptsRequest<->PeerReceiptsRequest",
			left:  reflect.TypeOf(pluginapi.PeerReceiptsRequest{}),
			right: reflect.TypeOf(turncollab.PeerReceiptsRequest{}),
		},
		{
			name:  "PeerReceiptItem<->PeerReceipt",
			left:  reflect.TypeOf(turncollab.PeerReceiptItem{}),
			right: reflect.TypeOf(pluginapi.PeerReceipt{}),
		},
		{
			name:  "PeerStatsResult<->PeerStatsResponse",
			left:  reflect.TypeOf(turncollab.PeerStatsResult{}),
			right: reflect.TypeOf(pluginapi.PeerStatsResponse{}),
			// MaxFates 为内部账本容量配置，线协议仅暴露实时计数与配额对。
			leftEx: map[string]bool{"MaxFates": true},
		},
		{
			name:  "PeerSearchRequest<->PeerSearchRequest",
			left:  reflect.TypeOf(pluginapi.PeerSearchRequest{}),
			right: reflect.TypeOf(turncollab.PeerSearchRequest{}),
		},
		{
			name:  "PeerSearchHit<->PeerSearchHit",
			left:  reflect.TypeOf(turncollab.PeerSearchHit{}),
			right: reflect.TypeOf(pluginapi.PeerSearchHit{}),
		},
		{
			name:  "PeerSearchResult<->PeerSearchResponse",
			left:  reflect.TypeOf(turncollab.PeerSearchResult{}),
			right: reflect.TypeOf(pluginapi.PeerSearchResponse{}),
		},
		{
			name:  "PeerStopRequest<->PeerStopRequest",
			left:  reflect.TypeOf(pluginapi.PeerStopRequest{}),
			right: reflect.TypeOf(turncollab.PeerStopRequest{}),
		},
		{
			name:    "PeerStopResult<->PeerStopResponse",
			left:    reflect.TypeOf(turncollab.PeerStopResult{}),
			right:   reflect.TypeOf(pluginapi.PeerStopResponse{}),
			rightEx: map[string]bool{"OK": true},
		},
		{
			name:  "PeerDetachRequest<->PeerDetachRequest",
			left:  reflect.TypeOf(pluginapi.PeerDetachRequest{}),
			right: reflect.TypeOf(turncollab.PeerDetachRequest{}),
		},
		{
			name:    "PeerDetachResult<->PeerDetachResponse",
			left:    reflect.TypeOf(turncollab.PeerDetachResult{}),
			right:   reflect.TypeOf(pluginapi.PeerDetachResponse{}),
			rightEx: map[string]bool{"OK": true},
		},
	}
	for _, spec := range specs {
		assertStructFieldSetParity(t, spec)
	}
}
