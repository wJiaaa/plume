// process_env.go 决定哪些环境变量不交给插件进程，以及宿主代插件启动的程序：第三方和本地插件默认拿不到名字像密钥的，
// 清单 env 声明过、用户也同意了的才给。launcher 不能依赖 workspace，所以在这里判断，由它在净化环境时调用。
package pluginruntime

import (
	"log"
	"runtime"
	"slices"
	"strings"
	"sync"

	"plume/internal/core/commands/market"
	"plume/internal/core/workspace/approval"
	pluginhost "plume/internal/plugin/host"
)

// pluginEnvPolicy 按插件来源和清单声明决定扣下哪些密钥类变量；同一个插件只在日志里提示一次，避免按需启动时反复刷。
type pluginEnvPolicy struct {
	dataDir string
	noticed sync.Map
}

// withholder 返回针对单个插件的判断函数，作为 launcher.WithholdEnv 注入。
func (p *pluginEnvPolicy) withholder(policy pluginhost.LaunchPolicy) func(name string) bool {
	return p.withholderFor(policy, runtime.GOOS == "windows")
}

func (p *pluginEnvPolicy) withholderFor(policy pluginhost.LaunchPolicy, foldCase bool) func(name string) bool {
	granted := p.grantedNames(policy)
	// 因为官方的编程引擎、SSH 等插件现在要靠登录环境里的密钥工作、清单又还没声明，所以先照旧全给；
	// 哪个官方插件声明了 env，就从那一版起按声明给。
	undeclaredOfficial := policy.Origin == pluginhost.OriginMarket && len(policy.DeclaredEnv) == 0
	return func(name string) bool {
		if !approval.IsSecretEnvName(name) || slices.ContainsFunc(granted, func(want string) bool {
			return want == name || (foldCase && strings.EqualFold(want, name))
		}) {
			return false
		}
		if undeclaredOfficial {
			p.noticeOnce(policy.PluginID, "plume: 官方插件 %s 会收到名字像密钥的环境变量，它的清单还没有用 env 声明需要哪些")
			return false
		}
		p.noticeOnce(policy.PluginID, "plume: 没有把名字像密钥的环境变量传给插件 %s，它需要时要在清单 env 里声明")
		return true
	}
}

// pluginEnvSubject 从目录里查出插件的来源和 env 声明，供代它启动程序时按同一条规则判断。
// 目录里查不到时来源为空，等同没有声明过的第三方插件，密钥类变量一律不给。
func (rt *Runtime) pluginEnvSubject(pluginID string) pluginhost.LaunchPolicy {
	subject := pluginhost.LaunchPolicy{PluginID: pluginID}
	if rt.host == nil {
		return subject
	}
	for _, entry := range rt.host.List().Plugins {
		if entry.ID == pluginID {
			subject.Origin, subject.DeclaredEnv = entry.Origin, entry.Env
			break
		}
	}
	return subject
}

// grantedNames 返回可以交给插件的密钥类变量名。第三方插件的声明还要在安装记录里有用户的同意：
// 旧版 Plume 会不经确认就把带 env 声明的包放进目录，那种情况不能当成同意过。
func (p *pluginEnvPolicy) grantedNames(policy pluginhost.LaunchPolicy) []string {
	if policy.Origin != pluginhost.OriginCommunity || len(policy.DeclaredEnv) == 0 {
		return policy.DeclaredEnv
	}
	approved := market.NewStore(p.dataDir).ListInstalled()[policy.PluginID].Permissions
	if approved == nil {
		return nil
	}
	return slices.DeleteFunc(slices.Clone(policy.DeclaredEnv), func(name string) bool {
		return !slices.Contains(approved.Env, name)
	})
}

// noticeOnce 只写插件编号，不写变量名和值，因为日志可能被用户导出给别人看。
func (p *pluginEnvPolicy) noticeOnce(pluginID, format string) {
	if _, seen := p.noticed.LoadOrStore(pluginID, struct{}{}); !seen {
		log.Printf(format, pluginID)
	}
}
