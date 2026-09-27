package pricing

import (
	"fmt"
	"math"
	"strings"
	"testing"
)

func giaHang(in, out float64, publisher bool) BaseRow {
	return BaseRow{Source: "models.dev", Model: "m", InputPerMtok: &in, OutputPerMtok: &out, IsPublisher: publisher}
}

// canGia so hai chiều giá của một hàng với giá muốn, sai số một phần tỷ.
func canGia(t *testing.T, label string, row BaseRow, in, out float64) {
	t.Helper()
	if row.InputPerMtok == nil || row.OutputPerMtok == nil {
		t.Fatalf("%s: hàng thiếu giá: %+v", label, row)
	}
	if math.Abs(*row.InputPerMtok-in) > 1e-9 || math.Abs(*row.OutputPerMtok-out) > 1e-9 {
		t.Fatalf("%s: vào %v ra %v, muốn %v và %v", label, *row.InputPerMtok, *row.OutputPerMtok, in, out)
	}
}

// TestTrungViKhongPhuThuocThuTu: cùng các hàng, mọi thứ tự vào phải ra cùng một
// giá, và giá đó là trung vị từng ô.
func TestTrungViKhongPhuThuocThuTu(t *testing.T) {
	rows := []BaseRow{
		giaHang(0.5, 2.5, false), giaHang(0.1, 0.5, false), giaHang(0.9, 1.5, false),
		giaHang(0.3, 3.5, false), giaHang(0.2, 1.0, false),
	}
	for shift := range rows {
		order := append(append([]BaseRow{}, rows[shift:]...), rows[:shift]...)
		canGia(t, fmt.Sprintf("thứ tự %d", shift), dedupeRows(order)[0], 0.3, 1.5)
	}
}

func TestTrungViSoChanLayGiuaHaiGiaGiua(t *testing.T) {
	canGia(t, "bốn nhà cung cấp", mergeRows([]BaseRow{
		giaHang(0.1, 1, false), giaHang(0.2, 2, false), giaHang(0.4, 4, false), giaHang(0.8, 8, false),
	}), 0.3, 3)
}

// TestNhaPhatHanhThangTrungVi: giá niêm yết của nhà phát hành là giá, dù mọi nhà
// bán lại nói khác. Giá nhà phát hành cố ý nằm NGOÀI trung vị (0.2 và 2), để
// phép kiểm không xanh nhờ trùng hợp.
func TestNhaPhatHanhThangTrungVi(t *testing.T) {
	canGia(t, "có nhà phát hành", mergeRows([]BaseRow{
		giaHang(0.1, 1, false), giaHang(0.2, 2, false), giaHang(0.9, 9, true),
	}), 0.9, 9)
}

// TestGoiMienPhiKhongKeoTrungVi: nhà cung cấp niêm yết 0 cả hai chiều là gói
// miễn phí của họ, không phải giá thị trường.
func TestGoiMienPhiKhongKeoTrungVi(t *testing.T) {
	canGia(t, "có hai gói miễn phí", mergeRows([]BaseRow{
		giaHang(0, 0, false), giaHang(0, 0, false),
		giaHang(0.2, 1, false), giaHang(0.3, 2, false), giaHang(0.4, 3, false),
	}), 0.3, 2)
}

// TestModelsDevRaCungGiaMoiLanDoc là lỗi thật: models.dev xếp giá theo khối nhà
// cung cấp, Go duyệt map theo thứ tự ngẫu nhiên, và bản trước giữ hàng gặp trước.
// Đọc cùng một tài liệu nhiều lần phải ra đúng một giá.
func TestModelsDevRaCungGiaMoiLanDoc(t *testing.T) {
	var blocks []string
	for i, price := range []float64{0.14, 0.15, 0.23184, 0.3, 0.375, 0.5, 0} {
		blocks = append(blocks, fmt.Sprintf(`"nha-%d":{"models":{"deepseek-v4.1-flash":{"cost":{"input":%v,"output":%v}}}}`,
			i, price, price*4))
	}
	raw := []byte("{" + strings.Join(blocks, ",") + "}")
	for lan := 0; lan < 30; lan++ {
		rows, err := parseModelsDev(raw)
		if err != nil {
			t.Fatal(err)
		}
		if len(rows) != 1 {
			t.Fatalf("lần %d: %d hàng, muốn 1", lan, len(rows))
		}
		// Sáu nhà cung cấp có giá; nhà thứ bảy niêm yết 0 là gói miễn phí.
		canGia(t, fmt.Sprintf("lần %d", lan), rows[0], 0.26592, 0.26592*4)
	}
}
