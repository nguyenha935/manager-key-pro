package pricing

import (
	"errors"
	"testing"

	"github.com/nguyenha935/manager-key-pro/internal/store"
)

// seedBase ghi một hàng giá đã đồng bộ, đúng hình dạng mà sync ghi ra.
func seedOneBaseRow(t *testing.T, db *store.DB, source, model string, in, out float64, publisher bool) {
	t.Helper()
	rows := []store.PricingBase{{
		Source:        source,
		Model:         model,
		InputPerMtok:  floatPtr(in),
		OutputPerMtok: floatPtr(out),
		IsPublisher:   publisher,
		SyncedAt:      store.Now(),
	}}
	if errSave := db.PricingBase().ReplaceSource(source, rows); errSave != nil {
		t.Fatalf("seed %s/%s: %v", source, model, errSave)
	}
}

// MỘT PIPELINE CHO MỌI NHÀ CUNG CẤP.
//
// Đây là vế chống hardcode: mỗi nhóm nhà cung cấp dưới đây phải resolve được bằng
// CÙNG một đường (canonical name → lookupNames → pricing_base), không nhánh riêng
// cho model nào. Nếu một ngày ai đó thêm nhánh "nếu là gpt-6 thì..." thì test này
// vẫn xanh — nhưng test kế tiếp (namespace/alias) sẽ chỉ ra rằng đường chung mới là
// đường phải sửa.
func TestResolveWorksForEveryProviderFamilyThroughOnePipeline(t *testing.T) {
	cases := []struct {
		name      string
		source    string
		model     string
		ask       string
		publisher bool
	}{
		{"openai/codex", "models.dev", "gpt-6-astra", "gpt-6-astra", true},
		{"anthropic/claude", "models.dev", "claude-opus-5", "claude-opus-5", true},
		{"google/gemini", "models.dev", "gemini-3.5-flash", "gemini-3.5-flash", true},
		// Nhà BÁN LẠI: cờ publisher = false. Một hàng bán lại vẫn phải resolve được
		// khi không có hàng nhà phát hành nào — precedence chỉ quyết định khi có cả hai.
		{"openrouter reseller", "openrouter", "qwen3.8-max", "qwen3.8-max", false},
		{"provider custom", "litellm", "custom-house-model-v2", "custom-house-model-v2", false},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			db := pricingTestDB(t)
			seedOneBaseRow(t, db, c.source, c.model, 1.25, 10, c.publisher)
			resolved, errResolve := Resolve(db, c.ask)
			if errResolve != nil {
				t.Fatalf("Resolve(%q) = %v, muốn có giá", c.ask, errResolve)
			}
			if resolved.Origin != "base:"+c.source {
				t.Fatalf("Origin = %q, muốn base:%s", resolved.Origin, c.source)
			}
			if resolved.Rate.InputPerMtok <= 0 || resolved.Rate.OutputPerMtok <= 0 {
				t.Fatalf("giá rỗng: %+v", resolved.Rate)
			}
		})
	}
}

// NAMESPACE VÀ ALIAS PHẢI ĐI QUA CÙNG MỘT PHÉP RÚT GỌN TÊN.
//
// Nhà bán lại đặt tên lồng nhau ("deepinfra/google/gemini-3.5-flash") trong khi nhà
// phát hành niêm yết tên gốc. Không có phép rút gọn chung thì mỗi nhà bán lại là một
// nhánh riêng trong mã.
func TestResolveDegradesNamespacedNamesForAnyProvider(t *testing.T) {
	cases := []struct{ listed, asked string }{
		{"gemini-3.5-flash", "deepinfra/google/gemini-3.5-flash"},
		{"claude-opus-5", "openrouter/anthropic/claude-opus-5"},
		{"gpt-6-astra", "azure/openai/gpt-6-astra"},
	}
	for _, c := range cases {
		t.Run(c.asked, func(t *testing.T) {
			db := pricingTestDB(t)
			seedOneBaseRow(t, db, "models.dev", c.listed, 2, 8, true)
			if _, errResolve := Resolve(db, c.asked); errResolve != nil {
				t.Fatalf("Resolve(%q) = %v, muốn tìm được qua tên gốc %q",
					c.asked, errResolve, c.listed)
			}
		})
	}
}

// CHƯA CÓ GIÁ THÌ PHẢI NÓI CHƯA CÓ GIÁ, không tính theo giá của model khác.
//
// Đây là vế đối xứng của hai test trên: phép rút gọn tên không được rộng đến mức một
// model chưa ai niêm yết lại nhận giá của họ hàng gần nhất.
func TestResolveRefusesUnknownModelInsteadOfGuessing(t *testing.T) {
	db := pricingTestDB(t)
	seedOneBaseRow(t, db, "models.dev", "gpt-6-astra", 10, 50, true)
	_, errResolve := Resolve(db, "model-khong-ai-niem-yet-2099")
	if !errors.Is(errResolve, ErrUnpriced) {
		t.Fatalf("Resolve = %v, muốn ErrUnpriced", errResolve)
	}
}

// NHÀ PHÁT HÀNH THẮNG NHÀ BÁN LẠI, và luật đó áp cho mọi model chứ không riêng nhóm
// nào. Hai hàng cùng model, hàng publisher phải thắng.
func TestPublisherOutranksResellerForAnyModel(t *testing.T) {
	db := pricingTestDB(t)
	if errSave := db.PricingBase().ReplaceSource("openrouter", []store.PricingBase{{
		Source: "openrouter", Model: "gpt-6-astra",
		InputPerMtok: floatPtr(99), OutputPerMtok: floatPtr(99),
		IsPublisher: false, SyncedAt: store.Now(),
	}}); errSave != nil {
		t.Fatalf("seed reseller: %v", errSave)
	}
	seedOneBaseRow(t, db, "models.dev", "gpt-6-astra", 10, 50, true)

	resolved, errResolve := Resolve(db, "gpt-6-astra")
	if errResolve != nil {
		t.Fatalf("Resolve: %v", errResolve)
	}
	if resolved.Origin != "base:models.dev" {
		t.Fatalf("Origin = %q, muốn base:models.dev (nhà phát hành thắng)", resolved.Origin)
	}
}

// PAYLOAD HỎNG KHÁC HẲN MỘT HÀNG HỎNG, và hai thứ đó phải dẫn tới hai hành động
// khác nhau: hàng hỏng thì loại hàng đó, payload hỏng thì giữ nguyên ảnh cũ.
//
// Trước bản này một hàng thiếu giá làm rơi TOÀN BỘ nguồn, nên model mới công bố
// biến mất khỏi bảng giá và bị chặn ở cổng nhận. Đo trên hệ thật 2026-09-06 sau khi
// tách row-level: models.dev 2.526 hàng hợp lệ / 268 hàng bị loại, litellm 2.648/163,
// openrouter 404/27 — cả ba trước đó đều 'error' và giữ ảnh cũ ngày 03/09.
func TestFatalPayloadKeepsPreviousSnapshotButBadRowDoesNot(t *testing.T) {
	t.Run("payload khong doc duoc: giu anh cu", func(t *testing.T) {
		db := pricingTestDB(t)
		seedOneBaseRow(t, db, "models.dev", "gpt-6-astra", 10, 50, true)
		withSources(t, []Source{{ID: "models.dev", Priority: 10, URL: "https://x.example/a", Parse: parseModelsDev}},
			map[string]string{"https://x.example/a": `{ khong phai JSON`})
		result := SyncSources(db)
		if result.Sources[0].OK {
			t.Fatalf("payload hỏng lại báo OK: %+v", result.Sources[0])
		}
		if _, errResolve := Resolve(db, "gpt-6-astra"); errResolve != nil {
			t.Fatalf("ảnh cũ bị xoá khi payload hỏng: %v", errResolve)
		}
	})

	t.Run("mot hang hong: cac hang khac van vao", func(t *testing.T) {
		db := pricingTestDB(t)
		withSources(t, []Source{{ID: "models.dev", Priority: 10, URL: "https://x.example/b", Parse: parseModelsDev}},
			map[string]string{"https://x.example/b": `{"openai":{"models":{` +
				`"gpt-6-astra":{"cost":{"input":10,"output":50}},` +
				`"nua-gia":{"cost":{"input":1.25}}}}}`})
		result := SyncSources(db)
		if got := result.Sources[0]; !got.OK || got.Models != 1 || got.Rejected != 1 {
			t.Fatalf("kết quả nguồn = %+v, muốn OK với 1 hàng vào và 1 hàng bị loại", got)
		}
		if _, errResolve := Resolve(db, "gpt-6-astra"); errResolve != nil {
			t.Fatalf("hàng hợp lệ bị chặn vì hàng bên cạnh hỏng: %v", errResolve)
		}
	})

	t.Run("moi hang deu hong: giu anh cu", func(t *testing.T) {
		db := pricingTestDB(t)
		seedOneBaseRow(t, db, "models.dev", "gpt-6-astra", 10, 50, true)
		withSources(t, []Source{{ID: "models.dev", Priority: 10, URL: "https://x.example/c", Parse: parseModelsDev}},
			map[string]string{"https://x.example/c": `{"openai":{"models":{"nua-gia":{"cost":{"input":1.25}}}}}`})
		result := SyncSources(db)
		if result.Sources[0].OK {
			t.Fatalf("không hàng nào hợp lệ mà báo OK: %+v", result.Sources[0])
		}
		if _, errResolve := Resolve(db, "gpt-6-astra"); errResolve != nil {
			t.Fatalf("ảnh cũ bị xoá khi mọi hàng đều hỏng: %v", errResolve)
		}
	})
}

// HAI KIỂU HÀNG HỎNG, HAI NHÁNH RIÊNG — và cả hai đều phải chỉ loại một hàng.
//
// Test ở trên chỉ phủ nhánh "giá thiếu" (rowComplete). Phép chứng minh bằng đột biến
// 2026-09-06 cho thấy nhánh "TÊN model sai" không có test nào bám: đổi nó về
// `return error` (tức quay lại lỗi toàn nguồn) mà mọi test vẫn xanh. Một nhánh không
// ai đo là một nhánh người sau sẽ đổi ngược lại.
func TestBadModelNameRejectsOnlyThatRow(t *testing.T) {
	tooLong := ""
	for range 210 {
		tooLong += "x"
	}
	rows := []store.PricingBase{
		{Source: "s", Model: "gpt-6-astra", InputPerMtok: floatPtr(10), OutputPerMtok: floatPtr(50)},
		{Source: "s", Model: "   ", InputPerMtok: floatPtr(1), OutputPerMtok: floatPtr(2)},
		{Source: "s", Model: tooLong, InputPerMtok: floatPtr(1), OutputPerMtok: floatPtr(2)},
		{Source: "s", Model: "claude-opus-5", InputPerMtok: floatPtr(15), OutputPerMtok: floatPtr(75)},
	}
	valid, rejected, errNormalize := normalizeSourceRowsPartial(rows)
	if errNormalize != nil {
		t.Fatalf("tên sai không được thành lỗi toàn nguồn: %v", errNormalize)
	}
	if rejected != 2 {
		t.Errorf("rejected = %d, muốn 2 (tên rỗng + tên quá dài)", rejected)
	}
	if len(valid) != 2 {
		t.Fatalf("giữ %d hàng hợp lệ, muốn 2: %+v", len(valid), valid)
	}
	for _, row := range valid {
		if row.Model != "gpt-6-astra" && row.Model != "claude-opus-5" {
			t.Errorf("hàng lạ đi qua được: %q", row.Model)
		}
	}
}
