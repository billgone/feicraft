package main

import (
	"bytes"
	"compress/zlib"
	"encoding/binary"
	"fmt"
	"hash/crc32"
	"image"
)

// writePNGChunk 写入一个 PNG 块（长度 + 类型 + 数据 + CRC32）。
func writePNGChunk(out *bytes.Buffer, chunkType string, payload []byte) {
	var length [4]byte
	binary.BigEndian.PutUint32(length[:], uint32(len(payload)))
	out.Write(length[:])
	out.WriteString(chunkType)
	out.Write(payload)
	crc := crc32.NewIEEE()
	crc.Write([]byte(chunkType))
	crc.Write(payload)
	var sum [4]byte
	binary.BigEndian.PutUint32(sum[:], crc.Sum32())
	out.Write(sum[:])
}

// encodePNG 以固定策略写出 8-bit 非预乘 RGBA（color type 6）PNG。
// 只使用 filter None 与 zlib 默认压缩，保证同输入跨次输出的字节完全一致。
func encodePNG(img *image.NRGBA) ([]byte, error) {
	if img == nil {
		return nil, fmt.Errorf("PNG 图像为空")
	}
	b := img.Bounds()
	w, h := b.Dx(), b.Dy()
	if w <= 0 || h <= 0 {
		return nil, fmt.Errorf("PNG 尺寸非法: %dx%d", w, h)
	}
	var out bytes.Buffer
	out.Write([]byte{0x89, 'P', 'N', 'G', 0x0d, 0x0a, 0x1a, 0x0a})

	ihdr := make([]byte, 13)
	binary.BigEndian.PutUint32(ihdr[0:4], uint32(w))
	binary.BigEndian.PutUint32(ihdr[4:8], uint32(h))
	ihdr[8] = 8 // 位深
	ihdr[9] = 6 // RGBA（非预乘）
	writePNGChunk(&out, "IHDR", ihdr)

	var compressed bytes.Buffer
	zw, err := zlib.NewWriterLevel(&compressed, zlib.DefaultCompression)
	if err != nil {
		return nil, err
	}
	stride := w * 4
	row := make([]byte, stride+1)
	for y := 0; y < h; y++ {
		row[0] = 0 // 过滤类型 None
		start := (b.Min.Y+y)*img.Stride + b.Min.X*4
		copy(row[1:], img.Pix[start:start+stride])
		if _, err := zw.Write(row); err != nil {
			return nil, err
		}
	}
	if err := zw.Close(); err != nil {
		return nil, err
	}
	writePNGChunk(&out, "IDAT", compressed.Bytes())
	writePNGChunk(&out, "IEND", nil)
	return out.Bytes(), nil
}

// icoFrame 是一帧待写入 ICO 的非预乘 RGBA 图像。
type icoFrame struct {
	size  int
	nrgba *image.NRGBA
}

// encodeBMPFrame 生成 ICO 内的 32bpp BMP 帧：BITMAPINFOHEADER + BGRA 自底向上像素 + 全零 AND mask。
func encodeBMPFrame(img *image.NRGBA) ([]byte, error) {
	b := img.Bounds()
	w, h := b.Dx(), b.Dy()
	if w <= 0 || h <= 0 || w > 128 || h > 128 || w != h {
		return nil, fmt.Errorf("BMP ICO 帧尺寸非法: %dx%d", w, h)
	}
	pixelBytes := w * h * 4
	maskRow := ((w + 31) / 32) * 4
	maskBytes := maskRow * h

	buf := make([]byte, 0, 40+pixelBytes+maskBytes)
	header := make([]byte, 40)
	binary.LittleEndian.PutUint32(header[0:4], 40)
	binary.LittleEndian.PutUint32(header[4:8], uint32(int32(w)))
	binary.LittleEndian.PutUint32(header[8:12], uint32(int32(2*h)))
	binary.LittleEndian.PutUint16(header[12:14], 1)
	binary.LittleEndian.PutUint16(header[14:16], 32)
	// biCompression 默认 0（BI_RGB）
	binary.LittleEndian.PutUint32(header[20:24], uint32(pixelBytes+maskBytes))
	buf = append(buf, header...)

	for y := h - 1; y >= 0; y-- {
		rowStart := (b.Min.Y+y)*img.Stride + b.Min.X*4
		for x := 0; x < w; x++ {
			off := rowStart + x*4
			buf = append(buf, img.Pix[off+2], img.Pix[off+1], img.Pix[off], img.Pix[off+3])
		}
	}
	buf = append(buf, make([]byte, maskBytes)...)
	return buf, nil
}

// encodeICO 组装多帧 ICO：≤128 写 BMP 帧，256 写 PNG 帧。
func encodeICO(frames []icoFrame) ([]byte, error) {
	if len(frames) == 0 {
		return nil, fmt.Errorf("ICO 至少需要一帧")
	}
	headerSize := 6 + 16*len(frames)
	directory := make([]byte, headerSize)
	binary.LittleEndian.PutUint16(directory[0:2], 0)
	binary.LittleEndian.PutUint16(directory[2:4], 1)
	binary.LittleEndian.PutUint16(directory[4:6], uint16(len(frames)))

	var payload bytes.Buffer
	offset := headerSize
	for i, frame := range frames {
		if frame.nrgba == nil {
			return nil, fmt.Errorf("ICO 第 %d 帧为空", i)
		}
		bounds := frame.nrgba.Bounds()
		if bounds.Dx() != frame.size || bounds.Dy() != frame.size {
			return nil, fmt.Errorf("ICO 第 %d 帧尺寸 %dx%d 与声明 %d 不符",
				i, bounds.Dx(), bounds.Dy(), frame.size)
		}
		var frameData []byte
		var err error
		if frame.size <= 128 {
			frameData, err = encodeBMPFrame(frame.nrgba)
		} else if frame.size == 256 {
			frameData, err = encodePNG(frame.nrgba)
		} else {
			err = fmt.Errorf("不支持的 ICO 尺寸 %d", frame.size)
		}
		if err != nil {
			return nil, err
		}
		entry := directory[6+16*i : 6+16*(i+1)]
		if frame.size == 256 {
			entry[0], entry[1] = 0, 0
		} else {
			entry[0], entry[1] = byte(frame.size), byte(frame.size)
		}
		binary.LittleEndian.PutUint16(entry[4:6], 1)
		binary.LittleEndian.PutUint16(entry[6:8], 32)
		binary.LittleEndian.PutUint32(entry[8:12], uint32(len(frameData)))
		binary.LittleEndian.PutUint32(entry[12:16], uint32(offset))
		offset += len(frameData)
		payload.Write(frameData)
	}
	out := make([]byte, 0, headerSize+payload.Len())
	out = append(out, directory...)
	out = append(out, payload.Bytes()...)
	return out, nil
}

// encodeICNS 写出 ICNS：8 字节头 + 若干 PNG 块（4 字节类型 + 大端长度 + PNG 数据）。
func encodeICNS(entries []icnsEntry, pngFor func(size int) ([]byte, error)) ([]byte, error) {
	if len(entries) == 0 {
		return nil, fmt.Errorf("ICNS 至少需要一个槽位")
	}
	var body bytes.Buffer
	total := 8
	for _, entry := range entries {
		if len(entry.Type) != 4 {
			return nil, fmt.Errorf("ICNS 类型必须为 4 字节: %q", entry.Type)
		}
		pngData, err := pngFor(entry.Size)
		if err != nil {
			return nil, fmt.Errorf("ICNS 槽位 %s(%d): %w", entry.Type, entry.Size, err)
		}
		var chunkHeader [8]byte
		copy(chunkHeader[0:4], entry.Type)
		binary.BigEndian.PutUint32(chunkHeader[4:8], uint32(8+len(pngData)))
		body.Write(chunkHeader[:])
		body.Write(pngData)
		total += 8 + len(pngData)
	}
	out := make([]byte, 0, total)
	var header [8]byte
	copy(header[0:4], "icns")
	binary.BigEndian.PutUint32(header[4:8], uint32(total))
	out = append(out, header[:]...)
	out = append(out, body.Bytes()...)
	return out, nil
}
