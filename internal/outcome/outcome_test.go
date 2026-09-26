package outcome

import (
	"encoding/json"
	"go/ast"
	"go/parser"
	"go/token"
	"strconv"
	"testing"
)

// TestMoiMaDeuCoNhan canh điều kiện để chỉ có MỘT bảng dịch.
//
// Bản trước có hai bảng dịch viết tay, một cho trang quản trị và một cho trang
// người dùng, và chúng lệch nhau: ba mã chỉ có ở bảng thứ nhất, nên trang người
// dùng in ra nguyên chuỗi tiếng Anh. Phép kiểm này đọc các hằng mã lỗi thẳng từ
// mã nguồn, nên thêm một mã mà quên nhãn là đỏ ngay.
func TestMoiMaDeuCoNhan(t *testing.T) {
	for _, code := range declaredCodes(t) {
		label, ok := LabelOf(Code(code))
		if !ok {
			t.Errorf("mã %q không có nhãn", code)
			continue
		}
		if label.Short == "" || label.Long == "" {
			t.Errorf("mã %q có nhãn rỗng: %+v", code, label)
		}
		if len([]rune(label.Short)) > 15 {
			t.Errorf("nhãn ngắn của %q dài %d ký tự, huy hiệu chỉ vừa 15",
				code, len([]rune(label.Short)))
		}
		switch label.Tone {
		case "warn", "error", "muted":
		default:
			t.Errorf("mã %q mang sắc thái lạ %q", code, label.Tone)
		}
	}
}

// TestDungMotMaCoTruTien canh luật tiền của bảng nhãn.
//
// Đúng một mã lỗi có trừ tiền: lượt đã trả chữ cho người dùng rồi mới đứt. Mọi
// mã còn lại đều không thu. Đây là chỗ duy nhất câu đó được viết ra, và giao
// diện đọc thẳng cột này chứ không tự suy.
func TestDungMotMaCoTruTien(t *testing.T) {
	var billed []Code
	for _, code := range AllCodes() {
		if label, ok := LabelOf(code); ok && label.Billed {
			billed = append(billed, code)
		}
	}
	if len(billed) != 1 || billed[0] != CodeInterruptedAfterOutput {
		t.Fatalf("các mã có trừ tiền = %v, muốn đúng một mã %q",
			billed, CodeInterruptedAfterOutput)
	}
}

func TestBangDichNhungDuocVaoTrang(t *testing.T) {
	var out map[string]Label
	if err := json.Unmarshal(LabelsJSON(), &out); err != nil {
		t.Fatalf("bảng dịch không đọc được dạng JSON: %v", err)
	}
	if len(out) != len(AllCodes()) {
		t.Fatalf("bảng dịch có %d mục, muốn %d", len(out), len(AllCodes()))
	}
}

// TestDaTraChuThiKhongGiXoaDuocViecDaPhucVu canh luật xuyên suốt của Decide.
func TestDaTraChuThiKhongGiXoaDuocViecDaPhucVu(t *testing.T) {
	cases := []struct {
		name    string
		in      Input
		outcome Outcome
		code    Code
	}{
		{"thành công bình thường",
			Input{Host: HostSucceeded, RealOutput: true}, OK, ""},
		{"máy chủ không nói gì mà có chữ",
			Input{RealOutput: true}, OK, ""},
		{"đã trả chữ rồi người gọi huỷ",
			Input{Host: HostCanceled, RealOutput: true}, Canceled, CodeInterruptedAfterOutput},
		{"đã trả chữ rồi nhà cung cấp hỏng",
			Input{Host: HostFailed, HTTPStatus: 500, RealOutput: true}, Canceled, CodeInterruptedAfterOutput},
		{"huỷ trước khi có chữ",
			Input{Host: HostCanceled}, Failed, CodeClientCanceled},
		{"xong mà không có chữ nào",
			Input{Host: HostSucceeded}, Failed, CodeNoOutput},
		{"nhà cung cấp chặn vì gọi quá nhanh",
			Input{Host: HostFailed, HTTPStatus: 429}, Failed, CodeUpstreamRateLimited},
		{"nhà cung cấp từ chối credential",
			Input{Host: HostFailed, HTTPStatus: 401}, Failed, CodeUpstreamAuth},
		{"nhà cung cấp quá tải",
			Input{Host: HostFailed, HTTPStatus: 529}, Failed, CodeUpstreamOverloaded},
		{"không có mã trạng thái, đọc câu chữ",
			Input{Host: HostFailed, HostError: "request timed out"}, Failed, CodeUpstreamTimeout},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			got := Decide(c.in)
			if got.Outcome != c.outcome || got.Code != c.code {
				t.Fatalf("ra %q/%q, muốn %q/%q", got.Outcome, got.Code, c.outcome, c.code)
			}
		})
	}
}

// TestThanhCongKhongBaoGioMangMaLoi canh luật một trục.
//
// Bản đầu có sáu giá trị kết quả và mười hai nơi cùng quyết định thành hay
// bại, nên 55% số dòng thành công vẫn mang kèm một mã lỗi. Stream canceled
// luôn mang đúng mã đứt sau khi có đầu ra, và chỉ sinh ra khi có đầu ra.
func TestThanhCongKhongBaoGioMangMaLoi(t *testing.T) {
	for _, host := range []HostOutcome{HostSucceeded, HostFailed, HostRejected, HostCanceled, ""} {
		for _, status := range []int{0, 200, 400, 429, 500, 503} {
			for _, real := range []bool{true, false} {
				got := Decide(Input{Host: host, HTTPStatus: status, RealOutput: real})
				if got.Outcome == OK && got.Code != "" {
					t.Fatalf("kết quả ok mà mang mã %q (máy chủ %q, mã trạng thái %d, có chữ %v)",
						got.Code, host, status, real)
				}
				if got.Outcome == Failed && got.Code == "" {
					t.Fatalf("kết quả failed mà không có mã (máy chủ %q, mã trạng thái %d, có chữ %v)",
						host, status, real)
				}
				if got.Outcome == Canceled && (got.Code != CodeInterruptedAfterOutput || !real) {
					t.Fatalf("stream canceled mang mã %q, có chữ %v (máy chủ %q, mã trạng thái %d)",
						got.Code, real, host, status)
				}
				if got.Outcome != OK && got.Outcome != Failed && got.Outcome != Canceled {
					t.Fatalf("kết quả lạ %q", got.Outcome)
				}
			}
		}
	}
}

// declaredCodes đọc mọi hằng kiểu Code thẳng từ mã nguồn.
//
// Đọc từ nguồn chứ không từ một danh sách viết tay: một danh sách viết tay chính
// là thứ phép kiểm này sinh ra để thay thế.
func declaredCodes(t *testing.T) []string {
	t.Helper()
	fset := token.NewFileSet()
	file, err := parser.ParseFile(fset, "outcome.go", nil, 0)
	if err != nil {
		t.Fatalf("đọc mã nguồn: %v", err)
	}

	var out []string
	for _, decl := range file.Decls {
		gen, ok := decl.(*ast.GenDecl)
		if !ok || gen.Tok != token.CONST {
			continue
		}
		for _, spec := range gen.Specs {
			value, ok := spec.(*ast.ValueSpec)
			if !ok {
				continue
			}
			ident, ok := value.Type.(*ast.Ident)
			if !ok || ident.Name != "Code" {
				continue
			}
			for _, v := range value.Values {
				lit, ok := v.(*ast.BasicLit)
				if !ok || lit.Kind != token.STRING {
					continue
				}
				unquoted, errQuote := strconv.Unquote(lit.Value)
				if errQuote != nil {
					t.Fatalf("đọc hằng %s: %v", lit.Value, errQuote)
				}
				out = append(out, unquoted)
			}
		}
	}
	if len(out) == 0 {
		t.Fatal("không đọc được hằng mã lỗi nào từ mã nguồn")
	}
	return out
}
