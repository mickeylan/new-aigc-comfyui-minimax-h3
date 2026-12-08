package service

import (
	"encoding/binary"
	"encoding/json"
	"fmt"
	"strings"
)

// validateGLBInput checks the GLB 2 container before it enters the task input
// store. Only self-contained assets are accepted: a model upload must not cause
// the ComfyUI loader to read another local file or fetch a remote texture.
// Geometry/UV suitability is a separate check for the projection workflow.
func validateGLBInput(data []byte) error {
	invalid := func(reason string) error { return fmt.Errorf("GLB 无效：%s", reason) }
	if len(data) < 20 || string(data[:4]) != "glTF" || binary.LittleEndian.Uint32(data[4:8]) != 2 {
		return invalid("需要 GLB 2.0 文件")
	}
	if uint64(binary.LittleEndian.Uint32(data[8:12])) != uint64(len(data)) {
		return invalid("文件长度与头部不一致")
	}
	var document []byte
	binSize := -1
	for offset := 12; offset < len(data); {
		if len(data)-offset < 8 {
			return invalid("分块头部不完整")
		}
		size := uint64(binary.LittleEndian.Uint32(data[offset : offset+4]))
		kind := string(data[offset+4 : offset+8])
		if size%4 != 0 || size > uint64(len(data)-offset-8) {
			return invalid("分块长度或对齐错误")
		}
		if offset == 12 && kind != "JSON" {
			return invalid("首个分块必须为 JSON")
		}
		start, end := offset+8, offset+8+int(size)
		switch kind {
		case "JSON":
			if document != nil {
				return invalid("重复的 JSON 分块")
			}
			document = data[start:end]
		case "BIN\x00":
			if binSize >= 0 {
				return invalid("重复的 BIN 分块")
			}
			binSize = int(size)
		}
		offset = end
	}
	var asset struct {
		Asset struct {
			Version string `json:"version"`
		} `json:"asset"`
		Buffers []struct {
			ByteLength int64  `json:"byteLength"`
			URI        string `json:"uri"`
		} `json:"buffers"`
		Images []struct {
			URI string `json:"uri"`
		} `json:"images"`
	}
	if err := json.Unmarshal(document, &asset); err != nil || asset.Asset.Version != "2.0" {
		return invalid("JSON 必须声明 glTF asset.version 2.0")
	}
	for i, buffer := range asset.Buffers {
		if buffer.ByteLength < 0 {
			return invalid("缓冲区长度无效")
		}
		if buffer.URI != "" {
			if !strings.HasPrefix(buffer.URI, "data:") {
				return invalid("缓冲区必须内嵌，不能引用外部文件或 URL")
			}
		} else if i != 0 || binSize < 0 || buffer.ByteLength > int64(binSize) || int64(binSize)-buffer.ByteLength > 3 {
			return invalid("内嵌缓冲区与 BIN 分块不匹配")
		}
	}
	for _, image := range asset.Images {
		if image.URI != "" && !strings.HasPrefix(image.URI, "data:") {
			return invalid("贴图必须内嵌，不能引用外部文件或 URL")
		}
	}
	return nil
}
