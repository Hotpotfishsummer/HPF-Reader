package booktext

import (
	"bytes"
	"encoding/binary"
	"fmt"
	"io"
	"regexp"

	"golang.org/x/text/encoding/charmap"
)

// ExtractMOBI 从无 DRM 的 MOBI / AZW3 (KF8) 电子书中抽取章节与段落。
//
// 支持：
//   - PalmDB 容器（BOOKMOBI / TEXtREAd）；
//   - 压缩方式：无压缩 (1)、PalmDOC LZ77 (2)、Huff/CDIC (17480)；
//   - MOBI6、Combo (MOBI6+KF8) 与纯 KF8 (AZW3)；
//   - 文本编码：UTF-8 (65001) 与 Windows-1252 (1252)；
//   - DRM 加密文件直接返回明确的 ErrUnsupportedFormat。
func ExtractMOBI(r io.ReaderAt, size int64) ([]Chapter, error) {
	pdb, err := parsePDB(r, size)
	if err != nil {
		return nil, err
	}

	rawHTML, encoding, err := extractMOBIHTML(pdb, 0)
	if err != nil {
		return nil, err
	}

	var text string
	switch encoding {
	case 1252:
		if decoded, decErr := charmap.Windows1252.NewDecoder().Bytes(rawHTML); decErr == nil {
			text = string(decoded)
		} else {
			text = string(rawHTML)
		}
	default:
		text = decodePlainText(rawHTML)
	}

	chapters := splitMOBIHTMLToChapters([]byte(text))
	if len(chapters) == 0 {
		return nil, fmt.Errorf("%w: no readable text in mobi/azw3", ErrMalformed)
	}
	return chapters, nil
}

type pdbFile struct {
	r       io.ReaderAt
	size    int64
	offsets []uint32
}

func parsePDB(r io.ReaderAt, size int64) (*pdbFile, error) {
	if size < 78 {
		return nil, fmt.Errorf("%w: file too small for PalmDB header", ErrMalformed)
	}
	var hdr [78]byte
	if _, err := r.ReadAt(hdr[:], 0); err != nil {
		return nil, fmt.Errorf("%w: read PalmDB header: %v", ErrMalformed, err)
	}
	ident := string(hdr[60:68])
	if ident != "BOOKMOBI" && ident != "TEXtREAd" {
		return nil, fmt.Errorf("%w: invalid PalmDB type %q (expected BOOKMOBI)", ErrMalformed, ident)
	}
	numRecords := int(binary.BigEndian.Uint16(hdr[76:78]))
	if numRecords <= 0 || int64(78+numRecords*8) > size {
		return nil, fmt.Errorf("%w: invalid PalmDB record count %d", ErrMalformed, numRecords)
	}
	tableBuf := make([]byte, numRecords*8)
	if _, err := r.ReadAt(tableBuf, 78); err != nil {
		return nil, fmt.Errorf("%w: read PalmDB record table: %v", ErrMalformed, err)
	}
	offsets := make([]uint32, numRecords)
	for i := 0; i < numRecords; i++ {
		offsets[i] = binary.BigEndian.Uint32(tableBuf[i*8 : i*8+4])
	}
	return &pdbFile{r: r, size: size, offsets: offsets}, nil
}

func (p *pdbFile) loadRecord(index int) ([]byte, error) {
	if index < 0 || index >= len(p.offsets) {
		return nil, fmt.Errorf("%w: record index %d out of range (total %d)", ErrMalformed, index, len(p.offsets))
	}
	start := int64(p.offsets[index])
	end := p.size
	if index+1 < len(p.offsets) {
		end = int64(p.offsets[index+1])
	}
	if start < 0 || end < start || end > p.size {
		return nil, fmt.Errorf("%w: invalid record %d bounds [%d, %d)", ErrMalformed, index, start, end)
	}
	if end-start > 16<<20 {
		return nil, fmt.Errorf("%w: record %d exceeds 16MiB", ErrMalformed, index)
	}
	buf := make([]byte, end-start)
	if _, err := p.r.ReadAt(buf, start); err != nil && err != io.EOF {
		return nil, err
	}
	return buf, nil
}

type mobiSectionHeader struct {
	compression   uint16
	textLength    uint32
	recordCount   uint16
	encryption    uint16
	encoding      uint32
	huffOffset    uint32
	huffCount     uint32
	trailingFlags uint16
	kf8Boundary   uint32
}

func parseMOBISectionHeader(rec0 []byte) (mobiSectionHeader, error) {
	if len(rec0) < 16 {
		return mobiSectionHeader{}, fmt.Errorf("%w: record 0 too short for PalmDOC header", ErrMalformed)
	}
	h := mobiSectionHeader{
		compression: binary.BigEndian.Uint16(rec0[0:2]),
		textLength:  binary.BigEndian.Uint32(rec0[4:8]),
		recordCount: binary.BigEndian.Uint16(rec0[8:10]),
		encryption:  binary.BigEndian.Uint16(rec0[12:14]),
		encoding:    65001, // 默认 UTF-8
		kf8Boundary: 0xFFFFFFFF,
	}
	if len(rec0) >= 32 && string(rec0[16:20]) == "MOBI" {
		headerLen := binary.BigEndian.Uint32(rec0[20:24])
		h.encoding = binary.BigEndian.Uint32(rec0[28:32])
		if len(rec0) >= 120 {
			h.huffOffset = binary.BigEndian.Uint32(rec0[112:116])
			h.huffCount = binary.BigEndian.Uint32(rec0[116:120])
		}
		// trailingFlags 位于 MOBI 头偏移 226 处（即 rec0 偏移 242）
		if headerLen >= 228 && len(rec0) >= 244 {
			h.trailingFlags = binary.BigEndian.Uint16(rec0[242:244])
		}
		// EXTH 标志位于 rec0 偏移 128
		if len(rec0) >= 132 {
			exthFlags := binary.BigEndian.Uint32(rec0[128:132])
			exthStart := 16 + int(headerLen)
			if exthFlags&0x40 != 0 && exthStart+12 <= len(rec0) && string(rec0[exthStart:exthStart+4]) == "EXTH" {
				h.kf8Boundary = parseEXTHBoundary(rec0[exthStart:])
			}
		}
	}
	return h, nil
}

func parseEXTHBoundary(exth []byte) uint32 {
	if len(exth) < 12 {
		return 0xFFFFFFFF
	}
	count := int(binary.BigEndian.Uint32(exth[8:12]))
	pos := 12
	for i := 0; i < count && pos+8 <= len(exth); i++ {
		recType := binary.BigEndian.Uint32(exth[pos : pos+4])
		recLen := int(binary.BigEndian.Uint32(exth[pos+4 : pos+8]))
		if recLen < 8 || pos+recLen > len(exth) {
			break
		}
		if recType == 121 && recLen >= 12 {
			return binary.BigEndian.Uint32(exth[pos+8 : pos+12])
		}
		pos += recLen
	}
	return 0xFFFFFFFF
}

func extractMOBIHTML(pdb *pdbFile, startRecord int) ([]byte, uint32, error) {
	rec0, err := pdb.loadRecord(startRecord)
	if err != nil {
		return nil, 0, err
	}
	hdr, err := parseMOBISectionHeader(rec0)
	if err != nil {
		return nil, 0, err
	}
	if hdr.encryption != 0 {
		return nil, 0, fmt.Errorf("%w: DRM 加密的 MOBI/AZW3 暂不支持文本抽取", ErrUnsupportedFormat)
	}

	// 若主段无文本记录但存在 KF8 boundary（Combo/KF8 文件），切到 KF8 段解析。
	if hdr.recordCount == 0 && startRecord == 0 && hdr.kf8Boundary != 0xFFFFFFFF && int(hdr.kf8Boundary) < len(pdb.offsets) {
		return extractMOBIHTML(pdb, int(hdr.kf8Boundary))
	}

	var decompress func([]byte) ([]byte, error)
	switch hdr.compression {
	case 1:
		decompress = func(b []byte) ([]byte, error) { return b, nil }
	case 2:
		decompress = func(b []byte) ([]byte, error) { return decompressPalmDOC(b), nil }
	case 17480:
		dec, hErr := newHuffCDICDecoder(pdb, startRecord, int(hdr.huffOffset), int(hdr.huffCount))
		if hErr != nil {
			return nil, 0, hErr
		}
		decompress = dec.decompress
	default:
		return nil, 0, fmt.Errorf("%w: unsupported MOBI compression %d", ErrUnsupportedFormat, hdr.compression)
	}

	var out bytes.Buffer
	if hdr.textLength > 0 && hdr.textLength < maxPlainTextBytes {
		out.Grow(int(hdr.textLength))
	}

	for i := 1; i <= int(hdr.recordCount); i++ {
		recIdx := startRecord + i
		if recIdx >= len(pdb.offsets) {
			break
		}
		rec, rErr := pdb.loadRecord(recIdx)
		if rErr != nil {
			return nil, 0, rErr
		}
		trimmed := removeTrailingEntries(rec, hdr.trailingFlags)
		plain, dErr := decompress(trimmed)
		if dErr != nil {
			return nil, 0, dErr
		}
		out.Write(plain)
		if out.Len() >= maxPlainTextBytes {
			break
		}
	}

	data := out.Bytes()
	if hdr.textLength > 0 && int(hdr.textLength) < len(data) {
		data = data[:hdr.textLength]
	}

	// Combo 文件兜底：如果 MOBI6 文本为空，尝试 KF8 段。
	if len(bytes.TrimSpace(data)) == 0 && startRecord == 0 && hdr.kf8Boundary != 0xFFFFFFFF && int(hdr.kf8Boundary) < len(pdb.offsets) {
		return extractMOBIHTML(pdb, int(hdr.kf8Boundary))
	}
	return data, hdr.encoding, nil
}

// removeTrailingEntries 按 MOBI trailingFlags 剥离每条文本记录尾部的附加字节与多字节重叠。
func removeTrailingEntries(data []byte, flags uint16) []byte {
	if flags == 0 || len(data) == 0 {
		return data
	}
	multibyte := flags&1 != 0
	numExtra := countBitsSet16(flags >> 1)
	for i := 0; i < numExtra && len(data) > 0; i++ {
		n := readVarLenFromEnd(data)
		if n <= 0 || n > len(data) {
			break
		}
		data = data[:len(data)-n]
	}
	if multibyte && len(data) > 0 {
		n := int(data[len(data)-1]&0x03) + 1
		if n <= len(data) {
			data = data[:len(data)-n]
		}
	}
	return data
}

func countBitsSet16(x uint16) int {
	c := 0
	for x > 0 {
		if x&1 == 1 {
			c++
		}
		x >>= 1
	}
	return c
}

func readVarLenFromEnd(data []byte) int {
	start := len(data) - 4
	if start < 0 {
		start = 0
	}
	val := 0
	for _, b := range data[start:] {
		if b&0x80 != 0 {
			val = 0
		}
		val = (val << 7) | int(b&0x7F)
	}
	return val
}

// decompressPalmDOC 解压 PalmDOC LZ77（compression = 2）。
func decompressPalmDOC(in []byte) []byte {
	out := make([]byte, 0, len(in)*2)
	for i := 0; i < len(in); i++ {
		b := in[i]
		switch {
		case b == 0:
			out = append(out, 0)
		case b <= 8:
			end := i + 1 + int(b)
			if end > len(in) {
				end = len(in)
			}
			out = append(out, in[i+1:end]...)
			i = end - 1
		case b <= 0x7F:
			out = append(out, b)
		case b <= 0xBF:
			if i+1 >= len(in) {
				break
			}
			i++
			pair := (int(b) << 8) | int(in[i])
			distance := (pair & 0x3FFF) >> 3
			length := (pair & 0x07) + 3
			if distance <= 0 || distance > len(out) {
				continue
			}
			for j := 0; j < length; j++ {
				out = append(out, out[len(out)-distance])
			}
		default:
			out = append(out, ' ', b^0x80)
		}
	}
	return out
}

// ---- Huff/CDIC (compression = 17480) 解码器 ----

type huffEntry1 struct {
	found   bool
	codeLen uint8
	value   uint32
}

type huffEntry2 struct {
	minCode uint32
	maxCode uint32
}

type cdicEntry struct {
	data         []byte
	decompressed bool
}

type huffCDICDecoder struct {
	table1 [256]huffEntry1
	table2 [33]huffEntry2
	dict   []cdicEntry
}

func newHuffCDICDecoder(pdb *pdbFile, startRecord, huffOffset, huffCount int) (*huffCDICDecoder, error) {
	if huffCount < 2 {
		return nil, fmt.Errorf("%w: invalid HUFF/CDIC record count %d", ErrMalformed, huffCount)
	}
	huffRec, err := pdb.loadRecord(startRecord + huffOffset)
	if err != nil {
		return nil, err
	}
	if len(huffRec) < 24 || string(huffRec[0:4]) != "HUFF" {
		return nil, fmt.Errorf("%w: invalid HUFF record", ErrMalformed)
	}
	offset1 := int(binary.BigEndian.Uint32(huffRec[16:20]))
	offset2 := int(binary.BigEndian.Uint32(huffRec[20:24]))
	if offset1+256*4 > len(huffRec) || offset2+32*8 > len(huffRec) {
		return nil, fmt.Errorf("%w: HUFF tables out of bounds", ErrMalformed)
	}

	d := &huffCDICDecoder{}
	for i := 0; i < 256; i++ {
		x := binary.BigEndian.Uint32(huffRec[offset1+i*4 : offset1+i*4+4])
		d.table1[i] = huffEntry1{
			found:   x&0x80 != 0,
			codeLen: uint8(x & 0x1F),
			value:   x >> 8,
		}
	}
	for i := 1; i <= 32; i++ {
		off := offset2 + (i-1)*8
		d.table2[i] = huffEntry2{
			minCode: binary.BigEndian.Uint32(huffRec[off : off+4]),
			maxCode: binary.BigEndian.Uint32(huffRec[off+4 : off+8]),
		}
	}

	for i := 1; i < huffCount; i++ {
		rec, rErr := pdb.loadRecord(startRecord + huffOffset + i)
		if rErr != nil {
			return nil, rErr
		}
		if len(rec) < 16 || string(rec[0:4]) != "CDIC" {
			return nil, fmt.Errorf("%w: invalid CDIC record %d", ErrMalformed, i)
		}
		hdrLen := int(binary.BigEndian.Uint32(rec[4:8]))
		codeLen := binary.BigEndian.Uint32(rec[8:12])
		numEntries := int(binary.BigEndian.Uint32(rec[12:16]))
		if hdrLen >= len(rec) || codeLen > 24 {
			return nil, fmt.Errorf("%w: invalid CDIC header", ErrMalformed)
		}
		buf := rec[hdrLen:]
		n := 1 << codeLen
		if rem := numEntries - len(d.dict); rem < n {
			n = rem
		}
		for j := 0; j < n && j*2+2 <= len(buf); j++ {
			off := int(binary.BigEndian.Uint16(buf[j*2 : j*2+2]))
			if off+2 > len(buf) {
				return nil, fmt.Errorf("%w: CDIC entry offset out of bounds", ErrMalformed)
			}
			x := binary.BigEndian.Uint16(buf[off : off+2])
			length := int(x & 0x7FFF)
			decompressed := x&0x8000 != 0
			if off+2+length > len(buf) {
				return nil, fmt.Errorf("%w: CDIC entry length out of bounds", ErrMalformed)
			}
			val := make([]byte, length)
			copy(val, buf[off+2:off+2+length])
			d.dict = append(d.dict, cdicEntry{data: val, decompressed: decompressed})
		}
	}
	return d, nil
}

func (d *huffCDICDecoder) decompress(in []byte) ([]byte, error) {
	return d.decompressDepth(in, 0)
}

func (d *huffCDICDecoder) decompressDepth(in []byte, depth int) ([]byte, error) {
	if depth > 32 {
		return nil, fmt.Errorf("%w: HUFF/CDIC recursion limit exceeded", ErrMalformed)
	}
	var out bytes.Buffer
	bitLen := len(in) * 8
	for i := 0; i < bitLen; {
		bits := read32BitsBE(in, i)
		e1 := d.table1[bits>>24]
		codeLen := int(e1.codeLen)
		value := e1.value
		if !e1.found {
			for codeLen > 0 && codeLen <= 32 && (bits>>(32-codeLen)) < d.table2[codeLen].minCode {
				codeLen++
			}
			if codeLen <= 0 || codeLen > 32 {
				break
			}
			value = d.table2[codeLen].maxCode
		}
		if codeLen <= 0 {
			break
		}
		i += codeLen
		if i > bitLen {
			break
		}
		code := int(value - (bits >> (32 - codeLen)))
		if code < 0 || code >= len(d.dict) {
			return nil, fmt.Errorf("%w: HUFF/CDIC code %d out of range", ErrMalformed, code)
		}
		entry := &d.dict[code]
		if !entry.decompressed {
			expanded, err := d.decompressDepth(entry.data, depth+1)
			if err != nil {
				return nil, err
			}
			entry.data = expanded
			entry.decompressed = true
		}
		out.Write(entry.data)
	}
	return out.Bytes(), nil
}

func read32BitsBE(b []byte, bitPos int) uint32 {
	startByte := bitPos >> 3
	end := bitPos + 32
	endByte := end >> 3
	var acc uint64
	for i := startByte; i <= endByte; i++ {
		var v byte
		if i < len(b) {
			v = b[i]
		}
		acc = (acc << 8) | uint64(v)
	}
	shift := uint(8 - (end & 7))
	return uint32((acc >> shift) & 0xFFFFFFFF)
}

// mobiPageBreakRe 匹配 MOBI 标准分页/分章标签 <mbp:pagebreak/>。
var mobiPageBreakRe = regexp.MustCompile(`(?i)<mbp:pagebreak\b[^>]*/?>`)

func splitMOBIHTMLToChapters(raw []byte) []Chapter {
	parts := mobiPageBreakRe.Split(string(raw), -1)
	if len(parts) >= 2 {
		var chapters []Chapter
		for _, part := range parts {
			paras, title := extractParagraphs([]byte(part))
			if len(paras) == 0 {
				continue
			}
			if title == "" {
				title = paras[0]
			}
			idx := len(chapters)
			chapters = append(chapters, Chapter{
				Index:      idx,
				Title:      title,
				Href:       fmt.Sprintf("mobi:%d", idx),
				Paragraphs: paras,
			})
		}
		if len(chapters) > 0 {
			return chapters
		}
	}
	return extractHTMLChapters(raw, "mobi")
}
