// pdf_engine.go 用随程序内嵌的 PDFium 读取自带解析器读不全的 PDF，入口为 extractPDFWithEngine。
package doctext

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"strings"
	"time"

	"github.com/klippa-app/go-pdfium"
	pdfiumerrors "github.com/klippa-app/go-pdfium/errors"
	"github.com/klippa-app/go-pdfium/references"
	"github.com/klippa-app/go-pdfium/requests"
	"github.com/klippa-app/go-pdfium/webassembly"
	"github.com/tetratelabs/wazero"
	"github.com/tetratelabs/wazero/api"
	"github.com/tetratelabs/wazero/experimental"
)

const (
	// pdfEngineTimeLimit 是读一份文件的总时限；到点时已经读出的页照常返回。
	pdfEngineTimeLimit = 20 * time.Second
	// pdfEngineMemoryPages 限制引擎能用的内存，每页 64 KiB，合 512 MiB：要放得下 64 MiB 的原文件和解压后的内容。
	pdfEngineMemoryPages = 8192
	// pdfCopyLimit 是另存成普通写法再读的文件上限。另存要把整份内容过一遍，加密的大文件会用光时限，超过就直接逐页取字。
	pdfCopyLimit = 4 * 1024 * 1024
)

// pdfEngineSlot 保证同时只开一个引擎：开着时要占两百多兆内存。
var pdfEngineSlot = make(chan struct{}, 1)

// extractPDFWithEngine 用 PDFium 打开文件并抽字。引擎用完就关，占的内存随垃圾回收还给系统。
//
// 只用解释执行：编译成机器码要申请可执行内存，正式签名并启用强化运行时的 macOS 程序这么做会被系统直接结束进程。
func extractPDFWithEngine(raw []byte) (res *Result, err error) {
	ctx, cancel := context.WithTimeout(context.Background(), pdfEngineTimeLimit)
	defer cancel()
	select {
	case pdfEngineSlot <- struct{}{}:
		defer func() { <-pdfEngineSlot }()
	case <-ctx.Done():
		return nil, ctx.Err()
	}
	// 引擎对畸形文件可能抛出异常，不能连累整个应用。
	defer func() {
		if r := recover(); r != nil {
			res, err = nil, fmt.Errorf("pdf engine panicked: %v", r)
		}
	}()

	pool, err := webassembly.Init(webassembly.Config{
		Context: ctx, MaxTotal: 1, Stdout: io.Discard, Stderr: io.Discard,
		FSConfig: wazero.NewFSConfig(), // 不给引擎任何目录，默认会把整个磁盘挂进去
		RuntimeConfig: wazero.NewRuntimeConfigInterpreter().
			WithCoreFeatures(api.CoreFeaturesV2 | experimental.CoreFeaturesExceptionHandling).
			WithMemoryLimitPages(pdfEngineMemoryPages).
			WithCloseOnContextDone(true),
	})
	if err != nil {
		return nil, fmt.Errorf("start pdf engine: %w", err)
	}
	defer func() { _ = pool.Close() }() // 结果已经取出，关闭失败只是晚一点还内存
	engine, err := pool.GetInstanceWithContext(ctx)
	if err != nil {
		return nil, fmt.Errorf("start pdf engine: %w", err)
	}
	return readWithPDFium(ctx, engine, raw)
}

func readWithPDFium(ctx context.Context, engine pdfium.Pdfium, raw []byte) (*Result, error) {
	opened, err := engine.OpenDocument(&requests.OpenDocument{File: &raw})
	if errors.Is(err, pdfiumerrors.ErrPassword) || errors.Is(err, pdfiumerrors.ErrSecurity) {
		return &Result{Unreadable: UnreadableEncrypted}, nil
	}
	if err != nil {
		return nil, fmt.Errorf("open pdf: %w", err)
	}
	// 有的文件不用密码就能打开，但作者不允许复制文字，照样当加密处理。
	allowed, err := engine.FPDF_GetDocPermissions(&requests.FPDF_GetDocPermissions{Document: opened.Document})
	if err != nil {
		return nil, fmt.Errorf("read pdf permissions: %w", err)
	}
	if !allowed.CopyOrExtractText {
		return &Result{Unreadable: UnreadableEncrypted}, nil
	}

	var fromPlain *Result
	if len(raw) <= pdfCopyLimit {
		res, complete := readPDFCopy(engine, opened.Document)
		if complete {
			return res, nil
		}
		fromPlain = res
	}
	fromEngine, err := readPDFPages(ctx, engine, opened.Document)
	if fromPlain == nil {
		return fromEngine, err
	}
	// 引擎一个字也没读到时，以自带解析器说的原因为准：内容损坏不能说成扫描件。
	if err != nil || fromEngine.ImageOnly || visibleRunes(fromPlain.Text) >= visibleRunes(fromEngine.Text) {
		return fromPlain, nil
	}
	return fromEngine, nil
}

// readPDFCopy 另存成没有加密、不用对象流的普通写法，再用自带解析器读；多数文件这样就读得全，结果和平时一致。
func readPDFCopy(engine pdfium.Pdfium, doc references.FPDF_DOCUMENT) (res *Result, complete bool) {
	var plain bytes.Buffer
	_, err := engine.FPDF_SaveAsCopy(&requests.FPDF_SaveAsCopy{
		Document: doc, Flags: requests.SaveFlagRemoveSecurity, FileWriter: &plain,
	})
	if err != nil {
		return nil, false // 存不出来就改为逐页取字
	}
	res, complete, _ = extractPDFBuiltin(plain.Bytes())
	return res, complete
}

func readPDFPages(ctx context.Context, engine pdfium.Pdfium, doc references.FPDF_DOCUMENT) (*Result, error) {
	count, err := engine.FPDF_GetPageCount(&requests.FPDF_GetPageCount{Document: doc})
	if err != nil {
		return nil, fmt.Errorf("count pdf pages: %w", err)
	}
	var sections pdfSections
	var pageErr error
	for i := range count.PageCount {
		if sections.full() || ctx.Err() != nil {
			break
		}
		text, err := readPDFPage(engine, doc, i)
		if err != nil {
			pageErr = err // 坏了一页不影响其他页
			continue
		}
		sections.add(i, text)
	}
	if len(sections.pages) == 0 {
		if err := errors.Join(pageErr, ctx.Err()); err != nil {
			return nil, fmt.Errorf("read pdf pages: %w", err)
		}
		return &Result{ImageOnly: true, PageCount: count.PageCount}, nil
	}
	return finalizeResult(strings.Join(sections.pages, "\n\n"), count.PageCount), nil
}

func readPDFPage(engine pdfium.Pdfium, doc references.FPDF_DOCUMENT, index int) (string, error) {
	page, err := engine.FPDF_LoadPage(&requests.FPDF_LoadPage{Document: doc, Index: index})
	if err != nil {
		return "", err
	}
	defer func() { _, _ = engine.FPDF_ClosePage(&requests.FPDF_ClosePage{Page: page.Page}) }()
	text, err := engine.FPDFText_LoadPage(&requests.FPDFText_LoadPage{Page: requests.Page{ByReference: &page.Page}})
	if err != nil {
		return "", err
	}
	defer func() { _, _ = engine.FPDFText_ClosePage(&requests.FPDFText_ClosePage{TextPage: text.TextPage}) }()
	chars, err := engine.FPDFText_CountChars(&requests.FPDFText_CountChars{TextPage: text.TextPage})
	if err != nil || chars.Count <= 0 {
		return "", err
	}
	got, err := engine.FPDFText_GetText(&requests.FPDFText_GetText{TextPage: text.TextPage, Count: min(chars.Count, MaxChars+pdfPageSlack)})
	if err != nil {
		return "", err
	}
	// 单词在行尾断开时，引擎用这个控制字符代替连字符，并且不再换行。
	return strings.ReplaceAll(got.Text, "\x02", "-"), nil
}
