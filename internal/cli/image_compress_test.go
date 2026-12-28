package cli

import (
	"bytes"
	"compress/zlib"
	"encoding/binary"
	"hash/crc32"
	"image"
	"image/color"
	"image/jpeg"
	"image/png"
	"math/rand"
	"testing"
)

// noisy looks like a photo to the encoders: PNG can't pack it, JPEG can.
func noisy(w, h int, alpha uint8) *image.NRGBA {
	r := rand.New(rand.NewSource(1))
	m := image.NewNRGBA(image.Rect(0, 0, w, h))
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			n := uint8(r.Intn(12))
			m.SetNRGBA(x, y, color.NRGBA{uint8(x*200/w) + n, uint8(y*200/h) + n, 90 + n, alpha})
		}
	}
	return m
}

func pngBytes(t *testing.T, m image.Image) []byte {
	t.Helper()
	var b bytes.Buffer
	if err := png.Encode(&b, m); err != nil {
		t.Fatal(err)
	}
	return b.Bytes()
}

func segment(marker byte, payload string) []byte {
	b := []byte{0xFF, marker, 0, 0}
	binary.BigEndian.PutUint16(b[2:], uint16(len(payload)+2))
	return append(b, payload...)
}

func TestCompressOpaquePNGBecomesJPEG(t *testing.T) {
	src := pngBytes(t, noisy(900, 700, 255))
	name, mime, out, ok := compressImage("hero.v2.png", src)
	if !ok || name != "hero.v2.jpg" || mime != "image/jpeg" || len(out) > len(src)/2 {
		t.Fatalf("ok=%v name=%s mime=%s %d -> %d", ok, name, mime, len(src), len(out))
	}
	cfg, err := jpeg.DecodeConfig(bytes.NewReader(out))
	if err != nil || cfg.Width != 900 || cfg.Height != 700 {
		t.Fatalf("dimensions changed: %+v %v", cfg, err)
	}
}

func TestCompressKeepsTransparentPNG(t *testing.T) {
	m := noisy(900, 700, 255)
	m.SetNRGBA(3, 3, color.NRGBA{})
	if name, mime, _, ok := compressImage("logo.png", pngBytes(t, m)); ok && (mime != "image/png" || name != "logo.png") {
		t.Fatalf("transparent PNG became %s %s", name, mime)
	}
}

func withChunk(src []byte, typ string, data []byte) []byte {
	chunk := binary.BigEndian.AppendUint32(nil, uint32(len(data)))
	body := append([]byte(typ), data...)
	chunk = binary.BigEndian.AppendUint32(append(chunk, body...), crc32.ChecksumIEEE(body))
	return bytes.Join([][]byte{src[:33], chunk, src[33:]}, nil) // right after IHDR
}

func TestCompressLeavesAnimatedPNG(t *testing.T) {
	if _, _, _, ok := compressImage("a.png", withChunk(pngBytes(t, noisy(900, 700, 255)), "acTL", make([]byte, 8))); ok {
		t.Fatal("animated PNG was re-encoded")
	}
}

func TestCompressPNGCarriesProfile(t *testing.T) {
	profile := bytes.Repeat([]byte("display-p3 "), 9000) // needs two segments
	var z bytes.Buffer
	w := zlib.NewWriter(&z)
	w.Write(profile)
	w.Close()
	src := withChunk(pngBytes(t, noisy(900, 700, 255)), "iCCP", append([]byte("P3\x00\x00"), z.Bytes()...))
	_, mime, out, ok := compressImage("shot.png", src)
	if !ok || mime != "image/jpeg" {
		t.Fatalf("ok=%v mime=%s", ok, mime)
	}
	var got []byte
	for seg := jpegColorSegments(out); len(seg) > 0; {
		n := 2 + int(binary.BigEndian.Uint16(seg[2:]))
		got, seg = append(got, seg[18:n]...), seg[n:]
	}
	if !bytes.Equal(got, profile) {
		t.Fatalf("profile lost: %d of %d bytes", len(got), len(profile))
	}
	if _, err := jpeg.Decode(bytes.NewReader(out)); err != nil {
		t.Fatal(err)
	}
}

func TestCompressJPEGKeepsOrientationAndProfile(t *testing.T) {
	var b bytes.Buffer
	if err := jpeg.Encode(&b, noisy(1600, 1200, 255), &jpeg.Options{Quality: 100}); err != nil {
		t.Fatal(err)
	}
	exif, icc, xmp := segment(0xE1, "Exif\x00\x00orientation"), segment(0xE2, "ICC_PROFILE\x00\x01\x01p3"), segment(0xE1, "http://ns.adobe.com/xap/1.0/\x00x")
	src := bytes.Join([][]byte{b.Bytes()[:2], exif, xmp, icc, b.Bytes()[2:]}, nil)
	name, _, out, ok := compressImage("photo.JPG", src)
	if !ok || name != "photo.JPG" || len(out) >= len(src) {
		t.Fatalf("ok=%v name=%s %d -> %d", ok, name, len(src), len(out))
	}
	if !bytes.HasPrefix(out[2:], append(append([]byte{}, exif...), icc...)) {
		t.Fatal("EXIF or ICC segment lost")
	}
	if _, err := jpeg.Decode(bytes.NewReader(out)); err != nil {
		t.Fatal(err)
	}
	if _, _, _, again := compressImage(name, out); again {
		t.Fatal("compressing the result again should change nothing")
	}
}

func TestCompressSkipsSmallAndOtherFiles(t *testing.T) {
	if _, _, _, ok := compressImage("s.png", pngBytes(t, noisy(40, 40, 255))); ok {
		t.Error("small image was compressed")
	}
	if _, _, _, ok := compressImage("v.mp4", make([]byte, 1<<20)); ok {
		t.Error("non-image was compressed")
	}
}
