// rpc.go 处理「拍档」界面 RPC：拍档的列出、读取、新建、修改、删除与技能管理，并把群组相关方法转给 handleGroupRPC。
package bots

import (
	"context"
	"encoding/json"
	"strings"
	"time"

	"github.com/wJiaaa/plume/pkg/pluginapi"
	"github.com/wJiaaa/plume/pkg/pluginsdk"
)

type idArgs struct {
	ID string `json:"id"`
}

type createArgs struct {
	botFields
}

type updateArgs struct {
	ID string `json:"id"`
	botFields
}

// DeleteResult 是 bots.delete 的返回值；Archived 为 false 表示记录已删但私聊会话归档失败。
type DeleteResult struct {
	OK       bool `json:"ok"`
	Archived bool `json:"archived"`
}

func (p *botsPlugin) handleUIRPC(ctx context.Context, req pluginapi.UIRPCRequest, host *pluginsdk.Host) (pluginapi.UIRPCResponse, error) {
	host = p.bindHost(host)
	if host == nil {
		return pluginapi.UIRPCResponse{}, pluginapi.NewError(pluginapi.CodeProcessExited, "host transport is not initialized")
	}
	var (
		out any
		err error
	)
	switch req.Method {
	case RPCList:
		out, err = p.rpcList(ctx, host)
	case RPCGet:
		out, err = p.rpcGet(ctx, host, req.Args)
	case RPCCreate:
		out, err = p.rpcCreate(ctx, host, req.Args)
	case RPCUpdate:
		out, err = p.rpcUpdate(ctx, host, req.Args)
	case RPCDelete:
		out, err = p.rpcDelete(ctx, host, req.Args)
	case RPCSkills:
		out, err = p.rpcSkills(ctx, host, req.Args)
	case RPCSkillSet, RPCSkillDraft, RPCSkillSave, RPCSkillDelete:
		out, err = p.rpcSkillChange(ctx, host, req.Method, req.Args)
	case RPCMemory:
		out, err = p.rpcMemory(ctx, host, req.Args)
	case RPCMemorySet:
		out, err = p.rpcMemorySet(ctx, host, req.Args)
	case RPCReorder:
		out, err = p.rpcReorder(ctx, host, req.Args)
	default:
		out, err = p.handleGroupRPC(ctx, host, req)
	}
	if err != nil {
		return pluginapi.UIRPCResponse{}, err
	}
	raw, err := json.Marshal(out)
	if err != nil {
		return pluginapi.UIRPCResponse{}, err
	}
	switch {
	case isMutation(req.Method):
		p.notifyChanged(ctx, host, req.SurfaceID)
		if req.Method == RPCCreate || req.Method == RPCDelete {
			p.syncTools(ctx, host)
		}
	case req.Method == RPCGroupSend || req.Method == RPCGroupRetry || req.Method == RPCGroupProjectConfirm:
		var in idArgs
		_ = json.Unmarshal(req.Args, &in)
		p.notify(ctx, host, "", EventGroupActivity, strings.TrimSpace(in.ID))
	}
	return pluginapi.UIRPCResponse{Result: raw}, nil
}

// handleGroupRPC 分派群组相关的界面 RPC。
func (p *botsPlugin) handleGroupRPC(ctx context.Context, host *pluginsdk.Host, req pluginapi.UIRPCRequest) (any, error) {
	switch req.Method {
	case RPCGroupList:
		return p.rpcGroupList(ctx, host)
	case RPCGroupCreate:
		return p.rpcGroupCreate(ctx, host, req.Args)
	case RPCGroupUpdate:
		return p.rpcGroupUpdate(ctx, host, req.Args)
	case RPCGroupDelete:
		return p.rpcGroupDelete(ctx, host, req.Args)
	case RPCGroupMessages:
		return p.rpcGroupMessages(ctx, host, req.Args)
	case RPCGroupSend:
		return p.rpcGroupSend(ctx, host, req.Args)
	case RPCGroupStop:
		return p.rpcGroupStop(ctx, host, req.Args)
	case RPCGroupRetry:
		return p.rpcGroupRetry(ctx, host, req.Args)
	case RPCGroupState:
		return p.rpcGroupState(ctx, host, req.Args)
	case RPCGroupRoute:
		return p.rpcGroupRoute(ctx, host, req.Args)
	case RPCGroupProjectConfirm:
		return p.rpcGroupProjectConfirm(ctx, host, req.Args)
	default:
		return nil, pluginapi.NewError(pluginapi.CodeNotFound, "unknown ui rpc method")
	}
}

func isMutation(method string) bool {
	switch method {
	case RPCCreate, RPCUpdate, RPCDelete, RPCGroupCreate, RPCGroupUpdate, RPCGroupDelete, RPCSkillSet, RPCSkillDraft, RPCSkillSave, RPCSkillDelete,
		RPCMemorySet, RPCReorder:
		return true
	}
	return false
}

func decodeArgs(raw json.RawMessage, dst any) error {
	if len(raw) == 0 {
		raw = json.RawMessage(`{}`)
	}
	if err := json.Unmarshal(raw, dst); err != nil {
		return invalid("invalid arguments: " + err.Error())
	}
	return nil
}

// botListItem 是 bots.list 的单项：记录本身，加上等用户确认的技能草稿数。
type botListItem struct {
	Bot
	PendingSkills int `json:"pendingSkills,omitempty"`
}

// rpcList 返回全部拍档；为控制载荷大小，列表不带指令正文，配置页另经 bots.get 读取。
func (p *botsPlugin) rpcList(ctx context.Context, host *pluginsdk.Host) (map[string][]botListItem, error) {
	bots, err := p.loadRecords(ctx, host)
	if err != nil {
		return nil, err
	}
	pending := pendingDrafts(p.homeRoot, bots)
	out := make([]botListItem, len(bots))
	for i, b := range bots {
		b.Instructions = ""
		out[i] = botListItem{Bot: b, PendingSkills: pending[b.ID]}
	}
	return map[string][]botListItem{"bots": out}, nil
}

func (p *botsPlugin) rpcGet(ctx context.Context, host *pluginsdk.Host, raw json.RawMessage) (map[string]Bot, error) {
	var in idArgs
	if err := decodeArgs(raw, &in); err != nil {
		return nil, err
	}
	bots, err := p.loadRecords(ctx, host)
	if err != nil {
		return nil, err
	}
	i := indexOfBot(bots, strings.TrimSpace(in.ID))
	if i < 0 {
		return nil, pluginapi.NewError(pluginapi.CodeNotFound, "bot not found")
	}
	return map[string]Bot{"bot": bots[i]}, nil
}

// rpcCreate 依次建目录、写文件、建私聊会话、保存记录；任一步失败都回滚已完成的步骤。
func (p *botsPlugin) rpcCreate(ctx context.Context, host *pluginsdk.Host, raw json.RawMessage) (map[string]Bot, error) {
	var in createArgs
	if err := decodeArgs(raw, &in); err != nil {
		return nil, err
	}
	if in.Name == nil || in.Avatar == nil || in.Model == nil {
		return nil, invalid("name, avatar and model are required")
	}
	if p.homeRoot == "" {
		return nil, errHomeUnavailable()
	}
	id, err := newBotID()
	if err != nil {
		return nil, err
	}
	now := time.Now().UnixMilli()
	b := Bot{ID: id, CreatedAt: now, UpdatedAt: now}
	if err := in.apply(&b); err != nil {
		return nil, err
	}
	home, err := writeHome(p.homeRoot, b)
	if err != nil {
		removeHome(p.homeRoot, id)
		return nil, err
	}
	res, err := host.Subsessions().Launch(ctx, pluginapi.SubsessionLaunchRequest{
		CWD:          home,
		Owner:        SessionOwnerID,
		Role:         RoleDMID,
		Title:        b.Name,
		Model:        b.Model,
		ToolDenylist: []string{learnToolName},
		PeerInbound:  seatLaunchPeerInbound(b),
	})
	if err == nil && strings.TrimSpace(res.SessionID) == "" {
		err = pluginapi.NewError(pluginapi.CodeInvalidResult, "launch returned empty session id")
	}
	if err != nil {
		removeHome(p.homeRoot, id)
		return nil, err
	}
	b.SessionID = strings.TrimSpace(res.SessionID)

	p.opMu.Lock()
	bots, err := p.loadRecords(ctx, host)
	if err == nil {
		err = p.saveRecords(ctx, host, append(bots, b))
	}
	p.opMu.Unlock()
	if err != nil {
		p.archiveSession(context.WithoutCancel(ctx), host, b.SessionID)
		removeHome(p.homeRoot, id)
		return nil, err
	}
	return map[string]Bot{"bot": b}, nil
}

// rpcUpdate 只修改传入的字段，并按新记录重写目录内 .plume/config.json，目录缺失时顺带补建。
func (p *botsPlugin) rpcUpdate(ctx context.Context, host *pluginsdk.Host, raw json.RawMessage) (map[string]Bot, error) {
	var in updateArgs
	if err := decodeArgs(raw, &in); err != nil {
		return nil, err
	}
	p.opMu.Lock()
	defer p.opMu.Unlock()
	bots, err := p.loadRecords(ctx, host)
	if err != nil {
		return nil, err
	}
	i := indexOfBot(bots, strings.TrimSpace(in.ID))
	if i < 0 {
		return nil, pluginapi.NewError(pluginapi.CodeNotFound, "bot not found")
	}
	b := bots[i]
	prevAllow := b.AllowPeerContact
	if err := in.apply(&b); err != nil {
		return nil, err
	}
	b.UpdatedAt = time.Now().UnixMilli()
	if _, err := writeHome(p.homeRoot, b); err != nil {
		return nil, err
	}
	bots[i] = b
	if err := p.saveRecords(ctx, host, bots); err != nil {
		return nil, err
	}
	var syncTargets []string
	if in.AllowPeerContact != nil || prevAllow != b.AllowPeerContact {
		syncTargets = p.collectBotSessionIDsLocked(ctx, host, b)
	}
	p.syncBotSessionsPeerInbound(ctx, host, syncTargets, seatStartPeerInbound(b))
	return map[string]Bot{"bot": b}, nil
}

func (p *botsPlugin) collectBotSessionIDsLocked(ctx context.Context, host *pluginsdk.Host, b Bot) []string {
	seen := map[string]bool{}
	var out []string
	add := func(raw string) {
		if sid := strings.TrimSpace(raw); sid != "" && !seen[sid] {
			seen[sid] = true
			out = append(out, sid)
		}
	}
	add(b.SessionID)
	if groups, err := p.loadGroups(ctx, host); err == nil {
		for _, g := range groups {
			if m, ok := g.member(b.ID); ok {
				for _, sid := range m.sessionIDs() {
					add(sid)
				}
			}
		}
	}
	return out
}

func (p *botsPlugin) syncBotSessionsPeerInbound(ctx context.Context, host *pluginsdk.Host, sessionIDs []string, policy string) {
	if host == nil || len(sessionIDs) == 0 {
		return
	}
	for _, sid := range sessionIDs {
		payload, err := json.Marshal(map[string]string{
			"sessionId":   sid,
			"peerInbound": policy,
		})
		if err != nil {
			continue
		}
		// 尽力将最新入网策略立即写回拍档既有私聊与群席位会话；单个已删会话失败不回滚已保存的拍档记录。
		_, _ = host.Capability(ctx, pluginapi.CapSessionsWrite, "set_peer_inbound", "", sid, payload)
	}
}

// rpcDelete 先删记录再停止并归档私聊会话；目录留在磁盘上，不做硬删。
func (p *botsPlugin) rpcDelete(ctx context.Context, host *pluginsdk.Host, raw json.RawMessage) (DeleteResult, error) {
	var in idArgs
	if err := decodeArgs(raw, &in); err != nil {
		return DeleteResult{}, err
	}
	p.opMu.Lock()
	bots, err := p.loadRecords(ctx, host)
	var removed Bot
	if err == nil {
		i := indexOfBot(bots, strings.TrimSpace(in.ID))
		if i < 0 {
			err = pluginapi.NewError(pluginapi.CodeNotFound, "bot not found")
		} else {
			removed = bots[i]
			err = p.saveRecords(ctx, host, append(bots[:i:i], bots[i+1:]...))
		}
	}
	p.opMu.Unlock()
	if err != nil {
		return DeleteResult{}, err
	}
	_ = p.saveMemory(ctx, host, removed.ID, nil)
	p.dropBotFromGroups(ctx, host, removed.ID)
	return DeleteResult{OK: true, Archived: p.archiveSession(ctx, host, removed.SessionID)}, nil
}

// archiveSession 尽力停止并归档拍档自己的私聊会话，返回归档是否成功。
func (p *botsPlugin) archiveSession(ctx context.Context, host *pluginsdk.Host, sessionID string) bool {
	sid := strings.TrimSpace(sessionID)
	if sid == "" {
		return true
	}
	payload, err := json.Marshal(map[string]string{"sessionId": sid})
	if err != nil {
		return false
	}
	_, _ = host.Capability(ctx, pluginapi.CapSessionsWrite, "stop", "", sid, payload)
	_, err = host.Capability(ctx, pluginapi.CapSessionsWrite, "archive", "", sid, payload)
	return err == nil
}
