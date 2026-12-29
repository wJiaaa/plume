// commands.go 实现内置浏览器原生斜杠命令（/open、/new-tab、/browser-devtools、/browser-settings）
// 的双语本地化定义与执行入口，直接读取 2bA 单轨 BrowserSettings 并经 *deskweb.BrowserManager 打开页面。
package tools

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"strings"

	deskweb "plume/internal/app/desktop/bridge/web"
	webpage "plume/internal/app/desktop/bridge/web/page"
	"plume/internal/app/state/extensions/browserdata"
	"plume/internal/infra/locales"
)

const (
	// CmdOpen 为在内置浏览器中打开网址或搜索的斜杠命令名。
	CmdOpen = "open"
	// CmdNewTab 为在内置浏览器中新建标签页的斜杠命令名。
	CmdNewTab = "new-tab"
	// CmdBrowserDevTools 为切换内置浏览器开发者工具的斜杠命令名。
	CmdBrowserDevTools = "browser-devtools"
	// CmdBrowserSettings 为打开内置浏览器设置的斜杠命令名。
	CmdBrowserSettings = "browser-settings"
)

// SlashCommand 描述一条可注册到命令面板的原生浏览器斜杠命令。
type SlashCommand struct {
	Name        string
	Usage       string
	Description string
}

// CommandRequest 描述一次斜杠命令执行输入。
type CommandRequest struct {
	Name      string
	Args      string
	SessionID string
	CWD       string
}

// CommandResult 描述斜杠命令的执行回执。
type CommandResult struct {
	Handled bool
	Output  string
	Data    json.RawMessage
}

// BrowserSlashCommands 返回按当前活动界面语言本地化的内置浏览器原生斜杠命令清单。
func (t *Toolkit) BrowserSlashCommands() []SlashCommand {
	m := commandMessages()
	urlHint := m.BrowserCmdURLOrQueryHint()
	return []SlashCommand{
		{Name: CmdOpen, Usage: urlHint, Description: m.BrowserCmdOpenDesc()},
		{Name: CmdNewTab, Usage: urlHint, Description: m.BrowserCmdNewTabDesc()},
		{Name: CmdBrowserDevTools, Description: m.BrowserCmdDevToolsDesc()},
		{Name: CmdBrowserSettings, Description: m.BrowserCmdSettingsDesc()},
	}
}

// ExecuteBrowserCommand 执行内置浏览器原生斜杠命令，并按当前活动界面语言返回本地化回执与错误。
func (t *Toolkit) ExecuteBrowserCommand(ctx context.Context, req CommandRequest) (CommandResult, error) {
	m := commandMessages()
	if !t.BrowserEnabled() {
		return CommandResult{Handled: true, Output: m.BrowserCmdModuleDisabled()}, nil
	}
	name := strings.ToLower(strings.TrimSpace(req.Name))
	poolSID := t.resolvePoolSID(req.SessionID)
	switch name {
	case CmdOpen:
		return t.execOpenCommand(ctx, m, poolSID, req.CWD, req.Args, false)
	case CmdNewTab:
		return t.execOpenCommand(ctx, m, poolSID, req.CWD, req.Args, true)
	case CmdBrowserDevTools:
		if t.opts.OnToggleDevTools != nil {
			t.opts.OnToggleDevTools(poolSID)
		}
		return CommandResult{Handled: true, Output: m.BrowserCmdDevToolsToggled()}, nil
	case CmdBrowserSettings:
		if t.opts.OnOpenBrowserSettings != nil {
			t.opts.OnOpenBrowserSettings()
		}
		return CommandResult{Handled: true, Output: m.BrowserCmdSettingsOpened()}, nil
	default:
		return CommandResult{Handled: false}, nil
	}
}

func (t *Toolkit) execOpenCommand(
	ctx context.Context,
	m locales.Messages,
	poolSID, cwd, rawArgs string,
	newTab bool,
) (CommandResult, error) {
	trimmed := strings.TrimSpace(rawArgs)
	if trimmed == "" {
		if newTab && t.opts.OnStartNewBlankTab != nil {
			t.opts.OnStartNewBlankTab(poolSID)
		} else if t.opts.OnRevealBrowserPanel != nil {
			t.opts.OnRevealBrowserPanel(poolSID)
		}
		msg := m.BrowserCmdPanelOpened()
		if newTab {
			msg = m.BrowserCmdNewTabOpened()
		}
		return CommandResult{Handled: true, Output: msg}, nil
	}
	svc := t.Service()
	if svc == nil || svc.BrowserManager() == nil {
		return CommandResult{}, wrapCommandOpenError(m, webpage.ErrDriverUnavailable)
	}
	resolvedURL, err := browserdata.ResolveOmniboxInput(svc.BrowserSettings().Get(), trimmed, func(u string) error {
		_, _, sErr := webpage.ValidateOpenURLScheme(u)
		return sErr
	})
	if err != nil {
		return CommandResult{Handled: true, Output: formatCommandTargetError(m, err)}, nil
	}
	effCWD := cmp.Or(strings.TrimSpace(cwd), t.resolveCWD(nil, poolSID))
	target, err := webpage.ResolveTarget(resolvedURL, webpage.PolicyOptions{CWD: effCWD, DataDir: t.opts.DataDir})
	if err != nil {
		return CommandResult{Handled: true, Output: formatCommandTargetError(m, err)}, nil
	}
	mgr := svc.BrowserManager()
	if target.Kind == webpage.TargetLocalHTML {
		mgr.ApproveFile(poolSID, target.LocalPath)
	} else if _, canonicalOrigin, host, ok := deskweb.NormalizeOrigin(target.URL); ok && !browserdata.IsCloudMetadataHost(host) {
		mgr.ApproveOrigin(poolSID, canonicalOrigin)
	}
	lease := t.browserLease()
	svc.RegisterLease(lease)
	info, _, err := mgr.OpenTabWithLease(ctx, lease, poolSID, t.resolveSurfaceID(poolSID), target, newTab, false)
	if err != nil {
		return CommandResult{}, wrapCommandOpenError(m, err)
	}
	if t.opts.OnRevealBrowserPanel != nil {
		t.opts.OnRevealBrowserPanel(poolSID)
	}
	if t.opts.OnBrowserMutated != nil {
		t.opts.OnBrowserMutated(poolSID, info.ID)
	}
	data, _ := json.Marshal(map[string]any{"tabId": info.ID, "url": info.URL})
	return CommandResult{
		Handled: true,
		Output:  m.BrowserCmdOpenedPage(cmp.Or(strings.TrimSpace(info.Title), info.URL)),
		Data:    data,
	}, nil
}

func commandMessages() locales.Messages {
	// 因为 ExecuteBrowserCommand 运行在后台协程且 shell 侧不透传语言参数，
	// 统一读取原子安全的应用当前活动语言（默认源语言 zh-Hans）。
	return locales.In(locales.ActiveLocale())
}

func formatCommandTargetError(m locales.Messages, err error) string {
	var schemeErr *webpage.SchemeBlockedError
	switch {
	case errors.As(err, &schemeErr):
		return m.BrowserSchemeBlocked()
	case errors.Is(err, webpage.ErrPathTraversal):
		return m.BrowserCmdPathTraversal()
	case errors.Is(err, webpage.ErrSensitivePath):
		return m.BrowserCmdSensitivePath()
	case errors.Is(err, webpage.ErrInvalidLocalHTML):
		return m.BrowserCmdInvalidLocalHTML()
	default:
		return m.BrowserCmdInvalidAddress()
	}
}

func wrapCommandOpenError(m locales.Messages, err error) error {
	switch {
	case errors.Is(err, webpage.ErrDriverUnavailable):
		return locales.Wrap(m.BrowserCmdDriverUnavailable(), err)
	case errors.Is(err, deskweb.ErrTabLimitReached):
		return locales.Wrap(m.BrowserCmdTabLimitReached(deskweb.MaxTabsPerSession), err)
	default:
		return locales.Wrap(m.BrowserCmdOpenFailed(err.Error()), err)
	}
}
