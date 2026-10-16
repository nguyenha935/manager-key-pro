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
	// Khớp tên đầy đủ, HOẶC tên đứng sau dấu gạch chéo cuối của một khoá
	// litellm: normalizeName chỉ bỏ tiền tố nhà bán lại nó biết, còn litellm
	// đặt nhiều model embedding dưới tiền tố của nền tảng (vertex_ai/,
	// jina_ai/, bedrock/...). So bằng substr chứ không bằng LIKE: dấu gạch
	// dưới trong tên model là ký tự đại diện của LIKE.
	bare, _ := normalizeName(model)
	name := Canonical(bare)
	var mode string
	if err := db.SQL().QueryRow(`
		SELECT mode FROM model_modes
		 WHERE mode = 'embedding'
		   AND (model = ?1 OR (length(model) > length(?1) + 1
		        AND substr(model, -length(?1)) = ?1
		        AND substr(model, -length(?1) - 1, 1) = '/'))
		 LIMIT 1`, name).Scan(&mode); err == nil {
		return true, EmbeddingByLiteLLM
	}
	return false, ""
}
