package pricing

import (
	"os"
	"testing"

	"github.com/nguyenha935/manager-key-pro/internal/store"
)

// putBase đặt một hàng giá đã đồng bộ, đủ để thành một ứng viên.
func putBase(t *testing.T, db *store.DB, source, model string, in, out float64) {
	t.Helper()
	if _, err := db.SQL().Exec(`
		INSERT INTO pricing_base (source, model, input_per_mtok, output_per_mtok,
			cached_per_mtok, cache_creation_per_mtok, is_publisher, synced_at)
		VALUES (?,?,?,?,NULL,NULL,1,?)`,
		source, model, in, out, store.Now()); err != nil {
		t.Fatalf("đặt giá nguồn %s: %v", model, err)
	}
}

func mustMatch(t *testing.T, db *store.DB, model string) (AutoMatch, bool) {
	t.Helper()
	match, ok, err := AutoMatchFor(db, model)
	if err != nil {
		t.Fatalf("tìm ứng viên cho %s: %v", model, err)
	}
	return match, ok
}

// TestTuMapChonUngVienGanNhat là ca thật đã đo trên máy chủ: một model ảnh chưa
// có giá, và đúng một model ảnh cùng họ đang có giá.
func TestTuMapChonUngVienGanNhat(t *testing.T) {
	db := newDB(t)
	putBase(t, db, "models.dev", "qwen-image", 500_000, 2_000_000)
	putBase(t, db, "models.dev", "qwen-coder-plus", 300_000, 1_200_000)
	putBase(t, db, "models.dev", "qwen3-max", 2_000_000, 6_000_000)

	match, ok := mustMatch(t, db, "qwen-image-3.0-pro")
	if !ok {
		t.Fatal("không map được dù có đúng một ứng viên cùng họ cùng định dạng")
	}
	if match.Target != "qwen-image" {
		t.Fatalf("đích = %q, muốn qwen-image", match.Target)
	}
	if match.Format != FormatImage || match.Family != "qwen" {
		t.Fatalf("họ %q định dạng %q, muốn qwen và image", match.Family, match.Format)
	}
	if match.PoolSize != 1 {
		t.Fatalf("hồ %d ứng viên, muốn 1 (hai model kia khác định dạng)", match.PoolSize)
	}
}

// TestTuMapTuChoiKhacDinhDang canh vế quan trọng nhất của phép nhận định dạng:
// cùng họ là chưa đủ.
func TestTuMapTuChoiKhacDinhDang(t *testing.T) {
	db := newDB(t)
	putBase(t, db, "models.dev", "qwen-coder-plus", 300_000, 1_200_000)

	if _, ok := mustMatch(t, db, "qwen-image-3.0-pro"); ok {
		t.Fatal("map một model ảnh về một model code chỉ vì cùng họ")
	}
}

// TestTuMapTuChoiHoRongTinHieuYeu canh ngưỡng an toàn. Hồ rộng và trải giá thì
// một tín hiệu tên yếu không đủ để quyết một chuyện đắt tiền.
func TestTuMapTuChoiHoRongTinHieuYeu(t *testing.T) {
	db := newDB(t)
	// Chín tên cùng họ cùng định dạng, giá trải một trăm lần, và không tên nào
	// chia chung token thứ hai với câu hỏi.
	prices := []float64{100_000, 300_000, 900_000, 1_500_000, 3_000_000,
		4_500_000, 6_000_000, 8_000_000, 10_000_000}
	names := []string{"gemini-1-flash", "gemini-2-flash", "gemini-3-flash",
		"gemini-4-flash", "gemini-5-flash", "gemini-6-flash", "gemini-7-flash",
		"gemini-8-flash", "gemini-9-flash"}
	for i, name := range names {
		putBase(t, db, "models.dev", name, prices[i]/4, prices[i])
	}

	if _, ok := mustMatch(t, db, "gemini-pro-agent"); ok {
		t.Fatal("nhận một phép map trong hồ rộng mà chỉ khớp mỗi token họ")
	}
}

// TestTuMapNhanHoChatDongGia là vế còn lại của ngưỡng: hồ chật và đồng giá thì
// chọn ai cũng không xê dịch tiền, nên tín hiệu tên yếu vẫn dùng được.
//
// Đây đúng là ca codex trên máy chủ thật.
func TestTuMapNhanHoChatDongGia(t *testing.T) {
	db := newDB(t)
	putBase(t, db, "models.dev", "codex-mini", 1_500_000, 6_000_000)
	putBase(t, db, "litellm", "codex-mini-latest", 1_500_000, 6_000_000)

	match, ok := mustMatch(t, db, "codex-auto-review")
	if !ok {
		t.Fatal("không nhận phép map dù hồ chỉ hai tên và hai giá bằng nhau")
	}
	if match.Prefix >= minStrongPrefix {
		t.Fatalf("ca này phải được nhận nhờ hồ đồng giá, không phải nhờ tên: prefix=%d", match.Prefix)
	}
	if match.Spread != 1 {
		t.Fatalf("độ trải = %v, muốn 1", match.Spread)
	}
}

// TestTuMapHoaThiChonGiaCao ghim chiều phá hoà. Quyết theo mức độ phát hiện
// được của sai số: thu thừa thì khách kêu, thu thiếu thì im lặng.
func TestTuMapHoaThiChonGiaCao(t *testing.T) {
	db := newDB(t)
	putBase(t, db, "models.dev", "glm-a-flash", 250_000, 1_000_000)
	putBase(t, db, "models.dev", "glm-b-flash", 750_000, 3_000_000)

	match, ok := mustMatch(t, db, "glm-c-flash")
	if !ok {
		t.Fatal("hồ hai tên đồng dạng mà không map được")
	}
	if match.Target != "glm-b-flash" {
		t.Fatalf("đích = %q, muốn glm-b-flash là bên giá cao hơn", match.Target)
	}
}

// TestTuMapLuonRaCungMotDapAn chặn đúng loại lỗi đã trả giá để biết: Go duyệt
// map theo thứ tự ngẫu nhiên, nên một phép chọn thiếu vế phá hoà cuối sẽ cho
// hai đáp án khác nhau ở hai lần chạy trên cùng dữ liệu.
func TestTuMapLuonRaCungMotDapAn(t *testing.T) {
	db := newDB(t)
	// Bốn ứng viên bằng nhau từng điểm một và bằng cả giá.
	for _, name := range []string{"kimi-w-turbo", "kimi-x-turbo", "kimi-y-turbo", "kimi-z-turbo"} {
		putBase(t, db, "models.dev", name, 1_000_000, 4_000_000)
	}
	first, ok := mustMatch(t, db, "kimi-q-turbo")
	if !ok {
		t.Fatal("không map được")
	}
	for i := 0; i < 50; i++ {
		again, ok := mustMatch(t, db, "kimi-q-turbo")
		if !ok || again.Target != first.Target {
			t.Fatalf("lần %d ra %q, lần đầu ra %q", i, again.Target, first.Target)
		}
	}
}

// TestTuMapKhongBaoGioTroVeChinhNo canh một vòng lặp hiển nhiên.
func TestTuMapKhongBaoGioTroVeChinhNo(t *testing.T) {
	db := newDB(t)
	putBase(t, db, "models.dev", "openrouter/glm-5.3", 1_400_000, 4_400_000)

	if match, ok := mustMatch(t, db, "glm-5.3"); ok {
		t.Fatalf("map %q về chính nó qua một tên có tiền tố nhà bán lại", match.Target)
	}
}

// TestTuMapNhanBienTheCungTenGoc: tên chỉ khác nhau ở hậu tố tầng là ứng viên gần
// nhất, không phải chính nó. Nhiều biến thể có giá thì lấy giá cao, như mọi ca hoà.
func TestTuMapNhanBienTheCungTenGoc(t *testing.T) {
	db := newDB(t)
	putBase(t, db, "models.dev", "kimi-k9-thinking", 0.6, 2.5)
	putBase(t, db, "models.dev", "kimi-x1", 3, 15)
	for _, model := range []string{"kimi-k9", "kimi-k9-high", "nha-ban/kimi-k9"} {
		if match, ok := mustMatch(t, db, model); !ok || match.Target != "kimi-k9-thinking" {
			t.Errorf("%s map về %q (%v), muốn kimi-k9-thinking", model, match.Target, ok)
		}
	}

	putBase(t, db, "models.dev", "kimi-k9-reasoning", 1.2, 8)
	if match, ok := mustMatch(t, db, "kimi-k9"); !ok || match.Target != "kimi-k9-reasoning" {
		t.Errorf("hai biến thể có giá: map về %q (%v), muốn bên giá cao", match.Target, ok)
	}

	// Đúng tên ấy dưới một nhà bán lại thì vẫn là chính nó.
	db = newDB(t)
	putBase(t, db, "models.dev", "openrouter/kimi-k9-thinking", 0.6, 2.5)
	if match, ok := mustMatch(t, db, "kimi-k9-thinking"); ok {
		t.Errorf("map về chính nó: %q", match.Target)
	}
}

// TestTuMapTrenDuLieuThat chạy thuật toán trên một BẢN SAO tệp dữ liệu thật và
// canh hai điều: nó tìm được đích cho các model chưa có giá, và nó KHÔNG đổi
// kết quả của model nào đang giải được.
//
// Vế thứ hai là vế quan trọng. Bảng tên gọi khác được hỏi TRƯỚC mọi bảng giá và
// hỏi theo từng tên đã nới, nên một hàng map ghi hớ có thể hút cả những model
// đang có giá riêng.
//
// Đặt MKP_PRICING_DB trỏ tới bản sao để chạy.
func TestTuMapTrenDuLieuThat(t *testing.T) {
	path := os.Getenv("MKP_PRICING_DB")
	if path == "" {
		t.Skip("đặt MKP_PRICING_DB=<bản sao mkp.db> để chạy")
	}
	db, errOpen := store.Open(path)
	if errOpen != nil {
		t.Fatalf("mở bản sao: %v", errOpen)
	}
	defer func() { _ = db.Close() }()

	served, errServed := servedModels(db)
	if errServed != nil {
		t.Fatal(errServed)
	}
	if len(served) == 0 {
		t.Skip("bản sao không có model nào máy chủ phục vụ")
	}

	before := map[string]string{}
	var unpriced []string
	for _, model := range served {
		if r, err := Resolve(db, model); err == nil {
			before[model] = r.Origin + "|" + r.Matched
		} else {
			unpriced = append(unpriced, model)
		}
	}
	t.Logf("%d model phục vụ, %d chưa có giá", len(served), len(unpriced))

	pool, errPool := LoadPool(db)
	if errPool != nil {
		t.Fatal(errPool)
	}
	mapped := 0
	for _, model := range unpriced {
		match, ok := AutoMatchIn(db, pool, model)
		if !ok {
			t.Logf("  %-28s không map được, sẽ phục vụ miễn phí", model)
			continue
		}
		target, errTarget := Resolve(db, match.Target)
		if errTarget != nil {
			t.Errorf("đích %q của %q không giải được giá: %v", match.Target, model, errTarget)
			continue
		}
		t.Logf("  %-28s → %-24s %s · giá thật %.4g / %.4g",
			model, match.Target, match.Reason(),
			target.InputPerMtok/1e6, target.OutputPerMtok/1e6)
		if _, err := db.SQL().Exec(`
			INSERT INTO pricing_alias (alias, target, note, updated_at)
			VALUES (?,?,'tự map thử',?)
			ON CONFLICT(alias) DO UPDATE SET target = excluded.target`,
			Canonical(model), match.Target, store.Now()); err != nil {
			t.Fatalf("ghi tên gọi khác: %v", err)
		}
		mapped++
	}

	changed := 0
	for model, was := range before {
		r, err := Resolve(db, model)
		if err != nil {
			t.Errorf("model %q đang có giá nay giải không được: %v", model, err)
			continue
		}
		if now := r.Origin + "|" + r.Matched; now != was {
			t.Errorf("model %q đổi giá vì phép map: %q thành %q", model, was, now)
			changed++
		}
	}
	t.Logf("đã map %d model, %d model đang có giá bị đổi", mapped, changed)
}

// servedModels đọc danh sách model máy chủ đang phục vụ từ bản sao.
func servedModels(db *store.DB) ([]string, error) {
	rows, err := db.SQL().Query(`SELECT model FROM host_models ORDER BY model`)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	var out []string
	for rows.Next() {
		var m string
		if err := rows.Scan(&m); err != nil {
			return nil, err
		}
		out = append(out, m)
	}
	return out, rows.Err()
}
