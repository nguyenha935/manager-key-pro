package pricing

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"testing"

	"github.com/nguyenha935/manager-key-pro/internal/store"
)

// stubFetch trỏ đường tải về một bảng câu trả lời dựng sẵn, khoá theo địa chỉ.
// Địa chỉ không có trong bảng trả lỗi, và đó chính là cách dựng một nguồn chết.
func stubFetch(t *testing.T, answers map[string]string) {
	t.Helper()
	previous := httpGet
	httpGet = func(_ context.Context, url string) ([]byte, error) {
		body, found := answers[url]
		if !found {
			return nil, fmt.Errorf("nguồn không trả lời")
		}
		return []byte(body), nil
	}
	t.Cleanup(func() { httpGet = previous })
}

// sourceURL tra địa chỉ của một nguồn trong sổ đăng ký, để phép kiểm không
// phải chép lại chuỗi địa chỉ.
func sourceURL(t *testing.T, id string) string {
	t.Helper()
	for _, src := range sources {
		if src.ID == id {
			return src.URL
		}
	}
	t.Fatalf("không có nguồn %q trong sổ đăng ký", id)
	return ""
}

const (
	modelsDevBody  = `{"anthropic":{"models":{"claude-opus-4":{"cost":{"input":15,"output":75,"cache_read":1.5,"cache_write":18.75}}}}}`
	liteLLMBody    = `{"anthropic/claude-opus-4":{"input_cost_per_token":0.000015,"output_cost_per_token":0.000075},"nua-gia":{"input_cost_per_token":0.000001}}`
	openRouterBody = `{"data":[{"id":"openrouter/anthropic/claude-opus-4","pricing":{"prompt":"0.000016","completion":"0.00008"}}]}`
)

func allSourcesOK(t *testing.T) map[string]string {
	t.Helper()
	return map[string]string{
		sourceURL(t, "models.dev"): modelsDevBody,
		sourceURL(t, "litellm"):    liteLLMBody,
		sourceURL(t, "openrouter"): openRouterBody,
	}
}

func countRows(t *testing.T, db *store.DB, source string) int {
	t.Helper()
	var n int
	if err := db.SQL().QueryRow(
		`SELECT COUNT(*) FROM pricing_base WHERE source = ?`, source).Scan(&n); err != nil {
		t.Fatalf("đếm hàng giá của %s: %v", source, err)
	}
	return n
}

// TestDongBoGhiDungBangGia canh vế cơ bản: ba nguồn vào đúng bảng pricing_base,
// mỗi nguồn một hàng riêng cho cùng một model, và cờ nhà phát hành chỉ bật ở
// nguồn niêm yết chứ không bật ở nhà bán lại.
func TestDongBoGhiDungBangGia(t *testing.T) {
	db := newDB(t)
	stubFetch(t, allSourcesOK(t))

	report, errSync := SyncAll(context.Background(), db)
	if errSync != nil {
		t.Fatalf("đồng bộ: %v", errSync)
	}
	if len(report.Errors) != 0 {
		t.Fatalf("không nguồn nào được hỏng, nhận %v", report.Errors)
	}
	for _, source := range []string{"models.dev", "litellm", "openrouter"} {
		if got := countRows(t, db, source); got != 1 {
			t.Errorf("nguồn %s có %d hàng, muốn 1", source, got)
		}
	}

	// Nửa giá là không có giá: hàng chỉ có chiều vào phải bị loại chứ không
	// được ghi với chiều ra bằng không.
	for _, result := range report.Sources {
		if result.Source == "litellm" && result.Rejected != 1 {
			t.Errorf("litellm loại %d hàng, muốn 1 (hàng thiếu chiều ra)", result.Rejected)
		}
	}

	type row struct {
		source      string
		in, out     float64
		cacheRead   any
		isPublisher int
	}
	rows, errQuery := db.SQL().Query(`
		SELECT source, input_per_mtok, output_per_mtok, cached_per_mtok, is_publisher
		  FROM pricing_base WHERE model = 'claude-opus-4' ORDER BY source`)
	if errQuery != nil {
		t.Fatalf("đọc bảng giá: %v", errQuery)
	}
	defer func() { _ = rows.Close() }()
	got := map[string]row{}
	for rows.Next() {
		var r row
		if errScan := rows.Scan(&r.source, &r.in, &r.out, &r.cacheRead, &r.isPublisher); errScan != nil {
			t.Fatalf("đọc hàng giá: %v", errScan)
		}
		got[r.source] = r
	}
	if errRows := rows.Err(); errRows != nil {
		t.Fatalf("duyệt bảng giá: %v", errRows)
	}
	if len(got) != 3 {
		t.Fatalf("claude-opus-4 có %d hàng, muốn 3", len(got))
	}
	if got["models.dev"].isPublisher != 1 {
		t.Errorf("hàng models.dev phải mang cờ nhà phát hành")
	}
	if got["openrouter"].isPublisher != 0 {
		t.Errorf("báo giá của nhà bán lại không được mang cờ nhà phát hành")
	}
	if got["models.dev"].cacheRead == nil {
		t.Errorf("giá đọc đệm nguồn có nêu, không được ghi thành rỗng")
	}
	if got["litellm"].cacheRead != nil {
		t.Errorf("nguồn không nêu giá đọc đệm thì cột phải rỗng, không phải số không")
	}
	if diff := got["litellm"].in - 15; diff > 1e-6 || diff < -1e-6 {
		t.Errorf("giá vào litellm = %v, muốn 15 (đô cho một token nhân lên một triệu)", got["litellm"].in)
	}
}

// TestMotNguonHongKhongChanNguonKhac là điều kiện sống của cả bậc đồng bộ: ba
// nguồn là ba danh mục công khai, và cái nào cũng có thể chết bất cứ lúc nào.
func TestMotNguonHongKhongChanNguonKhac(t *testing.T) {
	db := newDB(t)
	answers := allSourcesOK(t)
	delete(answers, sourceURL(t, "models.dev"))
	stubFetch(t, answers)

	report, errSync := SyncAll(context.Background(), db)
	if errSync != nil {
		t.Fatalf("đồng bộ: %v", errSync)
	}
	if len(report.Errors) != 1 || !strings.HasPrefix(report.Errors[0], "models.dev:") {
		t.Fatalf("lỗi của nguồn chết phải ra tới báo cáo, nhận %v", report.Errors)
	}
	if countRows(t, db, "models.dev") != 0 {
		t.Errorf("nguồn chết không được ghi hàng nào")
	}
	for _, source := range []string{"litellm", "openrouter"} {
		if countRows(t, db, source) != 1 {
			t.Errorf("nguồn %s phải ghi được dù nguồn khác chết", source)
		}
	}
	for _, result := range report.Sources {
		if result.Source == "models.dev" && (result.OK || result.State != "error") {
			t.Errorf("báo cáo của nguồn chết = %+v, muốn trạng thái lỗi", result)
		}
	}
}

// TestNguonHongGiuNguyenBangCu canh nhánh nguy hiểm nhất: một lần tải hỏng
// không được biến thành một lần xoá sạch giá.
func TestNguonHongGiuNguyenBangCu(t *testing.T) {
	db := newDB(t)
	stubFetch(t, allSourcesOK(t))
	if _, errSync := SyncAll(context.Background(), db); errSync != nil {
		t.Fatalf("đồng bộ lần đầu: %v", errSync)
	}

	stubFetch(t, map[string]string{})
	if _, errSync := SyncAll(context.Background(), db); errSync != nil {
		t.Fatalf("đồng bộ lần hai: %v", errSync)
	}
	for _, source := range []string{"models.dev", "litellm", "openrouter"} {
		if countRows(t, db, source) != 1 {
			t.Errorf("nguồn %s mất hàng cũ sau một lần tải hỏng", source)
		}
	}
}

// TestTrangThaiDongBoGhiVaoCaiDat canh đường đi của báo cáo ra giao diện: nó
// phải nằm lại trong bảng cài đặt, kèm cả lỗi, chứ không chỉ sống trong câu
// trả lời của lần bấm nút.
func TestTrangThaiDongBoGhiVaoCaiDat(t *testing.T) {
	db := newDB(t)
	answers := allSourcesOK(t)
	delete(answers, sourceURL(t, "openrouter"))
	stubFetch(t, answers)
	if _, errSync := SyncAll(context.Background(), db); errSync != nil {
		t.Fatalf("đồng bộ: %v", errSync)
	}

	var raw string
	if err := db.SQL().QueryRow(
		`SELECT value FROM settings WHERE key = ?`, SettingSyncState).Scan(&raw); err != nil {
		t.Fatalf("đọc trạng thái đồng bộ: %v", err)
	}
	var state SyncReport
	if err := json.Unmarshal([]byte(raw), &state); err != nil {
		t.Fatalf("đọc JSON trạng thái đồng bộ: %v", err)
	}
	if state.At == 0 {
		t.Errorf("trạng thái phải mang mốc thời gian")
	}
	if len(state.Sources) != len(sources) {
		t.Errorf("trạng thái có %d nguồn, muốn %d", len(state.Sources), len(sources))
	}
	if len(state.Errors) != 1 {
		t.Errorf("trạng thái phải giữ lại lỗi của nguồn chết, nhận %v", state.Errors)
	}
}

// TestTickerTatKhiSoGioBangKhong canh luồng nền DUY NHẤT của plugin: số 0 phải
// nghĩa là không có luồng nào được sinh ra.
func TestTickerTatKhiSoGioBangKhong(t *testing.T) {
	db := newDB(t)
	if TickerRunning() {
		t.Fatalf("chưa bật mà đã có luồng nền chạy")
	}

	stop := StartSyncTicker(db, 0)
	if TickerRunning() {
		t.Fatalf("số giờ bằng 0 phải là tắt, không được sinh luồng nào")
	}
	stop()

	stop = StartSyncTicker(db, 1)
	if !TickerRunning() {
		t.Fatalf("số giờ dương phải bật được luồng nền")
	}
	// Lần bật thứ hai không được sinh luồng thứ hai.
	stopAgain := StartSyncTicker(db, 1)
	stopAgain()
	if !TickerRunning() {
		t.Fatalf("lần bật thừa không được làm dừng luồng đang chạy")
	}
	stop()
	if TickerRunning() {
		t.Fatalf("hàm dừng phải chờ luồng thoát hẳn")
	}
}

// TestSoGioDongBoDocTuCaiDat canh chiều đọc cấu hình: gõ sai về mặc định, số 0
// mới là tắt.
func TestSoGioDongBoDocTuCaiDat(t *testing.T) {
	db := newDB(t)
	if got := SyncHours(db); got != defaultSyncHours {
		t.Errorf("chưa đặt = %d, muốn %d", got, defaultSyncHours)
	}
	for _, tc := range []struct {
		value string
		want  int
	}{
		{"0", 0},
		{"6", 6},
		{"không phải số", defaultSyncHours},
		{"-3", 0},
	} {
		if _, err := db.SQL().Exec(`
			INSERT INTO settings (key, value) VALUES (?, ?)
			ON CONFLICT(key) DO UPDATE SET value = excluded.value`,
			SettingSyncHours, tc.value); err != nil {
			t.Fatalf("ghi cài đặt: %v", err)
		}
		if got := SyncHours(db); got != tc.want {
			t.Errorf("SyncHours(%q) = %d, muốn %d", tc.value, got, tc.want)
		}
	}
}

// TestTyGiaChiLuuKhiHopLe canh ô nhập tỷ giá: con số sai đơn vị bị chặn ở cửa
// chứ không đi vào màn hình.
func TestTyGiaChiLuuKhiHopLe(t *testing.T) {
	db := newDB(t)
	if got := FXRate(db); got != 0 {
		t.Errorf("chưa đặt tỷ giá phải trả 0, nhận %v", got)
	}
	if err := SetFXRate(db, 26_300); err != nil {
		t.Fatalf("đặt tỷ giá: %v", err)
	}
	if got := FXRate(db); got != 26_300 {
		t.Errorf("tỷ giá = %v, muốn 26300", got)
	}
	if err := SetFXRate(db, 26.3); err == nil {
		t.Errorf("tỷ giá sai đơn vị phải bị từ chối")
	}
	if got := FXRate(db); got != 26_300 {
		t.Errorf("lần đặt hỏng không được đụng tới giá trị cũ, nhận %v", got)
	}
}
