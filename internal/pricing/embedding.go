package pricing

import "github.com/nguyenha935/manager-key-pro/internal/store"

// Hai lý do một model được coi là model embedding mà gói này trả lời được.
// Đường embeddings ghi lý do cạnh từng model để người vận hành biết vì sao nó
// được gọi thử.
const (
	EmbeddingByName    = "name"
	EmbeddingByLiteLLM = "litellm"
)

// IsEmbedding nói một tên model có phải model embedding không, và vì sao.
//
// Hai tầng, tầng rẻ trước: tên model (FormatOf), rồi loại model litellm khai.
// Máy chủ không có trường nào nói một model là embedding, nên đây là mọi bằng
// chứng có được trước khi gọi thử. Tầng thứ ba là người vận hành tự đánh dấu,
// và nó nằm ở đường embeddings vì nó là một quyết định chứ không phải một số
// liệu về giá.
//
// Lỗi đọc bảng chỉ làm mất tầng litellm, không làm hỏng câu trả lời theo tên.
func IsEmbedding(db *store.DB, model string) (bool, string) {
	if FormatOf(model) == FormatEmbedding {
		return true, EmbeddingByName
	}
	if db == nil {
		return false, ""
	}
	bare, _ := normalizeName(model)
	var mode string
	if err := db.SQL().QueryRow(
		`SELECT mode FROM model_modes WHERE model = ? AND mode = 'embedding' LIMIT 1`,
		Canonical(bare)).Scan(&mode); err == nil {
		return true, EmbeddingByLiteLLM
	}
	return false, ""
}
