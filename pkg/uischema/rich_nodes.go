// rich_nodes.go 定义面向声明式大表面与插件复用的 7 类通用原生节点（heading/stat/tabs/table/code_view/diff_view/rich_input）强类型契约与深拷贝。
package uischema

// TabsFieldActive 等常量定义复合/重型原生控件通过 ActionEvent.Values 回传的固定载荷键名。
const (
	TabsFieldActive    = "active"
	DiffFieldFile      = "file"
	DiffFieldSide      = "side"
	DiffFieldLine      = "line"
	DiffFieldComment   = "comment"
	RichInputFieldText = "text"
)

// StatSpec 描述通用指标卡（stat）节点的数值、变化量与语义色阶。
type StatSpec struct {
	Label string `json:"label"`
	Value string `json:"value"`
	Delta string `json:"delta,omitempty"`
	Tone  Tone   `json:"tone,omitempty"`
	Icon  string `json:"icon,omitempty"`
	Mono  bool   `json:"mono,omitempty"`
}

// Clone 返回 StatSpec 的值拷贝副本。
func (s *StatSpec) Clone() *StatSpec {
	if s == nil {
		return nil
	}
	cp := *s
	return &cp
}

// TabSpec 描述 tabs 容器中的单个页签及其声明式子节点树。
type TabSpec struct {
	ID       string `json:"id"`
	Label    string `json:"label"`
	Icon     string `json:"icon,omitempty"`
	Badge    string `json:"badge,omitempty"`
	Children []Node `json:"children"`
}

// Clone 返回 TabSpec 及其子树的深拷贝。
func (t TabSpec) Clone() TabSpec {
	out := t
	if len(t.Children) > 0 {
		out.Children = make([]Node, len(t.Children))
		for i := range t.Children {
			out.Children[i] = t.Children[i].Clone()
		}
	}
	return out
}

// TabsSpec 描述多页签容器（tabs），默认在宿主本地零 RPC 切换页签，可选开启 SubmitOnChange 回传切换事件。
type TabsSpec struct {
	ID             string    `json:"id,omitempty"`
	Active         string    `json:"active,omitempty"`
	BindState      string    `json:"bindState,omitempty"`
	SubmitOnChange bool      `json:"submitOnChange,omitempty"`
	Items          []TabSpec `json:"items"`
}

// Clone 返回 TabsSpec 及其页签子树的深拷贝。
func (t *TabsSpec) Clone() *TabsSpec {
	if t == nil {
		return nil
	}
	cp := *t
	if len(t.Items) > 0 {
		cp.Items = make([]TabSpec, len(t.Items))
		for i := range t.Items {
			cp.Items[i] = t.Items[i].Clone()
		}
	}
	return &cp
}

// TableColumn 描述通用数据表格（table）的单列表头、对齐与本地排序能力。
type TableColumn struct {
	ID       string `json:"id"`
	Title    string `json:"title"`
	Align    string `json:"align,omitempty"`
	Width    int    `json:"width,omitempty"`
	Sortable bool   `json:"sortable,omitempty"`
	Mono     bool   `json:"mono,omitempty"`
}

// TableRow 描述通用数据表格中的单行单元格文本与可选行点击动作。
type TableRow struct {
	ID              string   `json:"id"`
	Cells           []string `json:"cells"`
	Tone            Tone     `json:"tone,omitempty"`
	ActionID        string   `json:"actionId,omitempty"`
	RequiresGesture bool     `json:"requiresGesture,omitempty"`
}

// Clone 返回 TableRow 的深拷贝。
func (r TableRow) Clone() TableRow {
	out := r
	if len(r.Cells) > 0 {
		out.Cells = make([]string, len(r.Cells))
		copy(out.Cells, r.Cells)
	}
	return out
}

// TableSpec 描述通用原生数据表格（table），支持通过 FilterBy 绑定本地搜索状态实现零 RPC 实时过滤。
type TableSpec struct {
	Columns   []TableColumn `json:"columns"`
	Rows      []TableRow    `json:"rows"`
	FilterBy  string        `json:"filterBy,omitempty"`
	EmptyText string        `json:"emptyText,omitempty"`
	Compact   bool          `json:"compact,omitempty"`
}

// Clone 返回 TableSpec 的深拷贝。
func (t *TableSpec) Clone() *TableSpec {
	if t == nil {
		return nil
	}
	cp := *t
	if len(t.Columns) > 0 {
		cp.Columns = make([]TableColumn, len(t.Columns))
		copy(cp.Columns, t.Columns)
	}
	if len(t.Rows) > 0 {
		cp.Rows = make([]TableRow, len(t.Rows))
		for i := range t.Rows {
			cp.Rows[i] = t.Rows[i].Clone()
		}
	}
	return &cp
}

// CodeViewSpec 描述通用语法高亮只读代码展示块（code_view）。
type CodeViewSpec struct {
	Title     string `json:"title,omitempty"`
	Language  string `json:"language,omitempty"`
	Code      string `json:"code"`
	MaxHeight int    `json:"maxHeight,omitempty"`
	Wrap      bool   `json:"wrap,omitempty"`
}

// Clone 返回 CodeViewSpec 的值拷贝副本。
func (c *CodeViewSpec) Clone() *CodeViewSpec {
	if c == nil {
		return nil
	}
	cp := *c
	return &cp
}

// DiffAnnotationSpec 描述 diff_view 中锚定到指定侧与行号的只读批注。
type DiffAnnotationSpec struct {
	Side string `json:"side"`
	Line int    `json:"line"`
	Text string `json:"text"`
	Tone Tone   `json:"tone,omitempty"`
}

// DiffFileSpec 描述 diff_view 中的单个变更文件，支持传入 unified patch 或新旧全文。
type DiffFileSpec struct {
	Path        string               `json:"path"`
	Status      string               `json:"status,omitempty"`
	Patch       string               `json:"patch,omitempty"`
	OldText     string               `json:"oldText,omitempty"`
	NewText     string               `json:"newText,omitempty"`
	Language    string               `json:"language,omitempty"`
	Added       int                  `json:"added,omitempty"`
	Removed     int                  `json:"removed,omitempty"`
	Annotations []DiffAnnotationSpec `json:"annotations,omitempty"`
}

// Clone 返回 DiffFileSpec 的深拷贝。
func (f DiffFileSpec) Clone() DiffFileSpec {
	out := f
	if len(f.Annotations) > 0 {
		out.Annotations = make([]DiffAnnotationSpec, len(f.Annotations))
		copy(out.Annotations, f.Annotations)
	}
	return out
}

// DiffViewSpec 描述宿主内置原生差异对比器（diff_view），支持本地零 RPC 切换 Unified/Split 与折叠，行级批注提交时触发 LineActionID。
type DiffViewSpec struct {
	Mode         string         `json:"mode,omitempty"`
	Files        []DiffFileSpec `json:"files"`
	LineActionID string         `json:"lineActionId,omitempty"`
	EmptyText    string         `json:"emptyText,omitempty"`
}

// EffectiveMode 返回差异视图生效模式（"split" 或默认 "unified"）。
func (d DiffViewSpec) EffectiveMode() string {
	if d.Mode == "split" {
		return "split"
	}
	return "unified"
}

// Clone 返回 DiffViewSpec 的深拷贝。
func (d *DiffViewSpec) Clone() *DiffViewSpec {
	if d == nil {
		return nil
	}
	cp := *d
	if len(d.Files) > 0 {
		cp.Files = make([]DiffFileSpec, len(d.Files))
		for i := range d.Files {
			cp.Files[i] = d.Files[i].Clone()
		}
	}
	return &cp
}

// RichInputSpec 描述宿主内置原生富文本输入作曲器（rich_input），输入草稿与 IME 组合态全在宿主本地维护，仅提交/停止时触发动作。
type RichInputSpec struct {
	ID             string `json:"id"`
	Label          string `json:"label,omitempty"`
	Value          string `json:"value,omitempty"`
	Placeholder    string `json:"placeholder,omitempty"`
	MaxLines       int    `json:"maxLines,omitempty"`
	SendLabel      string `json:"sendLabel,omitempty"`
	StopLabel      string `json:"stopLabel,omitempty"`
	Running        bool   `json:"running,omitempty"`
	Disabled       bool   `json:"disabled,omitempty"`
	SubmitActionID string `json:"submitActionId"`
	StopActionID   string `json:"stopActionId,omitempty"`
}

// Clone 返回 RichInputSpec 的值拷贝副本。
func (r *RichInputSpec) Clone() *RichInputSpec {
	if r == nil {
		return nil
	}
	cp := *r
	return &cp
}
