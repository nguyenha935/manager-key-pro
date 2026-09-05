package logging

import (
	"encoding/json"
	"strings"
	"unicode/utf8"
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
// PHÉP ĐẾM TẠM LÀ PHÉP CỦA 9ROUTER: ~4 KÝ TỰ MỘT TOKEN, HẰNG SỐ.
//
// Bản trước dùng một tỉ lệ HỌC ĐƯỢC theo (nhà cung cấp, model), đo lại mỗi vòng
// janitor rồi ghi vào settings (q61_bytes_per_token:*, q64_bytes_per_token_model:*).
// Nó có lý lẽ đo được — kiro 3,67 byte/token, pix4k 2,58, nên một hằng số 4 lệch
// 8–35% — nhưng lý lẽ đó bỏ qua đúng cái giá anh Hà bắt: SỐ TIỀN CỦA MỘT REQUEST
// PHỤ THUỘC MỘT THAM SỐ MÁY TỰ SỬA SAU LƯNG. Cùng một request, tuần này và tuần
// sau ra hai số tiền khác nhau, và không ai đọc được vì sao.
//
// 9Router giải khác: estimateInputTokens = Math.ceil(JSON.stringify(body).length/4),
// estimateOutputTokens = Math.max(1, floor(contentLength/4)) — MỘT hằng số cho mọi
// nhà cung cấp (open-sse/utils/usageTracking.js). Đo lại luật này trên 4.750 hàng
// thật của mkp (2026-09-05, nhóm không cache): 2.021 hàng lệch dưới 10%, 1.379 hàng
// 10–25%, 1.286 hàng 25–50%, 64 hàng trên 50%. Sai số cùng cỡ với tỉ lệ học được,
// nhưng KHÔNG DRIFT và đọc được bằng mắt.
//
// Hai điều 9Router làm mà bản trước không làm, và chúng quan trọng hơn con số:
//
//  1. Số ước lượng luôn đeo nhãn `estimated` đi suốt tới DB, màn hình, hạn mức.
//  2. Số TRẢ CHO CLIENT được cộng ~2000 token đệm chống vỡ context, còn số ĐI VÀO
//     TIỀN là số RAW không đệm (estimateUsageRaw — "the number used for accounting,
//     cost, and quota so estimated usage is never padded"). mkp không cộng đệm ở
//     đâu cả nên nó chỉ cần giữ đúng vế thứ hai: số ghi vào cột là số thô.
//
// ĐO TRÊN SỐ KÝ TỰ, KHÔNG TRÊN THÂN ĐÃ LƯU. Bản đầu chia len(request_context) cho
// 4, và cột đó bị capExcerpt chặn ở 32KB nên nó đo cái trần chứ không đo prompt:
// cả 164 hàng ước lượng trên hệ thật ghi đúng một giá trị 8.195 (32.768 + 14 byte
// nhãn cắt, chia 4), không một hàng nào khác. Chạy lại parser lên thân của 9 hàng
// trong nhóm ra 36.575 → 266.637 token vào — thấp hơn thật khoảng 14 lần.

// CharsPerToken là hằng số của 9Router. Một con số, một chỗ.
const CharsPerToken = 4.0

// EstimateInput là mọi thứ một lần tự đếm cần, và KHÔNG có thân request đã cắt.
//
// Cả hai chiều đều là SỐ KÝ TỰ đã đếm sẵn, chia cho một hằng số. Truyền ĐỘ DÀI như
// một con số làm cái sai "đo cái trần" ở trên không viết lại được: không còn chuỗi
// nào để chia.
type EstimateInput struct {
	// RequestChars là SỐ KÝ TỰ thật của thân request (cột request_chars, v30), đếm ở
	// intercept_before trước khi cắt và trước khi lọc secret.
	RequestChars int64
	// RequestBytes là bậc DỰ PHÒNG cho hàng cũ sinh trước v30, khi RequestChars = 0.
	// Thân toàn ASCII thì hai số bằng nhau; thân tiếng Việt thì nó đếm phồng, và đếm
	// phồng vẫn hơn không đếm gì — nhưng chỉ dùng khi không còn số nào khác.
	RequestBytes int64
	// ServedContentChars là số ký tự nội dung upstream đã trả, cộng dồn theo từng
	// khung ngay lúc stream còn chạy (cột served_content_chars, v30).
	ServedContentChars int64
	// ResponseBody là bậc DỰ PHÒNG của chiều RA: hàng cũ chưa có cột cộng dồn thì
	// đếm lại trên thân đã lưu. Thân bị chặn 64KB nên bậc này đếm THIẾU phần giữa đã
	// cắt — đó chính là lý do cột cộng dồn ra đời.
	ResponseBody string
}

// inputChars trả số ký tự dùng cho chiều VÀO, kèm bậc dự phòng.
func (in EstimateInput) inputChars() int64 {
	if in.RequestChars > 0 {
		return in.RequestChars
	}
	return in.RequestBytes
}

// outputChars trả số ký tự dùng cho chiều RA, kèm bậc dự phòng.
func (in EstimateInput) outputChars() int64 {
	if in.ServedContentChars > 0 {
		return in.ServedContentChars
	}
	return ServedContentChars(in.ResponseBody)
}

// EstimatedUsage là kết quả một lần tự đếm. Zero value nghĩa là không đếm được.
type EstimatedUsage struct {
	InputTokens  int64
	OutputTokens int64
}

// Any báo có đếm được gì không.
func (e EstimatedUsage) Any() bool { return e.InputTokens > 0 || e.OutputTokens > 0 }

// EstimateUsage đếm token vào từ số ký tự của thân request và token ra từ số ký tự
// nội dung upstream đã trả, cả hai chia CharsPerToken.
//
// Không có ký tự vào nào thì chiều VÀO bỏ trống — đoán token vào từ độ dài phản hồi
// là bịa. Không có bằng chứng nội dung nào thì cả hai chiều bỏ trống: tự đếm cho
// một lượt chưa phục vụ là tính tiền một việc chưa xảy ra.
func EstimateUsage(in EstimateInput) EstimatedUsage {
	served := in.outputChars()
	if served <= 0 && strings.TrimSpace(in.ResponseBody) == "" {
		return EstimatedUsage{}
	}
	out := EstimatedUsage{}
	if chars := in.inputChars(); chars > 0 {
		out.InputTokens = int64(float64(chars) / CharsPerToken)
	}
	if served > 0 {
		out.OutputTokens = int64(float64(served) / CharsPerToken)
		if out.OutputTokens == 0 {
			out.OutputTokens = 1
		}
	}
	return out
}

// ServedContentChars đếm số KÝ TỰ upstream đã trả trong một hoặc nhiều khung SSE.
//
// Đếm ký tự chứ không đếm byte, cùng lý do như request_chars: phép chia là
// ~4 ký tự một token (9Router), nên đưa số byte vào là đếm phồng gấp ba với mọi
// nội dung tiếng Việt — mà nội dung sinh ra cho anh Hà thì phần lớn là tiếng Việt.
//
// Gọi được cho MỘT khung (đường cộng dồn ở handleStreamChunk) hoặc cho cả thân đã
// lưu (đường dự phòng cho hàng cũ chưa có cột served_content_chars). Cùng một hàm
// nên hai đường không thể lệch định nghĩa "nội dung đã phục vụ".
func ServedContentChars(body string) int64 { return int64(servedContentLength(body)) }

// servedContentLength đếm số ký tự upstream ĐÃ TRẢ, tính cả tool-call.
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
			// PHẢN HỒI KHÔNG STREAM của Anthropic Messages: mảng content ở CẤP CAO
			// NHẤT, không phải content_block của SSE.
			//
			// Thiếu vế này là đếm 0 ký tự ra cho MỌI lượt không stream. Đo trên hệ
			// thật 2026-09-05 ngay sau khi bật cột served_content_chars: hàng
			// 76e94f64 và 61d631b2 có thân 247 byte, output_tokens 7 của host, mà bộ
			// đếm ghi 0. Hàng nào host im lặng thì chiều RA của nó miễn phí.
			Content []struct {
				Text  string          `json:"text"`
				Name  string          `json:"name"`
				Input json.RawMessage `json:"input"`
			} `json:"content"`
			// Gemini: candidates[].content.parts[].text
			Candidates []struct {
				Content *struct {
					Parts []struct {
						Text string `json:"text"`
					} `json:"parts"`
				} `json:"content"`
			} `json:"candidates"`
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
					Content   string `json:"content"`
					Reasoning string `json:"reasoning_content"`
					// Phản hồi không stream của OpenAI mang tool call ở message,
					// không ở delta. Byte của tool-call LÀ output có tính tiền —
					// bài học đã đo ở 9Router (2.156 hàng Kiro đọc thành miễn phí).
					ToolCalls []struct {
						Function *struct {
							Name      string `json:"name"`
							Arguments string `json:"arguments"`
						} `json:"function"`
					} `json:"tool_calls"`
				} `json:"message"`
			} `json:"choices"`
		}
		if errUnmarshal := json.Unmarshal([]byte(payload), &frame); errUnmarshal != nil {
			continue
		}
		if d := frame.Delta; d != nil {
			total += runes(d.Text) + runes(d.Thinking) + runes(d.PartialJSON)
		}
		if b := frame.ContentBlock; b != nil {
			total += runes(b.Name) + runes(b.Text)
		}
		for i := range frame.Content {
			block := &frame.Content[i]
			total += runes(block.Text) + runes(block.Name) + runes(string(block.Input))
		}
		for i := range frame.Candidates {
			if c := frame.Candidates[i].Content; c != nil {
				for j := range c.Parts {
					total += runes(c.Parts[j].Text)
				}
			}
		}
		for i := range frame.Choices {
			if d := frame.Choices[i].Delta; d != nil {
				total += runes(d.Content) + runes(d.ReasoningContent) + runes(d.Reasoning)
				for j := range d.ToolCalls {
					if f := d.ToolCalls[j].Function; f != nil {
						total += runes(f.Name) + runes(f.Arguments)
					}
				}
			}
			if m := frame.Choices[i].Message; m != nil {
				total += runes(m.Content) + runes(m.Reasoning)
				for j := range m.ToolCalls {
					if f := m.ToolCalls[j].Function; f != nil {
						total += runes(f.Name) + runes(f.Arguments)
					}
				}
			}
		}
	}
	return total
}

// runes đếm ký tự, không đếm byte.
func runes(s string) int { return utf8.RuneCountInString(s) }
