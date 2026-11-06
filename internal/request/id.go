package request

import (
	"crypto/rand"
	"encoding/hex"
)

// NewID sinh mã request dạng UUID ngẫu nhiên, cùng dạng mã máy chủ đặt. Chỉ
// các đường plugin tự phục vụ (embeddings, Live) cần nó: lượt đi qua máy chủ
// mang mã của máy chủ.
func NewID() string {
	b := make([]byte, 16)
	_, _ = rand.Read(b)
	b[6] = (b[6] & 0x0f) | 0x40
	b[8] = (b[8] & 0x3f) | 0x80
	h := hex.EncodeToString(b)
	return h[:8] + "-" + h[8:12] + "-" + h[12:16] + "-" + h[16:20] + "-" + h[20:]
}
