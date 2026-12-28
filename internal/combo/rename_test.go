package combo

import (
	"bytes"
	"math/rand/v2"
	"strings"
	"testing"
	"time"
)

const tênThật, tênGọi = "model-that/x", "combo-a"

func khung(event, data string) string { return "event: " + event + "\ndata: " + data + "\n\n" }

// luồngMẫu là các luồng đủ hình dạng CPA chuyển cho plugin, viết với tên thật của model.
func luồngMẫu() map[string]string {
	ảnh := strings.Repeat("QUJD", 1<<19)
	resp := khung("response.created", `{"type":"response.created","response":{"id":"r1","model":"`+tênThật+`","output":[]}}`) +
		khung("response.output_text.delta", `{"type":"response.output_text.delta","delta":"chào <b> & \"model\":\"model-that/x\" } data: {"}`) +
		khung("response.completed", `{"type":"response.completed","response":{"model":"`+tênThật+`","usage":{"input_tokens":3}}}`)
	return map[string]string{
		"responses":      resp,
		"responses crlf": strings.ReplaceAll(resp, "\n", "\r\n"),
		"responses ảnh":  khung("response.completed", `{"type":"response.completed","response":{"model":"`+tênThật+`","output":[{"b64":"`+ảnh+`"}]}}`),
		"claude": khung("message_start", `{"type":"message_start","message":{"model":"`+tênThật+`","usage":{}}}`) +
			khung("content_block_delta", `{"type":"content_block_delta","delta":{"text":"xin"}}`) + khung("message_stop", `{"type":"message_stop"}`),
		"openai": `data: {"model":"` + tênThật + `","choices":[]}` + "\n\n" + "data: [DONE]\n\n",
		"gemini": `data: {"candidates":[],"modelVersion":"` + tênThật + `"}` + "\n\n",
	}
}

// đổiHết là kết quả đúng: mọi trường nêu tên model đổi sang tên khách gọi, chữ trong nội dung giữ nguyên.
func đổiHết(s string) string {
	for _, trường := range []string{`"model":"`, `"modelVersion":"`} {
		s = strings.ReplaceAll(s, trường+tênThật+`"`, trường+tênGọi+`"`)
	}
	return s
}

// TestLuatDoiTenMoiCachCat: cắt luồng ở BẤT KỲ chỗ nào thì khách vẫn nhận đúng cùng một chuỗi byte,
// và mọi khung đã đủ thì được chuyển ngay, không chờ khung sau.
func TestLuatDoiTenMoiCachCat(t *testing.T) {
	chạy := func(chunks [][]byte) (string, int) {
		w, giữ := newStreamRenamer(tênGọi), 0
		var out bytes.Buffer
		for _, c := range chunks {
			out.Write(w.Write(c))
			giữ = max(giữ, len(w.pending))
		}
		out.Write(w.Finish())
		return out.String(), giữ
	}
	for tên, gốc := range luồngMẫu() {
		t.Run(tên, func(t *testing.T) {
			muốn := đổiHết(gốc)
			if got, _ := chạy([][]byte{[]byte(gốc)}); got != muốn {
				t.Fatalf("một mẩu: khác kết quả đúng ở độ dài %d so với %d", len(got), len(muốn))
			}
			if len(gốc) < 4096 {
				for i := range len(gốc) {
					if got, _ := chạy([][]byte{[]byte(gốc[:i]), []byte(gốc[i:])}); got != muốn {
						t.Fatalf("cắt ở byte %d:\n%q\nmuốn\n%q", i, got, muốn)
					}
				}
			}
			for lượt := range 200 {
				if len(gốc) > 1<<20 && lượt >= 3 {
					break
				}
				r := rand.New(rand.NewPCG(uint64(lượt), 7))
				cỡ := 40
				if len(gốc) > 1<<20 {
					cỡ = 32 << 10
				}
				var chunks [][]byte
				for rest := gốc; rest != ""; {
					n := min(1+r.IntN(cỡ), len(rest))
					chunks, rest = append(chunks, []byte(rest[:n])), rest[n:]
				}
				if got, _ := chạy(chunks); got != muốn {
					t.Fatalf("lượt cắt %d ra khác", lượt)
				}
			}
		})
	}
	bắtĐầu := time.Now()
	chạy(func() (out [][]byte) {
		for rest := luồngMẫu()["responses ảnh"]; rest != ""; {
			n := min(4096, len(rest))
			out, rest = append(out, []byte(rest[:n])), rest[n:]
		}
		return out
	}())
	if mất := time.Since(bắtĐầu); mất > 5*time.Second {
		t.Fatalf("khung 2 MB cắt nhỏ mất %s", mất)
	}
}

// TestLuatDoiTenMauThieuXuongDong: CPA giao từng trường SSE thành một mẩu riêng, không có dấu xuống
// dòng, và xen chú thích giữ kết nối vào bất kỳ đâu. Mọi khung phải đi ra ngay khi đủ, đúng thứ tự,
// và chú thích không bao giờ giữ khung nào lại.
func TestLuatDoiTenMauThieuXuongDong(t *testing.T) {
	cặp := [][2]string{
		{"event: response.created", `data: {"type":"response.created","response":{"model":"` + tênThật + `"}}`},
		{"event: response.output_text.delta", `data: {"type":"response.output_text.delta","delta":"OK"}`},
		{"event: response.completed", `data: {"type":"response.completed","response":{"model":"` + tênThật + `"}}`},
	}
	for _, chúThích := range []string{"", ": keep-alive", ": keep-alive\n", ": keep-alive\n\n"} {
		// chỗ là bộ bit: mỗi bit nói có chú thích ở một khe giữa hai mẩu.
		for chỗ := range 1 << 6 {
			w := newStreamRenamer(tênGọi)
			var raNgoài []string
			gửi := func(c string) string {
				out := string(w.Write([]byte(c)))
				if out != "" {
					raNgoài = append(raNgoài, out)
				}
				return out
			}
			for i, p := range cặp {
				for j, mẩu := range p {
					if chúThích != "" && chỗ>>(2*i+j)&1 == 1 {
						if out := gửi(chúThích); !strings.Contains(out, ": keep-alive") {
							t.Fatalf("chú thích %q bị giữ lại", chúThích)
						}
					}
					if out := gửi(mẩu); j == 1 && !strings.Contains(out, đổiHết(mẩu)) {
						t.Fatalf("khung %q không đi ra ngay khi đủ: %q", mẩu, out)
					}
				}
			}
			if tail := w.Finish(); len(tail) > 0 {
				t.Fatalf("còn giữ %q tới cuối luồng", tail)
			}
			hết := strings.Join(raNgoài, "\n")
			trước := -1
			for _, p := range cặp {
				i := strings.Index(hết, p[0]+"\n"+đổiHết(p[1]))
				if i <= trước {
					t.Fatalf("khung %q thiếu hoặc sai thứ tự trong %q", p[0], hết)
				}
				trước = i
			}
		}
	}
	w := newStreamRenamer(tênGọi)
	if got := string(w.Write([]byte(`data: {"model":"m1"}data: {"model":"m2"}`))); got != `data: {"model":"combo-a"}`+"\n"+`data: {"model":"combo-a"}` {
		t.Fatalf("hai khung dính liền: %q", got)
	}
}

// TestLuatKhungQuaLon: khung vượt cỡ gom vẫn tới khách đủ từng byte.
func TestLuatKhungQuaLon(t *testing.T) {
	gốc := "data: " + `{"response":{"model":"` + tênThật + `"},"b":"` + strings.Repeat("A", maxFrame+1<<20) + `"}` + "\n\n" + `data: {"model":"` + tênThật + `"}` + "\n\n"
	w := newStreamRenamer(tênGọi)
	var out strings.Builder
	for rest := gốc; rest != ""; {
		n := min(60_000, len(rest))
		out.Write(w.Write([]byte(rest[:n])))
		rest = rest[n:]
	}
	out.Write(w.Finish())
	đầu, cuối, _ := strings.Cut(gốc, "\n\n")
	if out.String() != đầu+"\n\n"+đổiHết(cuối) {
		t.Fatalf("mất byte: ra %d, vào %d", out.Len(), len(gốc))
	}
}

// TestLuatThanLongSau: thân lồng hàng triệu lớp không được làm sập tiến trình, ở mọi chỗ đọc JSON của
// khách hay của nhà cung cấp.
func TestLuatThanLongSau(t *testing.T) {
	sâu := []byte(`{"model":"a","x":` + strings.Repeat("[", 10<<20) + strings.Repeat("]", 10<<20) + `}`)
	if out := bodyFor(sâu, "b"); len(out) < len(sâu) {
		t.Fatalf("thân bị cắt còn %d", len(out))
	}
	if out := renameModel(sâu, "b"); len(out) < len(sâu) {
		t.Fatalf("câu trả lời bị cắt còn %d", len(out))
	}
	r := newStreamRenamer("b")
	out := append(r.Write(append([]byte("data: "), sâu...)), r.Write([]byte("\n\n"))...)
	if out = append(out, r.Finish()...); len(out) < len(sâu) {
		t.Fatalf("luồng bị cắt còn %d", len(out))
	}
	if RequestedModel([]byte(`{"RequestedModel":"b","Body":`+strings.Repeat("[", 10<<20))) != "b" || ProtocolOf(sâu) != "" {
		t.Fatal("đọc sai tên model hoặc định dạng")
	}
}
