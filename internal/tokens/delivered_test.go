package tokens

import "testing"

// Một lượt embeddings trả vector: không có chữ nào để đếm và không có token ra
// nào được khai. Thiếu cờ Delivered thì nó bị coi là chưa phục vụ.
func TestKetQuaKhongPhaiChuVanLaDaPhucVu(t *testing.T) {
	im := Reconcile(ReconcileInput{RequestChars: 400, RequestBytes: 420, Delivered: true})
	if !im.RealOutput || im.Source != SourceEstimated || im.Shape.Total <= 0 || im.Shape.Output != 0 {
		t.Errorf("nhà cung cấp im lặng: %+v", im)
	}
	khai := Reconcile(ReconcileInput{
		Usage:        Usage{Input: 50, Total: 50, HaveInput: true, SawSubset: true},
		RequestChars: 120, RequestBytes: 130, Delivered: true,
	})
	if !khai.RealOutput || khai.Source != SourceUpstream || khai.Shape.Total != 50 {
		t.Errorf("nhà cung cấp có khai: %+v", khai)
	}
	// Không có cờ thì giữ nguyên hành vi cũ: không chữ, không lời khai, không
	// thu.
	if r := Reconcile(ReconcileInput{RequestChars: 400}); r.RealOutput || r.Source != SourceNone {
		t.Errorf("không cờ Delivered: %+v", r)
	}
}
