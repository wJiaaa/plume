//go:build !windows

package sandbox

import (
	"bytes"
	"context"
	"testing"
	"time"
)

func TestCommandKillsProcessGroupOnTimeout(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 300*time.Millisecond)
	defer cancel()

	// 派生后台孙子进程持有 stdout 管道；若未设 Setpgid 与进程组强杀，cmd.Run 会卡满 30 秒。
	cmd, err := Command(ctx, Policy{Mode: ModeFullAccess}, "sleep 30 & echo started; wait", t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	var out bytes.Buffer
	cmd.Stdout = &out
	cmd.Stderr = &out

	start := time.Now()
	_ = cmd.Run()
	if elapsed := time.Since(start); elapsed > 4*time.Second {
		t.Fatalf("超时后进程组未被及时回收，耗时 %v（疑似孙子进程占用管道挂死）", elapsed)
	}
}
