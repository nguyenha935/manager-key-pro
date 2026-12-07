package core

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http/httptest"
	"reflect"
	"strings"
	"testing"

	"github.com/nguyenha935/manager-key-pro/internal/catalog"
	"github.com/nguyenha935/manager-key-pro/internal/embed"
	"github.com/nguyenha935/manager-key-pro/internal/store"
)

// Ba nhóm model của Voyage giả, mỗi nhóm chỉ trả lời ở đúng một đường, như
// Voyage thật: ngày 2026-10-18 /v1/embeddings trả 400 "Model … is not
// supported" cho cả bốn model multimodal và context.
var (
	voyageChu     = map[string]bool{"voyage-4": true}
	voyageDaPT    = map[string]bool{"voyage-multimodal-3.5": true}
	voyageNguCanh = map[string]bool{"voyage-context-4": true}
)

// tokenMỗiMụcVoyage là số token Voyage giả khai cho mỗi input.
const tokenMỗiMụcVoyage = 9

func voyageTừChối(model string) (int, string) {
	return 400, fmt.Sprintf(`{"detail":"Model %s is not supported. Supported models are ['voyage-4']"}`, model)
}

// voyageTrả đóng vai Voyage ở cả ba đường.
func voyageTrả(_ int, c lượtGọiGiả) (int, string) {
	model, _ := c.Body["model"].(string)
	vec := `[0.1,0.2,0.3,0.4,0.5]`
	switch {
	case strings.HasSuffix(c.Path, "/v1/embeddings"):
		if !voyageChu[model] {
			return voyageTừChối(model)
		}
		return 200, openaiTrảVector(c, true)
	case strings.HasSuffix(c.Path, "/v1/multimodalembeddings"):
		if !voyageDaPT[model] {
			return voyageTừChối(model)
		}
		inputs, _ := c.Body["inputs"].([]any)
		rows := make([]string, len(inputs))
		for i := range inputs {
			rows[i] = fmt.Sprintf(`{"object":"embedding","embedding":%s,"index":%d}`, vec, i)
		}
		return 200, fmt.Sprintf(`{"object":"list","data":[%s],"model":%q,"usage":{"text_tokens":%d,"image_pixels":4096,"video_pixels":0,"total_tokens":%d}}`,
			strings.Join(rows, ","), model, len(inputs), tokenMỗiMụcVoyage*len(inputs))
	case strings.HasSuffix(c.Path, "/v1/contextualizedembeddings"):
		if !voyageNguCanh[model] {
			return voyageTừChối(model)
		}
		inputs, _ := c.Body["inputs"].([]any)
		docs := make([]string, len(inputs))
		auto, _ := c.Body["enable_auto_chunking"].(bool)
		for i, in := range inputs {
			var chunks []string
			switch v := in.(type) {
			case []any:
				for j := range v {
					chunks = append(chunks, fmt.Sprintf(`{"embedding":%s,"index":%d}`, vec, j))
				}
			case string:
				// Tự chia: tài liệu nguyên thành hai đoạn, mỗi đoạn kèm chữ.
				if auto {
					half := len(v) / 2
					chunks = append(chunks,
						fmt.Sprintf(`{"embedding":%s,"index":0,"text":%q}`, vec, v[:half]),
						fmt.Sprintf(`{"embedding":%s,"index":1,"text":%q}`, vec, v[half:]))
				}
			}
			docs[i] = fmt.Sprintf(`{"data":[%s],"index":%d}`, strings.Join(chunks, ","), i)
		}
		return 200, fmt.Sprintf(`{"data":[%s],"model":%q,"usage":{"total_tokens":%d},"chunker_version":"1.0.0"}`,
			strings.Join(docs, ","), model, tokenMỗiMụcVoyage*len(inputs))
	}
	return 404, `{"detail":"Not Found"}`
}

// thêmVoyage thêm một nguồn riêng trỏ vào Voyage giả, với một model của mỗi
// nhóm và một model không đường nào nhận, rồi đặt giá một micro mỗi token.
func (h *embedHarness) thêmVoyage() (*nhàCungCấpGiả, embed.Provider) {
	h.t.Helper()
	v := &nhàCungCấpGiả{trả: voyageTrả}
	srv := httptest.NewServer(v)
	h.t.Cleanup(srv.Close)
	h.svc.Secret = h.app.Secret
	models := []string{"voyage-4", "voyage-multimodal-3.5", "voyage-context-4", "voyage-khong-co"}
	var cm []catalog.ConfigModel
	for _, m := range models {
		cm = append(cm, catalog.ConfigModel{Name: m})
		if _, err := h.db.SQL().Exec(`
			INSERT INTO pricing (model, input_per_mtok, output_per_mtok, origin, updated_at)
			VALUES (?, 1000000, 0, 'admin', ?)`, m, store.Now()); err != nil {
			h.t.Fatalf("đặt giá %s: %v", m, err)
		}
	}
	p, err := h.svc.SaveProvider(embed.ProviderInput{
		Name: "Voyage", Dialect: embed.DialectOpenAI, BaseURL: srv.URL + "/v1", APIKey: "vkey", Models: cm,
	})
	if err != nil {
		h.t.Fatalf("thêm nguồn Voyage: %v", err)
	}
	h.svc.SyncNow(context.Background())
	return v, p
}

func (h *embedHarness) mụcCủa(model string) embed.TargetView {
	h.t.Helper()
	ov, err := h.svc.Overview()
	if err != nil {
		h.t.Fatal(err)
	}
	for _, v := range ov.Targets {
		if v.Model == model {
			return v
		}
	}
	h.t.Fatalf("không có model %s", model)
	return embed.TargetView{}
}

func giaoThứcOK(v embed.TargetView) []string {
	var out []string
	for _, p := range v.Protocols {
		if p.State == embed.StateOK {
			out = append(out, p.Protocol)
		}
	}
	return out
}

// TestEmbedDoGiaoThucTheoTungModel: lượt gọi thử thử cả ba đường của một
// credential kiểu OpenAI, và mỗi model dùng được ở đúng đường nó trả lời.
func TestEmbedDoGiaoThucTheoTungModel(t *testing.T) {
	h := newEmbedHarness(t)
	h.thêmVoyage()
	// openaiTrảVector trả vector 4 chiều, hai đường riêng của Voyage giả trả 5.
	want := map[string]struct {
		protocols []string
		dims      int
	}{
		"voyage-4":              {[]string{embed.ProtocolOpenAI}, 4},
		"voyage-multimodal-3.5": {[]string{embed.ProtocolMultimodal}, 5},
		"voyage-context-4":      {[]string{embed.ProtocolContextual}, 5},
	}
	for m, w := range want {
		v := h.mụcCủa(m)
		if v.State != embed.StateOK || !reflect.DeepEqual(giaoThứcOK(v), w.protocols) || len(v.Protocols) != 3 || v.Dims != w.dims {
			t.Errorf("%s: trạng thái %s, giao thức %v (%d hàng), %d chiều; muốn ok, %v, 3 hàng, %d chiều",
				m, v.State, giaoThứcOK(v), len(v.Protocols), v.Dims, w.protocols, w.dims)
		}
	}
	// Không đường nào nhận: failed, và chi tiết kể từng đường.
	v := h.mụcCủa("voyage-khong-co")
	if v.State != embed.StateFailed || !strings.Contains(v.Detail, "openai: HTTP 400") ||
		!strings.Contains(v.Detail, "multimodal: HTTP 400") || !strings.Contains(v.Detail, "contextual: HTTP 400") {
		t.Errorf("model không đường nào nhận: %s, chi tiết %q", v.State, v.Detail)
	}
	// Gọi thử không mở hàng request nào.
	var n int
	_ = h.db.SQL().QueryRow(`SELECT COUNT(*) FROM requests`).Scan(&n)
	if n != 0 {
		t.Errorf("gọi thử mở %d hàng request", n)
	}
}

// TestEmbedDaPhuongThucBocChuVaChoAnh: chữ thuần gửi model đa phương thức
// được bọc thành phần text; ảnh đi đúng tên trường của giao thức; tiền là
// total_tokens nhà cung cấp khai, gồm cả phần điểm ảnh.
func TestEmbedDaPhuongThucBocChuVaChoAnh(t *testing.T) {
	h := newEmbedHarness(t)
	h.attachCredit(1_000_000_000)
	v, _ := h.thêmVoyage()
	before := len(v.gọi())
	rec, out := h.post(`{"model":"voyage-multimodal-3.5","input":["a","b"],"input_type":"query"}`)
	if rec.Code != 200 {
		t.Fatalf("mã %d, thân %s", rec.Code, rec.Body.String())
	}
	calls := v.gọi()[before:]
	if len(calls) != 1 || !strings.HasSuffix(calls[0].Path, "/v1/multimodalembeddings") {
		t.Fatalf("lượt gọi: %+v", calls)
	}
	got, _ := json.Marshal(calls[0].Body["inputs"])
	if string(got) != `[{"content":[{"text":"a","type":"text"}]},{"content":[{"text":"b","type":"text"}]}]` ||
		calls[0].Body["input_type"] != "query" || calls[0].Body["input"] != nil {
		t.Errorf("thân gửi đi: %v", calls[0].Body)
	}
	if data, _ := out["data"].([]any); len(data) != 2 || out["model"] != "voyage-multimodal-3.5" {
		t.Errorf("thân trả: %s", rec.Body.String())
	}
	id, _, outcome, _, _ := h.lastRequest()
	source, _, total, cost, _, _ := h.chốtCủa(id)
	if outcome != "ok" || source != "upstream" || total != 2*tokenMỗiMụcVoyage || cost != total {
		t.Errorf("outcome=%s nguồn=%s token=%d tiền=%d", outcome, source, total, cost)
	}

	// Ảnh bằng đường dẫn.
	before = len(v.gọi())
	rec, _ = h.post(`{"model":"voyage-multimodal-3.5","input":[[{"type":"text","text":"mèo"},{"type":"image_url","image_url":{"url":"https://anh.test/meo.png"}}]]}`)
	if rec.Code != 200 {
		t.Fatalf("mã %d, thân %s", rec.Code, rec.Body.String())
	}
	got, _ = json.Marshal(v.gọi()[before].Body["inputs"])
	if string(got) != `[{"content":[{"text":"mèo","type":"text"},{"image_url":"https://anh.test/meo.png","type":"image_url"}]}]` {
		t.Errorf("thân ảnh đường dẫn: %s", got)
	}

	// Trộn đường dẫn với base64: từ chối trước khi gọi.
	before = len(v.gọi())
	rec, _ = h.post(`{"model":"voyage-multimodal-3.5","input":[[{"type":"image_url","image_url":"https://anh.test/a.png"}],[{"type":"image_base64","image_base64":"data:image/png;base64,iVBORw0KGgo="}]]}`)
	if rec.Code != 400 || !strings.Contains(rec.Body.String(), "lẫn") || len(v.gọi()) != before {
		t.Errorf("trộn đường dẫn và base64: mã %d, thân %s, %d lượt gọi", rec.Code, rec.Body.String(), len(v.gọi())-before)
	}
}

// TestEmbedTheoNguCanhTraiPhangTaiLieu: tài liệu chia đoạn đi thẳng, mỗi đoạn
// một vector theo thứ tự, kèm chỉ số tài liệu và đoạn; chuỗi phẳng thành mỗi
// chuỗi một tài liệu một đoạn, nên với khách nó y hệt /embeddings.
func TestEmbedTheoNguCanhTraiPhangTaiLieu(t *testing.T) {
	h := newEmbedHarness(t)
	h.attachCredit(1_000_000_000)
	v, _ := h.thêmVoyage()

	before := len(v.gọi())
	rec, out := h.post(`{"model":"voyage-context-4","input":[["a","b"],["c"]],"dimensions":256}`)
	if rec.Code != 200 {
		t.Fatalf("mã %d, thân %s", rec.Code, rec.Body.String())
	}
	call := v.gọi()[before]
	got, _ := json.Marshal(call.Body["inputs"])
	if !strings.HasSuffix(call.Path, "/v1/contextualizedembeddings") || string(got) != `[["a","b"],["c"]]` ||
		call.Body["output_dimension"] != float64(256) || call.Body["dimensions"] != nil {
		t.Errorf("thân gửi đi: %s %v", call.Path, call.Body)
	}
	data, _ := out["data"].([]any)
	wantRows := [][3]float64{{0, 0, 0}, {1, 0, 1}, {2, 1, 0}}
	if len(data) != 3 {
		t.Fatalf("muốn 3 vector, thân %s", rec.Body.String())
	}
	for i, w := range wantRows {
		row, _ := data[i].(map[string]any)
		if row["index"] != w[0] || row["document_index"] != w[1] || row["chunk_index"] != w[2] {
			t.Errorf("vector %d: %v, muốn index/document/chunk %v", i, row, w)
		}
	}
	id, _, _, _, _ := h.lastRequest()
	if s, _ := h.settlement(id, "served"); s.TotalTokens != 2*tokenMỗiMụcVoyage {
		t.Errorf("token đã chốt %d, muốn %d", s.TotalTokens, 2*tokenMỗiMụcVoyage)
	}

	// Chuỗi phẳng.
	before = len(v.gọi())
	rec, out = h.post(`{"model":"voyage-context-4","input":["x","y"]}`)
	if rec.Code != 200 {
		t.Fatalf("mã %d, thân %s", rec.Code, rec.Body.String())
	}
	got, _ = json.Marshal(v.gọi()[before].Body["inputs"])
	data, _ = out["data"].([]any)
	first, _ := data[0].(map[string]any)
	if string(got) != `[["x"],["y"]]` || len(data) != 2 || first["document_index"] != nil {
		t.Errorf("chuỗi phẳng: gửi %s, trả %s", got, rec.Body.String())
	}

	// Nhờ nhà cung cấp tự chia: tài liệu nguyên đi phẳng, trường riêng đi thẳng.
	before = len(v.gọi())
	rec, out = h.post(`{"model":"voyage-context-4","input":["mot tai lieu dai"],"enable_auto_chunking":true,"input_type":"document"}`)
	if rec.Code != 200 {
		t.Fatalf("mã %d, thân %s", rec.Code, rec.Body.String())
	}
	call = v.gọi()[before]
	got, _ = json.Marshal(call.Body["inputs"])
	data, _ = out["data"].([]any)
	second, _ := data[1].(map[string]any)
	if string(got) != `["mot tai lieu dai"]` || call.Body["input_type"] != "document" || len(data) != 2 ||
		second["chunk_index"] != float64(1) || second["text"] == nil {
		t.Errorf("tự chia: gửi %s %v, trả %s", got, call.Body, rec.Body.String())
	}
}

// TestEmbedDangInputSaiGiaoThucBiTuChoiKhongGoi: ảnh gửi model chỉ nhận chữ
// theo ngữ cảnh, hay tài liệu chia đoạn gửi model đa phương thức, bị từ chối
// với lý do mà không lượt gọi nào ra ngoài.
func TestEmbedDangInputSaiGiaoThucBiTuChoiKhongGoi(t *testing.T) {
	h := newEmbedHarness(t)
	h.attachCredit(1_000_000_000)
	v, _ := h.thêmVoyage()
	for _, c := range []struct{ body, why string }{
		{`{"model":"voyage-context-4","input":[[{"type":"image_url","image_url":"https://anh.test/a.png"}]]}`, "chỉ nhận chữ"},
		{`{"model":"voyage-multimodal-3.5","input":[["a","b"]]}`, "tài liệu chia đoạn"},
		{`{"model":"voyage-multimodal-3.5","input":[[{"type":"file","file":{"file_data":"data:application/pdf;base64,JVBERi0="}}]]}`, "không chở file"},
	} {
		before := len(v.gọi())
		rec, _ := h.post(c.body)
		if rec.Code != 400 || !strings.Contains(rec.Body.String(), c.why) || len(v.gọi()) != before {
			t.Errorf("%s: mã %d, thân %s, %d lượt gọi", c.body, rec.Code, rec.Body.String(), len(v.gọi())-before)
		}
	}
	// Lỗi của khách không làm cặp thành failed.
	if st := h.mụcCủa("voyage-context-4").State; st != embed.StateOK {
		t.Errorf("voyage-context-4 thành %s sau lỗi của khách", st)
	}
}

// TestEmbedPhanQuyetCuDuocGoiThuLai dựng lại bốn model Voyage bị bộ gọi thử
// cũ (chỉ thử /embeddings) đánh failed: cặp failed không có hàng giao thức nào
// được gọi thử lại đúng một lần.
func TestEmbedPhanQuyetCuDuocGoiThuLai(t *testing.T) {
	h := newEmbedHarness(t)
	_, p := h.thêmVoyage()
	if _, err := h.db.SQL().Exec(`DELETE FROM extra_protocols WHERE kind = 'embed' AND unit_id = ? AND model = 'voyage-multimodal-3.5'`, p.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := h.db.SQL().Exec(`
		UPDATE extra_targets SET state = 'failed', http_status = 400, detail = 'Model voyage-multimodal-3.5 is not supported',
		       state_at = ? WHERE kind = 'embed' AND unit_id = ? AND model = 'voyage-multimodal-3.5'`, store.Now()-3_600_000, p.ID); err != nil {
		t.Fatal(err)
	}
	h.svc.SyncNow(context.Background())
	v := h.mụcCủa("voyage-multimodal-3.5")
	if v.State != embed.StateOK || !reflect.DeepEqual(giaoThứcOK(v), []string{embed.ProtocolMultimodal}) {
		t.Errorf("sau lượt quét: %s, giao thức %v", v.State, giaoThứcOK(v))
	}
	// Một cặp failed CÓ hàng giao thức là phán quyết mới: không gọi thử lại.
	old := store.Now() - 3_600_000
	if _, err := h.db.SQL().Exec(`UPDATE extra_targets SET state_at = ? WHERE kind = 'embed' AND unit_id = ? AND model = 'voyage-khong-co'`,
		old, p.ID); err != nil {
		t.Fatal(err)
	}
	h.svc.SyncNow(context.Background())
	if again := h.mụcCủa("voyage-khong-co"); again.State != embed.StateFailed || again.StateAt != old {
		t.Errorf("cặp failed đã có kết quả từng giao thức bị gọi thử lại: %s lúc %d, muốn giữ %d", again.State, again.StateAt, old)
	}
}

// TestEmbedDoiTenGuiNhaCungCapXoaKetQuaGiaoThuc: đổi tên gửi nhà cung cấp là
// một model khác, nên kết quả gọi thử theo giao thức của tên cũ phải mất,
// không thì lượt phục vụ đi nhầm đường.
func TestEmbedDoiTenGuiNhaCungCapXoaKetQuaGiaoThuc(t *testing.T) {
	h := newEmbedHarness(t)
	_, p := h.thêmVoyage()
	in := embed.ProviderInput{ID: p.ID, Name: p.Name, Dialect: p.Dialect, BaseURL: p.BaseURL,
		Models: []catalog.ConfigModel{{Name: "voyage-context-4", Alias: "voyage-multimodal-3.5"}}}
	if _, err := h.svc.SaveProvider(in); err != nil {
		t.Fatal(err)
	}
	if _, err := h.svc.Scan(); err != nil {
		t.Fatal(err)
	}
	v := h.mụcCủa("voyage-multimodal-3.5")
	if v.State != embed.StatePending || len(v.Protocols) != 0 {
		t.Errorf("sau khi đổi tên gửi đi: %s, %d hàng giao thức; muốn pending và 0", v.State, len(v.Protocols))
	}
	var orphans int
	_ = h.db.SQL().QueryRow(`SELECT COUNT(*) FROM extra_protocols WHERE kind = 'embed' AND unit_id = ? AND model NOT IN (SELECT model FROM extra_targets WHERE kind = 'embed' AND unit_id = ?)`,
		p.ID, p.ID).Scan(&orphans)
	if orphans != 0 {
		t.Errorf("còn %d hàng giao thức của model đã bỏ", orphans)
	}
}
