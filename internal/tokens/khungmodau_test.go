package tokens

import (
	"strings"
	"testing"
)

// Số token vào ở khung message_start của luồng máy chủ dịch sang định dạng
// Claude là số máy chủ tự đếm bằng tiktoken o200k. Ba hình dạng lấy từ log gốc
// ngày 2026-09-25.

const (
	moDauDich  = `{"type":"message_start","message":{"usage":{"input_tokens":711505,"output_tokens":0}}}`
	chuDich    = `{"type":"content_block_delta","delta":{"type":"text_delta","text":"xin chào"}}`
	cuoiDich   = `{"type":"message_delta","usage":{"input_tokens":2435,"output_tokens":3088,"cache_read_input_tokens":220160}}`
	moDauClaud = `{"type":"message_start","message":{"usage":{"input_tokens":56217,"cache_read_input_tokens":0,"output_tokens":1}}}`
)

func gom(frames ...string) Usage {
	var u Usage
	for _, f := range frames {
		u.Merge(f)
	}
	return u
}

func vàoCủa(r Result) int64 { return r.Shape.UncachedInput + r.Shape.CacheRead + r.Shape.CacheWrite }

// TestLuongDichBiCatDungSoTuDem: request 7485eb4c, hy4-preview qua hermesgate,
// cắt sau 67 ký tự. Bản trước chốt 711.505 token vào của khung mở đầu như lời
// khai; số tự đếm với tỷ lệ 4,40 là 558.850.
func TestLuongDichBiCatDungSoTuDem(t *testing.T) {
	r := Reconcile(ReconcileInput{
		Usage: gom(moDauDich, chuDich), ServedChars: 67, RequestChars: 2_458_942,
		SourceFormat: "claude", Provider: "openai-compatible-hermesggate",
		Ratio: Ratios{Input: 4.40, Output: 2.78},
	})
	if got := vàoCủa(r); got != 558_850 {
		t.Fatalf("token vào %d, muốn 558.850 từ số tự đếm", got)
	}
	if r.Source != SourceEstimated || !strings.Contains(r.Note, NoteInputMoDau) {
		t.Fatalf("nguồn %q, ghi chú %q", r.Source, r.Note)
	}
}

// TestLuongDichChayTronDungLoiKhaiCuoi: request 8beb2241, khung mở đầu 284.072,
// khung cuối khai 2.435 vào cộng 220.160 đệm đọc.
func TestLuongDichChayTronDungLoiKhaiCuoi(t *testing.T) {
	u := gom(`{"type":"message_start","message":{"usage":{"input_tokens":284072,"output_tokens":0}}}`,
		chuDich, cuoiDich)
	if u.InputFromOpening {
		t.Fatal("khung cuối đã khai lại mà ảnh chụp vẫn mang cờ khung mở đầu")
	}
	if u.OpeningInput != 284_072 {
		t.Fatalf("số máy chủ đếm %d, muốn giữ 284.072 để học hệ số", u.OpeningInput)
	}
	r := Reconcile(ReconcileInput{
		Usage: u, ServedChars: 9000, RequestChars: 900_000,
		SourceFormat: "claude", Provider: "openai-compatible-hermesggate",
		Ratio: Ratios{Input: 3.79, Output: 2.82},
	})
	if r.Shape.UncachedInput != 2435 || r.Shape.CacheRead != 220_160 || r.Source != SourceUpstream {
		t.Fatalf("hình dạng %+v, nguồn %q", r.Shape, r.Source)
	}
}

// TestLuongClaudeGocBiCatGiuLoiKhai: nhà cung cấp Claude tự gửi khung mở đầu,
// nên con số ở đó là lời khai thật kể cả khi luồng bị cắt.
func TestLuongClaudeGocBiCatGiuLoiKhai(t *testing.T) {
	r := Reconcile(ReconcileInput{
		Usage: gom(moDauClaud, chuDich), ServedChars: 8, RequestChars: 220_000,
		SourceFormat: "claude", Provider: "claude",
		Ratio: Ratios{Input: 3.9, Output: 2.9},
	})
	if got := vàoCủa(r); got != 56_217 {
		t.Fatalf("token vào %d, muốn giữ 56.217 của nhà cung cấp", got)
	}
	if strings.Contains(r.Note, NoteInputMoDau) {
		t.Fatalf("ghi chú %q gọi lời khai của Claude là số tự đếm", r.Note)
	}
}

// TestLuongDichBiCatNhanHeSo: cùng request 7485eb4c, đã học được hệ số 0,741 của
// model. Chiều vào là số máy chủ đếm nhân hệ số, cộng token ảnh vì máy chủ bỏ
// qua khối ảnh khi đếm.
func TestLuongDichBiCatNhanHeSo(t *testing.T) {
	in := ReconcileInput{
		Usage: gom(moDauDich, chuDich), ServedChars: 67, RequestChars: 2_458_942,
		SourceFormat: "claude", Provider: "openai-compatible-hermesggate",
		Ratio:         Ratios{Input: 4.40, Output: 2.78},
		OpeningFactor: OpeningFactor{Value: 0.741, Samples: 208},
	}
	r := Reconcile(in)
	if got := vàoCủa(r); got != 527_225 {
		t.Fatalf("token vào %d, muốn 527.225 = 711.505 × 0,741", got)
	}
	if r.Source != SourceEstimated || !strings.Contains(r.Note, "hệ số hiệu chỉnh 0.741") {
		t.Fatalf("nguồn %q, ghi chú %q", r.Source, r.Note)
	}
	in.ImageTokens = 1600
	if got := vàoCủa(Reconcile(in)); got != 527_225+1600 {
		t.Fatalf("token vào %d, muốn cộng 1.600 token ảnh", got)
	}
}

// TestHeSoNgoaiKhoangThiDungSoTuDem: hệ số ngoài khoảng tin được là dữ liệu
// hỏng, không được quyết tiền.
func TestHeSoNgoaiKhoangThiDungSoTuDem(t *testing.T) {
	r := Reconcile(ReconcileInput{
		Usage: gom(moDauDich, chuDich), ServedChars: 67, RequestChars: 2_458_942,
		SourceFormat: "claude", Provider: "openai-compatible-hermesggate",
		Ratio:         Ratios{Input: 4.40, Output: 2.78},
		OpeningFactor: OpeningFactor{Value: 9, Samples: 40},
	})
	if got := vàoCủa(r); got != 558_850 {
		t.Fatalf("token vào %d, muốn 558.850 từ số tự đếm", got)
	}
}
