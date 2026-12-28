// visibility.go 实现同伴会话的纯内存谱系双向 BFS、单跳 PeerGrants 可见性计算、目标解析、
// 轻治理权限守卫（stop/detach 严格限制直属谱系）与 ReportBack 防双份循环判定。
package peer

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"slices"
	"strings"
)

// CausePeer 表示由同级会话互通来信触发的推演轮次来源标识。
const CausePeer = "peer"

// 同伴目标解析与治理守卫的哨兵错误。
var (
	// ErrEmptyTarget 表示目标会话引用为空。
	ErrEmptyTarget = errors.New("peer: target session cannot be empty")
	// ErrTargetNotFound 表示目标会话不存在或位于可见隔离边界之外。
	ErrTargetNotFound = errors.New("peer: target session not found or not visible")
	// ErrAmbiguousTarget 表示目标会话引用同时命中多个可见会话。
	ErrAmbiguousTarget = errors.New("peer: target session reference is ambiguous")

	// ErrGovernancePeerTriggered 表示同伴来信唤醒轮次禁止执行 stop/detach 等治理动作。
	ErrGovernancePeerTriggered = errors.New("peer: governance action is forbidden during a peer-triggered turn")
	// ErrNotSpawned 表示目标会话并非派生会话，无法解绑。
	ErrNotSpawned = errors.New("peer: target session is not a spawned session")
	// ErrManualForkDetach 表示非工具发起的手动分叉禁止经 detach 解绑。
	ErrManualForkDetach = errors.New("peer: cannot detach manual fork or non-tool-initiated session")
	// ErrNotDirectOrigin 表示调用方并非目标派生会话的直属来源（单跳 PeerGrants 绝不授予治理权）。
	ErrNotDirectOrigin = errors.New("peer: caller is not the direct origin session")
	// ErrSharedCheckoutDetach 表示派生会话与来源共用工作区目录，禁止解绑。
	ErrSharedCheckoutDetach = errors.New("peer: cannot detach session sharing checkout directory with origin")
)

// TurnContext 描述当前活跃轮次用于 ReportBack 防双份判定的因果与已读发件方纯值快照。
type TurnContext struct {
	CauseBy         string
	CauseSourceID   string
	ReadFromSenders []string
}

// CheckoutInfo 描述解绑判定所需的来源与目标工作区/受管工作树路径快照。
type CheckoutInfo struct {
	OriginCWD          string
	TargetCWD          string
	OriginWorktreeRoot string
	OriginWorktreeCWD  string
	TargetWorktreeRoot string
	TargetWorktreeCWD  string
}

// LinkedGroup 以纯内存无向 BFS 计算与 self 同属一条未归档顶层派生谱系的会话集合（含 self 自身）。
// 独立会话（KindStandalone）、子会话、已归档会话以及单跳 PeerGrants 绝不进入谱系连通分量。
func LinkedGroup(self SessionSnapshot, all []SessionSnapshot) []SessionSnapshot {
	if !IsTopLevel(self) {
		return nil
	}
	byID, adj := buildTopLevelLineageGraph(self, all)
	visited := bfsReachable(self.ID, adj)

	group := make([]SessionSnapshot, 0, len(visited))
	for id := range visited {
		group = append(group, byID[id])
	}
	slices.SortStableFunc(group, func(a, b SessionSnapshot) int {
		return cmp.Or(cmp.Compare(a.CreatedAt, b.CreatedAt), cmp.Compare(a.ID, b.ID))
	})
	return group
}

// LinkedSet 返回与 self 处于同一顶层派生谱系的同伴 ID 集合（不含 self 自身）。
func LinkedSet(self SessionSnapshot, all []SessionSnapshot) map[string]bool {
	group := LinkedGroup(self, all)
	if len(group) <= 1 {
		return nil
	}
	out := make(map[string]bool, len(group)-1)
	for _, s := range group {
		if s.ID != self.ID {
			out[s.ID] = true
		}
	}
	return out
}

func buildTopLevelLineageGraph(
	self SessionSnapshot,
	all []SessionSnapshot,
) (map[string]SessionSnapshot, map[string][]string) {
	byID := make(map[string]SessionSnapshot, len(all)+1)
	for _, s := range all {
		if IsTopLevel(s) {
			byID[s.ID] = s
		}
	}
	byID[self.ID] = self

	adj := make(map[string][]string, len(byID))
	for id, s := range byID {
		origin := s.SpawnOriginID()
		if origin == "" || origin == id {
			continue
		}
		if _, ok := byID[origin]; !ok {
			continue
		}
		adj[id] = append(adj[id], origin)
		adj[origin] = append(adj[origin], id)
	}
	return byID, adj
}

func bfsReachable(startID string, adj map[string][]string) map[string]bool {
	visited := map[string]bool{startID: true}
	queue := []string{startID}
	for len(queue) > 0 {
		cur := queue[0]
		queue = queue[1:]
		for _, nxt := range adj[cur] {
			if !visited[nxt] {
				visited[nxt] = true
				queue = append(queue, nxt)
			}
		}
	}
	return visited
}

// VisiblePeers 计算调用方 self 可见的全部同伴会话（不含 self 自身），排序规则为谱系同伴优先，其余按活跃时间倒序。
// 单跳 PeerGrants 仅开放 self -> target 的点对点可见性，绝不并入 linkedSet 或传递扩展至对端邻居。
func VisiblePeers(
	ctx context.Context,
	self SessionSnapshot,
	all []SessionSnapshot,
	linkedSet map[string]bool,
	commonDir CommonDirFunc,
) []SessionSnapshot {
	if !IsDiscoverable(self) {
		return nil
	}
	grantSet := buildSingleHopGrantSet(self)
	selfProject := strings.TrimSpace(self.ProjectID)
	resolver := newCommonDirResolver(ctx, self.CWD, commonDir)

	seen := make(map[string]bool, len(all))
	out := make([]SessionSnapshot, 0, len(all))
	for _, cand := range all {
		if cand.ID == self.ID || seen[cand.ID] || !IsDiscoverable(cand) {
			continue
		}
		seen[cand.ID] = true
		if isCandidateVisible(selfProject, cand, linkedSet, grantSet, resolver) {
			out = append(out, cand)
		}
	}

	sortVisiblePeers(out, linkedSet)
	return out
}

func buildSingleHopGrantSet(self SessionSnapshot) map[string]bool {
	if len(self.PeerGrants) == 0 {
		return nil
	}
	grants := make(map[string]bool, len(self.PeerGrants))
	for _, raw := range self.PeerGrants {
		if id := strings.TrimSpace(raw); id != "" && id != self.ID {
			grants[id] = true
		}
	}
	return grants
}

type commonDirResolver struct {
	ctx        context.Context
	selfCWD    string
	commonDir  CommonDirFunc
	cache      map[string]string
	selfLoaded bool
	selfCommon string
}

func newCommonDirResolver(ctx context.Context, selfCWD string, fn CommonDirFunc) *commonDirResolver {
	return &commonDirResolver{
		ctx:       ctx,
		selfCWD:   strings.TrimSpace(selfCWD),
		commonDir: fn,
		cache:     map[string]string{},
	}
}

func (r *commonDirResolver) resolve(rawCWD string) string {
	cwd := strings.TrimSpace(rawCWD)
	if cwd == "" || r.commonDir == nil {
		return ""
	}
	key := filepath.Clean(cwd)
	if cached, ok := r.cache[key]; ok {
		return cached
	}
	common, err := r.commonDir(r.ctx, cwd)
	if err != nil {
		r.cache[key] = ""
		return ""
	}
	norm := ""
	if trimmed := strings.TrimSpace(common); trimmed != "" {
		norm = filepath.Clean(trimmed)
	}
	r.cache[key] = norm
	return norm
}

func (r *commonDirResolver) sameRepo(candCWD string) bool {
	if r.selfCWD == "" || strings.TrimSpace(candCWD) == "" {
		return false
	}
	// 因为同项目会话已直接命中，所以延迟到真正需要比较 Git CommonDir 时再解析 self.CWD，
	// 避免同项目大列表分页触发无谓 git 子进程。
	if !r.selfLoaded {
		r.selfLoaded = true
		r.selfCommon = r.resolve(r.selfCWD)
	}
	if r.selfCommon == "" {
		return false
	}
	candCommon := r.resolve(candCWD)
	return candCommon != "" && SameCommonDir(r.selfCommon, candCommon)
}

func isCandidateVisible(
	selfProject string,
	cand SessionSnapshot,
	linkedSet map[string]bool,
	grantSet map[string]bool,
	resolver *commonDirResolver,
) bool {
	if linkedSet[cand.ID] || grantSet[cand.ID] {
		return true
	}
	if selfProject != "" && strings.TrimSpace(cand.ProjectID) == selfProject {
		return true
	}
	return resolver.sameRepo(cand.CWD)
}

func sortVisiblePeers(peers []SessionSnapshot, linkedSet map[string]bool) {
	slices.SortStableFunc(peers, func(a, b SessionSnapshot) int {
		al, bl := linkedSet[a.ID], linkedSet[b.ID]
		if al != bl {
			if al {
				return -1
			}
			return 1
		}
		if al {
			return cmp.Or(cmp.Compare(a.CreatedAt, b.CreatedAt), cmp.Compare(a.ID, b.ID))
		}
		return cmp.Or(cmp.Compare(b.UpdatedAt, a.UpdatedAt), cmp.Compare(a.CreatedAt, b.CreatedAt), cmp.Compare(a.ID, b.ID))
	})
}

// ResolveTarget 在可见同伴列表中按精确 ID、方括号引用、唯一短名、唯一标题、唯一前缀与 4 位以上 ID 前缀顺序解析目标会话。
func ResolveTarget(rawQuery string, visible []SessionSnapshot) (SessionSnapshot, error) {
	query := strings.TrimSpace(rawQuery)
	if query == "" {
		return SessionSnapshot{}, ErrEmptyTarget
	}
	bracketID := ExtractBracketRef(query)
	for _, s := range visible {
		if s.ID == query || (bracketID != "" && s.ID == bracketID) {
			return s, nil
		}
	}
	if hit, done, err := matchUniqueTarget(query, visible, func(s SessionSnapshot) bool {
		name := s.SpawnName()
		return name != "" && strings.EqualFold(name, query)
	}); done {
		return hit, err
	}
	if hit, done, err := matchUniqueTarget(query, visible, func(s SessionSnapshot) bool {
		title := strings.TrimSpace(s.Title)
		return title != "" && strings.EqualFold(title, query)
	}); done {
		return hit, err
	}
	lowerQ := strings.ToLower(query)
	if hit, done, err := matchUniqueTarget(query, visible, func(s SessionSnapshot) bool {
		title := strings.ToLower(strings.TrimSpace(s.Title))
		name := strings.ToLower(s.SpawnName())
		return (title != "" && strings.HasPrefix(title, lowerQ)) || (name != "" && strings.HasPrefix(name, lowerQ))
	}); done {
		return hit, err
	}
	if len(query) >= 4 {
		if hit, done, err := matchUniqueTarget(query, visible, func(s SessionSnapshot) bool {
			return strings.HasPrefix(s.ID, query)
		}); done {
			return hit, err
		}
	}
	return SessionSnapshot{}, fmt.Errorf("%w: %q (visible peers: %d)", ErrTargetNotFound, query, len(visible))
}

func matchUniqueTarget(
	query string,
	visible []SessionSnapshot,
	pred func(SessionSnapshot) bool,
) (SessionSnapshot, bool, error) {
	var hits []SessionSnapshot
	for _, s := range visible {
		if pred(s) {
			hits = append(hits, s)
		}
	}
	if len(hits) == 1 {
		return hits[0], true, nil
	}
	if len(hits) > 1 {
		labels := make([]string, 0, len(hits))
		for _, c := range hits {
			labels = append(labels, c.Address())
		}
		return SessionSnapshot{}, true, fmt.Errorf(
			"%w: %q matched %d sessions (%s); specify exact session id",
			ErrAmbiguousTarget, query, len(hits), strings.Join(labels, ", "),
		)
	}
	return SessionSnapshot{}, false, nil
}

// CanStop 校验调用方是否具备停止目标会话的轻治理权限：仅限非同伴唤醒轮次下的直属来源会话，单跳 PeerGrants 绝不授权。
func CanStop(caller, target SessionSnapshot, callerPeerTriggered bool) error {
	if callerPeerTriggered {
		return ErrGovernancePeerTriggered
	}
	originID := target.SpawnOriginID()
	if originID == "" || originID != strings.TrimSpace(caller.ID) {
		return ErrNotDirectOrigin
	}
	return nil
}

// CanDetach 校验调用方是否具备解绑目标派生会话的轻治理权限：
// 要求非同伴唤醒轮次、AI 工具发起的派生会话、调用方为直属来源或目标自身，且具备独立隔离工作树。
func CanDetach(caller, target SessionSnapshot, callerPeerTriggered bool, checkout CheckoutInfo) error {
	if callerPeerTriggered {
		return ErrGovernancePeerTriggered
	}
	if target.SpawnedFrom == nil || strings.TrimSpace(target.SpawnedFrom.SessionID) == "" {
		return ErrNotSpawned
	}
	if strings.TrimSpace(target.SpawnedFrom.ToolCallID) == "" {
		return ErrManualForkDetach
	}
	originID := target.SpawnOriginID()
	callerID := strings.TrimSpace(caller.ID)
	if strings.TrimSpace(target.ID) != callerID && originID != callerID {
		return ErrNotDirectOrigin
	}
	if !HasIsolatedCheckout(checkout) {
		return ErrSharedCheckoutDetach
	}
	return nil
}

// HasIsolatedCheckout 报告派生会话是否运行在与来源会话隔离的受管独立工作树目录中。
func HasIsolatedCheckout(info CheckoutInfo) bool {
	targetRoot := strings.TrimSpace(info.TargetWorktreeRoot)
	if targetRoot == "" {
		return false
	}
	originRoot := strings.TrimSpace(info.OriginWorktreeRoot)
	if originRoot != "" && SameCleanPath(targetRoot, originRoot) {
		return false
	}
	originWTCWD := strings.TrimSpace(info.OriginWorktreeCWD)
	targetWTCWD := strings.TrimSpace(info.TargetWorktreeCWD)
	if originWTCWD != "" && targetWTCWD != "" && SameCleanPath(targetWTCWD, originWTCWD) {
		return false
	}
	originCWD := strings.TrimSpace(info.OriginCWD)
	if originCWD == "" {
		return true
	}
	if SameCleanPath(targetRoot, originCWD) {
		return false
	}
	if targetWTCWD != "" && SameCleanPath(targetWTCWD, originCWD) {
		return false
	}
	if targetCWD := strings.TrimSpace(info.TargetCWD); targetCWD != "" && SameCleanPath(targetCWD, originCWD) {
		return false
	}
	return true
}

// ShouldBlockReportBackReply 判断启用 ReportBack 的派生会话向直属来源回信是否会触发双份汇报循环。
// 命中以下任一条件即阻断重复回寄：本轮由直属来源（或未指明来源）的同伴来信唤醒，或本轮中途已实际读入过直属来源来信。
func ShouldBlockReportBackReply(self SessionSnapshot, targetID string, turn TurnContext) bool {
	if self.SpawnedFrom == nil || !self.SpawnedFrom.ReportBack || strings.TrimSpace(self.SpawnedFrom.CallIn) != "" {
		return false
	}
	origin := self.SpawnOriginID()
	if origin == "" || origin != strings.TrimSpace(targetID) {
		return false
	}
	if strings.EqualFold(strings.TrimSpace(turn.CauseBy), CausePeer) {
		src := strings.TrimSpace(turn.CauseSourceID)
		if src == "" || src == origin {
			return true
		}
	}
	for _, sender := range turn.ReadFromSenders {
		if strings.TrimSpace(sender) == origin {
			return true
		}
	}
	return false
}

// SplitQueryTerms 将搜索查询按空白拆分为全小写词项列表。
func SplitQueryTerms(query string) []string {
	q := strings.TrimSpace(query)
	if q == "" {
		return nil
	}
	return strings.Fields(strings.ToLower(q))
}

// MatchesFilter 报告会话地址、标题、派生短名与 ID 的组合文本是否命中全部查询词项。
func MatchesFilter(s SessionSnapshot, terms []string) bool {
	if len(terms) == 0 {
		return true
	}
	haystack := strings.ToLower(s.Address() + " " + s.Title + " " + s.SpawnName() + " " + s.ID)
	for _, term := range terms {
		if !strings.Contains(haystack, term) {
			return false
		}
	}
	return true
}

// TextMatchesAllTerms 报告正文是否以大小写不敏感方式包含全部查询词项。
func TextMatchesAllTerms(text string, terms []string) bool {
	if len(terms) == 0 {
		return true
	}
	lower := strings.ToLower(text)
	for _, term := range terms {
		if !strings.Contains(lower, term) {
			return false
		}
	}
	return true
}

// ExtractBracketRef 从形如 "worker [sess-1]" 的展示地址末尾提取方括号内的会话 ID。
func ExtractBracketRef(raw string) string {
	if !strings.HasSuffix(raw, "]") {
		return ""
	}
	idx := strings.LastIndexByte(raw, '[')
	if idx < 0 || idx+1 >= len(raw)-1 {
		return ""
	}
	return strings.TrimSpace(raw[idx+1 : len(raw)-1])
}
