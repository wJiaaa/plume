// tree_layout.go 实现 Git 改动紧凑目录树构建（单子目录链折叠）与提交历史图谱轨道布局算法。
package gitutil

import (
	"sort"
	"strings"
)

// DiffItem 是改动、历史提交与分支对比视图共用的单文件行模型。
type DiffItem struct {
	Key     string
	Path    string
	OldPath string
	Status  byte // 'A', '?', 'M', 'D', 'R'
	Added   int
	Removed int
	Binary  bool
}

// TreeNode 是紧凑目录树节点，单子目录链自动折成一层并汇总子文件增删行数。
type TreeNode struct {
	Name      string
	Path      string
	IsFile    bool
	File      *DiffItem
	Added     int
	Removed   int
	FileCount int
	Children  []*TreeNode
}

type rawTreeNode struct {
	name     string
	path     string
	isFile   bool
	file     *DiffItem
	children map[string]*rawTreeNode
}

// BuildCompactTree 构造折叠单子目录链的紧凑目录树，并统计每层目录增删行数与文件数。
func BuildCompactTree(files []DiffItem) *TreeNode {
	root := &rawTreeNode{children: map[string]*rawTreeNode{}}
	for i := range files {
		f := files[i]
		dirOnly := strings.HasSuffix(f.Path, "/")
		rawParts := strings.Split(f.Path, "/")
		parts := make([]string, 0, len(rawParts))
		for _, seg := range rawParts {
			if seg != "" {
				parts = append(parts, seg)
			}
		}
		cur := root
		curPath := ""
		for idx, seg := range parts {
			if curPath == "" {
				curPath = seg
			} else {
				curPath += "/" + seg
			}
			if idx == len(parts)-1 {
				leafName := seg
				if dirOnly {
					leafName += "/"
				}
				fc := f
				cur.children["file:"+leafName] = &rawTreeNode{
					name:   leafName,
					path:   f.Path,
					isFile: true,
					file:   &fc,
				}
				continue
			}
			key := "dir:" + seg
			child := cur.children[key]
			if child == nil {
				child = &rawTreeNode{
					name:     seg,
					path:     curPath,
					children: map[string]*rawTreeNode{},
				}
				cur.children[key] = child
			}
			cur = child
		}
	}

	var compact func(raw *rawTreeNode, isRoot bool) *TreeNode
	compact = func(raw *rawTreeNode, isRoot bool) *TreeNode {
		if raw.isFile {
			var add, rem int
			if raw.file != nil {
				add, rem = raw.file.Added, raw.file.Removed
			}
			return &TreeNode{
				Name:      raw.name,
				Path:      raw.path,
				IsFile:    true,
				File:      raw.file,
				Added:     add,
				Removed:   rem,
				FileCount: 1,
			}
		}
		node := raw
		label := raw.name
		if !isRoot {
			for len(node.children) == 1 {
				var only *rawTreeNode
				for _, v := range node.children {
					only = v
				}
				if only == nil || only.isFile {
					break
				}
				label += "/" + only.name
				node = only
			}
		}
		children := make([]*TreeNode, 0, len(node.children))
		for _, ch := range node.children {
			children = append(children, compact(ch, false))
		}
		sort.Slice(children, func(i, j int) bool {
			if children[i].IsFile != children[j].IsFile {
				return !children[i].IsFile
			}
			return strings.ToLower(children[i].Name) < strings.ToLower(children[j].Name)
		})
		var add, rem, cnt int
		for _, ch := range children {
			add += ch.Added
			rem += ch.Removed
			cnt += ch.FileCount
		}
		return &TreeNode{
			Name:      label,
			Path:      node.path,
			Added:     add,
			Removed:   rem,
			FileCount: cnt,
			Children:  children,
		}
	}
	return compact(root, true)
}

// GraphLine 描述提交图谱中单条轨道连线的列号与配色编号。
type GraphLine struct {
	Lane   int
	Colour int
}

// GraphRow 描述单个提交节点在彩色轨道图中的位置与穿越/分叉/合流线段。
type GraphRow struct {
	Commit  CommitEntry
	Lane    int
	Through []GraphLine
	Out     []GraphLine // Lane 字段表示目标父提交所在列
	Merges  []GraphLine // Lane 字段表示合入来源列
	Colour  int
}

const gitGraphMaxLanes = 8

// BuildCommitGraph 将拓扑排序提交分配到彩色轨道并生成穿越/分叉/合流线段。
func BuildCommitGraph(commits []CommitEntry) []GraphRow {
	var open []string
	colours := map[int]int{}
	nextColour := 0
	colourFor := func(lane int) int {
		if c, ok := colours[lane]; ok {
			return c
		}
		c := nextColour
		nextColour++
		colours[lane] = c
		return c
	}

	rows := make([]GraphRow, 0, len(commits))
	for _, commit := range commits {
		lane := -1
		for i, sha := range open {
			if sha == commit.SHA {
				lane = i
				break
			}
		}
		if lane == -1 {
			for i, sha := range open {
				if sha == "" {
					lane = i
					break
				}
			}
			if lane == -1 {
				if len(open) < gitGraphMaxLanes {
					lane = len(open)
					open = append(open, "")
				} else {
					lane = gitGraphMaxLanes - 1
				}
			}
			delete(colours, lane)
		}
		colour := colourFor(lane)

		var merges []GraphLine
		var through []GraphLine
		for i := range open {
			if i == lane || open[i] == "" {
				continue
			}
			if open[i] == commit.SHA {
				merges = append(merges, GraphLine{Lane: i, Colour: colourFor(i)})
				open[i] = ""
				delete(colours, i)
			} else {
				through = append(through, GraphLine{Lane: i, Colour: colourFor(i)})
			}
		}

		open[lane] = ""
		var out []GraphLine
		for pi, parent := range commit.Parents {
			if pi == 0 {
				existing := -1
				for i, sha := range open {
					if sha == parent {
						existing = i
						break
					}
				}
				if existing != -1 {
					out = append(out, GraphLine{Lane: existing, Colour: colour})
				} else {
					open[lane] = parent
					colours[lane] = colour
					out = append(out, GraphLine{Lane: lane, Colour: colour})
				}
				continue
			}
			existing := -1
			for i, sha := range open {
				if sha == parent {
					existing = i
					break
				}
			}
			if existing != -1 {
				out = append(out, GraphLine{Lane: existing, Colour: colourFor(existing)})
				continue
			}
			slot := -1
			for i, sha := range open {
				if sha == "" {
					slot = i
					break
				}
			}
			if slot == -1 {
				if len(open) >= gitGraphMaxLanes {
					continue
				}
				slot = len(open)
				open = append(open, "")
			}
			open[slot] = parent
			delete(colours, slot)
			out = append(out, GraphLine{Lane: slot, Colour: colourFor(slot)})
		}

		for len(open) > 0 && open[len(open)-1] == "" {
			open = open[:len(open)-1]
		}
		rows = append(rows, GraphRow{
			Commit:  commit,
			Lane:    lane,
			Through: through,
			Out:     out,
			Merges:  merges,
			Colour:  colour,
		})
	}
	return rows
}

// CommitGraphWidths 计算每行提交图谱按当前最大活跃轨道数所需的累计显示宽度。
func CommitGraphWidths(rows []GraphRow, laneWidth float32) []float32 {
	widest := 1
	widths := make([]float32, len(rows))
	for i, r := range rows {
		if r.Lane+1 > widest {
			widest = r.Lane + 1
		}
		for _, t := range r.Through {
			if t.Lane+1 > widest {
				widest = t.Lane + 1
			}
		}
		for _, o := range r.Out {
			if o.Lane+1 > widest {
				widest = o.Lane + 1
			}
		}
		widths[i] = float32(widest) * laneWidth
	}
	return widths
}
