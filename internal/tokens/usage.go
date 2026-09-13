package tokens

// Usage là số liệu gom được từ một luồng, cộng dồn theo từng khung khi khung
// đi qua.
//
// VÌ SAO GỘP THEO TỪNG TRƯỜNG, LẤY GIÁ TRỊ LỚN NHẤT. Anthropic chia số liệu
// làm hai khung: khung mở đầu mang token vào và phần bộ nhớ đệm thật, với token
// ra là số giả 1; khung gần cuối mang token ra thật nhưng không nhắc lại token
// vào. Lấy một khung là mất nửa số liệu, bất kể lấy khung nào. Gộp lớn nhất
// theo từng trường giữ được cả hai, và số giả 1 tự thua số thật.
//
// Phép gộp này an toàn ở đây theo cách nó không an toàn ở bản trước: bản trước
// đọc lại cả thân đã lưu, nên một thân trộn hai lượt gọi sẽ cho giá trị lớn
// nhất của lượt lớn hơn. Ở đây mỗi luồng thuộc đúng một lượt, gom ngay khi
// khung đi qua.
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

	HaveInput  bool
	HaveOutput bool
}

// Any báo đã gom được gì chưa.
func (u Usage) Any() bool { return u.HaveInput || u.HaveOutput }

// RealOutput báo luồng này đã thật sự trả chữ cho người dùng hay chưa, xét
// theo số liệu nhà cung cấp khai.
//
// So với PlaceholderOutput chứ không phải với 0: khung mở đầu của Anthropic
// khai token ra bằng 1 trước khi model sinh chữ nào, nên hỏi "lớn hơn 0" sẽ
// coi một luồng đứt ngay từ đầu là đã phục vụ, rồi trừ tiền của người dùng.
func (u Usage) RealOutput() bool { return u.Output > PlaceholderOutput }

// Merge gom số liệu của một khung vào bộ đếm.
func (u *Usage) Merge(payload string) {
	f, ok := parseFrame(payload)
	if !ok {
		return
	}
	for _, n := range f.nodesOf() {
		u.mergeNode(n)
	}
}

func (u *Usage) mergeNode(n node) {
	in, cacheRead, cacheWrite, haveIn := n.inputOf()
	if haveIn {
		u.HaveInput = true
		u.Input = max64(u.Input, in)
		u.CacheRead = max64(u.CacheRead, cacheRead)
		u.CacheWrite = max64(u.CacheWrite, cacheWrite)
	}
	if out, haveOut := n.outputOf(); haveOut {
		u.HaveOutput = true
		u.Output = max64(u.Output, out)
	}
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

func (n node) reasoningOf() int64 {
	if d := n.OutputTokensDetails; d != nil && d.ReasoningTokens != nil {
		return *d.ReasoningTokens
	}
	if d := n.CompletionTokensDetails; d != nil && d.ReasoningTokens != nil {
		return *d.ReasoningTokens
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
	if d := n.InputTokensDetails; d != nil && cacheRead == 0 && d.CachedTokens != nil {
		cacheRead, any = *d.CachedTokens, true
	}
	if cacheRead == 0 && n.PromptCacheHitTokens != nil {
		cacheRead, any = *n.PromptCacheHitTokens, true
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
