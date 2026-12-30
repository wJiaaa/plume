// meta.go 处理 Word 文档的外围结构：numbering.xml 列表编号、页眉/页脚、脚注/尾注与页面横纵方向检测。
package word

import (
	"bytes"
	"context"
	"encoding/xml"
	"errors"
	"fmt"
	"html"
	"strings"

	"plume/internal/infra/doctext/documents/ooxml"
)

type wordNumberingParseState struct {
	abstracts map[string]map[int]wordListLevel
	numToAbs  map[string]string
	curAbsID  string
	curNumID  string
	curLvl    int
}

func (s *wordStyleSheet) parseNumberingXML(data []byte) {
	dec := xml.NewDecoder(bytes.NewReader(data))
	st := &wordNumberingParseState{
		abstracts: map[string]map[int]wordListLevel{},
		numToAbs:  map[string]string{},
		curLvl:    -1,
	}
	for {
		tok, err := dec.Token()
		if err != nil {
			break
		}
		switch t := tok.(type) {
		case xml.StartElement:
			st.handleStart(t)
		case xml.EndElement:
			st.handleEnd(t.Name.Local)
		}
	}
	for numID, absID := range st.numToAbs {
		if lvls, ok := st.abstracts[absID]; ok {
			s.listFormats[numID] = lvls
		}
	}
}

func (st *wordNumberingParseState) handleStart(t xml.StartElement) {
	switch t.Name.Local {
	case "abstractNum":
		st.curAbsID = ooxml.AttrVal(t.Attr, "abstractNumId")
		if st.curAbsID != "" && st.abstracts[st.curAbsID] == nil {
			st.abstracts[st.curAbsID] = map[int]wordListLevel{}
		}
	case "lvl":
		if st.curAbsID == "" {
			return
		}
		if lv, ok := ooxml.ParseIntAttr(t.Attr, "ilvl"); ok && lv >= 0 && lv <= 9 {
			st.curLvl = lv
			st.abstracts[st.curAbsID][st.curLvl] = wordListLevel{start: 1}
		}
	case "numFmt", "lvlText", "start":
		st.applyLevelProp(t)
	case "num":
		st.curNumID = ooxml.AttrVal(t.Attr, "numId")
	case "abstractNumId":
		if st.curNumID != "" {
			st.numToAbs[st.curNumID] = ooxml.AttrVal(t.Attr, "val")
		}
	}
}

func (st *wordNumberingParseState) applyLevelProp(t xml.StartElement) {
	if st.curAbsID == "" || st.curLvl < 0 {
		return
	}
	item := st.abstracts[st.curAbsID][st.curLvl]
	switch t.Name.Local {
	case "numFmt":
		item.numFmt = strings.ToLower(strings.TrimSpace(ooxml.AttrVal(t.Attr, "val")))
	case "lvlText":
		item.lvlText = ooxml.AttrVal(t.Attr, "val")
	case "start":
		if startVal, ok := ooxml.ParseIntAttr(t.Attr, "val"); ok && startVal >= 0 {
			item.start = startVal
		}
	}
	st.abstracts[st.curAbsID][st.curLvl] = item
}

func (st *wordNumberingParseState) handleEnd(local string) {
	switch local {
	case "lvl":
		st.curLvl = -1
	case "abstractNum":
		st.curAbsID = ""
	case "num":
		st.curNumID = ""
	}
}

func (s *wordStyleSheet) nextListMarker(numID string, level int) string {
	if s == nil {
		return "•"
	}
	level = max(0, level)
	if fmtDef, exists := s.listFormats[numID][level]; exists {
		if fmtDef.numFmt == "none" {
			return ""
		}
		if fmtDef.numFmt != "" && fmtDef.numFmt != "bullet" {
			key := fmt.Sprintf("%s:%d", numID, level)
			n := s.listCounter[key]
			if n == 0 {
				n = max(1, fmtDef.start)
			} else {
				n++
			}
			s.listCounter[key] = n
			return ooxml.FormatListOrdinal(fmtDef.numFmt, n) + "."
		}
	}
	bullets := []string{"•", "◦", "▪"}
	return bullets[level%len(bullets)]
}

func appendHFSection(ctx context.Context, st *ooxml.HTMLRenderState, sheet *wordStyleSheet, prefix, tag string) error {
	entries := ooxml.CollectMatchingEntries(st.Archive, prefix, ".xml")
	if len(entries) == 0 {
		return nil
	}
	var buf strings.Builder
	for _, ep := range entries {
		if err := ooxml.CheckCtx(ctx); err != nil {
			return err
		}
		remOut := st.OutputLimit - st.OutputLen() - buf.Len()
		if remOut <= 0 {
			return ooxml.ErrOutputTooLarge
		}
		data, err := st.Archive.ReadEntry(ep, 2*1024*1024)
		if err != nil {
			if errors.Is(err, ooxml.ErrParseTimeout) || errors.Is(err, context.Canceled) || errors.Is(err, ooxml.ErrOutputTooLarge) {
				return err
			}
			continue
		}
		sub := &ooxml.HTMLRenderState{
			Ctx:         ctx,
			Archive:     st.Archive,
			BaseDir:     "word",
			Rels:        ooxml.ParseRels(st.Archive, ooxml.RelPathForEntry(ep)),
			ImgBytes:    st.ImgBytes,
			ImgCache:    st.ImgCache,
			OutputLimit: min(512*1024, remOut),
		}
		err = renderWordFragmentWithSheet(sub, sheet, data)
		st.ImgBytes, st.ImgCache = sub.ImgBytes, sub.ImgCache
		if err != nil {
			return err
		}
		if strings.TrimSpace(sub.OutputString()) != "" {
			buf.WriteString(sub.OutputString())
		}
	}
	if buf.Len() == 0 {
		return nil
	}
	return st.Write(`<` + tag + ` class="doc-hf">` + buf.String() + `</` + tag + `>`)
}

func appendNotesSection(st *ooxml.HTMLRenderState, entryPath, elemName, title string) error {
	if err := ooxml.CheckCtx(st.Ctx); err != nil {
		return err
	}
	data, err := st.Archive.ReadEntry(entryPath, 4*1024*1024)
	if err != nil {
		if errors.Is(err, ooxml.ErrParseTimeout) || errors.Is(err, context.Canceled) || errors.Is(err, ooxml.ErrOutputTooLarge) {
			return err
		}
		return nil
	}
	items, err := collectWordNoteItems(st, data, elemName)
	if err != nil || len(items) == 0 {
		return err
	}
	return st.Write(`<section class="doc-notes"><h4>` + html.EscapeString(title) + `</h4><ol>` + strings.Join(items, "") + `</ol></section>`)
}

func collectWordNoteItems(st *ooxml.HTMLRenderState, data []byte, elemName string) ([]string, error) {
	dec := xml.NewDecoder(bytes.NewReader(data))
	var (
		items      []string
		cur        strings.Builder
		inNote     bool
		noteID     string
		notesBytes int
	)
	for tokCnt := 1; ; tokCnt++ {
		if tokCnt&4095 == 0 {
			if err := ooxml.CheckCtx(st.Ctx); err != nil {
				return nil, err
			}
		}
		tok, err := dec.Token()
		if err != nil {
			break
		}
		switch t := tok.(type) {
		case xml.StartElement:
			if t.Name.Local == elemName {
				noteID = ooxml.AttrVal(t.Attr, "id")
				if noteID != "" && noteID != "-1" && noteID != "0" {
					inNote = true
					cur.Reset()
				}
			} else if inNote && t.Name.Local == "br" {
				cur.WriteString("<br>")
			}
		case xml.EndElement:
			if t.Name.Local == elemName && inNote {
				if txt := strings.TrimSpace(cur.String()); txt != "" {
					li := fmt.Sprintf(`<li><sup>[%s]</sup> %s</li>`, html.EscapeString(noteID), txt)
					notesBytes += len(li)
					if st.OutputLen()+notesBytes > st.OutputLimit {
						return nil, ooxml.ErrOutputTooLarge
					}
					items = append(items, li)
				}
				inNote = false
			}
		case xml.CharData:
			if inNote {
				esc := html.EscapeString(string(t))
				if st.OutputLen()+notesBytes+cur.Len()+len(esc) > st.OutputLimit {
					return nil, ooxml.ErrOutputTooLarge
				}
				cur.WriteString(esc)
			}
		}
	}
	return items, nil
}

func detectWordLandscape(docXML []byte) bool {
	dec := xml.NewDecoder(bytes.NewReader(docXML))
	for {
		tok, err := dec.Token()
		if err != nil {
			break
		}
		se, ok := tok.(xml.StartElement)
		if !ok || se.Name.Local != "pgSz" {
			continue
		}
		if strings.EqualFold(ooxml.AttrVal(se.Attr, "orient"), "landscape") {
			return true
		}
		w, okW := ooxml.ParseIntAttr(se.Attr, "w")
		h, okH := ooxml.ParseIntAttr(se.Attr, "h")
		if okW && okH && w > h {
			return true
		}
	}
	return false
}
