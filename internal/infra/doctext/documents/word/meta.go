// meta.go 处理 Word 文档的外围结构：页眉/页脚、脚注/尾注与页面横纵方向检测。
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
