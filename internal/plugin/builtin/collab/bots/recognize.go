// recognize.go 从用户消息里认出这次要在哪个项目里干活，来源有三种：消息里存在的绝对路径、拖进来的文件夹（附件里的目录）、
// 群项目与 Plume 已知项目的名字或目录名（整词、不分大小写）。认出的路径落在已知项目里时归到那个项目，否则取它所在的
// git 仓库根目录。只认出一个且不在群里时自动加进工作项目（见 targetOf）。
package bots

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"
	"unicode"

	"github.com/wJiaaa/plume/pkg/pluginsdk"
)

const (
	maxKnownProjects = 500
	maxPathRunes     = 400
	minNameRunes     = 2
	rootSearchDepth  = 8
)

// knownProject 是视图随消息传来的 Plume 项目，只用来认项目，不存。
type knownProject struct {
	ID   string `json:"id"`
	Name string `json:"name"`
	Path string `json:"path"`
}

// recognizeProjects 返回消息里认出的项目，按目录去重、保持出现顺序；目录已不存在的不算。
func recognizeProjects(text string, atts []string, group []GroupProject, known []knownProject) []GroupProject {
	pool := slices.Clone(group)
	for _, k := range known[:min(len(known), maxKnownProjects)] {
		dir := strings.TrimSpace(k.Path)
		if !filepath.IsAbs(dir) {
			continue
		}
		dir = filepath.Clean(dir)
		if !slices.ContainsFunc(pool, func(x GroupProject) bool { return x.Dir == dir }) {
			pool = append(pool, namedProject(dir, k.ID, k.Name))
		}
	}
	var hits []GroupProject
	add := func(pr GroupProject) {
		if slices.ContainsFunc(hits, func(x GroupProject) bool { return x.Dir == pr.Dir }) {
			return
		}
		if info, err := os.Stat(pr.Dir); err == nil && info.IsDir() {
			hits = append(hits, pr)
		}
	}
	rs := maskURLs([]rune(text))
	for _, span := range pathSpans(rs) {
		if dir, ok := resolvePath(string(rs[span[0]:span[1]])); ok {
			add(owningProject(pool, dir))
		}
		for i := span[0]; i < span[1]; i++ {
			rs[i] = ' ' // 路径里的片段不再按名字认
		}
	}
	for _, a := range atts {
		if info, err := os.Stat(a); err == nil && info.IsDir() {
			add(owningProject(pool, filepath.Clean(a)))
		}
	}
	lower := lowerRunes(string(rs))
	for _, pr := range pool {
		if nameHit(lower, pr.Name) || nameHit(lower, filepath.Base(pr.Dir)) {
			add(pr)
		}
	}
	return hits
}

// maskURLs 把消息里的网址换成空格，网址里的路径和名字都不算项目。
func maskURLs(rs []rune) []rune {
	for i := 0; i+2 < len(rs); i++ {
		if rs[i] != ':' || rs[i+1] != '/' || rs[i+2] != '/' {
			continue
		}
		start, end := i, i
		for start > 0 && !pathStop(rs[start-1]) {
			start--
		}
		for end < len(rs) && !pathStop(rs[end]) {
			end++
		}
		for k := start; k < end; k++ {
			rs[k] = ' '
		}
		i = end
	}
	return rs
}

// pathSpans 找出消息里像绝对路径的片段（以 /、~/ 或 Windows 盘符开头），返回各自的起止下标；网址里的路径不算。
func pathSpans(rs []rune) [][2]int {
	var out [][2]int
	for i := 0; i < len(rs); i++ {
		if !pathStart(rs, i) || (i > 0 && !pathBoundary(rs[i-1])) {
			continue
		}
		j := i
		for j < len(rs) && j-i < maxPathRunes && !pathStop(rs[j]) {
			j++
		}
		out = append(out, [2]int{i, j})
		i = j
	}
	return out
}

func pathStart(rs []rune, i int) bool {
	next := func(k int) rune {
		if i+k < len(rs) {
			return rs[i+k]
		}
		return 0
	}
	switch {
	case rs[i] == '/':
		return next(1) != '/' && next(1) != 0 && !unicode.IsSpace(next(1))
	case rs[i] == '~':
		return next(1) == '/'
	case rs[i] < unicode.MaxASCII && unicode.IsLetter(rs[i]) && next(1) == ':':
		return next(2) == '\\' || next(2) == '/'
	}
	return false
}

// pathBoundary 判断路径前面的字符能不能当分界：紧跟在英文单词、相对路径或另一段路径后面的不算。
func pathBoundary(r rune) bool {
	return !isASCIIWord(r) && !strings.ContainsRune(`/\.-~`, r)
}

func pathStop(r rune) bool {
	return unicode.IsSpace(r) || strings.ContainsRune("\"'`<>|，。；！？、（）()「」『』【】[]{}", r)
}

// resolvePath 把消息里的路径片段落到一个存在的目录上：先按原样，再去掉结尾粘着的中文或标点；是文件时取所在目录。
// 层级太浅的目录（如 /tmp）和用户主目录本身不算项目。
func resolvePath(tok string) (string, bool) {
	home, _ := os.UserHomeDir()
	if rest, ok := strings.CutPrefix(tok, "~/"); ok && home != "" {
		tok = filepath.Join(home, rest)
	}
	tok = strings.TrimRight(tok, ".,;:!?")
	tries := []string{tok, strings.TrimRightFunc(tok, func(r rune) bool { return r >= unicode.MaxASCII || unicode.IsPunct(r) && r != '/' })}
	for _, cand := range tries {
		if cand == "" || !filepath.IsAbs(cand) {
			continue
		}
		cand = filepath.Clean(cand)
		info, err := os.Stat(cand)
		if err != nil {
			continue
		}
		if !info.IsDir() {
			cand = filepath.Dir(cand)
		}
		if strings.Count(filepath.ToSlash(cand), "/") < 2 || cand == home {
			return "", false
		}
		return cand, true
	}
	return "", false
}

// owningProject 把目录归到包含它的已知项目（取最深的那个）；都不包含时取它所在的 git 仓库根目录。
func owningProject(pool []GroupProject, dir string) GroupProject {
	best := -1
	for i, pr := range pool {
		inside := dir == pr.Dir || strings.HasPrefix(dir, pr.Dir+string(filepath.Separator))
		if inside && (best < 0 || len(pr.Dir) > len(pool[best].Dir)) {
			best = i
		}
	}
	if best >= 0 {
		return pool[best]
	}
	return namedProject(repoRoot(dir), "", "")
}

// repoRoot 从 dir 往上找带 .git 的目录，找不到（或到了用户主目录）就用 dir 本身。
func repoRoot(dir string) string {
	home, _ := os.UserHomeDir()
	for d, i := dir, 0; i < rootSearchDepth && d != home; i++ {
		if _, err := os.Stat(filepath.Join(d, ".git")); err == nil {
			return d
		}
		parent := filepath.Dir(d)
		if parent == d {
			break
		}
		d = parent
	}
	return dir
}

func lowerRunes(s string) []rune {
	rs := []rune(s)
	for i, r := range rs {
		rs[i] = unicode.ToLower(r)
	}
	return rs
}

// nameHit 判断 name 是否作为整词出现在已转成小写的 text 里：前后不能紧挨英文字母、数字、下划线或连字符；
// 紧跟在 @ 后面的是在叫拍档，不算。
func nameHit(text []rune, name string) bool {
	nr := lowerRunes(strings.TrimSpace(name))
	if len(nr) < minNameRunes {
		return false
	}
	word := func(r rune) bool { return isASCIIWord(r) || r == '-' }
	for i := 0; i+len(nr) <= len(text); i++ {
		if !slices.Equal(text[i:i+len(nr)], nr) {
			continue
		}
		if i > 0 && (word(text[i-1]) || text[i-1] == '@' || text[i-1] == '＠') {
			continue
		}
		if j := i + len(nr); j < len(text) && word(text[j]) {
			continue
		}
		return true
	}
	return false
}

// targetOf 把认出的项目变成这一轮的去处：只认出一个时就在那里，它不在群里就自动加进工作项目，并在群里留一条系统提示；
// 认出多个时不猜，交给拍档先问。
func (p *botsPlugin) targetOf(ctx context.Context, host *pluginsdk.Host, g Group, hits []GroupProject) (Group, roundTarget) {
	switch {
	case len(hits) == 0:
		return g, roundTarget{}
	case len(hits) > 1:
		return g, roundTarget{candidates: hits}
	}
	hit := hits[0]
	if g.hasProject(hit.Dir) {
		return g, roundTarget{dir: hit.Dir}
	}
	added := false
	next, err := p.mutateGroup(ctx, host, g.ID, func(g *Group) error {
		if !g.hasProject(hit.Dir) && len(g.Projects) < maxGroupProjects {
			g.Projects, added = append(g.Projects, hit), true
		}
		return nil
	})
	if err != nil {
		return g, roundTarget{dir: hit.Dir}
	}
	if added {
		_, _ = p.postMessage(ctx, host, g.ID, GroupMessage{Author: AuthorSystem, Notice: NoticeProjectAdded, Project: hit.Dir, At: time.Now().UnixMilli()})
		p.notifyChanged(ctx, host, "")
	}
	return next, roundTarget{dir: hit.Dir}
}
