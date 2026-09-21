package tokens

import (
	"strings"
	"testing"
)

// Số thật của lượt 8f5c0460 trên bản đang phục vụ: 103 ký tự đã đi qua, nhà
// cung cấp khai 99.164 token ra.
func nenVuotSan() ReconcileInput {
	return ReconcileInput{
		Usage: Usage{
			Input: 171140, CacheRead: 16797, Output: 99164,
			HaveInput: true, HaveOutput: true,
		},
		ServedChars:  103,
		RequestChars: 685000,
		RequestBytes: 705992,
		SourceFormat: "claude",
		Provider:     "claude",
	}
}

func TestOutputVuotSanCoGhiChu(t *testing.T) {
	ra := Reconcile(nenVuotSan())
	if !strings.Contains(ra.Note, NoteOutputVuotSan) {
		t.Fatalf("thiếu ghi chú vượt sàn, Note = %q", ra.Note)
	}
	// Ghi chú KHÔNG được hạ dòng xuống ước lượng: không con số nào bị thay.
	if ra.Source != SourceUpstream {
		t.Errorf("nguồn = %q, muốn upstream: ghi chú không thay con số nào", ra.Source)
	}
	if ra.Shape.Output != 99164 {
		t.Errorf("token ra = %d, muốn giữ nguyên 99164 lời khai", ra.Shape.Output)
	}
}

func TestKhongCoChuThiKhongKetLuan(t *testing.T) {
	in := nenVuotSan()
	in.ServedChars = 0
	if ra := Reconcile(in); strings.Contains(ra.Note, NoteOutputVuotSan) {
		t.Fatalf("0 ký tự không chứng minh được gì mà vẫn kết luận: Note = %q", ra.Note)
	}
}

func TestLoiKhaiBinhThuongKhongBiGanNhan(t *testing.T) {
	in := nenVuotSan()
	in.Usage.Output = 30 // 103 ký tự chia 30 token là 3,4 ký tự một token
	if ra := Reconcile(in); strings.Contains(ra.Note, NoteOutputVuotSan) {
		t.Fatalf("lời khai hợp lý bị gán nhãn vượt sàn: Note = %q", ra.Note)
	}
}

// HÀNG THẬT ĐÃ BỊ BÁO OAN, giữ lại làm phép kiểm hồi quy.
//
// Bản đầu của ghi chú này lấy sàn là một ký tự một token, và 100 giây sau khi
// lên bản chạy nó gán nhãn cho lượt 0318a916: claude-opus-5, 116 ký tự cho 121
// token ra, đã thu 133.880 micro. Tỷ lệ 0,96 là hoàn toàn hợp lệ vì bộ đếm đếm
// rune, còn một rune nhiều byte tốn nhiều token.
func TestKhongBaoOanChoTyLeGanMot(t *testing.T) {
	in := nenVuotSan()
	in.ServedChars = 116
	in.Usage.Output = 121
	if ra := Reconcile(in); strings.Contains(ra.Note, NoteOutputVuotSan) {
		t.Fatalf("116 ký tự cho 121 token ra là hợp lệ mà bị gán nhãn: Note = %q", ra.Note)
	}
}
