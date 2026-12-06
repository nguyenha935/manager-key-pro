package tokens

// Usage là số liệu gom được từ một luồng, cộng dồn theo từng khung khi khung
// đi qua.
//
// CHIỀU VÀO GOM THEO ẢNH CHỤP, KHÔNG THEO TỪNG TRƯỜNG. Chiều ra vẫn lấy lớn
// nhất, vì các khung delta lớn dần.
//
// Bản trước lấy lớn nhất cho CẢ ba trường của chiều vào, và nó ghép con số của
// hai khung khác nhau. Đo trên log gốc của máy chủ ngày 2026-09-19, một luồng
// gpt-5.6-terra qua codex:
//
//	khung mở đầu : {"input_tokens": 169666, "output_tokens": 0}
//	khung cuối   : {"input_tokens": 8688, "cache_read_input_tokens": 170496, ...}
//
// Khung mở đầu là con số máy chủ TỰ ĐOÁN lúc mở luồng, không cùng ảnh với khung
// cuối. Lấy lớn nhất theo từng trường cho 169.666 vào cộng 170.496 đệm, tức
// 340.162 token cho một lượt mà lời khai thật là 179.184 - phình 1,90 lần. Một
// luồng deepseek cùng ngày: khung mở đầu khai 182.402, khung cuối khai
// 3.073 + 132.096 = 135.169, và 135.169 khớp ĐÚNG prompt_tokens mà upstream
// khai ở đoạn API RESPONSE. Khung cuối là ảnh thật.
//
// Đo trên 400 lượt gần nhất: 80 lượt lệch quá 5%, tổng chiều vào phình 1,24
// lần, tức 1.984.014 token không tồn tại.
//
// Luật mới, phân biệt bằng việc khung có TỰ KHAI token vào hay không:
//
//	khung tự khai input_tokens (hoặc prompt_tokens) -> cả ba con số thuộc cùng
//	  một ảnh chụp, nên nó THAY ảnh đang giữ;
//	khung không tự khai -> nó chỉ bổ sung phần đệm, nên nó GỘP vào ảnh đang có.
//
// Luật này đúng với cả ba hình dạng thật trong kho mẫu và trên log máy chủ.
// Lối Anthropic thật là hai khung BỔ SUNG nhau, và đó là lý do phép gộp cũ tồn
// tại: khung mở đầu khai {input_tokens: 56217, cache_read: 0}, khung sau khai
// {cache_read: 47104} mà KHÔNG nhắc input_tokens. Còn khung cuối của luồng đã
// dịch thì tự khai input_tokens kèm phần đệm, tức nó nói trọn câu.
type Usage struct {
	Input      int64
	CacheRead  int64
	CacheWrite int64
	Output     int64
	Reasoning  int64
	// Tổng do nhà cung cấp khai, nếu có. Không phải phép cộng của các khoản
	// trên: nó là một lời khai riêng, và chỗ nó mâu thuẫn với các khoản là dấu
	// hiệu số liệu không đáng tin.
	Total int64

	// Hai cờ dưới đây ghi BẰNG CHỨNG về quy ước, không phải suy đoán. Chúng
	// bật theo TÊN TRƯỜNG xuất hiện trong khung.
	//
	// Ba trạng thái chứ không phải hai: một khung chỉ khai token vào mà không
	// khai phần đệm nào thì không nói gì về quy ước, và không được coi là bằng
	// chứng cho bên nào.
	SawSeparate bool // phần đệm nằm NGOÀI token vào (lối Anthropic)
	SawSubset   bool // phần đệm nằm TRONG token vào (lối OpenAI, Gemini, DeepSeek)

	// SearchUnits là số đơn vị tìm kiếm nhà cung cấp khai (Cohere Rerank).
	SearchUnits int64

	HaveInput  bool
	HaveOutput bool

	// InputFromOpening nói ảnh chụp chiều vào đang giữ lấy từ khung message_start
	// và chưa khung nào sau đó khai lại. Với luồng máy chủ dịch sang định dạng
	// Claude từ nhà cung cấp không phải Claude, con số ở khung ấy là số máy chủ
	// TỰ ĐẾM, không phải lời khai; xem Reconcile.
	InputFromOpening bool
	// OpeningInput là token vào của khung message_start, giữ lại kể cả khi khung
	// sau khai lại. Luồng đã dịch chạy trọn cho cặp số máy chủ đếm và lời khai
	// cuối, từ đó học hệ số hiệu chỉnh cho luồng bị cắt; xem OpeningFactor.
	OpeningInput int64
}

// Any báo đã gom được gì chưa.
func (u Usage) Any() bool { return u.HaveInput || u.HaveOutput || u.SearchUnits > 0 }

// RealOutput báo luồng này đã thật sự trả chữ cho người dùng hay chưa, xét
// theo số liệu nhà cung cấp khai.
//
// So với PlaceholderOutput chứ không phải với 0. Xem chính hằng ấy: tiền đề
// "Anthropic khai 1 ở khung mở đầu" đã bị số đo bác, nhưng ngưỡng vẫn giữ vì
// chiều sai của nó là hoàn tiền, không phải thu tiền.
func (u Usage) RealOutput() bool { return u.Output > PlaceholderOutput }

// Merge gom số liệu của một khung vào bộ đếm.
func (u *Usage) Merge(payload string) {
	f, ok := parseFrame(payload)
	if !ok {
		return
	}
	opening := f.Type == "message_start"
	for _, n := range f.nodesOf() {
		u.mergeNode(n, opening)
	}
}

func (u *Usage) mergeNode(n node, opening bool) {
	in, cacheRead, cacheWrite, haveIn := n.inputOf()
	if haveIn {
		u.HaveInput = true
		// KHUNG TỰ KHAI TOKEN VÀO thì cả ba con số của nó thuộc CÙNG một ảnh
		// chụp, nên nó THAY ảnh đang giữ. Khung không tự khai token vào chỉ bổ
		// sung phần đệm cho ảnh đang có, nên nó GỘP.
		//
		// Ảnh toàn số 0 không được ghi đè: một khung giữ chỗ không xoá số thật.
		if n.InputTokens != nil || n.PromptTokens != nil {
			if in+cacheRead+cacheWrite > 0 {
				u.Input, u.CacheRead, u.CacheWrite = in, cacheRead, cacheWrite
				u.InputFromOpening = opening
				if opening {
					u.OpeningInput = in
				}
			}
		} else {
			u.CacheRead = max64(u.CacheRead, cacheRead)
			u.CacheWrite = max64(u.CacheWrite, cacheWrite)
		}
	}
	if out, haveOut := n.outputOf(); haveOut {
		u.HaveOutput = true
		u.Output = max64(u.Output, out)
	}
	// Suy luận và tổng vẫn lấy lớn nhất, chưa theo ảnh chụp như chiều vào. Đo
	// ngày 2026-09-25 trên 3.770 phản hồi đã dịch: 104 phản hồi mang
	// total_tokens, và không phản hồi nào có hai giá trị tổng, hay hai giá trị
	// suy luận, khác nhau. Chưa có số đo nào đòi đổi; khi có, hai trường này
	// phải đi theo ảnh chụp như chiều vào.
	u.Reasoning = max64(u.Reasoning, n.reasoningOf())
	u.Total = max64(u.Total, deref(n.TotalTokens))

	if n.cacheSeparate() {
		u.SawSeparate = true
	}
	if n.cacheSubset() {
		u.SawSubset = true
	}
}

// cacheSeparate báo khung này thuộc hình dạng mà phần đệm TÁCH RỜI token vào.
//
// Quyết định bằng TÊN TRƯỜNG có mặt, không bằng phép so số. Phép so số sai, và
// sai theo cả hai chiều: trên 2.307 hàng có phần đệm đo được ở hệ thật, 2.281
// hàng có token vào lớn hơn phần đệm chỉ vì lời nhắc dài hơn phần đã đệm, nên
// phép so kết luận "đã gồm" và bỏ mất 254 triệu token; còn 14 hàng cùng nhà
// cung cấp có token vào bằng 2 và phần đệm 748.437 thì phép so kết luận ngược
// lại. Cùng một quy ước, hai kết luận.
func (n node) cacheSeparate() bool {
	return n.CacheReadInputTokens != nil || n.CacheCreationInputTok != nil
}

// cacheSubset báo khung này thuộc hình dạng mà phần đệm ĐÃ nằm trong token vào.
func (n node) cacheSubset() bool {
	if n.InputTokensDetails != nil && n.InputTokensDetails.CachedTokens != nil {
		return true
	}
	if n.PromptCacheHitTokens != nil {
		return true
	}
	if d := n.PromptTokensDetails; d != nil {
		return d.CachedTokens != nil || d.CachedCreationTokens != nil || d.CacheCreationTokens != nil
	}
	return false
}

func (n node) outputOf() (int64, bool) {
	if n.OutputTokens != nil {
		return *n.OutputTokens, true
	}
	if n.CompletionTokens != nil {
		return *n.CompletionTokens, true
	}
	return 0, false
}

// reasoningOf đọc phần suy luận, và nó phải nhận CẢ HAI tên.
//
// Đọc trực tiếp trên log gốc: khung message_delta của endpoint v1-messages khai
// output_tokens_details.thinking_tokens, còn khung của v1-responses khai
// output_tokens_details.reasoning_tokens. Cùng một tầng, hai tên. Nhận một tên
// là bỏ mất phần suy luận của cả một họ — đo được 59 trong 60 tệp log gần nhất
// mang thinking_tokens.
func (n node) reasoningOf() int64 {
	if d := n.OutputTokensDetails; d != nil {
		if d.ReasoningTokens != nil {
			return *d.ReasoningTokens
		}
		if d.ThinkingTokens != nil {
			return *d.ThinkingTokens
		}
	}
	if d := n.CompletionTokensDetails; d != nil && d.ReasoningTokens != nil {
		return *d.ReasoningTokens
	}
	// Hai tên khai NGAY Ở CẤP usage: 1.087 khung mang reasoning_tokens và
	// 1.212 khung mang completion_thinking_tokens, lớn nhất 32.886 token. Bỏ
	// chúng là đọc cả phần suy luận của một họ nhà cung cấp thành không.
	if n.ReasoningTokensTop != nil {
		return *n.ReasoningTokensTop
	}
	if n.ThinkingTokensTop != nil {
		return *n.ThinkingTokensTop
	}
	return 0
}

// inputOf đọc token vào, ưu tiên lối Anthropic vì đó là dạng gốc của họ model
// đang phục vụ; lối OpenAI là bản dịch của cổng trung gian.
func (n node) inputOf() (in, cacheRead, cacheWrite int64, any bool) {
	if n.InputTokens != nil {
		in, any = *n.InputTokens, true
	} else if n.PromptTokens != nil {
		in, any = *n.PromptTokens, true
	}
	if n.CacheReadInputTokens != nil {
		cacheRead, any = *n.CacheReadInputTokens, true
	}
	if n.CacheCreationInputTok != nil {
		cacheWrite, any = *n.CacheCreationInputTok, true
	}
	// Responses API và DeepSeek: phần đệm đã nằm trong token vào, giống
	// prompt_tokens_details của Chat API. Đọc chúng ở cùng chỗ để một hình dạng
	// mới không sinh thêm một nhánh quy ước mới.
	if d := n.InputTokensDetails; d != nil {
		if cacheRead == 0 && d.CachedTokens != nil {
			cacheRead, any = *d.CachedTokens, true
		}
		if cacheWrite == 0 && d.CacheWriteTokens != nil {
			cacheWrite, any = *d.CacheWriteTokens, true
		}
	}
	if cacheRead == 0 && n.PromptCacheHitTokens != nil {
		cacheRead, any = *n.PromptCacheHitTokens, true
	}
	// Đệm đọc và đệm ghi khai NGAY Ở CẤP usage. Đo trên toàn bộ log: 2.418
	// khung mang cached_tokens ở cấp ấy và 1.212 khung mang cache_write_tokens,
	// không khung nào trong số đó đi qua một khối details.
	if cacheRead == 0 && n.CachedTokensTop != nil {
		cacheRead, any = *n.CachedTokensTop, true
	}
	if cacheWrite == 0 && n.CacheWriteTokensTop != nil {
		cacheWrite, any = *n.CacheWriteTokensTop, true
	}
	// Token vào khai bằng hai nửa: phần chưa đệm và phần đệm. Lấy khi chưa có
	// con số vào nào, và cộng lại thành TỔNG token vào cho đúng nghĩa của
	// trường in ở đây.
	if in == 0 {
		if n.InputUncachedTokens != nil {
			in, any = *n.InputUncachedTokens, true
		} else if n.PromptCacheMissTokens != nil {
			in, any = *n.PromptCacheMissTokens, true
		}
		if in > 0 {
			in += cacheRead + cacheWrite
		}
	}
	if d := n.PromptTokensDetails; d != nil {
		if cacheRead == 0 && d.CachedTokens != nil {
			cacheRead, any = *d.CachedTokens, true
		}
		if cacheWrite == 0 && d.CachedCreationTokens != nil {
			cacheWrite, any = *d.CachedCreationTokens, true
		}
		if cacheWrite == 0 && d.CacheCreationTokens != nil {
			cacheWrite, any = *d.CacheCreationTokens, true
		}
	}
	return in, cacheRead, cacheWrite, any
}

func max64(a, b int64) int64 {
	if a > b {
		return a
	}
	return b
}
