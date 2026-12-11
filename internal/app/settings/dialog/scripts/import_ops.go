// import_ops.go 封装项目脚本设置页的持久化读写、排序移动、互斥保存、重置覆写与 .plume/scripts.json 只读导入去重逻辑。
package scripts

import (
	"plume/internal/infra/locales"
	"strings"
	"time"

	statediag "plume/internal/app/state/diagnostics"
	corescripts "plume/internal/core/workspace/project/scripts"
)

func selectedProject(st *statediag.ScriptsSettingsState, projects []statediag.ProjectChoice) *statediag.ProjectChoice {
	if st == nil || st.Scope != statediag.ScopeProject || st.SelectedProjectID == "" {
		return nil
	}
	for i := range projects {
		if projects[i].ID == st.SelectedProjectID {
			p := projects[i]
			return &p
		}
	}
	return nil
}

func currentScriptsForScope(host Host, proj *statediag.ProjectChoice) (list []corescripts.ProjectScript, overridden bool) {
	if host.Store == nil {
		return nil, false
	}
	if proj == nil {
		return host.Store.Global(), false
	}
	return host.Store.EffectiveForProject(proj.ID)
}

func persistScopeScripts(host Host, proj *statediag.ProjectChoice, list []corescripts.ProjectScript, preferWorktreeID string) error {
	if host.Store == nil {
		return nil
	}
	var err error
	if proj == nil {
		err = host.Store.SetGlobal(list, preferWorktreeID)
	} else {
		err = host.Store.SetForProject(proj.ID, list, preferWorktreeID)
	}
	if err == nil && host.OnChanged != nil {
		host.OnChanged()
	}
	return err
}

// SaveEditorScript 将编辑弹窗表单保存至当前作用域（支持新建与修改，维护工作树初始化互斥不变量）。
func SaveEditorScript(st *statediag.ScriptsSettingsState, host Host) error {
	if st == nil {
		return nil
	}
	proj := selectedProject(st, host.Projects)
	built, errMsg := st.Editor.BuildScript(locales.ScriptsNameRequired(), locales.ScriptsCommandRequired())
	if errMsg != "" {
		st.Editor.Error = errMsg
		Notify(st)
		return nil
	}

	cur, _ := currentScriptsForScope(host, proj)
	preferWT := ""
	if built.RunOnWorktreeCreate {
		preferWT = built.ID
	}

	updated := make([]corescripts.ProjectScript, 0, len(cur)+1)
	replaced := false
	for _, item := range cur {
		if built.ID != "" && item.ID == built.ID {
			updated = append(updated, built)
			replaced = true
			continue
		}
		updated = append(updated, item)
	}
	if !replaced {
		seen := make(map[string]bool, len(cur))
		for _, item := range cur {
			seen[item.ID] = true
		}
		built.ID = corescripts.SlugifyScriptID(built.Name, seen)
		if built.RunOnWorktreeCreate {
			preferWT = built.ID
		}
		updated = append(updated, built)
	}

	if err := persistScopeScripts(host, proj, updated, preferWT); err != nil {
		st.Editor.Error = err.Error()
		Notify(st)
		return err
	}
	st.Editor.Close()
	st.ActionError = ""
	Notify(st)
	return nil
}

// DeleteScopeScript 从当前作用域移除指定 ID 的项目脚本。
func DeleteScopeScript(st *statediag.ScriptsSettingsState, host Host, scriptID string) error {
	proj := selectedProject(st, host.Projects)
	cur, _ := currentScriptsForScope(host, proj)
	next := make([]corescripts.ProjectScript, 0, len(cur))
	for _, item := range cur {
		if item.ID != scriptID {
			next = append(next, item)
		}
	}
	if err := persistScopeScripts(host, proj, next, ""); err != nil {
		if st != nil {
			st.ActionError = err.Error()
			Notify(st)
		}
		return err
	}
	if st != nil {
		st.ActionError = ""
		Notify(st)
	}
	return nil
}

// MoveScopeScript 将指定索引的脚本上移（delta=-1）或下移（delta=+1）一位并持久化。
func MoveScopeScript(st *statediag.ScriptsSettingsState, host Host, index, delta int) error {
	proj := selectedProject(st, host.Projects)
	cur, _ := currentScriptsForScope(host, proj)
	target := index + delta
	if index < 0 || index >= len(cur) || target < 0 || target >= len(cur) {
		return nil
	}
	next := append([]corescripts.ProjectScript(nil), cur...)
	next[index], next[target] = next[target], next[index]
	if err := persistScopeScripts(host, proj, next, ""); err != nil {
		if st != nil {
			st.ActionError = err.Error()
			Notify(st)
		}
		return err
	}
	if st != nil {
		st.ActionError = ""
		Notify(st)
	}
	return nil
}

// ResetProjectScope 移除当前项目的独立覆写，恢复继承全局默认脚本。
func ResetProjectScope(st *statediag.ScriptsSettingsState, host Host) error {
	proj := selectedProject(st, host.Projects)
	if proj == nil || host.Store == nil {
		return nil
	}
	if err := host.Store.ResetProject(proj.ID); err != nil {
		if st != nil {
			st.ActionError = err.Error()
			Notify(st)
		}
		return err
	}
	if host.OnChanged != nil {
		host.OnChanged()
	}
	if st != nil {
		st.ActionError = ""
		st.ConfirmReset = false
		Notify(st)
	}
	return nil
}

// ImportFromRepoScripts 调用 corescripts.LoadRepoScripts 只读解析 <projectRoot>/.plume/scripts.json：
// - 解析失败：在 st.Import.Error 写入错误信息（顶部红框展示）；
// - 解析成功：按命令原文与忽略大小写名称双向去重后导入并反馈导入数，绝不自动运行脚本！
func ImportFromRepoScripts(st *statediag.ScriptsSettingsState, host Host, now time.Time) (imported int, skipped int, err error) {
	if st == nil {
		return 0, 0, nil
	}
	proj := selectedProject(st, host.Projects)
	if proj == nil {
		return 0, 0, nil
	}
	res := corescripts.LoadRepoScripts(proj.RootPath)
	st.Import.ScannedProjectID = proj.ID
	st.Import.Path = res.Path
	st.Import.Status = res.Status
	st.Import.Candidates = nil
	st.Import.Error = ""
	st.Import.LastImportedCount = 0
	st.Import.LastSkippedCount = 0
	st.Import.LastNotice = ""

	switch res.Status {
	case corescripts.RepoScriptsInvalid:
		st.Import.Error = strings.TrimSpace(res.Error)
		if st.Import.Error == "" {
			st.Import.Error = locales.ScriptsRepoInvalidTitle()
		}
		Notify(st)
		return 0, 0, nil
	case corescripts.RepoScriptsMissing:
		st.Import.LastNotice = locales.ScriptsRepoMissingNotice()
		st.Import.LastNoticeAt = now
		Notify(st)
		return 0, 0, nil
	}

	existing, _ := currentScriptsForScope(host, proj)
	importable := corescripts.FilterImportableScripts(existing, res.Scripts)
	st.Import.Candidates = append([]corescripts.ProjectScript(nil), res.Scripts...)
	skipped = len(res.Scripts) - len(importable)
	if len(importable) == 0 {
		st.Import.LastSkippedCount = skipped
		st.Import.LastNotice = locales.ScriptsImportAllDuplicate()
		st.Import.LastNoticeAt = now
		Notify(st)
		return 0, skipped, nil
	}

	// 同批次候选之间也按命令原文与忽略大小写名称去重，且绝不自动执行脚本。
	merged := append([]corescripts.ProjectScript(nil), existing...)
	actuallyImported := 0
	for _, cand := range importable {
		if len(corescripts.FilterImportableScripts(merged, []corescripts.ProjectScript{cand})) == 0 {
			skipped++
			continue
		}
		// 避免新导入脚本抢占已有工作树初始化角色。
		merged = append(merged, cand)
		actuallyImported++
	}
	if err := persistScopeScripts(host, proj, merged, ""); err != nil {
		st.Import.Error = err.Error()
		Notify(st)
		return 0, skipped, err
	}

	st.Import.LastImportedCount = actuallyImported
	st.Import.LastSkippedCount = skipped
	st.Import.LastNotice = scriptsImportedSummary(actuallyImported, skipped)
	st.Import.LastNoticeAt = now
	Notify(st)
	return actuallyImported, skipped, nil
}

// ImportSingleRepoCandidate 单条导入仓库候选脚本（同样按命令原文与忽略大小写名称去重，绝不自动运行）。
func ImportSingleRepoCandidate(st *statediag.ScriptsSettingsState, host Host, cand corescripts.ProjectScript, now time.Time) (bool, error) {
	if st == nil {
		return false, nil
	}
	proj := selectedProject(st, host.Projects)
	if proj == nil {
		return false, nil
	}
	existing, _ := currentScriptsForScope(host, proj)
	filtered := corescripts.FilterImportableScripts(existing, []corescripts.ProjectScript{cand})
	if len(filtered) == 0 {
		st.Import.LastNotice = locales.ScriptsImportAllDuplicate()
		st.Import.LastNoticeAt = now
		Notify(st)
		return false, nil
	}
	merged := append(append([]corescripts.ProjectScript(nil), existing...), filtered[0])
	if err := persistScopeScripts(host, proj, merged, ""); err != nil {
		st.ActionError = err.Error()
		Notify(st)
		return false, err
	}
	st.Import.LastImportedCount = 1
	st.Import.LastSkippedCount = 0
	st.Import.LastNotice = scriptsImportedSummary(1, 0)
	st.Import.LastNoticeAt = now
	Notify(st)
	return true, nil
}
