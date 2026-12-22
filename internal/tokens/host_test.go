package tokens

import (
	"strings"
	"testing"
)

// khungVào dựng một khung định dạng Responses đã khai đủ, để phép kiểm chỉ xoay
// ba ô chiều vào.
func khungVào(vào, đọc, ghi, ra int64) ReconcileInput {
	return ReconcileInput{
		Usage: Usage{Input: vào, CacheRead: đọc, CacheWrite: ghi, Output: ra, Total: vào + ra,
			HaveInput: true, HaveOutput: true},
		ServedChars: ra, SourceFormat: "openai-response", Provider: "codex",
	}
}

func máy(tươi, đọc, ghi, ra int64) *Shape {
	return &Shape{UncachedInput: tươi, CacheRead: đọc, CacheWrite: ghi, Output: ra,
		Total: tươi + đọc + ghi + ra, Quality: QualityComplete}
}

func TestBanGhiChiPhanXuKhiGiaiThichDuocKhung(t *testing.T) {
	for tên, ca := range map[string]struct {
		in             ReconcileInput
		host           *Shape
		tươi, đọc, ghi int64
		ghiChú         string
	}{
		"không có bản ghi": {khungVào(1000, 300, 0, 50), nil, 700, 300, 0, ""},
		"bản ghi chia ít hơn khung thì giữ phần chia của khung": {
			khungVào(1000, 300, 200, 50), máy(1000, 0, 0, 50), 500, 300, 200, ""},
		"bản ghi gộp hai loại đệm vào phần đọc thì giữ phần ghi của khung": {
			khungVào(1000, 300, 200, 50), máy(500, 500, 0, 50), 500, 300, 200, ""},
		"khung gộp hai loại đệm vào phần đọc thì chia lại": {
			khungVào(1000, 500, 0, 50), máy(500, 300, 200, 50), 500, 300, 200, NoteHostSplit},
		"bản ghi lớn hơn mà chia ít hơn thì phần thêm là vào tươi": {
			khungVào(1000, 300, 200, 50), máy(1400, 0, 0, 50), 900, 300, 200, NoteHostInput},
		"bản ghi lớn hơn mà chiều ra khác thì không cùng một thứ": {
			khungVào(50, 0, 0, 1372), máy(1500, 0, 0, 60), 50, 0, 0, ""},
		"bản ghi nhỏ hơn không vì lý do nào biết được": {
			khungVào(1000, 300, 200, 50), máy(400, 0, 0, 50), 500, 300, 200, ""},
		"bản ghi nhỏ hơn đúng phần ghi đệm nhưng phần đọc khác": {
			khungVào(1000, 300, 200, 50), máy(300, 500, 0, 50), 500, 300, 200, ""},
		"bản ghi nhỏ hơn đúng phần ghi đệm và không chia phần ấy": {
			khungVào(1000, 0, 200, 50), máy(800, 0, 0, 50), 600, 0, 200, NoteHostDouble},
	} {
		t.Run(tên, func(t *testing.T) {
			ca.in.Host = ca.host
			got := Reconcile(ca.in)
			s := got.Shape
			if s.UncachedInput != ca.tươi || s.CacheRead != ca.đọc || s.CacheWrite != ca.ghi {
				t.Fatalf("vào %d, đọc %d, ghi %d; muốn %d, %d, %d (%q)",
					s.UncachedInput, s.CacheRead, s.CacheWrite, ca.tươi, ca.đọc, ca.ghi, got.Note)
			}
			if s.Total != s.Billable()+s.Unclassified {
				t.Errorf("tổng %d không bằng tổng các khoản %d", s.Total, s.Billable()+s.Unclassified)
			}
			if got.Source != SourceUpstream || s.Output != ca.in.Usage.Output {
				t.Errorf("nguồn %q, ra %d: chiều ra không được đổi", got.Source, s.Output)
			}
			if (ca.ghiChú == "") != (got.Note == "") || !strings.Contains(got.Note, ca.ghiChú) {
				t.Errorf("ghi chú %q, muốn %q", got.Note, ca.ghiChú)
			}
		})
	}
}

// TestKhungKhongKhaiVaoThiLayBanGhiKhongUocLuong: ba lối mất chiều vào của khung,
// mỗi lối từng rơi xuống số tự ước lượng dù bản ghi có lời khai.
func TestKhungKhongKhaiVaoThiLayBanGhiKhongUocLuong(t *testing.T) {
	gốc := ReconcileInput{RequestChars: 40000, RequestBytes: 40000, ServedChars: 200,
		SourceFormat: "claude", Provider: "codex", Host: máy(2000, 7000, 1000, 50)}
	for tên, ca := range map[string]struct {
		usage Usage
		nguồn Source
	}{
		"khai 0":                    {Usage{Output: 50, HaveInput: true, HaveOutput: true}, SourceUpstream},
		"khai thấp phi lý":          {Usage{Input: 3, Output: 50, HaveInput: true, HaveOutput: true}, SourceUpstream},
		"chỉ có số máy chủ tự đếm":  {Usage{Input: 9000, OpeningInput: 9000, Output: 50, InputFromOpening: true, HaveInput: true, HaveOutput: true}, SourceUpstream},
		"im lặng hoàn toàn":         {Usage{}, SourceEstimated},
		"tổng bị chính nó phủ nhận": {Usage{Input: 9000, CacheRead: 9500, Output: 50, Total: 60, HaveInput: true, HaveOutput: true}, SourceEstimated},
	} {
		in := gốc
		in.Usage = ca.usage
		got := Reconcile(in)
		s := got.Shape
		if s.UncachedInput != 2000 || s.CacheRead != 7000 || s.CacheWrite != 1000 {
			t.Errorf("%s: vào %d, đọc %d, ghi %d; muốn đúng 2000, 7000, 1000 của bản ghi (%q)",
				tên, s.UncachedInput, s.CacheRead, s.CacheWrite, got.Note)
		}
		if s.Total != s.Billable() || got.Source != ca.nguồn || !strings.Contains(got.Note, NoteHostMissing) {
			t.Errorf("%s: tổng %d (các khoản %d), nguồn %q, ghi chú %q", tên, s.Total, s.Billable(), got.Source, got.Note)
		}
		if ca.nguồn == SourceEstimated && s.Quality != QualityEstimated {
			t.Errorf("%s: chất lượng %q trên dòng ước lượng", tên, s.Quality)
		}
	}
}

// TestChuaTraChuThiKhongChepChieuVao: dòng hoàn nguyên không mang chiều vào của bản
// ghi, vì dòng thu chiều vào đã xử lý mang nó.
func TestChuaTraChuThiKhongChepChieuVao(t *testing.T) {
	in := ReconcileInput{Usage: Usage{Input: 10, HaveInput: true}, SourceFormat: "openai", Provider: "codex",
		Host: máy(2000, 0, 0, 0)}
	if got := Reconcile(in); got.RealOutput || got.Shape.UncachedInput != 10 {
		t.Fatalf("%+v: muốn giữ 10 token vào của khung", got)
	}
}

// TestBanGhiKhongKhaiTronThiKhongDuocPhanXu canh ba điều kiện của HostClaim.
func TestBanGhiKhongKhaiTronThiKhongDuocPhanXu(t *testing.T) {
	trọn := Result{Source: SourceUpstream, Shape: *máy(10, 0, 5, 1)}
	if HostClaim(trọn) == nil {
		t.Fatal("bản ghi khai trọn mà không được phân xử")
	}
	ướcLượng, lệch, rỗng := trọn, trọn, trọn
	ướcLượng.Source = SourceEstimated
	lệch.Shape.Quality = QualityInconsistent
	rỗng.Shape = Shape{Output: 5, Quality: QualityComplete}
	for tên, r := range map[string]Result{"ước lượng": ướcLượng, "tổng lệch": lệch, "không có chiều vào": rỗng} {
		if HostClaim(r) != nil {
			t.Errorf("%s: bản ghi vẫn được phân xử", tên)
		}
	}
}

// TestPhanChuaPhanLoaiDuocGiaiThichThiThoiGhiNo: khung có phần tổng không quy được
// về khoản nào, và bản ghi nói đó là đệm đọc.
func TestPhanChuaPhanLoaiDuocGiaiThichThiThoiGhiNo(t *testing.T) {
	in := khungVào(1000, 0, 0, 50)
	in.Usage.Total = 4050
	in.Host = máy(1000, 3000, 0, 50)
	s := Reconcile(in).Shape
	if s.UncachedInput != 1000 || s.CacheRead != 3000 || s.Unclassified != 0 || s.Total != 4050 {
		t.Fatalf("%+v: muốn 1000 vào, 3000 đọc đệm, 0 chưa phân loại, tổng 4050", s)
	}
}
