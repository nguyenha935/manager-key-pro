package request

import (
	"fmt"
	"path/filepath"
	"testing"

	"github.com/nguyenha935/manager-key-pro/internal/store"
	"github.com/nguyenha935/manager-key-pro/internal/tokens"
)

// Bộ kiểm này canh phép đo tỷ lệ ký tự trên token. Ba điều phải đúng, và cả ba
// đều là lỗi đã đo được trên bản chạy thật:
//
// Trung vị chứ không tổng chia tổng, vì tiền thu theo từng lượt.
// Chia theo model, vì tỷ lệ là tính chất của bộ tách từ của model.
// Loại dòng chốt mang quy ước không còn hiệu lực, vì hình dạng của chúng đã sai.

// TestTrungViKhongBiDuoiKeoLech là lý do đổi khỏi tổng chia tổng.
//
// Chín lượt quanh 4,0 và một lượt có đuôi 40,0: trung vị vẫn 4,0 còn tổng chia
// tổng bị kéo lên. Đo trên relaygate: tổng chia tổng cho 4,843 trong khi
// trung vị là 4,159 và nửa số lượt nằm trong 4,074 tới 4,283.
func TestTrungViKhongBiDuoiKeoLech(t *testing.T) {
	list := make([]ratioSample, 0, 40)
	for i := 0; i < 39; i++ {
		list = append(list, ratioSample{ratio: 4.0, toks: 1000})
	}
	list = append(list, ratioSample{ratio: 40.0, toks: 1000})

	got, n, ok := medianOf(list, 30, true)
	if !ok {
		t.Fatal("bộ 40 mẫu bị từ chối")
	}
	if n != 40 {
		t.Fatalf("cỡ mẫu = %d, muốn 40", n)
	}
	if got != 4.0 {
		t.Fatalf("trung vị = %v, muốn 4.0: một lượt đuôi dài không được kéo tỷ lệ", got)
	}
}

// TestBoQuaTanThiKhongNhan canh vế chặn số bịa: một bộ tản quá trần không mô tả
// tỷ lệ nào cả, và lấy trung vị của nó là dựng ra một con số trông như đã đo.
//
// Đo được trên bản chạy thật: qwen3.8-max qua đường openai có trung vị 33,3 và
// phân vị 75 là 133,5, tức tản hơn 38 lần; các bộ lành tản 1,02 tới 1,25 lần.
func TestBoQuaTanThiKhongNhan(t *testing.T) {
	list := make([]ratioSample, 0, 40)
	for i := 0; i < 20; i++ {
		list = append(list, ratioSample{ratio: 3.0, toks: 1000})
	}
	for i := 0; i < 20; i++ {
		list = append(list, ratioSample{ratio: 130.0, toks: 1000})
	}
	if _, _, ok := medianOf(list, 30, true); ok {
		t.Fatal("bộ tản 43 lần mà vẫn được nhận làm tỷ lệ")
	}
}

// TestKhongDuMauThiKhongNhan: một vài lượt bất thường không được quyết tỷ lệ.
func TestKhongDuMauThiKhongNhan(t *testing.T) {
	list := make([]ratioSample, 0, 10)
	for i := 0; i < 10; i++ {
		list = append(list, ratioSample{ratio: 4.0, toks: 1000})
	}
	if _, _, ok := medianOf(list, 30, true); ok {
		t.Fatal("bộ 10 mẫu mà vẫn được nhận")
	}
}

// TestDoTachTheoModel canh điều bản trước làm sai: một tỷ lệ chung cho mọi
// model. Hai model cùng định dạng, tỷ lệ lệch nhau 47 phần trăm như đo được
// giữa claude-fable-5-1 và gpt-5.6-terra.
func TestDoTachTheoModel(t *testing.T) {
	db := newRatioDB(t)
	seedRatioRows(t, db, "mo-hinh-a", "claude", "openai-compatible-x", "independent", 40, 3.0)
	seedRatioRows(t, db, "mo-hinh-b", "claude", "openai-compatible-x", "independent", 40, 4.5)

	state, err := MeasureRatios(db)
	if err != nil {
		t.Fatalf("đo tỷ lệ: %v", err)
	}
	a, okA := state.ByModel["mo-hinh-a|claude"]
	b, okB := state.ByModel["mo-hinh-b|claude"]
	if !okA || !okB {
		t.Fatalf("thiếu bản riêng: %+v", state.ByModel)
	}
	if !nearRatio(a.Input, 3.0) {
		t.Fatalf("model a vào = %v, muốn khoảng 3.0", a.Input)
	}
	if !nearRatio(b.Input, 4.5) {
		t.Fatalf("model b vào = %v, muốn khoảng 4.5", b.Input)
	}
}

// TestLoaiDongChotQuyUocCu là phép canh đắt nhất của bộ này.
//
// Dòng chốt bằng một quy ước không còn hiệu lực mang hình dạng token sai, nên
// đo trên chúng là học lại chính cái sai. Khung trình khách claude đã dịch
// mang quy ước tách rời bất kể nhà cung cấp, nên dòng ghi "subset" của cặp ấy
// phải bị bỏ: đó là dòng đã trừ phần đệm hai lần.
func TestLoaiDongChotQuyUocCu(t *testing.T) {
	db := newRatioDB(t)
	// 40 dòng mang quy ước CŨ, tỷ lệ 6,0: trừ đệm hai lần làm token vào co lại
	// nên tỷ lệ ký tự trên token bị đẩy lên.
	seedRatioRows(t, db, "mo-hinh-c", "claude", "openai-compatible-x", "subset", 40, 6.0)
	// 40 dòng mang quy ước HIỆN HÀNH, tỷ lệ 4,0.
	seedRatioRows(t, db, "mo-hinh-c", "claude", "openai-compatible-x", "independent", 40, 4.0)

	state, err := MeasureRatios(db)
	if err != nil {
		t.Fatalf("đo tỷ lệ: %v", err)
	}
	r, ok := state.ByModel["mo-hinh-c|claude"]
	if !ok {
		t.Fatalf("thiếu bản riêng: %+v", state.ByModel)
	}
	if !nearRatio(r.Input, 4.0) {
		t.Fatalf("vào = %v, muốn khoảng 4.0: dòng chốt quy ước cũ vẫn được tính", r.Input)
	}
	if state.Samples["mo-hinh-c|claude"] != 40 {
		t.Fatalf("cỡ mẫu = %d, muốn 40: phép lọc quy ước không chạy",
			state.Samples["mo-hinh-c|claude"])
	}
}

// TestQuyUocChuaBietThiKhongLoc: phép lọc chỉ áp khi biết quy ước hiện hành,
// tức biết định dạng trình khách hoặc nhà cung cấp. Không biết cả hai thì giữ
// mọi dòng, chứ không bỏ sạch.
func TestQuyUocChuaBietThiKhongLoc(t *testing.T) {
	db := newRatioDB(t)
	seedRatioRows(t, db, "mo-hinh-d", "mot-dinh-dang-la", "mot-nha-cung-cap-la", "independent", 40, 3.5)

	state, err := MeasureRatios(db)
	if err != nil {
		t.Fatalf("đo tỷ lệ: %v", err)
	}
	if _, ok := state.ByModel["mo-hinh-d|mot-dinh-dang-la"]; !ok {
		t.Fatalf("không biết quy ước mà dòng chốt bị bỏ sạch: %+v", state.ByModel)
	}
}

func nearRatio(got, want float64) bool {
	d := got - want
	if d < 0 {
		d = -d
	}
	return d/want < 0.05
}

var _ = tokens.ConventionSubset

// newRatioDB dựng một cơ sở dữ liệu trống trên tệp tạm.
func newRatioDB(t *testing.T) *store.DB {
	t.Helper()
	db, err := store.Open(filepath.Join(t.TempDir(), "mkp.db"))
	if err != nil {
		t.Fatalf("mở cơ sở dữ liệu: %v", err)
	}
	t.Cleanup(func() { _ = db.Close() })
	return db
}

// BẬC GIỮA CỦA THANG LÙI PHẢI ĐƯỢC ĐIỀN.
//
// tokens.RatioFor lùi ba bậc: cặp model và định dạng, rồi định dạng, rồi bản
// chung. Bậc giữa là mã chết từ ngày nó được viết, vì không dòng nào trong
// MeasureRatios ghi vào state.ByFormat, và không phép kiểm nào hỏi. Hậu quả
// trên dữ liệu thật: một model chưa đủ ba mươi mẫu rơi thẳng xuống bản chung
// trộn mọi bộ tách từ, và lệch từ -17% tới +76%.
func TestDoTachTheoDinhDang(t *testing.T) {
	db := newRatioDB(t)
	// Hai model khác nhau trên CÙNG một định dạng, và một model trên định dạng
	// khác. Không model nào đủ ba mươi mẫu một mình, nên bậc một để trống và
	// bậc giữa phải đỡ.
	seedRatioRows(t, db, "mo-hinh-a", "claude", "openai-compatible-x", "independent", 16, 3.0)
	seedRatioRows(t, db, "mo-hinh-b", "claude", "openai-compatible-x", "independent", 16, 3.2)
	seedRatioRows(t, db, "mo-hinh-c", "openai", "openai-compatible-x", "subset", 32, 4.6)

	state, err := MeasureRatios(db)
	if err != nil {
		t.Fatalf("đo tỷ lệ: %v", err)
	}
	if len(state.ByModel) != 1 {
		t.Fatalf("mong đúng một cặp đủ mẫu riêng, ra %d: %+v",
			len(state.ByModel), state.ByModel)
	}
	cl, okCl := state.ByFormat["claude"]
	op, okOp := state.ByFormat["openai"]
	if !okCl || !okOp {
		t.Fatalf("bậc giữa không được điền: %+v", state.ByFormat)
	}
	// Định dạng claude trộn 3,0 và 3,2 nên trung vị nằm giữa hai số ấy.
	if cl.Input < 2.9 || cl.Input > 3.3 {
		t.Errorf("định dạng claude vào = %v, muốn trong khoảng 2,9 tới 3,3", cl.Input)
	}
	if !nearRatio(op.Input, 4.6) {
		t.Errorf("định dạng openai vào = %v, muốn khoảng 4,6", op.Input)
	}
	// Và hai định dạng phải KHÁC nhau, vì đó là cả lý do bậc này tồn tại: nếu
	// nó trả về cùng một số cho mọi định dạng thì nó chỉ là bản chung viết lại.
	if nearRatio(cl.Input, op.Input) {
		t.Errorf("hai định dạng ra cùng một tỷ lệ %v và %v", cl.Input, op.Input)
	}
}

// Bậc giữa KHÔNG được chặn theo độ tản, khác bậc một.
//
// Một định dạng trộn nhiều model có bộ tách từ khác nhau nên nó tất yếu tản.
// Bật trần độ tản ở đây là loại bỏ đúng bậc mình vừa dựng, và hệ lại rơi xuống
// bản chung, tức bậc còn xa hơn.
func TestBacGiuaKhongBiTranDoTanLoai(t *testing.T) {
	db := newRatioDB(t)
	// Hai model lệch nhau hơn trần độ tản 1,6 lần: 2,0 và 4,8.
	seedRatioRows(t, db, "mo-hinh-a", "claude", "openai-compatible-x", "independent", 16, 2.0)
	seedRatioRows(t, db, "mo-hinh-b", "claude", "openai-compatible-x", "independent", 16, 4.8)

	state, err := MeasureRatios(db)
	if err != nil {
		t.Fatalf("đo tỷ lệ: %v", err)
	}
	if _, ok := state.ByFormat["claude"]; !ok {
		t.Fatalf("bậc giữa bị trần độ tản loại, nên hệ rơi xuống bản chung: %+v",
			state.ByFormat)
	}
}

// seedRatioRows dựng n cặp hàng request và dòng chốt có tỷ lệ ký tự trên token
// đúng bằng ratio, với một chút dao động để trung vị có nghĩa.
func seedRatioRows(t *testing.T, db *store.DB, model, format, provider, convention string,
	n int, ratio float64) {
	t.Helper()
	for i := 0; i < n; i++ {
		id := fmt.Sprintf("%s-%s-%d", model, convention, i)
		// Dao động nhỏ quanh tỷ lệ mục tiêu, dưới trần độ tản.
		nhich := 1.0 + float64(i%5)*0.01
		inTok := int64(1000 + i)
		outTok := int64(200 + i)
		reqChars := int64(float64(inTok) * ratio * nhich)
		servedChars := int64(float64(outTok) * ratio * nhich)
		if _, err := db.SQL().Exec(`
			INSERT INTO requests (request_id, key_id, user_id, started_at,
				source_format, request_chars, auth_provider)
			VALUES (?, 'k', 'u', ?, ?, ?, ?)`,
			id, store.Now(), format, reqChars, provider); err != nil {
			t.Fatalf("dựng hàng request: %v", err)
		}
		if _, err := db.SQL().Exec(`
			INSERT INTO settlements (request_id, attempt_key, kind, key_id, user_id,
				model, provider, uncached_input, cache_read, cache_write,
				output, reasoning, token_source, convention, served_chars, settled_at)
			VALUES (?, 'a', 'served', 'k', 'u', ?, ?, ?, 0, 0, ?, 0, 'upstream', ?, ?, ?)`,
			id, model, provider, inTok, outTok, convention, servedChars, store.Now()); err != nil {
			t.Fatalf("dựng dòng chốt: %v", err)
		}
	}
}

// CHIỀU RA KHÔNG BỊ TRẦN ĐỘ TẢN LOẠI, và mỗi chiều lùi riêng.
//
// Đo trên dữ liệu thật: độ tản (phân vị 75 chia phân vị 25) của chiều vào là
// 1,04 tới 1,63, còn chiều ra là 1,00 tới 10,02 - một câu trả lời có thể là mã
// nguồn, JSON hay văn xuôi. Áp trần 1,6 cho chiều ra làm SÁU trên mười cặp mất
// số đo của chính mình và phải dùng 1,857 của bản chung, sai tới 53%.
func TestChieuRaKhongBiTranDoTanLoai(t *testing.T) {
	db := newRatioDB(t)
	// Một cặp đủ mẫu, chiều vào chặt và chiều ra TẢN RỘNG quanh trung vị 2,0.
	seedRatioRowsHaiChieu(t, db, "mo-hinh-a", "claude", "openai-compatible-x", "independent",
		40, 3.0, 2.0, 3.0)

	state, err := MeasureRatios(db)
	if err != nil {
		t.Fatalf("đo tỷ lệ: %v", err)
	}
	r, ok := state.ByModel["mo-hinh-a|claude"]
	if !ok {
		t.Fatalf("cặp không được nhận: %+v", state.ByModel)
	}
	if !nearRatio(r.Input, 3.0) {
		t.Errorf("chiều vào = %v, muốn khoảng 3,0", r.Input)
	}
	// Điều đang canh: chiều ra là số đo CỦA CẶP ẤY, không phải số của bản chung.
	if r.Output < 1.7 || r.Output > 2.4 {
		t.Errorf("chiều ra = %v, muốn khoảng 2,0 (số đo của chính cặp)", r.Output)
	}
	if r.OutputSource != "trung vị của mo-hinh-a|claude" {
		t.Errorf("nguồn chiều ra = %q, muốn nói rõ là trung vị của cặp", r.OutputSource)
	}
	if r.InputSource != "trung vị của mo-hinh-a|claude" {
		t.Errorf("nguồn chiều vào = %q", r.InputSource)
	}
}

// CHIỀU VÀO TẢN QUÁ thì lùi xuống bậc ĐỊNH DẠNG, không nhảy thẳng xuống bản chung.
//
// Bình luận của MeasureRatios tuyên bố thang lùi ba bậc, nhưng bản trước lấy
// state.Global cho ô trống, bỏ qua bậc giữa. Khi đó có bản riêng của cặp lại
// TỆ HƠN không có: không có thì RatioFor tự lùi xuống định dạng.
func TestChieuVaoTanQuaThiLuiXuongBacDinhDang(t *testing.T) {
	db := newRatioDB(t)
	// Cặp A: chiều vào tản hơn trần 1,6 lần nên bị loại; chiều ra lành.
	seedRatioRowsHaiChieu(t, db, "mo-hinh-a", "claude", "openai-compatible-x", "independent",
		40, 3.0, 2.0, 1.0)
	seedRatioRowsHaiChieu(t, db, "mo-hinh-a", "claude", "openai-compatible-x", "independent",
		40, 9.0, 2.0, 1.0)
	// Một model khác trên cùng định dạng, để bậc giữa có số riêng KHÁC bản chung.
	seedRatioRowsHaiChieu(t, db, "mo-hinh-b", "claude", "openai-compatible-x", "independent",
		40, 6.0, 2.0, 1.0)
	// Và một định dạng khác, đông mẫu, để bản chung bị kéo về phía nó.
	seedRatioRowsHaiChieu(t, db, "mo-hinh-c", "openai", "openai-compatible-x", "subset",
		200, 12.0, 2.0, 1.0)

	state, err := MeasureRatios(db)
	if err != nil {
		t.Fatalf("đo tỷ lệ: %v", err)
	}
	r, ok := state.ByModel["mo-hinh-a|claude"]
	if !ok {
		t.Fatalf("cặp không được nhận: %+v", state.ByModel)
	}
	dinhDang, okFormat := state.ByFormat["claude"]
	if !okFormat {
		t.Fatalf("bậc giữa trống, không kiểm được phép lùi: %+v", state.ByFormat)
	}
	if !nearRatio(r.Input, dinhDang.Input) {
		t.Errorf("chiều vào lùi về %v, mà bậc định dạng là %v và bản chung là %v",
			r.Input, dinhDang.Input, state.Global.Input)
	}
	if r.InputSource != dinhDang.InputSource {
		t.Errorf("nguồn chiều vào = %q, muốn nguồn của bậc định dạng %q",
			r.InputSource, dinhDang.InputSource)
	}
}

// seedRatioRowsHaiChieu dựng n cặp hàng với tỷ lệ RIÊNG cho từng chiều, và một
// hệ số tản riêng cho chiều ra.
//
// Có mặt cạnh seedRatioRows vì hai phép kiểm mới cần đặt hai chiều lệch nhau và
// cần làm chiều ra tản rộng - thứ seedRatioRows cố ý không làm.
func seedRatioRowsHaiChieu(t *testing.T, db *store.DB, model, format, provider,
	convention string, n int, tyLeVao, tyLeRa, tanRa float64) {
	t.Helper()
	for i := 0; i < n; i++ {
		id := fmt.Sprintf("%s-%s-%v-%d", model, convention, tyLeVao, i)
		nhich := 1.0 + float64(i%5)*0.01
		// Chiều ra nhân thêm hệ số tản: MỘT NỬA mẫu nằm đúng tỷ lệ mục tiêu,
		// một phần tư xuống thấp và một phần tư lên cao. Trung vị vì thế đúng
		// bằng tyLeRa, còn phân vị 75 chia 25 thì rộng - đúng hình dạng của
		// chiều ra trên dữ liệu thật.
		heSoRa := 1.0
		if tanRa > 1.0 {
			switch i % 4 {
			case 0:
				heSoRa = 1.0 / tanRa
			case 3:
				heSoRa = tanRa
			}
		}
		inTok := int64(1000 + i)
		outTok := int64(200 + i)
		reqChars := int64(float64(inTok) * tyLeVao * nhich)
		servedChars := int64(float64(outTok) * tyLeRa * nhich * heSoRa)
		if _, err := db.SQL().Exec(`
			INSERT INTO requests (request_id, key_id, user_id, started_at,
				source_format, request_chars, auth_provider)
			VALUES (?, 'k', 'u', ?, ?, ?, ?)`,
			id, store.Now(), format, reqChars, provider); err != nil {
			t.Fatalf("dựng hàng request: %v", err)
		}
		if _, err := db.SQL().Exec(`
			INSERT INTO settlements (request_id, attempt_key, kind, key_id, user_id,
				model, provider, uncached_input, cache_read, cache_write,
				output, reasoning, token_source, convention, served_chars, settled_at)
			VALUES (?, 'a', 'served', 'k', 'u', ?, ?, ?, 0, 0, ?, 0, 'upstream', ?, ?, ?)`,
			id, model, provider, inTok, outTok, convention, servedChars, store.Now()); err != nil {
			t.Fatalf("dựng dòng chốt: %v", err)
		}
	}
}

// TestDongCongCuKhongVaoBanDo: chiều vào của công cụ tạo ảnh là câu mô tả ảnh, còn
// request_chars là cả thân request, nên thương của hai số không phải tỷ lệ nào cả.
func TestDongCongCuKhongVaoBanDo(t *testing.T) {
	db := newRatioDB(t)
	seedRatioRows(t, db, "mo-hinh-anh", "claude", "openai-compatible-x", "independent", 40, 4.0)
	if _, err := db.SQL().Exec(`UPDATE settlements SET kind = 'tool'`); err != nil {
		t.Fatal(err)
	}
	state, err := MeasureRatios(db)
	if err != nil {
		t.Fatalf("đo tỷ lệ: %v", err)
	}
	if r, có := state.ByModel["mo-hinh-anh|claude"]; có {
		t.Fatalf("dòng của công cụ cho ra tỷ lệ %+v", r)
	}
}
