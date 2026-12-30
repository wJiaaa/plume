package documents

import (
	"bytes"
	"context"
	"fmt"
	"image"
	"image/color"
	"image/png"
	"strings"
	"testing"

	"plume/internal/infra/doctext/documents/ooxml"
	"plume/internal/infra/doctext/documents/ppt"
)

func TestWordFidelityPaginationStylesAndMergedTable(t *testing.T) {
	png := samplePNGBytes()
	docxRaw := buildTestZip(t, map[string][]byte{
		"word/theme/theme1.xml": []byte(`<?xml version="1.0"?><a:theme xmlns:a="http://schemas.openxmlformats.org/drawingml/2006/main"><a:themeElements><a:clrScheme name="Corp">
			<a:dk1><a:srgbClr val="112233"/></a:dk1>
			<a:lt1><a:srgbClr val="FFFFFF"/></a:lt1>
			<a:accent1><a:srgbClr val="1D4ED8"/></a:accent1>
			<a:accent2><a:srgbClr val="0F766E"/></a:accent2>
		</a:clrScheme></a:themeElements></a:theme>`),
		"word/styles.xml": []byte(`<?xml version="1.0"?><w:styles xmlns:w="http://schemas.openxmlformats.org/wordprocessingml/2006/main">
			<w:docDefaults><w:rPrDefault><w:rPr><w:rFonts w:eastAsia="PingFang SC"/><w:sz w:val="22"/></w:rPr></w:rPrDefault></w:docDefaults>
			<w:style w:type="paragraph" w:styleId="BaseNotice">
				<w:pPr><w:jc w:val="center"/><w:shd w:val="clear" w:fill="EEF2FF"/></w:pPr>
				<w:rPr><w:b/><w:color w:themeColor="accent1"/></w:rPr>
			</w:style>
			<w:style w:type="paragraph" w:styleId="SubNotice">
				<w:basedOn w:val="BaseNotice"/>
				<w:pPr><w:pBdr><w:left w:val="single" w:sz="18" w:color="1D4ED8"/></w:pBdr></w:pPr>
			</w:style>
			<w:style w:type="table" w:styleId="GridStyled">
				<w:tblPr>
					<w:tblBorders>
						<w:top w:val="single" w:sz="12" w:color="334155"/>
						<w:bottom w:val="single" w:sz="12" w:color="334155"/>
						<w:left w:val="single" w:sz="12" w:color="334155"/>
						<w:right w:val="single" w:sz="12" w:color="334155"/>
						<w:insideH w:val="dashed" w:sz="6" w:color="94A3B8"/>
						<w:insideV w:val="single" w:sz="6" w:color="CBD5E1"/>
					</w:tblBorders>
				</w:tblPr>
			</w:style>
		</w:styles>`),
		"word/numbering.xml": []byte(`<?xml version="1.0"?><w:numbering xmlns:w="http://schemas.openxmlformats.org/wordprocessingml/2006/main">
			<w:abstractNum w:abstractNumId="1"><w:lvl w:ilvl="0"><w:start w:val="1"/><w:numFmt w:val="decimal"/></w:lvl></w:abstractNum>
			<w:num w:numId="9"><w:abstractNumId w:val="1"/></w:num>
		</w:numbering>`),
		"word/_rels/document.xml.rels": []byte(`<?xml version="1.0"?><Relationships><Relationship Id="rPic" Target="media/logo.png"/></Relationships>`),
		"word/media/logo.png":          png,
		"word/document.xml": []byte(`<?xml version="1.0"?><w:document xmlns:w="http://schemas.openxmlformats.org/wordprocessingml/2006/main" xmlns:r="http://schemas.openxmlformats.org/officeDocument/2006/relationships" xmlns:a="http://schemas.openxmlformats.org/drawingml/2006/main" xmlns:mc="http://schemas.openxmlformats.org/markup-compatibility/2006"><w:body>
			<w:p><w:pPr><w:pStyle w:val="SubNotice"/></w:pPr>
				<w:r><w:t>继承居中与主题色</w:t></w:r>
				<w:r><w:rPr><w:b w:val="0"/><w:color w:val="DC2626"/><w:highlight w:val="yellow"/></w:rPr><w:t>红色高亮且取消加粗</w:t></w:r>
				<w:r><w:rPr><w:color w:val="red;background:url(https://evil.example)"/><w:rFonts w:ascii="Arial';evil:1"/></w:rPr><w:t>注入色过滤</w:t></w:r>
				<w:del><w:r><w:t>不应出现的已删修订</w:t></w:r></w:del>
			</w:p>
			<w:p><w:pPr><w:numPr><w:ilvl w:val="0"/><w:numId w:val="9"/></w:numPr></w:pPr><w:r><w:t>有序项甲</w:t></w:r></w:p>
			<w:p><w:pPr><w:numPr><w:ilvl w:val="0"/><w:numId w:val="9"/></w:numPr></w:pPr><w:r><w:t>有序项乙</w:t></w:r></w:p>
			<w:p><mc:AlternateContent><mc:Choice><w:r><a:blip r:embed="rPic"/></w:r></mc:Choice><mc:Fallback><w:r><a:blip r:embed="rPic"/></w:r></mc:Fallback></mc:AlternateContent></w:p>
			<w:tbl>
				<w:tblPr><w:tblStyle w:val="GridStyled"/></w:tblPr>
				<w:tblGrid><w:gridCol w:w="2000"/><w:gridCol w:w="4000"/><w:gridCol w:w="4000"/></w:tblGrid>
				<w:tr><w:trPr><w:tblHeader/></w:trPr>
					<w:tc><w:tcPr><w:shd w:val="clear" w:fill="1E293B"/></w:tcPr><w:p><w:r><w:t>分组</w:t></w:r></w:p></w:tc>
					<w:tc><w:tcPr><w:gridSpan w:val="2"/><w:shd w:val="clear" w:themeFill="accent2"/></w:tcPr><w:p><w:r><w:t>跨两列表头</w:t></w:r></w:p></w:tc>
				</w:tr>
				<w:tr>
					<w:tc><w:tcPr><w:vMerge w:val="restart"/><w:vAlign w:val="center"/></w:tcPr><w:p><w:r><w:t>跨两行类别</w:t></w:r></w:p></w:tc>
					<w:tc><w:tcPr><w:tcBorders><w:bottom w:val="none"/></w:tcBorders></w:tcPr><w:p><w:r><w:t>行1左</w:t></w:r></w:p></w:tc>
					<w:tc><w:p><w:r><w:t>行1右</w:t></w:r></w:p></w:tc>
				</w:tr>
				<w:tr>
					<w:tc><w:tcPr><w:vMerge/></w:tcPr><w:p/></w:tc>
					<w:tc><w:p><w:r><w:t>行2左</w:t></w:r></w:p></w:tc>
					<w:tc><w:p><w:r><w:t>行2右</w:t></w:r></w:p></w:tc>
				</w:tr>
			</w:tbl>
			<w:p><w:r><w:t>第一页尾段</w:t><w:br w:type="page"/><w:t>第二页首段</w:t></w:r></w:p>
			<w:p><w:pPr><w:pageBreakBefore/></w:pPr><w:r><w:t>第三页段前分页</w:t></w:r></w:p>
			<w:p><w:pPr><w:sectPr/></w:pPr><w:r><w:t>第三页分节末段</w:t></w:r></w:p>
			<w:p><w:r><w:t>第四页懒渲染页</w:t></w:r></w:p>
			<w:sectPr><w:pgSz w:w="16838" w:h="11906" w:orient="landscape"/></w:sectPr>
		</w:body></w:document>`),
	})

	prev, err := ParseBytes(context.Background(), "fidelity.docx", docxRaw)
	if err != nil {
		t.Fatalf("ParseBytes fidelity.docx failed: %v", err)
	}
	h := prev.HTML
	wants := []string{
		StrictHTMLCSP,
		`doc-body doc-landscape`,
		`text-align:center`,
		`background-color:#EEF2FF`,
		`border-left:3.0px solid #1D4ED8`,
		`color:#1D4ED8`,
		`color:#DC2626;background-color:#FFFF00`,
		`<span class="doc-bullet">1.</span>有序项甲`,
		`<span class="doc-bullet">2.</span>有序项乙`,
		`<colgroup><col style="width:20.00%"><col style="width:40.00%"><col style="width:40.00%"></colgroup>`,
		`<th colspan="2" style="background-color:#0F766E;`,
		`<td rowspan="2" style="vertical-align:middle;`,
		`border-bottom:none`,
		`dashed #94A3B8`,
		`data-page="1"`,
		`data-page="2"`,
		`data-page="3"`,
		`class="doc-page doc-page-lazy" data-page="4"`,
	}
	for _, want := range wants {
		if !strings.Contains(h, want) {
			t.Fatalf("docx fidelity html missing %q\nhtml=%s", want, h)
		}
	}
	// 验证 AlternateContent 的 Fallback 已被跳过：同一张图只出现 1 次，且修订删文与恶意 CSS 注入被过滤。
	if cnt := strings.Count(h, "data:image/png;base64,"); cnt != 1 {
		t.Fatalf("mc:Fallback 应被跳过，期望内嵌图 1 次，实际=%d", cnt)
	}
	for _, forbidden := range []string{"不应出现的已删修订", "evil.example", "evil:1", "<script"} {
		if strings.Contains(h, forbidden) {
			t.Fatalf("docx fidelity html must not contain %q", forbidden)
		}
	}
	// 确认取消加粗生效：红色高亮这段不被 <strong> 包裹。
	if strings.Contains(h, `<strong>红色高亮且取消加粗</strong>`) {
		t.Fatalf("w:b w:val=0 应覆盖继承样式的粗体")
	}
}

func TestPPTFidelityLayoutShapesBackgroundAndGroup(t *testing.T) {
	png := samplePNGBytes()
	pptxRaw := buildTestZip(t, map[string][]byte{
		"ppt/presentation.xml": []byte(`<?xml version="1.0"?><p:presentation xmlns:p="http://schemas.openxmlformats.org/presentationml/2006/main" xmlns:r="http://schemas.openxmlformats.org/officeDocument/2006/relationships">
			<p:sldSz cx="12192000" cy="6858000"/>
			<p:sldIdLst><p:sldId id="256" r:id="rS1"/><p:sldId id="257" r:id="rS2"/></p:sldIdLst>
		</p:presentation>`),
		"ppt/_rels/presentation.xml.rels": []byte(`<?xml version="1.0"?><Relationships>
			<Relationship Id="rS1" Target="slides/slide1.xml"/>
			<Relationship Id="rS2" Target="slides/slide2.xml"/>
		</Relationships>`),
		"ppt/theme/theme1.xml": []byte(`<?xml version="1.0"?><a:theme xmlns:a="http://schemas.openxmlformats.org/drawingml/2006/main"><a:themeElements><a:clrScheme name="DarkDeck">
			<a:dk1><a:srgbClr val="0F172A"/></a:dk1>
			<a:lt1><a:srgbClr val="F8FAFC"/></a:lt1>
			<a:accent1><a:srgbClr val="3B82F6"/></a:accent1>
			<a:accent2><a:srgbClr val="10B981"/></a:accent2>
		</a:clrScheme></a:themeElements></a:theme>`),
		"ppt/slideMasters/_rels/slideMaster1.xml.rels": []byte(`<?xml version="1.0"?><Relationships><Relationship Id="rTh" Target="../theme/theme1.xml"/></Relationships>`),
		"ppt/slideMasters/slideMaster1.xml": []byte(`<?xml version="1.0"?><p:sldMaster xmlns:p="http://schemas.openxmlformats.org/presentationml/2006/main" xmlns:a="http://schemas.openxmlformats.org/drawingml/2006/main">
			<p:cSld>
				<p:bg><p:bgPr><a:solidFill><a:schemeClr val="dk1"/></a:solidFill></p:bgPr></p:bg>
				<p:spTree>
					<p:sp><p:spPr><a:xfrm><a:off x="0" y="0"/><a:ext cx="12192000" cy="342900"/></a:xfrm><a:solidFill><a:schemeClr val="accent1"/></a:solidFill></p:spPr></p:sp>
					<p:sp><p:nvSpPr><p:nvPr><p:ph type="title"/></p:nvPr></p:nvSpPr><p:spPr><a:xfrm><a:off x="609600" y="685800"/><a:ext cx="10972800" cy="1028700"/></a:xfrm></p:spPr><p:txBody><a:p><a:r><a:t>母版提示不得泄漏</a:t></a:r></a:p></p:txBody></p:sp>
				</p:spTree>
			</p:cSld>
			<p:clrMap bg1="lt1" tx1="dk1" bg2="lt2" tx2="dk2" accent1="accent1" accent2="accent2"/>
			<p:txStyles><p:titleStyle><a:lvl1pPr algn="ctr"><a:defRPr sz="3600" b="1"/></a:lvl1pPr></p:titleStyle></p:txStyles>
		</p:sldMaster>`),
		"ppt/slideLayouts/_rels/slideLayout1.xml.rels": []byte(`<?xml version="1.0"?><Relationships><Relationship Id="rM1" Target="../slideMasters/slideMaster1.xml"/></Relationships>`),
		"ppt/slideLayouts/slideLayout1.xml": []byte(`<?xml version="1.0"?><p:sldLayout xmlns:p="http://schemas.openxmlformats.org/presentationml/2006/main" xmlns:a="http://schemas.openxmlformats.org/drawingml/2006/main">
			<p:cSld><p:spTree>
				<p:sp><p:nvSpPr><p:nvPr><p:ph type="body" idx="1"/></p:nvPr></p:nvSpPr><p:spPr><a:xfrm><a:off x="609600" y="2057400"/><a:ext cx="5486400" cy="3429000"/></a:xfrm></p:spPr><p:txBody><a:p><a:r><a:t>版式占位提示不泄漏</a:t></a:r></a:p></p:txBody></p:sp>
			</p:spTree></p:cSld>
		</p:sldLayout>`),
		"ppt/slides/_rels/slide1.xml.rels": []byte(`<?xml version="1.0"?><Relationships>
			<Relationship Id="rLay" Target="../slideLayouts/slideLayout1.xml"/>
			<Relationship Id="rImg" Target="../media/hero.png"/>
			<Relationship Id="rNote" Target="../notesSlides/notesSlide1.xml"/>
		</Relationships>`),
		"ppt/slides/_rels/slide2.xml.rels": []byte(`<?xml version="1.0"?><Relationships>
			<Relationship Id="rLay" Target="../slideLayouts/slideLayout1.xml"/>
			<Relationship Id="rBg" Target="../media/bg.png"/>
		</Relationships>`),
		"ppt/media/hero.png":              png,
		"ppt/media/bg.png":                png,
		"ppt/notesSlides/notesSlide1.xml": []byte(`<?xml version="1.0"?><p:notes xmlns:p="http://schemas.openxmlformats.org/presentationml/2006/main" xmlns:a="http://schemas.openxmlformats.org/drawingml/2006/main"><a:p><a:r><a:t>演讲提示要点</a:t></a:r></a:p></p:notes>`),
		"ppt/slides/slide1.xml": []byte(`<?xml version="1.0"?><p:sld xmlns:p="http://schemas.openxmlformats.org/presentationml/2006/main" xmlns:a="http://schemas.openxmlformats.org/drawingml/2006/main" xmlns:r="http://schemas.openxmlformats.org/officeDocument/2006/relationships"><p:cSld><p:spTree>
			<p:sp><p:nvSpPr><p:nvPr><p:ph type="title"/></p:nvPr></p:nvSpPr><p:txBody><a:p><a:r><a:t>年度技术路线</a:t></a:r></a:p></p:txBody></p:sp>
			<p:sp><p:nvSpPr><p:nvPr><p:ph type="body" idx="1"/></p:nvPr></p:nvSpPr><p:txBody>
				<a:p><a:pPr><a:buAutoNum type="arabicPeriod"/></a:pPr><a:r><a:t>里程碑一</a:t></a:r></a:p>
				<a:p><a:pPr><a:buAutoNum type="arabicPeriod"/></a:pPr><a:r><a:t>里程碑二</a:t></a:r></a:p>
			</p:txBody></p:sp>
			<p:grpSp>
				<p:grpSpPr><a:xfrm><a:off x="6096000" y="2057400"/><a:ext cx="4876800" cy="2743200"/><a:chOff x="0" y="0"/><a:chExt cx="1000" cy="1000"/></a:xfrm></p:grpSpPr>
				<p:sp>
					<p:spPr>
						<a:xfrm><a:off x="250" y="250"/><a:ext cx="500" cy="500"/></a:xfrm>
						<a:prstGeom prst="roundRect"/>
						<a:solidFill><a:schemeClr val="accent2"/></a:solidFill>
						<a:ln w="25400"><a:solidFill><a:srgbClr val="FFFFFF"/></a:solidFill><a:prstDash val="dash"/></a:ln>
					</p:spPr>
					<p:txBody><a:bodyPr anchor="ctr"/><a:p><a:r><a:rPr sz="2000"/><a:t>组合内卡片</a:t></a:r></a:p></p:txBody>
				</p:sp>
			</p:grpSp>
			<p:pic>
				<p:blipFill><a:blip r:embed="rImg"/></p:blipFill>
				<p:spPr><a:xfrm><a:off x="9144000" y="685800"/><a:ext cx="2438400" cy="1371600"/></a:xfrm></p:spPr>
			</p:pic>
			<p:graphicFrame>
				<p:xfrm><a:off x="609600" y="5486400"/><a:ext cx="10972800" cy="1028700"/></p:xfrm>
				<a:graphic><a:graphicData><a:tbl>
					<a:tblGrid><a:gridCol w="5000"/><a:gridCol w:w="5000"/></a:tblGrid>
					<a:tr><a:tc gridSpan="2"><a:tcPr><a:solidFill><a:srgbClr val="1E293B"/></a:solidFill></a:tcPr><a:txBody><a:p><a:r><a:t>合并汇总列</a:t></a:r></a:p></a:txBody></a:tc><a:tc hMerge="1"/></a:tr>
				</a:tbl></a:graphicData></a:graphic>
			</p:graphicFrame>
		</p:spTree></p:cSld></p:sld>`),
		"ppt/slides/slide2.xml": []byte(`<?xml version="1.0"?><p:sld xmlns:p="http://schemas.openxmlformats.org/presentationml/2006/main" xmlns:a="http://schemas.openxmlformats.org/drawingml/2006/main" xmlns:r="http://schemas.openxmlformats.org/officeDocument/2006/relationships" xmlns:mc="http://schemas.openxmlformats.org/markup-compatibility/2006">
			<p:cSld>
				<p:bg><p:bgPr><a:blipFill><a:blip r:embed="rBg"/></a:blipFill></p:bgPr></p:bg>
				<p:spTree>
					<p:sp>
						<p:nvSpPr><p:cNvSpPr txBox="1"/></p:nvSpPr>
						<p:spPr><a:xfrm><a:off x="1219200" y="1371600"/><a:ext cx="6096000" cy="1371600"/></a:xfrm></p:spPr>
						<p:style><a:fillRef idx="1"><a:schemeClr val="accent1"/></a:fillRef></p:style>
						<p:txBody><a:p><a:r><a:rPr><a:solidFill><a:schemeClr val="accent1"/></a:solidFill></a:rPr><a:t>覆盖色表文本框</a:t></a:r></a:p></p:txBody>
					</p:sp>
					<mc:AlternateContent><mc:Choice><p:sp><p:spPr><a:xfrm><a:off x="1219200" y="3429000"/><a:ext cx="3048000" cy="685800"/></a:xfrm></p:spPr><p:txBody><a:p><a:r><a:t>仅渲染一次</a:t></a:r></a:p></p:txBody></p:sp></mc:Choice><mc:Fallback><p:sp><p:txBody><a:p><a:r><a:t>回退重复项</a:t></a:r></a:p></p:txBody></p:sp></mc:Fallback></mc:AlternateContent>
				</p:spTree>
			</p:cSld>
			<p:clrMapOvr><a:overrideClrMapping accent1="accent2"/></p:clrMapOvr>
		</p:sld>`),
	})

	prev, err := ParseBytes(context.Background(), "roadmap.pptx", pptxRaw)
	if err != nil {
		t.Fatalf("ParseBytes roadmap.pptx failed: %v", err)
	}
	if prev.SlideCount != 2 {
		t.Fatalf("expected 2 slides, got %d", prev.SlideCount)
	}
	h := prev.HTML
	wants := []string{
		StrictHTMLCSP,
		`container-type:inline-size`,
		`background:#0F172A;color:#F8FAFC`,                     // 继承母版深色背景并切浅字
		`background:#3B82F6`,                                   // 母版顶部装饰色条
		`left:5.000%;top:10.000%;width:90.000%;height:15.000%`, // 标题继承母版占位符坐标
		`text-align:center`,                                    // 标题继承母版居中对齐
		`年度技术路线`,
		`<span class="slide-bullet">1.</span>`, // 有序列表编号
		`<span class="slide-bullet">2.</span>`,
		`left:60.000%;top:40.000%;width:20.000%;height:20.000%`, // 组合形状内子块仿射投影精确坐标
		`border-radius:1.2cqw`,                                  // roundRect 圆角
		`dashed #FFFFFF`,                                        // 虚线描边
		`<td colspan="2" style="background-color:#1E293B`,       // 幻灯片合并表格
		`演讲提示要点`,
		`class="slide-bg-img"`, // 第 2 页图片背景
		`color:#10B981`,        // clrMapOvr 预提取将 accent1 重映射到 accent2
		`仅渲染一次`,
	}
	for _, want := range wants {
		if !strings.Contains(h, want) {
			t.Fatalf("pptx fidelity html missing %q\nhtml=%s", want, h)
		}
	}
	for _, forbidden := range []string{"母版提示不得泄漏", "版式占位提示不泄漏", "回退重复项", "<script"} {
		if strings.Contains(h, forbidden) {
			t.Fatalf("pptx fidelity html must not contain %q", forbidden)
		}
	}
}

func TestPPTLongDeckLazyRenderingAndBudget(t *testing.T) {
	png := samplePNGBytes()
	const slideTotal = 65
	files := map[string][]byte{
		"ppt/theme/theme1.xml":                         []byte(`<?xml version="1.0"?><a:theme xmlns:a="http://schemas.openxmlformats.org/drawingml/2006/main"><a:themeElements><a:clrScheme name="Std"><a:accent1><a:srgbClr val="2563EB"/></a:accent1></a:clrScheme></a:themeElements></a:theme>`),
		"ppt/slideMasters/_rels/slideMaster1.xml.rels": []byte(`<?xml version="1.0"?><Relationships><Relationship Id="rTh" Target="../theme/theme1.xml"/></Relationships>`),
		"ppt/slideMasters/slideMaster1.xml":            []byte(`<?xml version="1.0"?><p:sldMaster xmlns:p="http://schemas.openxmlformats.org/presentationml/2006/main" xmlns:a="http://schemas.openxmlformats.org/drawingml/2006/main"><p:cSld><p:bg><p:bgPr><a:solidFill><a:srgbClr val="FFFFFF"/></a:solidFill></p:bgPr></p:cSld></p:sldMaster>`),
		"ppt/slideLayouts/_rels/slideLayout1.xml.rels": []byte(`<?xml version="1.0"?><Relationships><Relationship Id="rM1" Target="../slideMasters/slideMaster1.xml"/></Relationships>`),
		"ppt/slideLayouts/slideLayout1.xml":            []byte(`<?xml version="1.0"?><p:sldLayout xmlns:p="http://schemas.openxmlformats.org/presentationml/2006/main" xmlns:a="http://schemas.openxmlformats.org/drawingml/2006/main"><p:cSld><p:spTree/></p:cSld></p:sldLayout>`),
		"ppt/media/shared.png":                         png,
	}
	var presIDs, presRels strings.Builder
	for i := 1; i <= slideTotal; i++ {
		fmt.Fprintf(&presIDs, `<p:sldId id="%d" r:id="rS%d"/>`, 255+i, i)
		fmt.Fprintf(&presRels, `<Relationship Id="rS%d" Target="slides/slide%d.xml"/>`, i, i)
		files[fmt.Sprintf("ppt/slides/_rels/slide%d.xml.rels", i)] = []byte(`<?xml version="1.0"?><Relationships>
			<Relationship Id="rLay" Target="../slideLayouts/slideLayout1.xml"/>
			<Relationship Id="rPic" Target="../media/shared.png"/>
		</Relationships>`)
		files[fmt.Sprintf("ppt/slides/slide%d.xml", i)] = []byte(fmt.Sprintf(`<?xml version="1.0"?><p:sld xmlns:p="http://schemas.openxmlformats.org/presentationml/2006/main" xmlns:a="http://schemas.openxmlformats.org/drawingml/2006/main" xmlns:r="http://schemas.openxmlformats.org/officeDocument/2006/relationships"><p:cSld><p:spTree>
			<p:sp><p:spPr><a:xfrm><a:off x="609600" y="685800"/><a:ext cx="9144000" cy="1028700"/></a:xfrm></p:spPr><p:txBody><a:p><a:r><a:t>第 %d 页标题</a:t></a:r></a:p></p:txBody></p:sp>
			<p:pic><p:blipFill><a:blip r:embed="rPic"/></p:blipFill><p:spPr><a:xfrm><a:off x="609600" y="2057400"/><a:ext cx="3048000" cy="2057400"/></a:xfrm></p:spPr></p:pic>
		</p:spTree></p:cSld></p:sld>`, i))
	}
	files["ppt/presentation.xml"] = []byte(`<?xml version="1.0"?><p:presentation xmlns:p="http://schemas.openxmlformats.org/presentationml/2006/main" xmlns:r="http://schemas.openxmlformats.org/officeDocument/2006/relationships"><p:sldSz cx="12192000" cy="6858000"/><p:sldIdLst>` + presIDs.String() + `</p:sldIdLst></p:presentation>`)
	files["ppt/_rels/presentation.xml.rels"] = []byte(`<?xml version="1.0"?><Relationships>` + presRels.String() + `</Relationships>`)

	prev, err := ParseBytes(context.Background(), "long-deck.pptx", buildTestZip(t, files))
	if err != nil {
		t.Fatalf("ParseBytes 65-slide pptx failed: %v", err)
	}
	if prev.SlideCount != slideTotal {
		t.Fatalf("expected SlideCount=%d, got %d", slideTotal, prev.SlideCount)
	}
	h := prev.HTML
	// 保持纯离线无脚本沙箱与 CSS 视口懒渲染规则。
	if !strings.Contains(h, StrictHTMLCSP) || strings.Contains(h, "<script") {
		t.Fatalf("长 PPT 必须维持无脚本严格 CSP 沙箱")
	}
	if !strings.Contains(h, "content-visibility:auto") {
		t.Fatalf("长 PPT 必须启用 content-visibility:auto 按视口懒渲染")
	}
	// 前 3 页首屏立即渲染，第 4..65 页共 62 页启用 slide-lazy + contain-intrinsic-size + loading="lazy"。
	if !strings.Contains(h, `<section class="slide-wrap" data-slide="1">`) || !strings.Contains(h, `<section class="slide-wrap" data-slide="3">`) {
		t.Fatalf("前 3 页应首屏即时渲染（不带 slide-lazy）")
	}
	lazyCount := strings.Count(h, `class="slide-wrap slide-lazy"`)
	if lazyCount != slideTotal-ppt.EagerSlides {
		t.Fatalf("期望 %d 页启用按视口懒渲染，实际=%d", slideTotal-ppt.EagerSlides, lazyCount)
	}
	if !strings.Contains(h, `contain-intrinsic-size:auto 820px`) {
		t.Fatalf("懒渲染幻灯片必须携带 contain-intrinsic-size 防滚动条跳动")
	}
	if lazyImgs := strings.Count(h, `loading="lazy" decoding="async"`); lazyImgs != slideTotal-ppt.EagerSlides {
		t.Fatalf("期望 %d 张非首屏图片启用 loading=lazy，实际=%d", slideTotal-ppt.EagerSlides, lazyImgs)
	}
	if !strings.Contains(h, "第 65 页标题") {
		t.Fatalf("末页内容缺失")
	}
}

func buildLargeOpaquePNG(t *testing.T, w, h int) []byte {
	t.Helper()
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	var seed uint32 = 0x9E3779B9
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			seed ^= seed << 13
			seed ^= seed >> 17
			seed ^= seed << 5
			img.SetRGBA(x, y, color.RGBA{
				R: uint8(seed),
				G: uint8(seed >> 8),
				B: uint8(seed >> 16),
				A: 255,
			})
		}
	}
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		t.Fatalf("encode png: %v", err)
	}
	return buf.Bytes()
}

func TestWordAndPPTImageCompressionAndOmittedPlaceholder(t *testing.T) {
	largePNG := buildLargeOpaquePNG(t, 1800, 1200)
	if len(largePNG) <= ooxml.InlineImgCompressThreshold {
		t.Fatalf("测试样本 PNG 应大于压缩阈值，got=%d", len(largePNG))
	}

	docxRaw := buildTestZip(t, map[string][]byte{
		"word/_rels/document.xml.rels": []byte(`<?xml version="1.0"?><Relationships>
			<Relationship Id="rBig" Target="media/photo.png"/>
			<Relationship Id="rEmf" Target="media/vector.emf"/>
		</Relationships>`),
		"word/media/photo.png":  largePNG,
		"word/media/vector.emf": []byte("emf-binary"),
		"word/document.xml": []byte(`<?xml version="1.0"?><w:document xmlns:w="http://schemas.openxmlformats.org/wordprocessingml/2006/main" xmlns:r="http://schemas.openxmlformats.org/officeDocument/2006/relationships" xmlns:a="http://schemas.openxmlformats.org/drawingml/2006/main"><w:body>
			<w:p><w:r><a:blip r:embed="rBig"/></w:r></w:p>
			<w:p><w:r><a:blip r:embed="rEmf"/></w:r></w:p>
		</w:body></w:document>`),
	})

	prev, err := ParseBytes(context.Background(), "images.docx", docxRaw)
	if err != nil {
		t.Fatalf("ParseBytes images.docx failed: %v", err)
	}
	if !strings.Contains(prev.HTML, "data:image/jpeg;base64,") {
		t.Fatalf("不透明大 PNG 应自动降采样并压缩为 JPEG data URI，len(raw)=%d", len(largePNG))
	}
	if len(prev.HTML) >= len(largePNG) {
		t.Fatalf("压缩后的整份 HTML (%d) 应明显小于未压缩大图 (%d)", len(prev.HTML), len(largePNG))
	}
	if !strings.Contains(prev.HTML, "doc-img-omitted") || !strings.Contains(prev.HTML, "EMF") {
		t.Fatalf("不支持的 EMF 图片应显示显式占位提示，html=%s", prev.HTML)
	}
}

func TestPPTVectorShapesArrowsSmartArtAndCharts(t *testing.T) {
	pptxRaw := buildTestZip(t, map[string][]byte{
		"ppt/presentation.xml": []byte(`<?xml version="1.0"?><p:presentation xmlns:p="http://schemas.openxmlformats.org/presentationml/2006/main" xmlns:r="http://schemas.openxmlformats.org/officeDocument/2006/relationships">
			<p:sldSz cx="12192000" cy="6858000"/>
			<p:sldIdLst><p:sldId id="256" r:id="rS1"/></p:sldIdLst>
		</p:presentation>`),
		"ppt/_rels/presentation.xml.rels": []byte(`<?xml version="1.0"?><Relationships><Relationship Id="rS1" Target="slides/slide1.xml"/></Relationships>`),
		"ppt/slides/_rels/slide1.xml.rels": []byte(`<?xml version="1.0"?><Relationships>
			<Relationship Id="rChart1" Target="../charts/chart1.xml"/>
			<Relationship Id="rData1" Target="../diagrams/data1.xml"/>
			<Relationship Id="rDraw1" Target="../diagrams/drawing1.xml"/>
			<Relationship Id="rData2" Target="../diagrams/data2.xml"/>
		</Relationships>`),
		"ppt/charts/chart1.xml": []byte(`<?xml version="1.0"?><c:chartSpace xmlns:c="http://schemas.openxmlformats.org/drawingml/2006/chart" xmlns:a="http://schemas.openxmlformats.org/drawingml/2006/main">
			<c:chart>
				<c:title><c:tx><c:rich><a:p><a:r><a:t>季度营收对比</a:t></a:r></a:p></c:rich></c:tx></c:title>
				<c:plotArea><c:barChart>
					<c:ser>
						<c:tx><c:strRef><c:strCache><c:pt idx="0"><c:v>2025</c:v></c:pt></c:strCache></c:strRef></c:tx>
						<c:cat><c:strRef><c:strCache><c:pt idx="0"><c:v>Q1</c:v></c:pt><c:pt idx="1"><c:v>Q2</c:v></c:pt></c:strCache></c:strRef></c:cat>
						<c:val><c:numRef><c:numCache><c:pt idx="0"><c:v>120</c:v></c:pt><c:pt idx="1"><c:v>180</c:v></c:pt></c:numCache></c:numRef></c:val>
					</c:ser>
				</c:barChart></c:plotArea>
			</c:chart>
		</c:chartSpace>`),
		"ppt/diagrams/drawing1.xml": []byte(`<?xml version="1.0"?><dsp:drawing xmlns:dsp="http://schemas.microsoft.com/office/drawing/2008/diagram" xmlns:a="http://schemas.openxmlformats.org/drawingml/2006/main">
			<dsp:spTree>
				<dsp:sp>
					<dsp:spPr><a:xfrm><a:off x="0" y="0"/><a:ext cx="1000" cy="500"/></a:xfrm><a:prstGeom prst="hexagon"/><a:solidFill><a:srgbClr val="2563EB"/></a:solidFill></dsp:spPr>
					<dsp:txBody><a:p><a:r><a:t>预排版SmartArt节点</a:t></a:r></a:p></dsp:txBody>
				</dsp:sp>
			</dsp:spTree>
		</dsp:drawing>`),
		"ppt/diagrams/data2.xml": []byte(`<?xml version="1.0"?><dgm:dataModel xmlns:dgm="http://schemas.openxmlformats.org/drawingml/2006/diagram" xmlns:a="http://schemas.openxmlformats.org/drawingml/2006/main">
			<dgm:ptLst>
				<dgm:pt modelId="1" type="node"><dgm:t><a:p><a:r><a:t>需求评审</a:t></a:r></a:p></dgm:t></dgm:pt>
				<dgm:pt modelId="2" type="node"><dgm:t><a:p><a:r><a:t>灰度发布</a:t></a:r></a:p></dgm:t></dgm:pt>
			</dgm:ptLst>
		</dgm:dataModel>`),
		"ppt/slides/slide1.xml": []byte(`<?xml version="1.0"?><p:sld xmlns:p="http://schemas.openxmlformats.org/presentationml/2006/main" xmlns:a="http://schemas.openxmlformats.org/drawingml/2006/main" xmlns:r="http://schemas.openxmlformats.org/officeDocument/2006/relationships" xmlns:c="http://schemas.openxmlformats.org/drawingml/2006/chart" xmlns:dgm="http://schemas.openxmlformats.org/drawingml/2006/diagram"><p:cSld><p:spTree>
			<p:sp>
				<p:spPr>
					<a:xfrm><a:off x="600000" y="600000"/><a:ext cx="2400000" cy="900000"/></a:xfrm>
					<a:prstGeom prst="rightArrow"/>
					<a:solidFill><a:srgbClr val="10B981"/></a:solidFill>
				</p:spPr>
				<p:txBody><a:p><a:r><a:t>推进箭头</a:t></a:r></a:p></p:txBody>
			</p:sp>
			<p:cxnSp>
				<p:spPr>
					<a:xfrm flipH="1" flipV="1"><a:off x="3200000" y="600000"/><a:ext cx="1800000" cy="900000"/></a:xfrm>
					<a:ln w="25400"><a:solidFill><a:srgbClr val="F59E0B"/></a:solidFill><a:tailEnd type="triangle"/></a:ln>
				</p:spPr>
			</p:cxnSp>
			<p:graphicFrame>
				<p:xfrm><a:off x="600000" y="1800000"/><a:ext cx="5000000" cy="3000000"/></p:xfrm>
				<a:graphic><a:graphicData><c:chart r:id="rChart1"/></a:graphicData></a:graphic>
			</p:graphicFrame>
			<p:graphicFrame>
				<p:xfrm><a:off x="6000000" y="1800000"/><a:ext cx="5000000" cy="1800000"/></p:xfrm>
				<a:graphic><a:graphicData><dgm:relIds r:dm="rData1"/></a:graphicData></a:graphic>
			</p:graphicFrame>
			<p:graphicFrame>
				<p:xfrm><a:off x="6000000" y="4000000"/><a:ext cx="5000000" cy="1800000"/></p:xfrm>
				<a:graphic><a:graphicData><dgm:relIds r:dm="rData2"/></a:graphicData></a:graphic>
			</p:graphicFrame>
		</p:spTree></p:cSld></p:sld>`),
	})

	prev, err := ParseBytes(context.Background(), "rich-visuals.pptx", pptxRaw)
	if err != nil {
		t.Fatalf("ParseBytes rich-visuals.pptx failed: %v", err)
	}
	h := prev.HTML
	for _, want := range []string{
		StrictHTMLCSP,
		`class="slide-geom-svg"`,
		`推进箭头`,
		`class="slide-el slide-line-svg"`,
		`transform:scaleX(-1) scaleY(-1)`,
		`<line x1="0.0" y1="0.0" x2="100.0" y2="100.0"`,
		`<polygon points=`,
		`季度营收对比`,
		`class="slide-chart-svg"`,
		`fill="#`,
		`Q1`,
		`Q2`,
		`预排版SmartArt节点`,
		`class="slide-el slide-smartart"`,
		`需求评审`,
		`灰度发布`,
	} {
		if !strings.Contains(h, want) {
			t.Fatalf("pptx rich visual html missing %q\nhtml=%s", want, h)
		}
	}
	if strings.Contains(h, "<script") {
		t.Fatal("静态 SVG 输出绝不能包含 <script>")
	}
}
