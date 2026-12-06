package pricing

import "github.com/nguyenha935/manager-key-pro/internal/store"

// Hai lý do một model được coi là model rerank mà gói pricing trả lời được.
const (
	RerankByName    = "name"
	RerankByLiteLLM = "litellm"
)

// IsRerank nói một tên model có phải model rerank không, và vì sao.
//
// Tầng 1 kiểm tên model (FormatOf == FormatRerank). Tầng 2 tra bảng model_modes
// của LiteLLM (mode = 'rerank') để nhận ra cả những model không mang chữ
// "rerank" ở tiền tố (như bge-reranker-v2-m3, jina-colbert-v2).
func IsRerank(db *store.DB, model string) (bool, string) {
	if FormatOf(model) == FormatRerank {
		return true, RerankByName
	}
	if db == nil {
		return false, ""
	}
	bare, _ := normalizeName(model)
	name := Canonical(bare)
	var mode string
	if err := db.SQL().QueryRow(`
		SELECT mode FROM model_modes
		 WHERE mode = 'rerank'
		   AND (model = ?1 OR (length(model) > length(?1) + 1
		        AND substr(model, -length(?1)) = ?1
		        AND substr(model, -length(?1) - 1, 1) = '/'))
		 LIMIT 1`, name).Scan(&mode); err == nil {
		return true, RerankByLiteLLM
	}
	return false, ""
}
