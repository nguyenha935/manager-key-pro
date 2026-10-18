package core

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"image"
	"image/png"
	"reflect"
	"strings"
	"testing"
)

// anhPNGBase64 dựng một ảnh PNG 16×16 thật, dạng base64.
func anhPNGBase64(t *testing.T) string {
	t.Helper()
	var buf bytes.Buffer
	img := image.NewRGBA(image.Rect(0, 0, 16, 16))
	for i := range img.Pix {
		img.Pix[i] = byte(i * 37)
	}
	if err := png.Encode(&buf, img); err != nil {
		t.Fatal(err)
	}
	return base64.StdEncoding.EncodeToString(buf.Bytes())
}

// TestEmbedGeminiNhanAnhVaChu: mỗi mục nội dung là MỘT content gửi Google,
// ảnh data URI đi bằng inlineData, ảnh đường dẫn đi bằng fileData kèm kiểu
// đoán theo đuôi tệp; tiền là token Google khai, và độ dài yêu cầu chỉ đếm
// chữ, không đếm ảnh hay đường dẫn.
func TestEmbedGeminiNhanAnhVaChu(t *testing.T) {
	h := newEmbedHarness(t)
	h.attachCredit(1_000_000_000)
	anh := anhPNGBase64(t)
	rec, out := h.post(`{"model":"Gemini Embedding 2","input":[` +
		`[{"type":"text","text":"mèo đỏ"},{"type":"image_url","image_url":{"url":"data:image/png;base64,` + anh + `"}}],` +
		`[{"type":"image_url","image_url":{"url":"https://anh.test/meo.webp"}}]]}`)
	if rec.Code != 200 {
		t.Fatalf("mã %d, thân %s", rec.Code, rec.Body.String())
	}
	if data, _ := out["data"].([]any); len(data) != 2 {
		t.Fatalf("muốn 2 vector, thân %s", rec.Body.String())
	}
	calls := h.google.gọi()
	if len(calls) != 1 {
		t.Fatalf("muốn 1 lượt gọi Google, có %d", len(calls))
	}
	reqs, _ := calls[0].Body["requests"].([]any)
	if len(reqs) != 2 {
		t.Fatalf("muốn 2 content, có %d", len(reqs))
	}
	partsOf := func(i int) string {
		r, _ := reqs[i].(map[string]any)
		content, _ := r["content"].(map[string]any)
		b, _ := json.Marshal(content["parts"])
		return string(b)
	}
	want0 := `[{"text":"mèo đỏ"},{"inlineData":{"data":"` + anh + `","mimeType":"image/png"}}]`
	want1 := `[{"fileData":{"fileUri":"https://anh.test/meo.webp","mimeType":"image/webp"}}]`
	if partsOf(0) != want0 || partsOf(1) != want1 {
		t.Errorf("phần gửi Google:\n%s\n%s\nmuốn\n%s\n%s", partsOf(0), partsOf(1), want0, want1)
	}
	id, _, outcome, _, _ := h.lastRequest()
	source, _, total, cost, reqChars, reqBytes := h.chốtCủa(id)
	if outcome != "ok" || source != "upstream" || total != 2*tokenMỗiCâu || cost != total {
		t.Errorf("outcome=%s nguồn=%s token=%d tiền=%d", outcome, source, total, cost)
	}
	if reqChars != 6 || reqBytes != int64(len("mèo đỏ")) {
		t.Errorf("độ dài yêu cầu %d ký tự %d byte, muốn chỉ phần chữ 6 và %d", reqChars, reqBytes, len("mèo đỏ"))
	}
}

// TestEmbedOpenAIChuyenNguyenMucNoiDung: giao thức OpenAI không dịch gì, nên
// mục nội dung đi tới nhà cung cấp đúng từng byte khách gửi và nhà cung cấp
// tự quyết nó nhận dạng nào. Cặp đã gọi thử và chỉ /embeddings trả lời, nên
// mục có ảnh không bị chuyển sang đường đa phương thức.
func TestEmbedOpenAIChuyenNguyenMucNoiDung(t *testing.T) {
	h := newEmbedHarness(t)
	h.attachCredit(1_000_000_000)
	h.svc.SyncNow(context.Background())
	before := len(h.openai.gọi())
	input := `[[{"type":"text","text":"a"},{"type":"image_url","image_url":{"url":"https://anh.test/a.png"}}],{"image":"https://anh.test/b.png"}]`
	rec, _ := h.post(`{"model":"text-embedding-3-small","input":` + input + `}`)
	if rec.Code != 200 {
		t.Fatalf("mã %d, thân %s", rec.Code, rec.Body.String())
	}
	calls := h.openai.gọi()[before:]
	var want any
	_ = json.Unmarshal([]byte(input), &want)
	if len(calls) != 1 || !reflect.DeepEqual(calls[0].Body["input"], want) {
		t.Fatalf("input gửi nhà cung cấp: %+v", calls)
	}
}

// TestEmbedGeminiTuChoiTaiLieuChiaDoan: Gemini không có đường cho tài liệu
// chia đoạn, nên khách nhận 400 mà không lượt gọi nào ra ngoài.
func TestEmbedGeminiTuChoiTaiLieuChiaDoan(t *testing.T) {
	h := newEmbedHarness(t)
	h.attachCredit(1_000_000_000)
	rec, _ := h.post(`{"model":"Gemini Embedding 2","input":[["đoạn 1","đoạn 2"]]}`)
	if rec.Code != 400 || !strings.Contains(rec.Body.String(), "tài liệu chia đoạn") || len(h.google.gọi()) != 0 {
		t.Errorf("mã %d, thân %s, %d lượt gọi Google", rec.Code, rec.Body.String(), len(h.google.gọi()))
	}
}

// TestEmbedSoChieuKhachXinKhongGhiDeCot: cột số chiều là số chiều MẶC ĐỊNH.
// Bản cũ ghi đè nó bằng số chiều của mọi lượt thành công, nên một lượt xin
// dimensions làm bảng quản trị báo sai.
func TestEmbedSoChieuKhachXinKhongGhiDeCot(t *testing.T) {
	h := newEmbedHarness(t)
	h.attachCredit(1_000_000_000)
	h.google.trả = func(_ int, c lượtGọiGiả) (int, string) {
		reqs, _ := c.Body["requests"].([]any)
		n := 3
		if r, _ := reqs[0].(map[string]any); r["outputDimensionality"] != nil {
			n = int(r["outputDimensionality"].(float64))
		}
		vals := strings.TrimSuffix(strings.Repeat("0.5,", n), ",")
		vecs := strings.TrimSuffix(strings.Repeat(`{"values":[`+vals+`]},`, len(reqs)), ",")
		return 200, fmt.Sprintf(`{"embeddings":[%s],"usageMetadata":{"promptTokenCount":%d}}`, vecs, len(reqs))
	}
	dims := func() map[string]int {
		ov, err := h.svc.Overview()
		if err != nil {
			t.Fatal(err)
		}
		out := map[string]int{}
		for _, v := range ov.Targets {
			if v.Model == "Gemini Embedding 2" {
				out[v.CredentialID] = v.Dims
			}
		}
		return out
	}
	h.svc.SyncNow(context.Background())
	for id, d := range dims() {
		if d != 3 {
			t.Fatalf("gọi thử: %s có %d chiều, muốn 3", id, d)
		}
	}
	if rec, _ := h.post(`{"model":"Gemini Embedding 2","input":"x","dimensions":5}`); rec.Code != 200 {
		t.Fatalf("mã %d, thân %s", rec.Code, rec.Body.String())
	}
	for id, d := range dims() {
		if d != 3 {
			t.Errorf("sau lượt xin 5 chiều, %s có %d chiều, muốn giữ 3", id, d)
		}
	}
}
