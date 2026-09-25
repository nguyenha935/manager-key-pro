package request

import "testing"

// TestSoThoDiTheoNhaCungCapCuaBanGhi dựng lại lượt gọi thành công của request
// c95b4416. Dòng request ghi auth_provider claude vì credential claude được
// chọn đầu tiên và trả rỗng, rồi ai box phục vụ. Bản ghi của máy chủ là số thô
// của ai box: 48.166 vào ĐÃ gồm 44.032 đệm, tổng 49.352.
//
// Đọc theo nhà cung cấp của dòng request (claude, tách rời) là cộng phần đệm
// thêm một lần. Đường này chốt tiền cho lượt hỏng mà đã trả chữ, và không có
// trọng tài theo tổng nào đứng sau, nên sai ở đây là thu sai.
func TestSoThoDiTheoNhaCungCapCuaBanGhi(t *testing.T) {
	var in UsagePayload
	in.Provider = "openai-compatible-ai box"
	in.Detail.InputTokens = 48166
	in.Detail.OutputTokens = 1186
	in.Detail.ReasoningTokens = 643
	in.Detail.CachedTokens = 44032
	in.Detail.CacheReadTokens = 44032
	in.Detail.TotalTokens = 49352

	shape := shapeOf(in)
	if shape.UncachedInput != 48166-44032 {
		t.Fatalf("vào tươi = %d, muốn %d: bản ghi của ai box đã gồm phần đệm",
			shape.UncachedInput, 48166-44032)
	}
	if shape.CacheRead != 44032 {
		t.Fatalf("đệm đọc = %d, muốn 44032", shape.CacheRead)
	}
	if shape.Total != 49352 {
		t.Fatalf("tổng = %d, muốn 49352 là total máy chủ ghi", shape.Total)
	}
	if got := shape.Billable() + shape.Unclassified; got != shape.Total {
		t.Fatalf("năm khoản cộng lại = %d, tổng = %d", got, shape.Total)
	}
}
