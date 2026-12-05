// ssh_store_xlsx_test.go 验证加密主机库 CRUD/排序/密码隔离、密钥失效改名 .bad-<ts> 挪旁与纯 Go .xlsx 导出/导入公式行拦截。
package sshops

import (
	"archive/zip"
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestStoreEncryptedCRUDCorruptQuarantineAndSecretIsolation(t *testing.T) {
	dir := t.TempDir()
	now := time.Date(2026, 12, 5, 10, 0, 0, 0, time.UTC)
	st, err := openStoreWithClock(dir, func() time.Time { return now })
	if err != nil {
		t.Fatalf("OpenStore 失败: %v", err)
	}

	h1, err := st.Upsert(HostInput{
		Name: "alpha", Group: "prod", Address: "10.0.0.1", Port: 22, User: "ops", Password: "super-secret-password-1", Tags: []string{"web", "prod"},
	})
	if err != nil {
		t.Fatalf("Upsert h1 失败: %v", err)
	}
	h2, err := st.Upsert(HostInput{
		Name: "beta", Group: "prod", Address: "10.0.0.2", Port: 2222, User: "root", Password: "super-secret-password-2", Favorite: true,
	})
	if err != nil {
		t.Fatalf("Upsert h2 失败: %v", err)
	}
	_ = st.TouchConnected(h1.ID)

	// 1. 磁盘密文绝不含明文密码。
	rawVault, err := os.ReadFile(filepath.Join(dir, hostsVaultFilename))
	if err != nil {
		t.Fatalf("读取主机库文件失败: %v", err)
	}
	if strings.Contains(string(rawVault), "super-secret-password") {
		t.Fatal("主机库文件不得包含明文密码")
	}

	// 2. 对外 PublicHost JSON 不含密码字段。
	pubJSON, _ := json.Marshal(st.ListPublic("", ""))
	if strings.Contains(string(pubJSON), "super-secret-password") {
		t.Fatal("PublicHost 序列化结果不得泄露密码")
	}

	// 3. 排序：收藏优先（beta 排在 alpha 之前）。
	list := st.ListPublic("", "")
	if len(list) != 2 || list[0].ID != h2.ID || list[1].ID != h1.ID {
		t.Fatalf("收藏应排在首位，实际排序: %+v", list)
	}

	// 4. 编辑主机留空密码保持原密码不变。
	if _, err := st.Upsert(HostInput{
		ID: h1.ID, Name: "alpha-renamed", Group: "prod", Address: "10.0.0.1", Port: 22, User: "ops", Password: "",
	}); err != nil {
		t.Fatalf("留空密码更新失败: %v", err)
	}
	sec, ok := st.getSecretHost(h1.ID)
	if !ok || sec.Password != "super-secret-password-1" {
		t.Fatalf("留空密码应保留原密码，got=%q", sec.Password)
	}

	// 5. 模拟密钥失效/更换 vault.key -> 旧库改名 .bad-<ts> 挪旁并重开空库。
	keyPath := filepath.Join(dir, "vault.key")
	origKey, kerr := os.ReadFile(keyPath)
	if kerr != nil || len(origKey) == 0 {
		t.Fatalf("读取 vault.key 失败: len=%d err=%v", len(origKey), kerr)
	}
	mutKey := append([]byte(nil), origKey...)
	mutKey[0] ^= 0x01
	if err := os.WriteFile(keyPath, mutKey, 0o600); err != nil {
		t.Fatalf("改写 vault.key 失败: %v", err)
	}
	reopened, err := openStoreWithClock(dir, func() time.Time { return now.Add(time.Minute) })
	if err != nil {
		t.Fatalf("密钥失效后应重开空库而非报错: %v", err)
	}
	badPath := reopened.RecoveredFrom()
	if !strings.Contains(badPath, hostsVaultFilename+".bad-") {
		t.Fatalf("旧库应改名为 .bad-<ts> 挪旁，got=%q", badPath)
	}
	if _, err := os.Stat(badPath); err != nil {
		t.Fatalf("挪旁后的备份文件应存在: %v", err)
	}
	if got := reopened.ListPublic("", ""); len(got) != 0 {
		t.Fatalf("密钥失效挪旁后应重开空库，got=%d", len(got))
	}
}

func TestXLSXExportTemplateAndImportValidationWithFormulaBlocked(t *testing.T) {
	dir := t.TempDir()
	st, err := OpenStore(dir)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := st.Upsert(HostInput{
		Name: "existing", Address: "10.0.0.9", Port: 22, User: "root", Password: "pw",
	}); err != nil {
		t.Fatal(err)
	}

	// 1. 导出标准模板并验证可解压。
	tplPath := filepath.Join(dir, "ssh-template.xlsx")
	if err := ExportTemplate(tplPath); err != nil {
		t.Fatalf("ExportTemplate 失败: %v", err)
	}
	prevTpl, err := ParseImportXLSX(tplPath, st)
	if err != nil || len(prevTpl.Rows) != 1 || !prevTpl.Rows[0].Selectable {
		t.Fatalf("模板文件应可回读解析为 1 行合法示例: preview=%+v err=%v", prevTpl, err)
	}

	// 2. 构造含合法行、重复行、缺必填行、非法端口行与 XML <f> 公式行的测试工作簿。
	xlsxPath := filepath.Join(dir, "import-mixed.xlsx")
	if err := writeFormulaTestXLSX(xlsxPath); err != nil {
		t.Fatalf("构造测试 xlsx 失败: %v", err)
	}
	prev, err := ParseImportXLSX(xlsxPath, st)
	if err != nil {
		t.Fatalf("ParseImportXLSX 失败: %v", err)
	}
	if prev.ValidCount != 1 || prev.FormulaCount != 2 || prev.DuplicateCnt != 1 || prev.ErrorCount != 2 {
		t.Fatalf("导入校验计数不符合预期: %+v", prev)
	}
	for _, r := range prev.Rows {
		if r.HasFormula && (r.Selectable || r.Selected) {
			t.Fatalf("含公式行必须禁用勾选: %+v", r)
		}
	}

	// 即使恶意尝试将公式行强置 Selected=true，CommitImport 仍拒绝导入。
	for i := range prev.Rows {
		if prev.Rows[i].HasFormula {
			prev.Rows[i].Selected = true
		}
	}
	imported, skipped, err := CommitImport(st, prev)
	if err != nil {
		t.Fatalf("CommitImport 失败: %v", err)
	}
	if imported != 1 || skipped != 5 {
		t.Fatalf("CommitImport 期望导入 1 跳过 5，got imported=%d skipped=%d", imported, skipped)
	}
}

func writeFormulaTestXLSX(path string) error {
	baseBytes, err := BuildXLSXBytes([][]string{{"名称", "主机地址", "端口", "用户名", "密码", "分组", "标签", "备注"}})
	if err != nil {
		return err
	}
	zr, err := zip.NewReader(bytes.NewReader(baseBytes), int64(len(baseBytes)))
	if err != nil {
		return err
	}
	var out bytes.Buffer
	zw := zip.NewWriter(&out)
	customSheet := `<?xml version="1.0" encoding="UTF-8" standalone="yes"?>` +
		`<worksheet xmlns="http://schemas.openxmlformats.org/spreadsheetml/2006/main"><sheetData>` +
		`<row r="1"><c r="A1" t="inlineStr"><is><t>名称</t></is></c><c r="B1" t="inlineStr"><is><t>主机地址</t></is></c><c r="C1" t="inlineStr"><is><t>端口</t></is></c><c r="D1" t="inlineStr"><is><t>用户名</t></is></c><c r="E1" t="inlineStr"><is><t>密码</t></is></c></row>` +
		`<row r="2"><c r="A2" t="inlineStr"><is><t>ok-node</t></is></c><c r="B2" t="inlineStr"><is><t>10.1.1.1</t></is></c><c r="C2"><v>22</v></c><c r="D2" t="inlineStr"><is><t>ops</t></is></c><c r="E2" t="inlineStr"><is><t>pass1</t></is></c></row>` +
		`<row r="3"><c r="A3" t="inlineStr"><is><t>dup-node</t></is></c><c r="B3" t="inlineStr"><is><t>10.0.0.9</t></is></c><c r="C3"><v>22</v></c><c r="D3" t="inlineStr"><is><t>root</t></is></c><c r="E3" t="inlineStr"><is><t>pw</t></is></c></row>` +
		`<row r="4"><c r="A4" t="inlineStr"><is><t>bad-port</t></is></c><c r="B4" t="inlineStr"><is><t>10.1.1.2</t></is></c><c r="C4"><v>99999</v></c><c r="D4" t="inlineStr"><is><t>ops</t></is></c><c r="E4" t="inlineStr"><is><t>pw</t></is></c></row>` +
		`<row r="5"><c r="A5" t="inlineStr"><is><t>missing-pwd</t></is></c><c r="B5" t="inlineStr"><is><t>10.1.1.3</t></is></c><c r="C5"><v>22</v></c><c r="D5" t="inlineStr"><is><t>ops</t></is></c><c r="E5" t="inlineStr"><is><t></t></is></c></row>` +
		`<row r="6"><c r="A6" t="inlineStr"><is><t>xml-formula</t></is></c><c r="B6"><f>HYPERLINK("http://evil")</f><v>10.1.1.4</v></c><c r="C6"><v>22</v></c><c r="D6" t="inlineStr"><is><t>ops</t></is></c><c r="E6" t="inlineStr"><is><t>pw</t></is></c></row>` +
		`<row r="7"><c r="A7" t="inlineStr"><is><t>=CMD|calc</t></is></c><c r="B7" t="inlineStr"><is><t>10.1.1.5</t></is></c><c r="C7"><v>22</v></c><c r="D7" t="inlineStr"><is><t>ops</t></is></c><c r="E7" t="inlineStr"><is><t>pw</t></is></c></row>` +
		`</sheetData></worksheet>`

	for _, f := range zr.File {
		w, err := zw.Create(f.Name)
		if err != nil {
			return err
		}
		if f.Name == "xl/worksheets/sheet1.xml" {
			_, _ = w.Write([]byte(customSheet))
			continue
		}
		rc, err := f.Open()
		if err != nil {
			return err
		}
		_, _ = bytes.NewBuffer(nil).ReadFrom(rc)
		rc.Close()
		rc2, _ := f.Open()
		var buf bytes.Buffer
		_, _ = buf.ReadFrom(rc2)
		rc2.Close()
		_, _ = w.Write(buf.Bytes())
	}
	if err := zw.Close(); err != nil {
		return err
	}
	return os.WriteFile(path, out.Bytes(), 0o600)
}
