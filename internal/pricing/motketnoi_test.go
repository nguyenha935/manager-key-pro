package pricing

import (
	"testing"
	"time"
)

// TestModelCanMapKhongXinKetNoiThuHai chạy danh sách model cần map trên hồ MỘT
// kết nối. Giải giá từng model là câu đọc thứ hai; gọi nó khi câu đọc danh sách
// còn giữ kết nối là treo ngay với một kết nối, và treo cả hồ thật khi đủ bốn
// người giữ kiểu đó cùng lúc.
func TestModelCanMapKhongXinKetNoiThuHai(t *testing.T) {
	db := newDB(t)
	db.SQL().SetMaxOpenConns(1)
	putHostModel(t, db, "model-chua-co-gia")

	done := make(chan error, 1)
	var wanted []string
	go func() {
		var err error
		wanted, err = unresolvedModels(db)
		done <- err
	}()
	select {
	case err := <-done:
		if err != nil {
			t.Fatal(err)
		}
		if len(wanted) != 1 || wanted[0] != "model-chua-co-gia" {
			t.Fatalf("model cần map = %v, muốn đúng [model-chua-co-gia]", wanted)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("treo: danh sách model cần map xin kết nối thứ hai khi còn giữ kết nối đầu")
	}
}
