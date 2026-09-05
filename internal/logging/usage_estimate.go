package logging

import (
	"encoding/json"
	"strings"
)

// TỰ ĐẾM khi không nguồn nào báo token.
//
// VÌ SAO CẦN: đường usage của host là nguồn DUY NHẤT mkp từng có, và nó im lặng
// theo nhà cung cấp. Đo trên hệ thật 2026-09-01: credential
// openai-compatibility:xpiki phục vụ 87/87 lượt với 0 token vào, 0 token ra, 0
// cache; 38/38 hàng gpt-5.6-sol có tool_calls trong thân đều 0 token và thân của
// chúng KHÔNG chứa khung usage nào để mà đọc lại. Với nhóm đó, "đọc lại từ thân"
// cũng hết đường — chỉ còn tự đếm.
//
// 9Router giải đúng chuyện này (open-sse/utils/stream.js:110, patch của anh Hà):
// stream kết thúc THÀNH CÔNG mà không usage hợp lệ thì gọi estimateUsageRaw, ~4
// ký tự một token, và gắn cờ `estimated: true` để mọi tầng phân biệt được số suy
// ra với số nhà cung cấp đo. mkp không có bản nào của đường này.
//
// Ở mkp, ước lượng ghi vào cột recovered_* với usage_source='estimated', nên nó
// KHÔNG trộn vào input_tokens/output_tokens của host: hàng nào host báo sau thì
// AttachUsage xoá phần ước lượng đúng như nó đã xoá phần cứu.
//
// CHIỀU VÀO ĐO TRÊN CỘT SỐ, KHÔNG TRÊN THÂN ĐÃ LƯU. Bản đầu chia
// len(request_context) cho 4, và cột đó bị capExcerpt chặn ở 32KB nên nó đo cái
// trần chứ không đo prompt: cả 164 hàng ước lượng trên hệ thật ghi đúng một giá
// trị 8.195 (32.768 + 14 byte nhãn cắt, chia 4), không một hàng nào khác. Chạy
// lại parser lên thân của 9 hàng trong nhóm ra 36.575 → 266.637 token vào, trung
// bình 118.796 — thấp hơn thật khoảng 14 lần. Mọi lượt Claude Code đều vượt trần
// nên cả nhóm bị đóng đinh ở đó. Từ bản này chiều VÀO đọc request_bytes
// (migrate v25), đo ở intercept_before trước mọi phép cắt.

// TỈ LỆ KHÔNG CÒN LÀ HẰNG SỐ. Bản trước dùng 4 cho mọi nhà cung cấp (con số của
// 9Router), và nó sai đo được: trên hàng host có cả request_bytes lẫn số host tự
// đo, tỉ lệ thật là kiro 3,67 byte/token và openai-compatible-pix4k 2,58 — dùng 4
// là đếm thiếu 8% ở nhóm đầu, 35% ở nhóm sau. Tỉ lệ giờ đo từ chính dữ liệu của
// nhà cung cấp đó (store.CalibrateBytesPerToken) và truyền vào qua EstimateInput.

// EstimateInput là mọi thứ một lần tự đếm cần, và KHÔNG có thân request đã cắt.
//
// Vì sao là một struct chứ hai chuỗi như bản trước: bản trước nhận
// (requestBody, responseBody) rồi chia len(requestBody) cho 4. requestBody đến
// từ cột request_context, mà cột đó bị capExcerpt chặn ở 32KB — nên với mọi
// prompt vượt trần nó không đo prompt, nó đo cái trần, và cả 12 hàng ước lượng
// trên hệ thật ghi đúng một giá trị 8.195 (= 32.782/4) dù prompt thật của một
// hàng trong đó là 104.324 token. Truyền ĐỘ DÀI như một con số làm cái sai đó
// không viết lại được: không còn chuỗi nào để chia.
type EstimateInput struct {
	// RequestBytes là độ dài THẬT của thân request, cột request_bytes (v25), đo ở
	// intercept_before trước khi cắt và trước khi lọc secret.
	RequestBytes int64
	// BytesPerToken là tỉ lệ ĐÃ HIỆU CHUẨN cho nhà cung cấp của hàng này. <= 0 thì
	// dùng mặc định 4 — xem store.BytesPerTokenFor.
	BytesPerToken float64
	// ResponseBody là thân phản hồi đã lưu. Chiều RA đếm trên NỘI DUNG đã trả nên
	// nó cần chuỗi thật, không phải độ dài: chỉ text/reasoning/tool được tính,
	// còn vỏ giao thức SSE thì không.
	ResponseBody string
}

// bytesPerTokenFallback dùng khi lời gọi không truyền tỉ lệ nào.
const bytesPerTokenFallback = 4.0

// ratio trả tỉ lệ dùng cho lần đếm này.
func (in EstimateInput) ratio() float64 {
	if in.BytesPerToken > 0 {
		return in.BytesPerToken
	}
	return bytesPerTokenFallback
}

// EstimatedUsage là kết quả một lần tự đếm. Zero value nghĩa là không đếm được.
type EstimatedUsage struct {
	InputTokens  int64
	OutputTokens int64
}

// Any báo có đếm được gì không.
func (e EstimatedUsage) Any() bool { return e.InputTokens > 0 || e.OutputTokens > 0 }

// EstimateUsage đếm token vào từ ĐỘ DÀI THẬT của thân request và token ra từ
// NỘI DUNG upstream đã trả.
//
// RequestBytes = 0 thì chiều VÀO bỏ trống — không có số đo nào, và đoán token vào
// từ độ dài phản hồi là bịa. ResponseBody rỗng thì cả hai chiều bỏ trống: không
// có bằng chứng nào cho thấy lượt gọi đã phục vụ, mà tự đếm cho một lượt chưa
// phục vụ là tính tiền một việc chưa xảy ra.
func EstimateUsage(in EstimateInput) EstimatedUsage {
	if strings.TrimSpace(in.ResponseBody) == "" {
		return EstimatedUsage{}
	}
	ratio := in.ratio()
	out := EstimatedUsage{}
	if in.RequestBytes > 0 {
		out.InputTokens = int64(float64(in.RequestBytes) / ratio)
	}
	if content := servedContentLength(in.ResponseBody); content > 0 {
		out.OutputTokens = int64(float64(content) / ratio)
		if out.OutputTokens == 0 {
			out.OutputTokens = 1
		}
	}
	return out
}

// servedContentLength đếm số ký tự upstream ĐÃ TRẢ, tính cả byte của tool-call.
//
// BYTE CỦA TOOL-CALL LÀ OUTPUT CÓ TÍNH TIỀN — bài học đo được ở 9Router
// (fix-kiro-usage-and-bad-body-scope, defect 1): totalContentLength thiếu
// tool.name.length + arguments nên lượt nào chỉ trả về một tool call báo OUT = 0,
// và 2.156 hàng Kiro của một account đọc thành miễn phí. Đúng hình dạng của 38
// hàng gpt-5.6-sol ở mkp: thân đầy đủ tool_calls, token 0.
//
// Đếm trên các khung SSE đã lưu, bỏ phần vỏ giao thức: chỉ text, reasoning, tên
// tool và arguments của nó là thứ upstream thật sự sinh ra.
func servedContentLength(responseBody string) int {
	total := 0
	for _, payload := range jsonPayloads(responseBody) {
		var frame struct {
			// Anthropic: content_block_delta mang text/thinking.
			Delta *struct {
				Text        string `json:"text"`
				Thinking    string `json:"thinking"`
				PartialJSON string `json:"partial_json"`
			} `json:"delta"`
			// Anthropic content_block_start: tool_use mang tên tool.
			ContentBlock *struct {
				Name string `json:"name"`
				Text string `json:"text"`
			} `json:"content_block"`
			// OpenAI-shaped: choices[].delta mang content/reasoning/tool_calls.
			Choices []struct {
				Delta *struct {
					Content          string `json:"content"`
					ReasoningContent string `json:"reasoning_content"`
					Reasoning        string `json:"reasoning"`
					ToolCalls        []struct {
						Function *struct {
							Name      string `json:"name"`
							Arguments string `json:"arguments"`
						} `json:"function"`
					} `json:"tool_calls"`
				} `json:"delta"`
				Message *struct {
					Content string `json:"content"`
				} `json:"message"`
			} `json:"choices"`
		}
		if errUnmarshal := json.Unmarshal([]byte(payload), &frame); errUnmarshal != nil {
			continue
		}
		if d := frame.Delta; d != nil {
			total += len(d.Text) + len(d.Thinking) + len(d.PartialJSON)
		}
		if b := frame.ContentBlock; b != nil {
			total += len(b.Name) + len(b.Text)
		}
		for i := range frame.Choices {
			if d := frame.Choices[i].Delta; d != nil {
				total += len(d.Content) + len(d.ReasoningContent) + len(d.Reasoning)
				for j := range d.ToolCalls {
					if f := d.ToolCalls[j].Function; f != nil {
						total += len(f.Name) + len(f.Arguments)
					}
				}
			}
			if m := frame.Choices[i].Message; m != nil {
				total += len(m.Content)
			}
		}
	}
	return total
}
