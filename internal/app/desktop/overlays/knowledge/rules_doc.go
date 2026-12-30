// rules_doc.go 管理单份项目规范在弹窗内的草稿、磁盘基线与读写结果，核心类型为 rulesDoc。
package knowledge

import (
	"errors"
	"io/fs"
	"path/filepath"
	"strings"

	"github.com/egoist/mygo/ui"

	"plume/internal/core/agent/prompt"
	"plume/internal/infra/locales"
)

// scopeGlobal 是对所有项目和对话生效的个人规范，存在偏好设置里，只在对话没有绑定项目时由弹窗直接编辑。
const scopeGlobal prompt.InstructionScope = "global"

type rulesProblem uint8

const (
	rulesOK rulesProblem = iota
	rulesLoadFailed
	rulesSaveFailed
	rulesNoPermission
	rulesSymlink
	rulesConflict
)

func (p rulesProblem) text() string {
	switch p {
	case rulesLoadFailed:
		return locales.KnowErrLoad()
	case rulesSaveFailed:
		return locales.KnowErrSave()
	case rulesNoPermission:
		return locales.KnowErrPermission()
	case rulesSymlink:
		return locales.KnowRulesErrSymlink()
	case rulesConflict:
		return locales.KnowRulesConflict()
	default:
		return ""
	}
}

func classifyRulesSaveError(err error) rulesProblem {
	switch {
	case err == nil:
		return rulesOK
	case errors.Is(err, prompt.ErrInstructionConflict):
		return rulesConflict
	case errors.Is(err, prompt.ErrInstructionSymlink):
		return rulesSymlink
	case errors.Is(err, fs.ErrPermission):
		return rulesNoPermission
	default:
		return rulesSaveFailed
	}
}

// rulesDoc 保存一页规范的草稿与上次读写时的磁盘内容；两页各有一份，来回切换不丢草稿。
type rulesDoc struct {
	scope       prompt.InstructionScope
	draft       *ui.Signal[string]
	base        *ui.Signal[string]
	path        *ui.Signal[string]
	exists      *ui.Signal[bool]
	loaded      *ui.Signal[bool]
	saving      *ui.Signal[bool]
	saved       *ui.Signal[bool]
	problem     *ui.Signal[rulesProblem]
	fingerprint string
	crlf        bool // 原文件用 CRLF 换行；编辑框内统一用 LF，保存时换回去，避免整份文件都变成改动
	cancelSaved func()
}

func newRulesDoc(scope prompt.InstructionScope) *rulesDoc {
	return &rulesDoc{
		scope: scope,
		draft: ui.NewSignal(""), base: ui.NewSignal(""), path: ui.NewSignal(""),
		exists: ui.NewSignal(false), loaded: ui.NewSignal(false),
		saving: ui.NewSignal(false), saved: ui.NewSignal(false),
		problem: ui.NewSignal(rulesOK),
	}
}

func (d *rulesDoc) dirty() bool { return d.draft.Get() != d.base.Get() }

func (d *rulesDoc) dirtyNow() bool { return d.draft.Peek() != d.base.Peek() }

// adopt 用磁盘内容更新基线；keepDraft 为真时保留保存期间用户继续输入的文字。
func (d *rulesDoc) adopt(doc prompt.ProjectInstructionDoc, displayPath string, keepDraft bool) {
	d.crlf = strings.Contains(doc.Content, "\r\n")
	content := strings.ReplaceAll(doc.Content, "\r\n", "\n")
	d.fingerprint = doc.Fingerprint
	d.base.Set(content)
	if !keepDraft {
		d.draft.Set(content)
	}
	d.path.Set(displayPath)
	d.exists.Set(doc.Exists)
	d.problem.Set(rulesOK)
}

func (d *rulesDoc) stopSavedFeedback() {
	if d.cancelSaved != nil {
		d.cancelSaved()
		d.cancelSaved = nil
	}
	d.saved.Set(false)
}

// rulesDisplayPath 共用规范显示仓库内相对路径，个人规范显示缩写后的本机路径。
func rulesDisplayPath(scope prompt.InstructionScope, cwd, path string) string {
	if scope == prompt.InstructionScopePersonal {
		return homeRelative(path)
	}
	root := prompt.FindRepoRoot(cwd)
	if root == "" {
		root = cwd
	}
	if rel, err := filepath.Rel(root, path); err == nil && !strings.HasPrefix(rel, "..") {
		return filepath.ToSlash(rel)
	}
	return homeRelative(path)
}

func (ss *session) loadRules(d *rulesDoc, cwd string) {
	if d.scope == scopeGlobal {
		doc := prompt.ProjectInstructionDoc{Exists: true}
		if ss.host.GlobalRules != nil {
			doc.Content = ui.Untrack(ss.host.GlobalRules)
		}
		d.adopt(doc, "", false)
		d.loaded.Set(true)
		return
	}
	in := prompt.ReadProjectInstructionInput{CWD: cwd, DataDir: ss.host.DataDir, Scope: d.scope}
	var (
		doc     prompt.ProjectInstructionDoc
		display string
		err     error
	)
	ss.run(func() {
		if doc, err = prompt.ReadProjectInstruction(in); err == nil {
			display = rulesDisplayPath(in.Scope, in.CWD, doc.Path)
		}
	}, func() {
		if !ss.alive() {
			return
		}
		if err != nil {
			d.problem.Set(rulesLoadFailed)
			return
		}
		d.adopt(doc, display, false)
		d.loaded.Set(true)
	})
}

func (ss *session) saveRules(d *rulesDoc, cwd string) {
	if !d.loaded.Peek() || d.saving.Peek() || !d.dirtyNow() {
		return
	}
	content := d.draft.Peek()
	if d.crlf {
		content = strings.ReplaceAll(content, "\n", "\r\n")
	}
	in := prompt.SaveProjectInstructionInput{
		CWD: cwd, DataDir: ss.host.DataDir, Scope: d.scope, Content: content, ExpectedFingerprint: d.fingerprint,
	}
	d.stopSavedFeedback()
	if d.scope == scopeGlobal {
		if ss.host.SaveGlobalRules != nil {
			ss.host.SaveGlobalRules(content)
			d.adopt(prompt.ProjectInstructionDoc{Content: content, Exists: true}, "", true)
			ss.showSaved(d)
		}
		return
	}
	d.saving.Set(true)
	var (
		doc     prompt.ProjectInstructionDoc
		display string
		err     error
	)
	ss.run(func() {
		if doc, err = prompt.SaveProjectInstruction(in); err == nil {
			display = rulesDisplayPath(in.Scope, in.CWD, doc.Path)
		}
	}, func() {
		if !ss.alive() {
			return
		}
		d.saving.Set(false)
		if err != nil {
			d.problem.Set(classifyRulesSaveError(err))
			return
		}
		d.adopt(doc, display, true)
		ss.showSaved(d)
	})
}

// showSaved 让保存按钮短暂显示「已保存」。
func (ss *session) showSaved(d *rulesDoc) {
	d.saved.Set(true)
	d.cancelSaved = ss.ctx.After(savedFeedbackDuration, func() {
		d.cancelSaved = nil
		d.saved.Set(false)
	})
}
