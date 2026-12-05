// xls_cfbf.go 实现纯 Go Compound File Binary Format（OLE2 / CFBF）容器只读解析，供旧版 .xls 工作簿提取 Workbook 流。
package documents

import (
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"strings"
	"unicode/utf16"
)

var cfbfMagic = []byte{0xD0, 0xCF, 0x11, 0xE0, 0xA1, 0xB1, 0x1A, 0xE1}

const (
	cfbfEndOfChain uint32 = 0xFFFFFFFE
	cfbfFreeSect   uint32 = 0xFFFFFFFF
	cfbfMaxRegSect uint32 = 0xFFFFFFFA
)

type cfbfReader struct {
	ctx         context.Context
	data        []byte
	sectorSize  int
	miniSecSize int
	miniCutoff  uint32
	fat         []uint32
	miniFAT     []uint32
	miniStream  []byte
	dirEntries  []cfbfDirEntry
}

type cfbfDirEntry struct {
	name      string
	objType   byte
	startSect uint32
	size      uint64
}

func openCFBF(ctx context.Context, raw []byte) (*cfbfReader, error) {
	if err := checkCtx(ctx); err != nil {
		return nil, err
	}
	if len(raw) < 512 || !bytes.Equal(raw[:8], cfbfMagic) {
		return nil, errors.New("不是有效的旧版 Excel (.xls / CFBF) 文件")
	}
	majorVer := binary.LittleEndian.Uint16(raw[26:28])
	sectorShift := binary.LittleEndian.Uint16(raw[30:32])
	miniShift := binary.LittleEndian.Uint16(raw[32:34])
	if sectorShift < 9 || sectorShift > 12 || miniShift < 4 || miniShift > sectorShift {
		return nil, errors.New("不支持的 CFBF 扇区尺寸配置")
	}
	r := &cfbfReader{
		ctx:         ctx,
		data:        raw,
		sectorSize:  1 << sectorShift,
		miniSecSize: 1 << miniShift,
		miniCutoff:  binary.LittleEndian.Uint32(raw[56:60]),
	}
	if r.miniCutoff == 0 {
		r.miniCutoff = 4096
	}

	totalSectors := len(raw)/r.sectorSize - 1
	if totalSectors <= 0 {
		return nil, errors.New("CFBF 文件扇区数据不完整")
	}
	perSect := r.sectorSize / 4
	maxFATSectors := min(totalSectors, (totalSectors+perSect-1)/perSect+2)

	numFATSect := int(binary.LittleEndian.Uint32(raw[44:48]))
	firstDirSect := binary.LittleEndian.Uint32(raw[48:52])
	firstMiniFATSect := binary.LittleEndian.Uint32(raw[60:64])
	numMiniFATSect := int(binary.LittleEndian.Uint32(raw[64:68]))
	firstDIFATSect := binary.LittleEndian.Uint32(raw[68:72])
	numDIFATSect := int(binary.LittleEndian.Uint32(raw[72:76]))

	if numFATSect <= 0 || numFATSect > maxFATSectors {
		return nil, errors.New("CFBF 文件分配表大小异常")
	}
	if numDIFATSect < 0 || numDIFATSect > totalSectors {
		return nil, errors.New("CFBF DIFAT 扇区数超出文件容量")
	}

	// 1. 收集 DIFAT 中的全部 FAT 扇区号（头部 109 项 + 外部 DIFAT 链，严格去重防环与超限）。
	fatSectors := make([]uint32, 0, numFATSect)
	seenFATSect := make(map[uint32]bool, numFATSect)
	appendFATSect := func(s uint32) error {
		if seenFATSect[s] {
			return errors.New("CFBF FAT 扇区列表存在重复引用")
		}
		seenFATSect[s] = true
		fatSectors = append(fatSectors, s)
		return nil
	}
	for i := 0; i < 109 && len(fatSectors) < numFATSect; i++ {
		s := binary.LittleEndian.Uint32(raw[76+i*4 : 80+i*4])
		if s == cfbfFreeSect || s == cfbfEndOfChain {
			break
		}
		if err := appendFATSect(s); err != nil {
			return nil, err
		}
	}
	difatSect := firstDIFATSect
	visitedDIFAT := make(map[uint32]bool)
	for step := 0; step < numDIFATSect && len(fatSectors) < numFATSect && difatSect <= cfbfMaxRegSect; step++ {
		if err := checkCtx(ctx); err != nil {
			return nil, err
		}
		if visitedDIFAT[difatSect] {
			return nil, errors.New("CFBF DIFAT 扇区链存在循环引用")
		}
		visitedDIFAT[difatSect] = true
		sec, err := r.sectorBytes(difatSect)
		if err != nil {
			return nil, err
		}
		entriesPerSect := r.sectorSize/4 - 1
		for i := 0; i < entriesPerSect && len(fatSectors) < numFATSect; i++ {
			s := binary.LittleEndian.Uint32(sec[i*4 : i*4+4])
			if s == cfbfFreeSect || s == cfbfEndOfChain {
				break
			}
			if err := appendFATSect(s); err != nil {
				return nil, err
			}
		}
		difatSect = binary.LittleEndian.Uint32(sec[entriesPerSect*4 : entriesPerSect*4+4])
	}

	// 2. 构建完整 FAT 链，确保容量不超过文件实际扇区容量上界。
	if int64(len(fatSectors))*int64(perSect) > int64(totalSectors)+int64(perSect)*2 {
		return nil, errors.New("CFBF FAT 容量超出文件扇区上限")
	}
	r.fat = make([]uint32, 0, len(fatSectors)*perSect)
	for _, fs := range fatSectors {
		if err := checkCtx(ctx); err != nil {
			return nil, err
		}
		sec, err := r.sectorBytes(fs)
		if err != nil {
			return nil, err
		}
		for i := 0; i < perSect; i++ {
			r.fat = append(r.fat, binary.LittleEndian.Uint32(sec[i*4:i*4+4]))
		}
	}

	// 3. 读取目录流并解析目录项。
	dirBytes, err := r.readChain(firstDirSect, 4*1024*1024)
	if err != nil {
		return nil, fmt.Errorf("读取 CFBF 目录失败：%v", err)
	}
	for off := 0; off+128 <= len(dirBytes); off += 128 {
		ent := dirBytes[off : off+128]
		objType := ent[66]
		if objType == 0 {
			continue
		}
		nameBytes := int(binary.LittleEndian.Uint16(ent[64:66]))
		if nameBytes > 64 {
			nameBytes = 64
		}
		name := decodeUTF16LE(ent[:nameBytes])
		name = strings.TrimRight(name, "\x00")
		startSect := binary.LittleEndian.Uint32(ent[116:120])
		var size uint64
		if majorVer >= 4 {
			size = binary.LittleEndian.Uint64(ent[120:128])
		} else {
			size = uint64(binary.LittleEndian.Uint32(ent[120:124]))
		}
		r.dirEntries = append(r.dirEntries, cfbfDirEntry{
			name:      name,
			objType:   objType,
			startSect: startSect,
			size:      size,
		})
	}
	if len(r.dirEntries) == 0 {
		return nil, errors.New("CFBF 目录为空")
	}

	// 4. 若存在 MiniFAT 与根条目 MiniStream，则加载以支持小流读取。
	if firstMiniFATSect <= cfbfMaxRegSect && numMiniFATSect > 0 {
		if mfBytes, err := r.readChain(firstMiniFATSect, 4*1024*1024); err == nil {
			r.miniFAT = make([]uint32, len(mfBytes)/4)
			for i := range r.miniFAT {
				r.miniFAT[i] = binary.LittleEndian.Uint32(mfBytes[i*4 : i*4+4])
			}
		}
	}
	for _, e := range r.dirEntries {
		if e.objType == 5 && e.size > 0 && e.startSect <= cfbfMaxRegSect { // Root Storage
			limit := int64(min(e.size, uint64(MaxFileBytes)))
			if ms, err := r.readChain(e.startSect, limit); err == nil {
				if uint64(len(ms)) > e.size {
					ms = ms[:e.size]
				}
				r.miniStream = ms
			}
			break
		}
	}
	return r, nil
}

func (r *cfbfReader) sectorBytes(sect uint32) ([]byte, error) {
	off := int64(sect+1) * int64(r.sectorSize)
	if off < 512 || off+int64(r.sectorSize) > int64(len(r.data)) {
		return nil, errors.New("CFBF 扇区越界")
	}
	return r.data[off : off+int64(r.sectorSize)], nil
}

func (r *cfbfReader) readChain(start uint32, maxBytes int64) ([]byte, error) {
	if start == cfbfEndOfChain || start == cfbfFreeSect {
		return nil, nil
	}
	var out bytes.Buffer
	visited := make(map[uint32]bool)
	cur := start
	for cur <= cfbfMaxRegSect {
		if len(visited)&255 == 0 {
			if err := checkCtx(r.ctx); err != nil {
				return nil, err
			}
		}
		if visited[cur] {
			return nil, errors.New("CFBF 扇区链存在循环引用")
		}
		visited[cur] = true
		sec, err := r.sectorBytes(cur)
		if err != nil {
			return nil, err
		}
		if int64(out.Len()+len(sec)) > maxBytes+int64(r.sectorSize) {
			return nil, ErrOutputTooLarge
		}
		out.Write(sec)
		if int(cur) >= len(r.fat) {
			break
		}
		cur = r.fat[cur]
	}
	return out.Bytes(), nil
}

func (r *cfbfReader) readMiniChain(start uint32, size uint64) ([]byte, error) {
	var out bytes.Buffer
	visited := make(map[uint32]bool)
	cur := start
	for cur <= cfbfMaxRegSect && uint64(out.Len()) < size {
		if len(visited)&255 == 0 {
			if err := checkCtx(r.ctx); err != nil {
				return nil, err
			}
		}
		if visited[cur] {
			return nil, errors.New("CFBF MiniStream 扇区链存在循环")
		}
		visited[cur] = true
		off := int(cur) * r.miniSecSize
		if off < 0 || off+r.miniSecSize > len(r.miniStream) {
			return nil, errors.New("CFBF MiniStream 扇区越界")
		}
		out.Write(r.miniStream[off : off+r.miniSecSize])
		if int(cur) >= len(r.miniFAT) {
			break
		}
		cur = r.miniFAT[cur]
	}
	b := out.Bytes()
	if uint64(len(b)) > size {
		b = b[:size]
	}
	return b, nil
}

func (r *cfbfReader) readStreamByName(names ...string) ([]byte, string, error) {
	for _, target := range names {
		for _, e := range r.dirEntries {
			if e.objType != 2 { // Stream
				continue
			}
			if strings.EqualFold(e.name, target) {
				if e.size > uint64(MaxFileBytes) {
					return nil, "", ErrFileTooLarge
				}
				if e.size < uint64(r.miniCutoff) && len(r.miniStream) > 0 {
					b, err := r.readMiniChain(e.startSect, e.size)
					return b, e.name, err
				}
				b, err := r.readChain(e.startSect, int64(e.size))
				if err != nil {
					return nil, "", err
				}
				if uint64(len(b)) > e.size {
					b = b[:e.size]
				}
				return b, e.name, nil
			}
		}
	}
	return nil, "", errors.New("未找到 Excel 工作簿流（Workbook）")
}

func decodeUTF16LE(b []byte) string {
	n := len(b) / 2
	if n == 0 {
		return ""
	}
	u16 := make([]uint16, n)
	for i := 0; i < n; i++ {
		u16[i] = binary.LittleEndian.Uint16(b[i*2 : i*2+2])
	}
	return string(utf16.Decode(u16))
}

func decodeLatin1(b []byte) string {
	runes := make([]rune, len(b))
	for i, c := range b {
		runes[i] = rune(c)
	}
	return string(runes)
}

func readBIFF8String(b []byte, lenBytes int) string {
	if len(b) < lenBytes+1 {
		return ""
	}
	var cch int
	if lenBytes == 1 {
		cch = int(b[0])
	} else {
		cch = int(binary.LittleEndian.Uint16(b[0:2]))
	}
	flags := b[lenBytes]
	data := b[lenBytes+1:]
	if flags&0x01 != 0 {
		if len(data) < cch*2 {
			cch = len(data) / 2
		}
		return decodeUTF16LE(data[:cch*2])
	}
	if len(data) < cch {
		cch = len(data)
	}
	return decodeLatin1(data[:cch])
}
