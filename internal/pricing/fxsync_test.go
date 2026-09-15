package pricing

import (
	"context"
	"fmt"
	"testing"

	"github.com/nguyenha935/manager-key-pro/internal/store"
)

// Bộ kiểm này canh đường tự lấy tỷ giá, dùng máy chủ giả qua chỗ nối httpGet
// nên nó không bao giờ đi ra mạng.
//
// Ba điều phải đúng: nguồn lùi thật sự lùi được, một trang lỗi trả HTTP 200
// không lọt, và chế độ thủ công không bị lượt tự động ghi đè.

// fakeFX thay httpGet bằng bảng trả lời dựng sẵn, và đếm số lần từng địa chỉ
// bị gọi.
func fakeFX(t *testing.T, answers map[string]string, failures map[string]bool) *map[string]int {
	t.Helper()
	calls := map[string]int{}
	goc := httpGet
	httpGet = func(_ context.Context, url string) ([]byte, error) {
		calls[url]++
		if failures[url] {
			return nil, fmt.Errorf("giả vờ hỏng")
		}
		if body, ok := answers[url]; ok {
			return []byte(body), nil
		}
		return nil, fmt.Errorf("không có câu trả lời dựng sẵn cho %s", url)
	}
	t.Cleanup(func() { httpGet = goc })
	return &calls
}

const erAPIOK = `{"result":"success","time_last_update_unix":1789344151,
	"time_next_update_unix":1789432221,"base_code":"USD","rates":{"USD":1,"VND":25872.72}}`

// erAPIThieuKhoa dựng lại đúng thứ exchangerate.host trả về ngày 2026-09-15:
// HTTP 200 kèm thân báo thiếu khoá API. Chỉ kiểm mã HTTP là không đủ.
const erAPIThieuKhoa = `{"success":false,"error":{"code":101,"type":"missing_access_key"}}`

const cdnOK = `{"date":"2026-09-13","usd":{"eur":0.86,"vnd":25850.5}}`

// TestLayDuocTyGiaTuNguonChinh là đường bình thường.
func TestLayDuocTyGiaTuNguonChinh(t *testing.T) {
	db := newDB(t)
	fakeFX(t, map[string]string{fxSources[0].url: erAPIOK}, nil)

	state := SyncFX(context.Background(), db)
	if !state.OK {
		t.Fatalf("không lấy được: %+v", state)
	}
	if state.Rate != 25872.72 {
		t.Fatalf("tỷ giá = %v, muốn 25872.72", state.Rate)
	}
	if state.Source != fxSources[0].name {
		t.Fatalf("nguồn = %q", state.Source)
	}
	if state.AsOf == 0 {
		t.Fatal("không giữ mốc của chính dữ liệu, nên không biết tỷ giá già bao nhiêu")
	}
	if got := FXRate(db); got != 25872.72 {
		t.Fatalf("cơ sở dữ liệu giữ %v", got)
	}
	// Và bản ghi phải đọc lại được, vì màn hình đọc nó chứ không gọi lại mạng.
	if lai := LoadFXState(db); lai.Rate != state.Rate || lai.Source != state.Source {
		t.Fatalf("đọc lại được %+v", lai)
	}
}

// TestTrangLoiTraHai Tram Khong Lot: nguồn chính trả 200 kèm thân lỗi.
func TestTrangLoiTraHaiTramKhongLot(t *testing.T) {
	db := newDB(t)
	calls := fakeFX(t, map[string]string{
		fxSources[0].url: erAPIThieuKhoa,
		fxSources[1].url: cdnOK,
	}, nil)

	state := SyncFX(context.Background(), db)
	if !state.OK {
		t.Fatalf("nguồn lùi không cứu được: %+v", state)
	}
	if state.Source != fxSources[1].name {
		t.Fatalf("nguồn = %q, muốn lùi sang %q", state.Source, fxSources[1].name)
	}
	if state.Rate != 25850.5 {
		t.Fatalf("tỷ giá = %v, muốn 25850.5", state.Rate)
	}
	if (*calls)[fxSources[0].url] != 1 {
		t.Fatalf("nguồn chính bị gọi %d lần", (*calls)[fxSources[0].url])
	}
}

// TestHongCaHaiNguonThiGiuTyGiaCu là vế an toàn: mất mạng không được làm mất
// con số đang dùng.
func TestHongCaHaiNguonThiGiuTyGiaCu(t *testing.T) {
	db := newDB(t)
	if err := SetFXRate(db, 25000); err != nil {
		t.Fatalf("đặt tỷ giá nền: %v", err)
	}
	fakeFX(t, nil, map[string]bool{fxSources[0].url: true, fxSources[1].url: true})

	state := SyncFX(context.Background(), db)
	if state.OK {
		t.Fatal("hỏng cả hai nguồn mà vẫn báo thành công")
	}
	if state.Error == "" {
		t.Fatal("không ghi lý do, nên màn hình không nói được vì sao")
	}
	if got := FXRate(db); got != 25000 {
		t.Fatalf("tỷ giá cũ bị xoá, còn %v", got)
	}
	if state.Rate != 25000 {
		t.Fatalf("bản ghi không nói con số nào đang áp: %+v", state)
	}
}

// TestCheDoThuCongKhongBiGhiDe canh quyết định của người vận hành.
func TestCheDoThuCongKhongBiGhiDe(t *testing.T) {
	db := newDB(t)
	if err := SetFXRate(db, 24000); err != nil {
		t.Fatalf("đặt tỷ giá tay: %v", err)
	}
	if _, err := db.SQL().Exec(`
		INSERT INTO settings (key, value) VALUES (?, 'manual')
		ON CONFLICT(key) DO UPDATE SET value = excluded.value`, SettingFXMode); err != nil {
		t.Fatalf("đặt chế độ thủ công: %v", err)
	}
	calls := fakeFX(t, map[string]string{fxSources[0].url: erAPIOK}, nil)

	SyncFX(context.Background(), db)
	if got := FXRate(db); got != 24000 {
		t.Fatalf("chế độ thủ công mà tỷ giá bị đổi thành %v", got)
	}
	if len(*calls) != 0 {
		t.Fatalf("chế độ thủ công mà vẫn đi ra mạng: %v", *calls)
	}
}

// TestTyGiaNgoaiKhoangBiTuChoi: một nguồn hỏng không được đưa số rác vào hệ.
func TestTyGiaNgoaiKhoangBiTuChoi(t *testing.T) {
	db := newDB(t)
	fakeFX(t, map[string]string{
		fxSources[0].url: `{"result":"success","rates":{"VND":0.00025}}`,
		fxSources[1].url: `{"date":"2026-09-13","usd":{"vnd":999999999}}`,
	}, nil)

	state := SyncFX(context.Background(), db)
	if state.OK {
		t.Fatalf("nhận số rác: %+v", state)
	}
	if got := FXRate(db); got != 0 {
		t.Fatalf("số rác lọt vào cơ sở dữ liệu: %v", got)
	}
}

// TestDiTruKhoaCu canh đúng chỗ đợt viết lại v1 đã sót.
func TestDiTruKhoaCu(t *testing.T) {
	db := newDB(t)
	if _, err := db.SQL().Exec(
		`INSERT INTO settings (key, value) VALUES (?, '25876.38')`, settingFXLegacyRate); err != nil {
		t.Fatalf("dựng khoá cũ: %v", err)
	}
	if got := FXRate(db); got != 0 {
		t.Fatalf("khoá mới lẽ ra chưa có gì, đang là %v", got)
	}

	MigrateFXLegacy(db)
	if got := FXRate(db); got != 25876.38 {
		t.Fatalf("sau di trú tỷ giá = %v, muốn 25876.38", got)
	}
}

// TestDiTruKhongDeLenTyGiaDaCo: di trú chỉ lấp chỗ trống.
func TestDiTruKhongDeLenTyGiaDaCo(t *testing.T) {
	db := newDB(t)
	if err := SetFXRate(db, 26000); err != nil {
		t.Fatalf("đặt tỷ giá hiện tại: %v", err)
	}
	if _, err := db.SQL().Exec(
		`INSERT INTO settings (key, value) VALUES (?, '25876.38')`, settingFXLegacyRate); err != nil {
		t.Fatalf("dựng khoá cũ: %v", err)
	}

	MigrateFXLegacy(db)
	if got := FXRate(db); got != 26000 {
		t.Fatalf("di trú đè lên tỷ giá đang dùng, còn %v", got)
	}
}

// TestMocDuLieuKhacMocGoi: hai mốc phải tách được.
func TestMocDuLieuKhacMocGoi(t *testing.T) {
	db := newDB(t)
	fakeFX(t, map[string]string{fxSources[0].url: erAPIOK}, nil)

	truoc := store.Now()
	state := SyncFX(context.Background(), db)
	if state.FetchedAt < truoc {
		t.Fatalf("mốc gọi %d nằm trước lúc gọi %d", state.FetchedAt, truoc)
	}
	if state.AsOf >= state.FetchedAt {
		t.Fatalf("mốc dữ liệu %d không nằm trước mốc gọi %d, tức hai mốc đang bị lẫn",
			state.AsOf, state.FetchedAt)
	}
	if state.NextAt <= state.AsOf {
		t.Fatalf("mốc cập nhật kế %d không sau mốc dữ liệu %d", state.NextAt, state.AsOf)
	}
}

// TestDiTruXongThiDonKhoaCu: khoá cũ hết việc thì phải biến mất, nếu không nó
// nằm lại mãi và đi ra cổng cài đặt mỗi lần màn hình quản trị hỏi.
func TestDiTruXongThiDonKhoaCu(t *testing.T) {
	db := newDB(t)
	if _, err := db.SQL().Exec(
		`INSERT INTO settings (key, value) VALUES (?, '25876.38')`, settingFXLegacyRate); err != nil {
		t.Fatalf("dựng khoá cũ: %v", err)
	}

	MigrateFXLegacy(db)
	if got := FXRate(db); got != 25876.38 {
		t.Fatalf("tỷ giá = %v, muốn 25876.38", got)
	}
	var con int
	if err := db.SQL().QueryRow(
		`SELECT COUNT(*) FROM settings WHERE key = ?`, settingFXLegacyRate).Scan(&con); err != nil {
		t.Fatal(err)
	}
	if con != 0 {
		t.Fatal("di trú xong mà khoá cũ còn lại")
	}
}

// TestKhongDiTruThiKhongDonKhoaCu là vế an toàn: phép dọn chỉ được chạy khi giá
// trị đã thật sự chuyển sang khoá mới. Xoá nhầm ở đây là mất tỷ giá.
func TestKhongDiTruThiKhongDonKhoaCu(t *testing.T) {
	db := newDB(t)
	if _, err := db.SQL().Exec(
		`INSERT INTO settings (key, value) VALUES (?, 'khong-phai-so')`, settingFXLegacyRate); err != nil {
		t.Fatalf("dựng khoá cũ hỏng: %v", err)
	}

	MigrateFXLegacy(db)
	var con int
	if err := db.SQL().QueryRow(
		`SELECT COUNT(*) FROM settings WHERE key = ?`, settingFXLegacyRate).Scan(&con); err != nil {
		t.Fatal(err)
	}
	if con != 1 {
		t.Fatal("không di trú được mà vẫn xoá khoá cũ, tức mất luôn thứ để soi khi cần")
	}
}

// TestDaDiTruTuLauVanDonKhoaCu canh nhánh dễ quên nhất, và là nhánh của chính
// bản đang chạy: tỷ giá mới đã có nên hàm thoát sớm, mà khoá cũ vẫn phải đi.
func TestDaDiTruTuLauVanDonKhoaCu(t *testing.T) {
	db := newDB(t)
	if err := SetFXRate(db, 26000); err != nil {
		t.Fatalf("đặt tỷ giá hiện tại: %v", err)
	}
	if _, err := db.SQL().Exec(
		`INSERT INTO settings (key, value) VALUES (?, '25876.38')`, settingFXLegacyRate); err != nil {
		t.Fatalf("dựng khoá cũ: %v", err)
	}

	MigrateFXLegacy(db)
	if got := FXRate(db); got != 26000 {
		t.Fatalf("tỷ giá đang dùng bị đổi thành %v", got)
	}
	var con int
	if err := db.SQL().QueryRow(
		`SELECT COUNT(*) FROM settings WHERE key = ?`, settingFXLegacyRate).Scan(&con); err != nil {
		t.Fatal(err)
	}
	if con != 0 {
		t.Fatal("hệ đã di trú từ lâu mà khoá cũ vẫn nằm lại")
	}
}
