package tokens

import (
	"strings"
	"testing"
)

// TestDemImLangDuocGhiChu canh mục "nhìn thấy được" của phần đệm bị bỏ qua.
//
// Trình khách xin dùng đệm, nhà cung cấp không khai token đệm nào, nên hệ tính
// toàn bộ token vào theo giá thường: thu giá đầy cho phần thật ra chỉ là đệm
// đọc. Đo được 936 lượt như vậy trên bản chạy thật.
func TestDemImLangDuocGhiChu(t *testing.T) {
	got := Reconcile(ReconcileInput{
		Usage: Usage{
			Input: 10000, Output: 500,
			HaveInput: true, HaveOutput: true,
		},
		HasCacheControl: true,
		RequestChars:    33000,
		ServedChars:     700,
		Provider:        "openai-compatible-hermesggate",
		Ratio:           Ratios{Input: 3.3, Output: 1.4},
	})
	if !strings.Contains(got.Note, NoteCacheSilent) {
		t.Fatalf("lý do = %q, phải nói rõ nhà cung cấp im lặng về đệm", got.Note)
	}
	// Ghi chú KHÔNG thay một con số nào, nên nó không được hạ nguồn token.
	if got.Source != SourceUpstream {
		t.Fatalf("nguồn = %q, muốn %q: ghi chú không thay số nên không phải ước lượng",
			got.Source, SourceUpstream)
	}
	if got.Shape.Quality == QualityEstimated {
		t.Fatal("ghi chú làm chất lượng tụt xuống ước lượng")
	}
	if got.Shape.UncachedInput != 10000 {
		t.Fatalf("token vào = %d, muốn giữ nguyên 10000", got.Shape.UncachedInput)
	}
}

// TestCoLoiKhaiDemThiKhongGhiChu là vế ngược: có lời khai thì không có gì để
// nói, và ghi chú lúc ấy chỉ làm loãng cột lý do.
func TestCoLoiKhaiDemThiKhongGhiChu(t *testing.T) {
	got := Reconcile(ReconcileInput{
		Usage: Usage{
			Input: 10000, Output: 500, CacheRead: 8000,
			HaveInput: true, HaveOutput: true, SawSubset: true,
		},
		HasCacheControl: true,
		RequestChars:    33000,
		ServedChars:     700,
		Provider:        "openai-compatible-hermesggate",
		Ratio:           Ratios{Input: 3.3, Output: 1.4},
	})
	if strings.Contains(got.Note, NoteCacheSilent) {
		t.Fatalf("có lời khai đệm mà vẫn ghi chú im lặng: %q", got.Note)
	}
}

// TestThanKhongXinDemThiKhongGhiChu: không xin đệm thì không có gì bị bỏ qua.
func TestThanKhongXinDemThiKhongGhiChu(t *testing.T) {
	got := Reconcile(ReconcileInput{
		Usage: Usage{
			Input: 10000, Output: 500,
			HaveInput: true, HaveOutput: true,
		},
		HasCacheControl: false,
		RequestChars:    33000,
		ServedChars:     700,
		Provider:        "openai-compatible-hermesggate",
		Ratio:           Ratios{Input: 3.3, Output: 1.4},
	})
	if strings.Contains(got.Note, NoteCacheSilent) {
		t.Fatalf("thân không xin đệm mà vẫn ghi chú: %q", got.Note)
	}
}
