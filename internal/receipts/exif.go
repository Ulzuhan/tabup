package receipts

import (
	"bytes"
	"encoding/binary"
)

// orientation reads the EXIF Orientation (1–8) of an encoded image, 1 when
// it has none. libvips (behind sharp's rotate()) honours it in JPEG (APP1),
// PNG (eXIf), WebP (EXIF chunk) and TIFF (IFD0 of the file itself); GIF
// carries no EXIF.
func orientation(format string, data []byte) int {
	var tiff []byte
	switch format {
	case "jpeg":
		tiff, _ = jpegHeaders(data)
	case "png":
		tiff = pngEXIF(data)
	case "webp":
		tiff = webpEXIF(data)
	case "tiff":
		tiff = data
	}
	if o := tiffOrientation(tiff); o >= 1 && o <= 8 {
		return o
	}
	return 1
}

var exifHeader = []byte("Exif\x00\x00")

// jpegHeaders skips length-delimited segments. APP payloads can contain
// arbitrary bytes, including a thumbnail with its own frame header.
func jpegHeaders(d []byte) (exif, progressive []byte) {
	if len(d) < 4 || d[0] != 0xFF || d[1] != 0xD8 {
		return exif, progressive
	}
	i := 2
	for i+4 <= len(d) {
		if d[i] != 0xFF {
			return exif, progressive
		}
		marker := d[i+1]
		if marker == 0xFF { // fill byte
			i++
			continue
		}
		if marker == 0xD8 || (marker >= 0xD0 && marker <= 0xD7) || marker == 0x01 {
			i += 2
			continue
		}
		if marker == 0xDA || marker == 0xD9 { // start of scan, end of image
			return exif, progressive
		}
		length := int(binary.BigEndian.Uint16(d[i+2:]))
		if length < 2 || i+2+length > len(d) {
			return exif, progressive
		}
		seg := d[i+4 : i+2+length]
		if marker == 0xE1 && exif == nil && bytes.HasPrefix(seg, exifHeader) {
			exif = seg[len(exifHeader):]
		}
		if marker == 0xC2 {
			progressive = seg
		}
		i += 2 + length
	}
	return exif, progressive
}

// pngEXIF returns the eXIf chunk.
func pngEXIF(d []byte) []byte {
	const sig = "\x89PNG\r\n\x1a\n"
	if !bytes.HasPrefix(d, []byte(sig)) {
		return nil
	}
	i := len(sig)
	for i+8 <= len(d) {
		n := int(binary.BigEndian.Uint32(d[i:]))
		typ := string(d[i+4 : i+8])
		if n < 0 || i+8+n > len(d) {
			return nil
		}
		if typ == "eXIf" {
			return d[i+8 : i+8+n]
		}
		if typ == "IDAT" || typ == "IEND" {
			return nil
		}
		i += 12 + n
	}
	return nil
}

// webpEXIF returns the EXIF chunk of an extended WebP, without an "Exif\0\0"
// prefix if a writer put one there.
func webpEXIF(d []byte) []byte {
	if len(d) < 12 || string(d[0:4]) != "RIFF" || string(d[8:12]) != "WEBP" {
		return nil
	}
	i := 12
	for i+8 <= len(d) {
		typ := string(d[i : i+4])
		n := int(binary.LittleEndian.Uint32(d[i+4:]))
		if n < 0 || i+8+n > len(d) {
			return nil
		}
		if typ == "EXIF" {
			return bytes.TrimPrefix(d[i+8:i+8+n], exifHeader)
		}
		i += 8 + n + n&1
	}
	return nil
}

// tiffOrientation reads tag 0x0112 of IFD0 of a TIFF structure.
func tiffOrientation(t []byte) int {
	if len(t) < 8 {
		return 0
	}
	var bo binary.ByteOrder
	switch string(t[:4]) {
	case "II*\x00":
		bo = binary.LittleEndian
	case "MM\x00*":
		bo = binary.BigEndian
	default:
		return 0
	}
	ifd := int(bo.Uint32(t[4:]))
	if ifd < 8 || ifd+2 > len(t) {
		return 0
	}
	n := int(bo.Uint16(t[ifd:]))
	for k := 0; k < n; k++ {
		e := ifd + 2 + 12*k
		if e+12 > len(t) {
			return 0
		}
		if bo.Uint16(t[e:]) != 0x0112 {
			continue
		}
		switch bo.Uint16(t[e+2:]) {
		case 3: // SHORT
			return int(bo.Uint16(t[e+8:]))
		case 4: // LONG, from writers that get it wrong
			return int(bo.Uint32(t[e+8:]))
		}
		return 0
	}
	return 0
}
