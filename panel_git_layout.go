// panel_git_layout.go 实现紧凑目录树构建（单子目录链折叠）与提交历史图谱轨道布局算法。
package main

import (
	"sort"
	"strings"

	"plume/internal/gitutil"
)

// gitDiffItem 是改动、历史提交与分支对比视图共用的单文件行模型。
type gitDiffItem struct {
	Key     string
	Path    string
	OldPath string
	Status  byte // 'A', '?', 'M', 'D', 'R'
	Added   int
	Removed int
	Binary  bool
}

// gitTreeNode 是紧凑目录树节点，单子目录链自动折成一层并汇总子文件增删行数。
type gitTreeNode struct {
	Name      string
	Path      string
	IsFile    bool
	File      *gitDiffItem
	Added     int
	Removed   int
	FileCount int
	Children  []*gitTreeNode
}

type gitRawTreeNode struct {
	name     string
	path     string
	isFile   bool
	file     *gitDiffItem
	children map[string]*gitRawTreeNode
}

// buildGitCompactTree 对齐 Electron diff-layout.ts，构造折叠单子目录链的紧凑目录树。
func buildGitCompactTree(files []gitDiffItem) *gitTreeNode {
	root := &gitRawTreeNode{children: map[string]*gitRawTreeNode{}}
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
				cur.children["file:"+leafName] = &gitRawTreeNode{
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
				child = &gitRawTreeNode{
					name:     seg,
					path:     curPath,
					children: map[string]*gitRawTreeNode{},
				}
				cur.children[key] = child
			}
			cur = child
		}
	}

	var compact func(raw *gitRawTreeNode, isRoot bool) *gitTreeNode
	compact = func(raw *gitRawTreeNode, isRoot bool) *gitTreeNode {
		if raw.isFile {
			var add, rem int
			if raw.file != nil {
				add, rem = raw.file.Added, raw.file.Removed
			}
			return &gitTreeNode{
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
				var only *gitRawTreeNode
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
		children := make([]*gitTreeNode, 0, len(node.children))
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
		return &gitTreeNode{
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

type gitGraphLine struct {
	lane   int
	colour int
}

type gitGraphRow struct {
	commit  gitutil.CommitEntry
	lane    int
	through []gitGraphLine
	out     []gitGraphLine // lane 字段表示目标父提交所在列
	merges  []gitGraphLine // lane 字段表示合入来源列
	colour  int
}

const gitGraphMaxLanes = 8

// buildGitCommitGraph 对齐 Electron graph.ts，把拓扑排序提交分配到彩色轨道并生成穿越/分叉/合流线段。
func buildGitCommitGraph(commits []gitutil.CommitEntry) []gitGraphRow {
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

	rows := make([]gitGraphRow, 0, len(commits))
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

		var merges []gitGraphLine
		var through []gitGraphLine
		for i := range open {
			if i == lane || open[i] == "" {
				continue
			}
			if open[i] == commit.SHA {
				merges = append(merges, gitGraphLine{lane: i, colour: colourFor(i)})
				open[i] = ""
				delete(colours, i)
			} else {
				through = append(through, gitGraphLine{lane: i, colour: colourFor(i)})
			}
		}

		open[lane] = ""
		var out []gitGraphLine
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
					out = append(out, gitGraphLine{lane: existing, colour: colour})
				} else {
					open[lane] = parent
					colours[lane] = colour
					out = append(out, gitGraphLine{lane: lane, colour: colour})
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
				out = append(out, gitGraphLine{lane: existing, colour: colourFor(existing)})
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
			out = append(out, gitGraphLine{lane: slot, colour: colourFor(slot)})
		}

		for len(open) > 0 && open[len(open)-1] == "" {
			open = open[:len(open)-1]
		}
		rows = append(rows, gitGraphRow{
			commit:  commit,
			lane:    lane,
			through: through,
			out:     out,
			merges:  merges,
			colour:  colour,
		})
	}
	return rows
}

func gitCommitGraphWidths(rows []gitGraphRow, laneWidth float32) []float32 {
	widest := 1
	widths := make([]float32, len(rows))
	for i, r := range rows {
		if r.lane+1 > widest {
			widest = r.lane + 1
		}
		for _, t := range r.through {
			if t.lane+1 > widest {
				widest = t.lane + 1
			}
		}
		for _, o := range r.out {
			if o.lane+1 > widest {
				widest = o.lane + 1
			}
		}
		widths[i] = float32(widest) * laneWidth
	}
	return widths
}
