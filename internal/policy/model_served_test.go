package policy

import (
	"testing"

	"github.com/nguyenha935/manager-key-pro/internal/store"
)

// servedSet dựng hàm tra cứu giống servedModels.Allows: (cho phép, đã có bằng chứng).
func servedSet(models ...string) func(string) (bool, bool) {
	set := map[string]bool{}
	for _, m := range models {
		set[m] = true
	}
	return func(name string) (bool, bool) {
		if name == "" {
			return true, false
		}
		return set[name], true
	}
}

// MODEL HOST KHÔNG PHỤC VỤ PHẢI BỊ CHẶN Ở CỔNG, không đi ra ngoài rồi mới lỗi.
//
// Đo trên hệ thật 2026-09-07: host phục vụ 27 model nhưng bảng chọn của trang key hiện
// 32 — 5 model chỉ có trong config mà host không route tới.
func TestCheckModelServedBlocksUnservedModel(t *testing.T) {
	d := CheckModelServed("model-khong-co-that", "model-khong-co-that",
		servedSet("claude-opus-5", "gpt-6-astra"))
	if d.Allowed {
		t.Fatalf("cho qua một model host không phục vụ")
	}
	if d.Code != "model_not_served" {
		t.Errorf("mã = %q, muốn model_not_served", d.Code)
	}
	if d.Status != 404 {
		t.Errorf("status = %d, muốn 404", d.Status)
	}
}

func TestCheckModelServedAllowsServedModel(t *testing.T) {
	if d := CheckModelServed("claude-opus-5", "claude-opus-5",
		servedSet("claude-opus-5")); !d.Allowed {
		t.Fatalf("chặn oan một model host đang phục vụ: %+v", d)
	}
}

// ALIAS PHẢI ĐI QUA. Client gửi alias còn host phục vụ tên đã giải — chỉ cần MỘT
// trong hai nằm trong danh sách. Chặt hơn thế là chặn oan mọi request dùng alias.
func TestCheckModelServedAcceptsEitherName(t *testing.T) {
	if d := CheckModelServed("alias-cua-client", "claude-opus-5",
		servedSet("claude-opus-5")); !d.Allowed {
		t.Errorf("chặn oan khi TÊN ĐÃ GIẢI được phục vụ: %+v", d)
	}
	if d := CheckModelServed("claude-opus-5", "ten-noi-bo-khac",
		servedSet("claude-opus-5")); !d.Allowed {
		t.Errorf("chặn oan khi TÊN CLIENT GỬI được phục vụ: %+v", d)
	}
}

// FAIL-OPEN: CHƯA CÓ BẰNG CHỨNG THÌ CHO QUA.
//
// Anh Hà chốt hướng này, và lý do đúng: nếu model thật sự không khả dụng thì CHÍNH
// HOST từ chối. Cổng này chỉ đỡ một vòng đi ra ngoài. Đổi chiều thì một lần đọc
// loopback lỗi (host đang restart) thành mất TOÀN BỘ lưu lượng.
func TestCheckModelServedFailsOpenWithoutEvidence(t *testing.T) {
	noEvidence := func(string) (bool, bool) { return false, false }
	if d := CheckModelServed("bat-ky-model-nao", "bat-ky-model-nao", noEvidence); !d.Allowed {
		t.Fatalf("chặn khi chưa đọc được danh sách model của host — một lỗi đọc thành"+
			" mất toàn bộ lưu lượng: %+v", d)
	}
}

// Không có hàm tra cứu (chưa nối bộ đệm) cũng phải cho qua, cùng một lý do.
func TestCheckModelServedFailsOpenWithoutLookup(t *testing.T) {
	if d := CheckModelServed("bat-ky", "bat-ky", nil); !d.Allowed {
		t.Fatalf("chặn khi không có hàm tra cứu: %+v", d)
	}
}

// HAI MÃ PHẢI PHÂN BIỆT ĐƯỢC: model_not_allowed là quyết định của admin về key,
// model_not_served là trạng thái của host. Hai chuyện dẫn tới hai việc khác nhau.
func TestNotAllowedAndNotServedAreDifferentCodes(t *testing.T) {
	served := servedSet("claude-opus-5")
	// Host phục vụ, nhưng key không cho.
	notAllowed := CheckModel(store.Key{AllowedModels: []string{"gpt-6-astra"}}, "claude-opus-5", "claude-opus-5")
	if notAllowed.Allowed || notAllowed.Code != "model_not_allowed" {
		t.Fatalf("mã của 'key không cho' = %+v", notAllowed)
	}
	// Key cho, nhưng host không phục vụ.
	notServed := CheckModelServed("gpt-6-astra", "gpt-6-astra", served)
	if notServed.Allowed || notServed.Code != "model_not_served" {
		t.Fatalf("mã của 'host không phục vụ' = %+v", notServed)
	}
	if notAllowed.Code == notServed.Code {
		t.Errorf("hai tình huống khác nhau lại dùng cùng một mã %q", notAllowed.Code)
	}
}
