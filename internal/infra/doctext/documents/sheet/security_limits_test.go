// security_limits_test.go 验证 CFBF 容器防循环与 BIFF8 SST/公式字符串预算上限边界。
package sheet

import (
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"strings"
	"testing"
	"time"

	"plume/internal/infra/doctext/documents/ooxml"
)

func TestCFBFMaliciousDIFATAndFATCapacityBlockedFast(t *testing.T) {
	// 构造 2KB 恶意 CFBF：numFATSect=131072、numDIFATSect=0x7FFFFFFF、DIFAT 自循环。
	raw := make([]byte, 2048)
	copy(raw[0:8], cfbfMagic)
	binary.LittleEndian.PutUint16(raw[26:28], 3)
	binary.LittleEndian.PutUint16(raw[30:32], 9) // 512B sector
	binary.LittleEndian.PutUint16(raw[32:34], 6)
	binary.LittleEndian.PutUint32(raw[44:48], 131072) // 恶意大 numFATSect
	binary.LittleEndian.PutUint32(raw[48:52], 0)
	binary.LittleEndian.PutUint32(raw[56:60], 4096)
	binary.LittleEndian.PutUint32(raw[68:72], 0)          // firstDIFATSect = 0
	binary.LittleEndian.PutUint32(raw[72:76], 0x7FFFFFFF) // 恶意大 numDIFATSect
	for i := 0; i < 109; i++ {
		binary.LittleEndian.PutUint32(raw[76+i*4:80+i*4], 0)
	}
	// Sector 0 DIFAT 自指向 0 形成环。
	binary.LittleEndian.PutUint32(raw[512+127*4:512+128*4], 0)

	start := time.Now()
	if _, err := openCFBF(context.Background(), raw); err == nil {
		t.Fatal("恶意超容 numFATSect/numDIFATSect 的 CFBF 必须被拒绝")
	}
	if time.Since(start) > time.Second {
		t.Fatalf("恶意 CFBF 拦截耗时过长：%v", time.Since(start))
	}

	// 构造合法 numFATSect=2 但 DIFAT 形成自环的 4KB CFBF。
	rawLoop := make([]byte, 4096)
	copy(rawLoop[0:8], cfbfMagic)
	binary.LittleEndian.PutUint16(rawLoop[26:28], 3)
	binary.LittleEndian.PutUint16(rawLoop[30:32], 9)
	binary.LittleEndian.PutUint16(rawLoop[32:34], 6)
	binary.LittleEndian.PutUint32(rawLoop[44:48], 2)
	binary.LittleEndian.PutUint32(rawLoop[68:72], 1) // DIFAT sector 1
	binary.LittleEndian.PutUint32(rawLoop[72:76], 3)
	for i := 0; i < 109; i++ {
		binary.LittleEndian.PutUint32(rawLoop[76+i*4:80+i*4], cfbfFreeSect)
	}
	// DIFAT sector 1 (offset 512*2): 所有项 free，末尾 next 指回自己 1 构成循环。
	for i := 0; i < 127; i++ {
		binary.LittleEndian.PutUint32(rawLoop[1024+i*4:1024+i*4+4], cfbfFreeSect)
	}
	binary.LittleEndian.PutUint32(rawLoop[1024+127*4:1024+128*4], 1)
	if _, err := openCFBF(context.Background(), rawLoop); err == nil || !strings.Contains(err.Error(), "循环") {
		t.Fatalf("DIFAT 循环引用必须报错，got=%v", err)
	}
}

func TestBIFF8SSTCancelAndFormulaStringBudget(t *testing.T) {
	canceledCtx, cancel := context.WithCancel(context.Background())
	cancel()
	var sst bytes.Buffer
	_ = binary.Write(&sst, binary.LittleEndian, uint32(1))
	_ = binary.Write(&sst, binary.LittleEndian, uint32(1))
	_ = binary.Write(&sst, binary.LittleEndian, uint16(1))
	sst.WriteByte(0)
	sst.WriteByte('a')
	if _, err := parseBIFF8SST(canceledCtx, [][]byte{sst.Bytes()}); err == nil {
		t.Fatal("parseBIFF8SST 必须在已取消 ctx 下立即返回错误")
	}

	// 构造带公式缓存字符串 (biffRecFormula + biffRecString) 且预算极小的 sheet 流，验证不吞 ErrOutputTooLarge。
	rec := func(id uint16, payload []byte) []byte {
		out := make([]byte, 4+len(payload))
		binary.LittleEndian.PutUint16(out[0:2], id)
		binary.LittleEndian.PutUint16(out[2:4], uint16(len(payload)))
		copy(out[4:], payload)
		return out
	}
	var sh bytes.Buffer
	sh.Write(rec(biffRecBOF, make([]byte, 16)))
	form := make([]byte, 16)
	form[6] = 0 // cached string
	form[12], form[13] = 0xFF, 0xFF
	sh.Write(rec(biffRecFormula, form))
	strVal := strings.Repeat("Z", 128)
	strRec := make([]byte, 3+len(strVal))
	binary.LittleEndian.PutUint16(strRec[0:2], uint16(len(strVal)))
	copy(strRec[3:], strVal)
	sh.Write(rec(biffRecString, strRec))
	sh.Write(rec(biffRecEOF, nil))
	if _, _, err := parseBIFF8Sheet(context.Background(), "S1", sh.Bytes(), nil, nil, 32); !errors.Is(err, ooxml.ErrOutputTooLarge) {
		t.Fatalf("biffRecString 超预算必须返回 ErrOutputTooLarge，不可吞错，got=%v", err)
	}
}
