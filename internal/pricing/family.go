package pricing

import "strings"

// HỌ VÀ ĐỊNH DẠNG: hai câu hỏi phải trả lời được trước khi dám map giá.
//
// Gói này từ chối đoán giá theo họ trên đường tra giá, và điều đó không đổi.
// Nhưng khi KHÔNG nguồn nào niêm yết một model, phép chọn giữa "đoán một giá
// gần đúng" và "phục vụ không công" cần một phép đo độ gần, và hai hàm dưới
// đây là phép đo ấy.
//
// Chúng KHÔNG dùng lại familyProvider. Hàm đó trả lời một câu khác — model này
// do nhà phát hành nào làm ra — và nó gộp gpt với o3 vào cùng một tên, trả rỗng
// cho codex, và tồn tại chỉ để gắn cờ nhà phát hành cho một hàng giá đã đồng
// bộ. Sửa nó để phục vụ phép map sẽ làm hỏng cờ ấy, đúng loại hỏng đã ghi lại
// ở dedupeRows.

// Format là loại đầu ra của một model, tức thứ quyết định model đó đọc bảng giá
// nào của nhà cung cấp.
type Format string

// Các định dạng nhận ra được. Danh sách này xếp theo mức độ nhà cung cấp TÁCH
// RIÊNG bảng giá, không phải theo mức độ quan trọng của phương thức.
const (
	FormatText          Format = "text"
	FormatCode          Format = "code"
	FormatImage         Format = "image"
	FormatVideo         Format = "video"
	FormatAudio         Format = "audio"
	FormatSpeech        Format = "speech"
	FormatTranscription Format = "transcription"
	FormatEmbedding     Format = "embedding"
	FormatRerank        Format = "rerank"
	FormatOCR           Format = "ocr"
	FormatModeration    Format = "moderation"
)

// tokenSeparators là mọi ký tự ngăn cách trong tên model.
//
// Dấu chấm KHÔNG có ở đây: "3.0" phải là một token để phép so biến thể chấm và
// gạch còn chỗ bám. Tên thật trong bảng giá có cả "gemini-2.5-pro:batch" lẫn
// "gemini-2.5-pro@eu", nên hai dấu ấy phải cắt.
const tokenSeparators = "-_:@/ "

// nameTokens cắt một tên model thành các token, sau khi bỏ tiền tố nhà bán lại
// và cắt các hậu tố tầng.
//
// Bỏ tiền tố là bắt buộc: 2.626 trong số tên của bảng giá đã đồng bộ có dấu
// gạch chéo, và giữ nó lại thì token đầu thành "@cf" hay "deepinfra", phá cả
// phép nhận họ lẫn phép nhận định dạng.
func nameTokens(model string) []string {
	bare := bareName(model)
	if bare == "" {
		return nil
	}
	return strings.FieldsFunc(bare, func(r rune) bool {
		return strings.ContainsRune(tokenSeparators, r)
	})
}

// bareName trả tên trần: bỏ phần trước dấu gạch chéo cuối, bỏ hậu tố tầng.
func bareName(model string) string {
	name := Canonical(model)
	if i := strings.LastIndexByte(name, '/'); i >= 0 {
		name = name[i+1:]
	}
	// Cắt lặp: "gemini-3.8-flash-high-thinking" phải rụng cả hai tầng.
	for changed := true; changed; {
		changed = false
		for _, suffix := range tierSuffixes {
			if strings.HasSuffix(name, suffix) && len(name) > len(suffix) {
				name = name[:len(name)-len(suffix)]
				changed = true
			}
		}
	}
	return strings.Trim(name, "-")
}

// formatRule là một dòng của bảng nhận định dạng.
type formatRule struct {
	format Format
	// exact là các token phải khớp NGUYÊN VẸN.
	exact []string
	// prefix là các tiền tố token.
	prefix []string
}

// formatRules xếp theo thứ tự xét, và khớp đầu tiên thắng.
//
// Hai điều đáng nói, cả hai đều là quyết định chứ không phải bỏ sót:
//
// "vision" KHÔNG nằm trong nhóm ảnh. Một model vision nhận ảnh VÀO và trả chữ
// RA; bảng giá của nó là bảng giá chữ. deepseek-v4-flash-vision-exp đang được
// máy chủ phục vụ và có giá chữ thật.
//
// "code" và "coder" khớp NGUYÊN VẸN chứ không theo tiền tố, vì "codex" chứa
// "code". Đo trên bảng giá thật: 22 tên chứa codex, 168 chứa code. Khớp theo
// tiền tố sẽ xếp codex-auto-review vào nhóm code và tách nó khỏi codex-mini,
// tức tách nó khỏi đúng hai ứng viên duy nhất map được.
var formatRules = []formatRule{
	// Năm token nguyên vẹn là năm họ model embedding đặt tên không có chữ
	// "embed": bge-m3, multilingual-e5-large, gte-qwen2, all-MiniLM-L6-v2,
	// voyage-3. Thiếu chúng thì đường embeddings không nhận ra model mà người
	// vận hành vừa khai, và phép map giá xếp chúng chung nhóm với model chữ.
	// Rerank ĐỨNG TRƯỚC Embedding: "rerank" là tên tác vụ cụ thể, còn "bge" và
	// "voyage" là tên họ hãng làm cả hai loại model. Đặt ngược thì bge-reranker-v2-m3
	// và voyage-rerank-2.5 bị nhận nhầm là model embedding.
	{format: FormatRerank, prefix: []string{"rerank"}, exact: []string{"rank", "ranker"}},
	{format: FormatEmbedding, prefix: []string{"embed"},
		exact: []string{"bge", "e5", "gte", "minilm", "voyage"}},
	{format: FormatTranscription, exact: []string{"whisper", "transcribe", "transcription", "stt", "asr"}},
	{format: FormatSpeech, exact: []string{"tts", "speech", "voice"}},
	{format: FormatAudio, exact: []string{"audio", "realtime"}},
	{format: FormatVideo, exact: []string{"video", "veo", "sora", "kling"}},
	{format: FormatImage, exact: []string{"image", "images", "imagen", "dall", "dalle", "flux", "diffusion", "midjourney"}},
	{format: FormatOCR, exact: []string{"ocr"}},
	{format: FormatModeration, exact: []string{"moderation", "guard", "guardrail", "shield"}},
	{format: FormatCode, exact: []string{"code", "coder", "codestral"}},
}

// FormatOf đọc định dạng từ tên model.
//
// Khớp theo TOKEN chứ không theo chuỗi con. Đó là điều làm hai cặp bao hàm
// phiền phức biến mất: "embed" với "embedding", "code" với "coder". Dưới phép
// khớp chuỗi con, thứ tự giữa chúng thành ra quan trọng và dễ sai; dưới phép
// khớp token, chúng chỉ là hai token cùng trỏ về một định dạng.
//
// Model đa phương thức lấy khớp ĐẦU TIÊN trong bảng. gemini-2.5-flash-native-audio
// là audio vì nhà cung cấp có dòng giá token audio riêng cho nó; tính nó theo
// giá của anh em chữ là đúng cái sai mà cả gói này dựng ra để chặn.
func FormatOf(model string) Format {
	tokens := nameTokens(model)
	for _, rule := range formatRules {
		for _, token := range tokens {
			for _, want := range rule.exact {
				if token == want {
					return rule.format
				}
			}
			for _, want := range rule.prefix {
				if strings.HasPrefix(token, want) {
					return rule.format
				}
			}
		}
	}
	return FormatText
}

// familyAlias gom các tên gọi khác nhau của cùng một hồ giá.
//
// Ngắn có chủ đích. Mỗi dòng thêm vào là một khẳng định rằng hai họ CHIA CHUNG
// bảng giá, và khẳng định sai ở đây là thu sai tiền. gemma KHÔNG gộp về gemini
// và o3 KHÔNG gộp về gpt, vì chúng có bảng giá riêng.
var familyAlias = map[string]string{
	"kimi":      "moonshot",
	"zhipu":     "glm",
	"chatgpt":   "gpt",
	"codestral": "mistral",
	"ministral": "mistral",
	"magistral": "mistral",
}

// FamilyOf trả tên họ của một model, tức nhãn gom các model chia chung một bảng
// giá. Rỗng khi tên không đọc được.
//
// Luật: token đầu của tên trần, cắt phần đuôi là chữ số. Phép cắt đuôi số là
// thứ gom "qwen3.8-max" về cùng hồ với "qwen-image" — 266 tên qwen trong bảng
// giá thật nằm rải ở cả hai dạng.
func FamilyOf(model string) string {
	tokens := nameTokens(model)
	if len(tokens) == 0 {
		return ""
	}
	head := tokens[0]
	trimmed := strings.TrimRight(head, "0123456789.")
	// Giữ nguyên khi phép cắt ăn gần hết: "o1", "o3", "o4" là tên họ thật, và
	// rút chúng về "o" sẽ gộp ba bảng giá khác nhau vào một hồ.
	if len(trimmed) < 2 {
		trimmed = head
	}
	if alias, known := familyAlias[trimmed]; known {
		return alias
	}
	return trimmed
}
