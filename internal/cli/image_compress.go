package cli

import (
	"bytes"
	"compress/zlib"
	"encoding/binary"
	"errors"
	"image"
	"image/jpeg"
	"image/png"
	"io"
	"path/filepath"
	"strings"
)

const (
	// Smaller images are uploaded as they are: little to gain.
	compressMinBytes = 300 << 10
	// Decoding takes about 4 bytes per pixel; beyond this, upload the original.
	compressMaxPixels = 80_000_000
	compressQuality   = 85
)

// compressImage re-encodes a JPEG or PNG to a smaller file, or reports false
// when the original should be uploaded instead.
//
// It never changes the dimensions, since code may address pixels (sprites,
// textures), and never drops what changes how the image looks: a JPEG keeps
// its EXIF orientation and ICC profile, and a PNG only becomes a JPEG (with its
// ICC profile) when it is opaque, 8-bit and not animated. Other PNGs are only
// re-packed losslessly.
func compressImage(name string, body []byte) (newName, mimeType string, out []byte, ok bool) {
	if len(body) < compressMinBytes {
		return "", "", nil, false
	}
	cfg, format, err := image.DecodeConfig(bytes.NewReader(body))
	if err != nil || cfg.Width <= 0 || cfg.Height <= 0 || cfg.Width*cfg.Height > compressMaxPixels {
		return "", "", nil, false
	}

	newName = name
	switch format {
	case "jpeg":
		img, err := jpeg.Decode(bytes.NewReader(body))
		if err != nil {
			return "", "", nil, false
		}
		if _, cmyk := img.(*image.CMYK); cmyk {
			return "", "", nil, false
		}
		mimeType, out = "image/jpeg", encodeJPEG(img, jpegColorSegments(body))
	case "png":
		chunks := pngChunks(body)
		if chunks["acTL"] != nil { // animated: the decoder only sees the first frame
			return "", "", nil, false
		}
		img, err := png.Decode(bytes.NewReader(body))
		if err != nil {
			return "", "", nil, false
		}
		if chunks["cICP"] != nil || chunks["gAMA"] != nil && chunks["sRGB"] == nil && chunks["iCCP"] == nil {
			return "", "", nil, false // color info neither encoder can carry over
		}
		profile, err := pngICCSegments(chunks["iCCP"])
		if err != nil {
			return "", "", nil, false
		}
		if opaque8Bit(img) {
			if j := encodeJPEG(img, profile); j != nil && len(j) < len(body)/2 {
				mimeType, out = "image/jpeg", j
				newName = strings.TrimSuffix(name, filepath.Ext(name)) + ".jpg"
				break
			}
		}
		if chunks["iCCP"] != nil { // the PNG encoder drops the profile
			return "", "", nil, false
		}
		var buf bytes.Buffer
		if png.Encode(&buf, img) == nil {
			mimeType, out = "image/png", buf.Bytes()
		}
	default:
		return "", "", nil, false
	}
	// Not worth another generation of loss for a few percent.
	if out == nil || len(out) > len(body)*8/10 {
		return "", "", nil, false
	}
	return newName, mimeType, out, true
}

func opaque8Bit(img image.Image) bool {
	switch m := img.(type) {
	case *image.RGBA:
		return m.Opaque()
	case *image.NRGBA:
		return m.Opaque()
	case *image.Gray:
		return true
	}
	return false // palette images are flat graphics, 16-bit ones are data
}

func encodeJPEG(img image.Image, segments []byte) []byte {
	var buf bytes.Buffer
	if err := jpeg.Encode(&buf, img, &jpeg.Options{Quality: compressQuality}); err != nil {
		return nil
	}
	b := buf.Bytes()
	if len(segments) == 0 {
		return b
	}
	out := make([]byte, 0, len(b)+len(segments))
	out = append(out, b[:2]...) // SOI
	out = append(out, segments...)
	return append(out, b[2:]...)
}

// jpegColorSegments returns the EXIF (orientation) and ICC profile segments,
// markers included, in their original order.
func jpegColorSegments(b []byte) []byte {
	var out []byte
	for i := 2; i+4 <= len(b) && b[i] == 0xFF; {
		marker := b[i+1]
		if marker == 0xFF { // fill byte
			i++
			continue
		}
		if marker == 0xDA || marker == 0xD9 {
			break
		}
		end := i + 2 + int(binary.BigEndian.Uint16(b[i+2:]))
		if end > len(b) || end < i+4 {
			break
		}
		payload := b[i+4 : end]
		if marker == 0xE1 && bytes.HasPrefix(payload, []byte("Exif\x00")) ||
			marker == 0xE2 && bytes.HasPrefix(payload, []byte("ICC_PROFILE\x00")) {
			out = append(out, b[i:end]...)
		}
		i = end
	}
	return out
}

// pngChunks returns the chunks before the pixel data, by type.
func pngChunks(b []byte) map[string][]byte {
	seen := map[string][]byte{}
	for i := 8; i+12 <= len(b); {
		n, typ := int(binary.BigEndian.Uint32(b[i:])), string(b[i+4:i+8])
		if typ == "IDAT" || i+12+n > len(b) {
			break
		}
		seen[typ] = b[i+8 : i+8+n : i+8+n]
		if n == 0 {
			seen[typ] = []byte{}
		}
		i += 12 + n
	}
	return seen
}

// pngICCSegments turns an iCCP chunk into the JPEG segments for that profile.
func pngICCSegments(chunk []byte) ([]byte, error) {
	if chunk == nil {
		return nil, nil
	}
	// profile name, NUL, compression method (0 = zlib), data
	i := bytes.IndexByte(chunk, 0)
	if i < 0 || i+2 > len(chunk) || chunk[i+1] != 0 {
		return nil, errors.New("bad iCCP chunk")
	}
	r, err := zlib.NewReader(bytes.NewReader(chunk[i+2:]))
	if err != nil {
		return nil, err
	}
	profile, err := io.ReadAll(io.LimitReader(r, 4<<20+1))
	if err != nil {
		return nil, err
	}
	const head, maxPart = "ICC_PROFILE\x00", 65535 - 2 - 14
	parts := (len(profile) + maxPart - 1) / maxPart
	if parts == 0 || parts > 64 {
		return nil, errors.New("bad ICC profile size")
	}
	var out []byte
	for n := 1; n <= parts; n++ {
		part := profile[(n-1)*maxPart : min(n*maxPart, len(profile))]
		out = append(out, 0xFF, 0xE2)
		out = binary.BigEndian.AppendUint16(out, uint16(2+14+len(part)))
		out = append(out, head...)
		out = append(out, byte(n), byte(parts))
		out = append(out, part...)
	}
	return out, nil
}
