// cancel_grace_test.go 验证超时后的宽限：插件回了话就不上报，一直没回才上报一次，用户自己取消不上报。
package transport

import (
	"context"
	"encoding/json"
	"sync/atomic"
	"testing"
	"time"

	"github.com/wJiaaa/plume/pkg/pluginapi"
)

// servePlugin 扮演插件：answersCancel 为真时，收到取消就给那次请求回一个终态错误。
func servePlugin(h *mockPipeHarness, answersCancel bool) (canceled <-chan string) {
	seen := make(chan string, 8)
	go func() {
		for {
			env, err := pluginapi.ReadFrame(h.inR)
			if err != nil {
				return
			}
			if env.Op != pluginapi.OpCancel {
				continue
			}
			var body pluginapi.CancelBody
			if json.Unmarshal(env.Body, &body) != nil {
				return
			}
			if answersCancel {
				_ = h.writePluginFrame(pluginapi.Envelope{
					V: pluginapi.ProtocolVersion, Kind: pluginapi.KindResponse, ID: body.RequestID,
					OK: pluginapi.BoolPtr(false), Error: pluginapi.NewError(pluginapi.CodeCancelled, "stopped"),
				})
			}
			seen <- body.RequestID
		}
	}()
	return seen
}

func TestDeadlineReportsOnlyUnresponsivePlugins(t *testing.T) {
	const grace = 60 * time.Millisecond
	calls := map[string]func(context.Context, *HostTransport, func()) error{
		"工具": func(ctx context.Context, tr *HostTransport, report func()) error {
			_, err := tr.CallTool(ctx, pluginapi.ToolCall{Tool: "slow", Input: json.RawMessage(`{}`)}, nil, report)
			return err
		},
		"界面动作": func(ctx context.Context, tr *HostTransport, report func()) error {
			return tr.SendUIAction(ctx, pluginapi.UIActionRequest{SurfaceID: "s", ActionID: "a", Payload: json.RawMessage(`{}`)}, report)
		},
	}
	for name, call := range calls {
		for _, tc := range []struct {
			what       string
			answers    bool
			userCancel bool
			want       int32
		}{
			{"插件回应了取消", true, false, 0},
			{"插件没回应", false, false, 1},
			{"用户自己取消", false, true, 0},
		} {
			h := newMockPipeHarness(t, Callbacks{PluginID: "p.grace", Generation: "inst:1", CancelGrace: grace})
			canceled := servePlugin(h, tc.answers)
			var reports atomic.Int32
			ctx, cancel := context.WithTimeout(context.Background(), 30*time.Millisecond)
			if tc.userCancel {
				cancel()
				ctx, cancel = context.WithCancel(context.Background())
				time.AfterFunc(30*time.Millisecond, cancel)
			}
			err := call(ctx, h.tr, func() { reports.Add(1) })
			cancel()
			want := pluginapi.CodeDeadlineExceeded
			if tc.userCancel {
				want = pluginapi.CodeCancelled
			}
			assertCode(t, err, want)
			select {
			case <-canceled:
			case <-time.After(5 * time.Second):
				t.Fatalf("%s／%s：插件没收到取消通知", name, tc.what)
			}
			// 不该上报的要等宽限期确实过完才能下结论；该上报的等到为止，机器忙时不误判。
			limit := 5 * grace
			if tc.want > 0 {
				limit = 10 * time.Second
			}
			deadline := time.After(limit)
			tick := time.NewTicker(5 * time.Millisecond)
			for waiting := true; waiting && (tc.want == 0 || reports.Load() < tc.want); {
				select {
				case <-tick.C:
				case <-deadline:
					waiting = false
				}
			}
			tick.Stop()
			if got := reports.Load(); got != tc.want {
				t.Errorf("%s／%s：应上报 %d 次，实际 %d 次", name, tc.what, tc.want, got)
			}
			h.close()
		}
	}
}
