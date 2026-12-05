// batch.go 实现批量多机执行前的二次身份核验快照冻结与发前核验（身份/指纹变更即中止，结果绝不进 AI 对话）。
package sshops

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"sync"
	"time"
)

// PrepareBatchSnapshot 在弹出批量二次确认弹窗前冻结每台目标主机的账号、地址、指纹与完整命令快照。
func PrepareBatchSnapshot(store *Store, pool *Pool, hostIDs []string, command string) (BatchSnapshot, error) {
	cmd := strings.TrimSpace(command)
	if cmd == "" {
		return BatchSnapshot{}, errors.New("ssh: batch command required")
	}
	if store == nil {
		return BatchSnapshot{}, ErrHostNotFound
	}
	seen := map[string]bool{}
	snap := BatchSnapshot{
		ID:        "batch-" + randomShortHex(),
		Command:   cmd,
		CreatedAt: time.Now().UnixMilli(),
	}
	for _, rawID := range hostIDs {
		id := strings.TrimSpace(rawID)
		if id == "" || seen[id] {
			continue
		}
		seen[id] = true
		pub, ok := store.GetPublic(id)
		if !ok {
			return BatchSnapshot{}, fmt.Errorf("%w: %s", ErrHostNotFound, id)
		}
		addr := fmt.Sprintf("%s:%d", pub.Address, pub.Port)
		fp := pub.Fingerprint
		if pool != nil {
			if ls, found := pool.FindByHostID(id); found {
				s := ls.Snapshot()
				addr = s.Addr
				if s.Fingerprint != "" {
					fp = s.Fingerprint
				}
			}
		}
		snap.Targets = append(snap.Targets, BatchTargetSnapshot{
			HostID:      pub.ID,
			Name:        pub.Name,
			User:        pub.User,
			Addr:        addr,
			Fingerprint: fp,
			Command:     cmd,
		})
	}
	if len(snap.Targets) == 0 {
		return BatchSnapshot{}, errors.New("ssh: no target hosts selected")
	}
	return snap, nil
}

// VerifyBatchTarget 在真正向远端发送命令前逐项比对主机库与活跃会话中的账号、地址与指纹是否与确认快照一致。
func VerifyBatchTarget(store *Store, pool *Pool, target BatchTargetSnapshot) (*LiveSession, error) {
	if store == nil {
		return nil, ErrIdentityChanged
	}
	pub, ok := store.GetPublic(target.HostID)
	if !ok {
		return nil, fmt.Errorf("%w: host %s removed", ErrIdentityChanged, target.HostID)
	}
	curAddr := fmt.Sprintf("%s:%d", pub.Address, pub.Port)
	if pub.User != target.User || curAddr != target.Addr {
		return nil, fmt.Errorf("%w: %s@%s changed to %s@%s", ErrIdentityChanged, target.User, target.Addr, pub.User, curAddr)
	}
	if target.Fingerprint != "" && pub.Fingerprint != target.Fingerprint {
		return nil, fmt.Errorf("%w: fingerprint changed from %s to %s", ErrIdentityChanged, target.Fingerprint, pub.Fingerprint)
	}
	if pool == nil {
		return nil, ErrSessionNotFound
	}
	ls, found := pool.FindByHostID(target.HostID)
	if !found {
		return nil, ErrSessionNotFound
	}
	liveSnap := ls.Snapshot()
	if liveSnap.User != target.User || liveSnap.Addr != target.Addr {
		return nil, fmt.Errorf("%w: live session %s@%s differs from snapshot %s@%s",
			ErrIdentityChanged, liveSnap.User, liveSnap.Addr, target.User, target.Addr)
	}
	if target.Fingerprint != "" && liveSnap.Fingerprint != target.Fingerprint {
		return nil, fmt.Errorf("%w: live fingerprint %s differs from snapshot %s",
			ErrIdentityChanged, liveSnap.Fingerprint, target.Fingerprint)
	}
	return ls, nil
}

// ExecuteBatch 依据已二次确认的 BatchSnapshot 并行执行多机命令。
// 任意目标若在确认后发生账号/地址/指纹变更即中止执行（Status="aborted"）；若尚无活跃连接，仅在指纹严格匹配下临时建连执行后关闭。
// 全部结果作为纯值返回给批量弹窗展示，绝不写入任何 AI 对话消息历史。
func ExecuteBatch(ctx context.Context, store *Store, pool *Pool, snap BatchSnapshot, perHostTimeout time.Duration) []BatchResult {
	if perHostTimeout <= 0 {
		perHostTimeout = DefaultExecTimeout
	}
	results := make([]BatchResult, len(snap.Targets))
	var wg sync.WaitGroup
	for i, target := range snap.Targets {
		wg.Add(1)
		go func(idx int, tgt BatchTargetSnapshot) {
			defer wg.Done()
			results[idx] = runSingleBatchTarget(ctx, store, pool, tgt, perHostTimeout)
		}(i, target)
	}
	wg.Wait()
	return results
}

func runSingleBatchTarget(ctx context.Context, store *Store, pool *Pool, tgt BatchTargetSnapshot, timeout time.Duration) BatchResult {
	res := BatchResult{
		HostID: tgt.HostID,
		Name:   tgt.Name,
		Addr:   tgt.Addr,
	}
	if tgt.Fingerprint == "" {
		res.Status = "aborted"
		res.Err = ErrHostKeyUnknown.Error()
		return res
	}
	ls, err := VerifyBatchTarget(store, pool, tgt)
	ephemeral := false
	if errors.Is(err, ErrSessionNotFound) && pool != nil {
		// 复核主机库未变更后再建临时非 PTY 连接，且拒绝任何未知或变更指纹。
		if verifyStoreOnly(store, tgt) != nil {
			res.Status = "aborted"
			res.Err = ErrIdentityChanged.Error()
			return res
		}
		tmp, cerr := pool.Connect(ctx, tgt.HostID, ConnectOptions{SkipPTY: true})
		if cerr != nil {
			res.Status = "error"
			res.Err = cerr.Error()
			return res
		}
		if tmp.Snapshot().Fingerprint != tgt.Fingerprint {
			_ = pool.Disconnect(tmp.ID)
			res.Status = "aborted"
			res.Err = ErrIdentityChanged.Error()
			return res
		}
		ls = tmp
		ephemeral = true
	} else if err != nil {
		res.Status = "aborted"
		res.Err = err.Error()
		return res
	}
	if ephemeral {
		defer func() { _ = pool.Disconnect(ls.ID) }()
	}

	execCtx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	out := ls.Exec(execCtx, tgt.Command, DefaultExecOutputLimit)
	res.Output = out.Output
	res.ExitCode = out.ExitCode
	res.DurationMS = out.DurationMS
	switch {
	case out.Unknown:
		res.Status = "unknown"
		if out.Err != nil {
			res.Err = out.Err.Error()
		} else {
			res.Err = out.UnknownWhy
		}
	case out.Err != nil:
		res.Status = "error"
		res.Err = out.Err.Error()
	case out.ExitCode != 0:
		res.Status = "error"
		res.Err = fmt.Sprintf("exit code %d", out.ExitCode)
	default:
		res.Status = "ok"
	}
	return res
}

func verifyStoreOnly(store *Store, tgt BatchTargetSnapshot) error {
	if store == nil {
		return ErrIdentityChanged
	}
	pub, ok := store.GetPublic(tgt.HostID)
	if !ok {
		return ErrIdentityChanged
	}
	curAddr := fmt.Sprintf("%s:%d", pub.Address, pub.Port)
	if pub.User != tgt.User || curAddr != tgt.Addr || pub.Fingerprint != tgt.Fingerprint {
		return ErrIdentityChanged
	}
	return nil
}
