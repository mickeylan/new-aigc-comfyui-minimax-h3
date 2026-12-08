package service

import (
	"encoding/binary"
	"strings"
	"testing"
)

// A small self-contained GLB, not a signature-only stand-in for a model.
func glbInputFixture(document string, bin []byte) []byte {
	jsonChunk := []byte(document)
	for len(jsonChunk)%4 != 0 {
		jsonChunk = append(jsonChunk, ' ')
	}
	data := make([]byte, 20)
	copy(data, "glTF")
	binary.LittleEndian.PutUint32(data[4:], 2)
	binary.LittleEndian.PutUint32(data[12:], uint32(len(jsonChunk)))
	copy(data[16:], "JSON")
	data = append(data, jsonChunk...)
	if bin != nil {
		for len(bin)%4 != 0 {
			bin = append(bin, 0)
		}
		header := make([]byte, 8)
		binary.LittleEndian.PutUint32(header, uint32(len(bin)))
		copy(header[4:], "BIN\x00")
		data = append(data, header...)
		data = append(data, bin...)
	}
	binary.LittleEndian.PutUint32(data[8:], uint32(len(data)))
	return data
}

func TestGLBInputContainer(t *testing.T) {
	const document = `{"asset":{"version":"2.0"},"buffers":[{"byteLength":3}]}`
	valid := glbInputFixture(document, []byte{1, 2, 3})
	mutate := func(change func([]byte)) []byte {
		data := append([]byte(nil), valid...)
		change(data)
		return data
	}
	for _, tc := range []struct {
		name string
		data []byte
	}{
		{"embedded binary", valid},
		{"JSON only", glbInputFixture(`{"asset":{"version":"2.0"}}`, nil)},
		{"embedded data URI", glbInputFixture(`{"asset":{"version":"2.0"},"images":[{"uri":"data:image/png;base64,AA=="}]}`, nil)},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if err := validateGLBInput(tc.data); err != nil {
				t.Fatalf("valid GLB rejected: %v", err)
			}
		})
	}
	for _, tc := range []struct {
		name string
		data []byte
	}{
		{"empty", nil},
		{"signature only", []byte("glTF-binary")},
		{"wrong magic", mutate(func(b []byte) { b[0] = 'x' })},
		{"old version", mutate(func(b []byte) { binary.LittleEndian.PutUint32(b[4:], 1) })},
		{"wrong length", mutate(func(b []byte) { binary.LittleEndian.PutUint32(b[8:], uint32(len(b)+4)) })},
		{"chunk overflows file", mutate(func(b []byte) { binary.LittleEndian.PutUint32(b[12:], ^uint32(0)) })},
		{"unaligned chunk", mutate(func(b []byte) { binary.LittleEndian.PutUint32(b[12:], 3) })},
		{"BIN before JSON", mutate(func(b []byte) { copy(b[16:], "BIN\x00") })},
		{"invalid JSON", glbInputFixture(`not JSON`, nil)},
		{"missing asset", glbInputFixture(`{}`, nil)},
		{"wrong asset version", glbInputFixture(`{"asset":{"version":"1.0"}}`, nil)},
		{"missing binary", glbInputFixture(document, nil)},
		{"short binary", glbInputFixture(`{"asset":{"version":"2.0"},"buffers":[{"byteLength":9}]}`, []byte{1})},
		{"negative buffer length", glbInputFixture(`{"asset":{"version":"2.0"},"buffers":[{"byteLength":-1}]}`, nil)},
		{"external buffer", glbInputFixture(`{"asset":{"version":"2.0"},"buffers":[{"byteLength":4,"uri":"../private.bin"}]}`, nil)},
		{"external image", glbInputFixture(`{"asset":{"version":"2.0"},"images":[{"uri":"file:///private.png"}]}`, nil)},
		{"remote image", glbInputFixture(`{"asset":{"version":"2.0"},"images":[{"uri":"https://example.invalid/image.png"}]}`, nil)},
		{"second internal buffer", glbInputFixture(`{"asset":{"version":"2.0"},"buffers":[{"byteLength":3},{"byteLength":3}]}`, []byte{1, 2, 3})},
		{"truncated chunk header", func() []byte {
			b := append(append([]byte(nil), valid...), 0, 0, 0, 0)
			binary.LittleEndian.PutUint32(b[8:], uint32(len(b)))
			return b
		}()},
		{"duplicate JSON", func() []byte {
			b := append(append([]byte(nil), valid...), valid[12:len(valid)-12]...)
			binary.LittleEndian.PutUint32(b[8:], uint32(len(b)))
			return b
		}()},
		{"duplicate BIN", func() []byte {
			b := append(append([]byte(nil), valid...), valid[len(valid)-12:]...)
			binary.LittleEndian.PutUint32(b[8:], uint32(len(b)))
			return b
		}()},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if err := validateGLBInput(tc.data); err == nil || !strings.Contains(err.Error(), "GLB") {
				t.Fatalf("invalid GLB must fail with a useful error, got %v", err)
			}
		})
	}
}
