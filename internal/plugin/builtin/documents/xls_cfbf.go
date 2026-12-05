// xls_cfbf.go 实现纯 Go Compound File Binary Format（OLE2 / CFBF）容器只读解析，供旧版 .xls 工作簿提取 Workbook 流。
package documents

import (
	"bytes"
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

func openCFBF(raw []byte) (*cfbfReader, error) {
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
		data:        raw,
		sectorSize:  1 << sectorShift,
		miniSecSize: 1 << miniShift,
		miniCutoff:  binary.LittleEndian.Uint32(raw[56:60]),
	}
	if r.miniCutoff == 0 {
		r.miniCutoff = 4096
	}

	numFATSect := int(binary.LittleEndian.Uint32(raw[44:48]))
	firstDirSect := binary.LittleEndian.Uint32(raw[48:52])
	firstMiniFATSect := binary.LittleEndian.Uint32(raw[60:64])
	numMiniFATSect := int(binary.LittleEndian.Uint32(raw[64:68]))
	firstDIFATSect := binary.LittleEndian.Uint32(raw[68:72])
	numDIFATSect := int(binary.LittleEndian.Uint32(raw[72:76]))

	if numFATSect <= 0 || numFATSect > 131072 {
		return nil, errors.New("CFBF 文件分配表大小异常")
	}

	// 1. 收集 DIFAT 中的全部 FAT 扇区号（头部 109 项 + 外部 DIFAT 链）。
	fatSectors := make([]uint32, 0, numFATSect)
	for i := 0; i < 109 && len(fatSectors) < numFATSect; i++ {
		s := binary.LittleEndian.Uint32(raw[76+i*4 : 80+i*4])
		if s == cfbfFreeSect || s == cfbfEndOfChain {
			break
		}
		fatSectors = append(fatSectors, s)
	}
	difatSect := firstDIFATSect
	for step := 0; step < numDIFATSect && len(fatSectors) < numFATSect && difatSect <= cfbfMaxRegSect; step++ {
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
			fatSectors = append(fatSectors, s)
		}
		difatSect = binary.LittleEndian.Uint32(sec[entriesPerSect*4 : entriesPerSect*4+4])
	}

	// 2. 构建完整 FAT 链。
	perSect := r.sectorSize / 4
	r.fat = make([]uint32, 0, len(fatSectors)*perSect)
	for _, fs := range fatSectors {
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

type sstCursor struct {
	chunks [][]byte
	ci     int
	off    int
}

func (c *sstCursor) nextChunk() bool {
	for c.ci < len(c.chunks) && c.off >= len(c.chunks[c.ci]) {
		c.ci++
		c.off = 0
	}
	return c.ci < len(c.chunks)
}

func (c *sstCursor) readByte() (byte, bool) {
	if !c.nextChunk() {
		return 0, false
	}
	b := c.chunks[c.ci][c.off]
	c.off++
	return b, true
}

func (c *sstCursor) readUint16() (uint16, bool) {
	b0, ok0 := c.readByte()
	b1, ok1 := c.readByte()
	return uint16(b0) | uint16(b1)<<8, ok0 && ok1
}

func (c *sstCursor) readUint32() (uint32, bool) {
	lo, ok0 := c.readUint16()
	hi, ok1 := c.readUint16()
	return uint32(lo) | uint32(hi)<<16, ok0 && ok1
}

func (c *sstCursor) skip(n int) bool {
	for n > 0 {
		if !c.nextChunk() {
			return false
		}
		step := min(n, len(c.chunks[c.ci])-c.off)
		c.off += step
		n -= step
	}
	return true
}

func (c *sstCursor) readChars(n int, highByte bool) (string, bool) {
	var sb strings.Builder
	sb.Grow(n)
	for rem := n; rem > 0; {
		if c.ci < len(c.chunks) && c.off >= len(c.chunks[c.ci]) {
			c.ci++
			c.off = 0
			if c.ci >= len(c.chunks) || len(c.chunks[c.ci]) == 0 {
				return sb.String(), false
			}
			highByte = c.chunks[c.ci][0]&0x01 != 0
			c.off = 1
		}
		if c.ci >= len(c.chunks) {
			return sb.String(), false
		}
		avail := len(c.chunks[c.ci]) - c.off
		if highByte {
			chars := min(rem, avail/2)
			if chars == 0 {
				return sb.String(), false
			}
			sb.WriteString(decodeUTF16LE(c.chunks[c.ci][c.off : c.off+chars*2]))
			c.off += chars * 2
			rem -= chars
		} else {
			chars := min(rem, avail)
			sb.WriteString(decodeLatin1(c.chunks[c.ci][c.off : c.off+chars]))
			c.off += chars
			rem -= chars
		}
	}
	return sb.String(), true
}
