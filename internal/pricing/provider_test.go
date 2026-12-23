package pricing

import "testing"

func TestParseProviderModelsPerMillion(t *testing.T) {
	raw := []byte(`{"data":[
		{"id":"gemini-3.8-flash","pricing":{"input":0.16275,"output":0.81375,"cache_read":0.016275,"cache_write":0.16275,"currency":"USD","unit":"per_1m_tokens"}},
		{"id":"khong-gia","object":"model"},
		{"id":"tien-la","pricing":{"input":1,"output":2,"currency":"VND"}}
	]}`)
	rows, err := parseProviderModels(raw)
	if err != nil {
		t.Fatal(err)
	}
	if len(rows) != 1 || rows[0].Model != "gemini-3.8-flash" {
		t.Fatalf("mong đúng một hàng có giá USD, có %+v", rows)
	}
	if *rows[0].InputPerMtok != 0.16275 || *rows[0].OutputPerMtok != 0.81375 || *rows[0].CachedPerMtok != 0.016275 {
		t.Fatalf("giá đọc sai: %+v", rows[0])
	}
	// Hàng từ endpoint KHÔNG mang cờ nhà phát hành: đọc được giá ở một endpoint
	// chỉ nói đó là giá endpoint ấy tính. Gán true ở đây từng làm mọi router
	// bán lại mang mức tin cậy cao nhất và ghi đè giá chính hãng.
	if rows[0].IsPublisher {
		t.Fatal("hàng từ endpoint không được mang cờ nhà phát hành")
	}
}

func TestParseProviderModelsPerToken(t *testing.T) {
	raw := []byte(`{"data":[{"id":"x/y","pricing":{"prompt":"0.000001","completion":"0.000002"}}]}`)
	rows, err := parseProviderModels(raw)
	if err != nil || len(rows) != 1 {
		t.Fatalf("rows=%+v err=%v", rows, err)
	}
	if *rows[0].InputPerMtok != 1 || *rows[0].OutputPerMtok != 2 {
		t.Fatalf("quy đổi mỗi token sang mỗi triệu sai: %+v", rows[0])
	}
}

// TestBacNguonGia canh luật ĐÃ ĐẢO: danh mục công khai thắng endpoint của
// router bán lại.
//
// Phép kiểm trước đây khẳng định điều ngược lại, và nó xanh suốt trong khi hệ
// thu sai. Số đo trên bản chạy thật: api.relay-x.example khai claude-opus-5 là 4,5 đô
// vào và 9,0 ghi cache, trong khi Anthropic công bố 5,0 và 6,25.
func TestBacNguonGia(t *testing.T) {
	for _, c := range []struct {
		source string
		bac    int
	}{
		{"models.dev", 0},
		{"litellm", 0},
		{"openrouter", 0},
		{"provider:api.relay-x.example", 1},
		{"provider:api.relay-m.example", 1},
	} {
		if got := sourceTier(c.source); got != c.bac {
			t.Errorf("sourceTier(%q) = %d, muốn %d", c.source, got, c.bac)
		}
	}
}

// TestKhongTronHaiBacTrongMotHangGia canh luật khó thấy nhất: một model có giá
// ở danh mục công khai thì router bán lại không được góp MỘT Ô NÀO, kể cả ô mà
// danh mục công khai để trống.
//
// Trộn hai bậc cho ra một bộ số không nhà cung cấp nào từng công bố, và nó
// trông hợp lệ nên không ai phát hiện.
func TestKhongTronHaiBacTrongMotHangGia(t *testing.T) {
	db := newDB(t)
	// Danh mục công khai: có giá vào ra, KHÔNG có giá cache.
	putBaseCache(t, db, "models.dev", "m", 5, 25, nil, nil, false)
	// Router bán lại: có đủ bốn ô, và giá cache của họ cao hơn.
	putBaseCache(t, db, "provider:api.relay-x.example", "m", 4.5, 22.5, usdPtr(0.45), usdPtr(9), false)

	got, _ := Resolve(db, "m")
	if got.Rate.InputPerMtok != usdToMicro(5) {
		t.Fatalf("giá vào = %v, muốn của models.dev", got.Rate.InputPerMtok)
	}
	// Giá cache phải SUY RA từ giá vào của bậc 0, không được lấy của bậc 1.
	if got.Rate.CacheWritePerMtok == usdToMicro(9) {
		t.Fatal("ô ghi cache lấy của router bán lại, tức hai bậc đã bị trộn")
	}
	if got.Rate.CacheReadPerMtok == usdToMicro(0.45) {
		t.Fatal("ô đọc cache lấy của router bán lại, tức hai bậc đã bị trộn")
	}
}

// TestTrongCungBacLayMucCaoNhat canh quyết định của người vận hành: ba danh mục công khai
// là các mức giá khác nhau của cùng một nhà cung cấp, cả ba đều đúng, và hệ
// lấy mức cao.
//
// Số thật của deepseek-v4.1-flash, đối chiếu trang giá DeepSeek công bố:
// litellm và openrouter khai mức off-peak, models.dev khai mức peak.
func TestTrongCungBacLayMucCaoNhat(t *testing.T) {
	db := newDB(t)
	putBaseCache(t, db, "litellm", "d", 0.15, 0.6, usdPtr(0.003), nil, false)
	putBaseCache(t, db, "openrouter", "d", 0.15, 0.6, usdPtr(0.003), nil, false)
	putBaseCache(t, db, "models.dev", "d", 0.3, 1.2, usdPtr(0.006), nil, false)

	got, _ := Resolve(db, "d")
	if got.Rate.InputPerMtok != usdToMicro(0.3) {
		t.Fatalf("giá vào = %v, muốn mức cao nhất 0.3", got.Rate.InputPerMtok)
	}
	if got.Rate.OutputPerMtok != usdToMicro(1.2) {
		t.Fatalf("giá ra = %v, muốn mức cao nhất 1.2", got.Rate.OutputPerMtok)
	}
	if got.Rate.CacheReadPerMtok != usdToMicro(0.006) {
		t.Fatalf("giá đọc cache = %v, muốn mức cao nhất 0.006", got.Rate.CacheReadPerMtok)
	}
}

// TestChiCoRouterThiVanDungGiaCuaRouter: bậc dưới KHÔNG bị loại hẳn, nó là
// nguồn lùi cuối. Model chỉ router có thì giá của họ là giá duy nhất tồn tại.
func TestChiCoRouterThiVanDungGiaCuaRouter(t *testing.T) {
	db := newDB(t)
	putBaseCache(t, db, "provider:api.relay-x.example", "rieng", 1, 2, nil, nil, false)

	got, _ := Resolve(db, "rieng")
	if got.Rate.InputPerMtok != usdToMicro(1) {
		t.Fatalf("giá vào = %v, muốn 1: model chỉ router có thì vẫn phải dùng", got.Rate.InputPerMtok)
	}
}

// TestDanhMucCongKhaiKhongBiLoaiLaNgoaiLai dùng đúng số ngày 2026-09-27 của
// deepseek-v4.1-flash. litellm và openrouter khai 0,035 vào, 0,29 ra, 0,001 đọc
// cache; models.dev khai 0,15, 0,6 và 0,015. Luật loại ngoại lai từng coi
// models.dev (cao hơn 4,3 lần) là nguồn sai đơn vị, nên giá đọc cache rơi 15
// lần và nguồn thắng đổi theo từng lượt đồng bộ. Người vận hành chốt: giữa các danh mục
// công khai mỗi ô lấy mức cao nhất, không loại nguồn nào.
func TestDanhMucCongKhaiKhongBiLoaiLaNgoaiLai(t *testing.T) {
	db := newDB(t)
	putBaseCache(t, db, "litellm", "d", 0.035, 0.29, usdPtr(0.001), nil, false)
	putBaseCache(t, db, "openrouter", "d", 0.035, 0.29, usdPtr(0.001), nil, false)
	putBaseCache(t, db, "models.dev", "d", 0.15, 0.6, usdPtr(0.015), nil, false)

	got, err := Resolve(db, "d")
	if err != nil {
		t.Fatal(err)
	}
	if got.Rate.InputPerMtok != usdToMicro(0.15) || got.Rate.OutputPerMtok != usdToMicro(0.6) ||
		got.Rate.CacheReadPerMtok != usdToMicro(0.015) {
		t.Fatalf("giá = vào %v ra %v đọc cache %v, muốn mức cao nhất 0,15 / 0,6 / 0,015",
			got.Rate.InputPerMtok, got.Rate.OutputPerMtok, got.Rate.CacheReadPerMtok)
	}
}

// TestRouterLechDonViVanBiLoai là vế còn lại: luật loại ngoại lai vẫn chặn
// router khai bằng đơn vị của chính họ (api.relay-m.example lệch đúng 7,16 lần).
func TestRouterLechDonViVanBiLoai(t *testing.T) {
	db := newDB(t)
	putBaseCache(t, db, "provider:api.relay-x.example", "r", 1, 2, nil, nil, false)
	putBaseCache(t, db, "provider:api.relay-m.example", "r", 7.16, 14.32, nil, nil, false)

	got, err := Resolve(db, "r")
	if err != nil {
		t.Fatal(err)
	}
	if got.Rate.InputPerMtok != usdToMicro(1) || got.Rate.OutputPerMtok != usdToMicro(2) {
		t.Fatalf("giá = vào %v ra %v, muốn 1 / 2: router lệch đơn vị lọt qua",
			got.Rate.InputPerMtok, got.Rate.OutputPerMtok)
	}
}

// TestHangTenChinhXacThangHangNhaBanLai canh vế đi kèm: hàng có tiền tố nhà bán
// lại chỉ để tra ra model không có hàng mang đúng tên, không góp giá khi đã có.
// Thiếu vế này thì bỏ luật loại ngoại lai là để nhà bán lại đắt nhất quyết định
// giá: số thật ngày 2026-09-27 là tee/ 0,65 vào và nebius/ 0,3 đọc cache.
func TestHangTenChinhXacThangHangNhaBanLai(t *testing.T) {
	db := newDB(t)
	putBaseCache(t, db, "litellm", "d", 0.035, 0.29, usdPtr(0.001), nil, false)
	putBaseCache(t, db, "models.dev", "d", 0.15, 0.6, usdPtr(0.015), nil, false)
	putBaseCache(t, db, "models.dev", "tee/d", 0.65, 1.45, usdPtr(0.13), nil, false)
	putBaseCache(t, db, "models.dev", "nebius/deepseek-ai/d", 0.3, 1.2, usdPtr(0.3), nil, false)

	got, err := Resolve(db, "d")
	if err != nil {
		t.Fatal(err)
	}
	if got.Rate.InputPerMtok != usdToMicro(0.15) || got.Rate.OutputPerMtok != usdToMicro(0.6) ||
		got.Rate.CacheReadPerMtok != usdToMicro(0.015) {
		t.Fatalf("giá = vào %v ra %v đọc cache %v, muốn giá của chính model 0,15 / 0,6 / 0,015",
			got.Rate.InputPerMtok, got.Rate.OutputPerMtok, got.Rate.CacheReadPerMtok)
	}
}

// TestChiCoHangNhaBanLaiThiVanTraDuoc: model chỉ được niêm yết qua nhà bán lại
// thì vẫn phải có giá, lấy mức cao nhất trong các hàng ấy.
func TestChiCoHangNhaBanLaiThiVanTraDuoc(t *testing.T) {
	db := newDB(t)
	putBaseCache(t, db, "models.dev", "deepinfra/rieng", 0.2, 0.6, usdPtr(0.006), nil, false)
	putBaseCache(t, db, "litellm", "together-ai/rieng", 0.3, 1.2, usdPtr(0.006), nil, false)

	got, err := Resolve(db, "rieng")
	if err != nil {
		t.Fatal(err)
	}
	if got.Rate.InputPerMtok != usdToMicro(0.3) || got.Rate.OutputPerMtok != usdToMicro(1.2) {
		t.Fatalf("giá = vào %v ra %v, muốn 0,3 / 1,2", got.Rate.InputPerMtok, got.Rate.OutputPerMtok)
	}
}
