package portal

import (
	"reflect"
	"regexp"
	"sort"
	"strings"
	"testing"

	"github.com/nguyenha935/manager-key-pro/internal/ngonngu"
)

// HÀM VẼ ĐỌC TRƯỜNG NÀO THÌ BẢN ĐỒ CỘT PHẢI KHAI ĐÚNG TRƯỜNG ẤY.
//
// Đây là phép kiểm bắt đúng lớp lỗi đã sống trên bản chạy thật: restrictLogs
// xoá khỏi JSON mọi trường không thuộc cột được tick, và logColumnFields khai
// thiếu so với thứ hàm vẽ đọc. JS viết Number(l.x||0) nên một trường bị xoá in
// ra số 0 chứ không phải dấu gạch — một lời nói dối im lặng. Đo được 6.587
// dòng in "↓0 / ↑0" dưới một con số tổng đúng, vì cột "total" khai đúng một
// trường trong khi ô ấy đọc bảy.
//
// Phép kiểm QUÉT CHÍNH TRANG ĐÃ PHỤC VỤ, nên nó thấy cả lớp hàm dùng chung vừa
// được nhúng vào. Quét văn bản chứ không render: cùng lý do như th_vocab.js và
// glossary.js của dự án — mã vẽ nằm rải trong hàng chục hàm và nhiều nhánh chỉ
// hiện ở ca lỗi mà fixture không dựng tới.

var (
	reĐọcTrường = regexp.MustCompile(`\bl\.([a-z_][a-z0-9_]*)\b`)
	reKhaiHàm   = regexp.MustCompile(`(?:function\s+([A-Za-z_$][\w$]*)\s*\(\s*l\b|(?:const|let|var)\s+([A-Za-z_$][\w$]*)\s*=\s*l\s*=>)`)
	reMụcCột    = regexp.MustCompile(`\{\s*id:\s*'([a-z_]+)'`)
	// Mọi định danh, KỂ CẢ tham chiếu hàm không có ngoặc. "render: oTongToken"
	// là một tham chiếu chứ không phải một lời gọi, và bản đầu của phép kiểm này
	// bỏ sót đúng nó: đột biến trả bản đồ cột về như cũ mà nó vẫn xanh. Quét
	// rộng hơn chỉ làm phép kiểm NGHIÊM hơn, không lỏng hơn.
	reĐịnhDanh = regexp.MustCompile(`\b([A-Za-z_$][\w$]*)\b`)
)

// thânNgoặc trả về đoạn từ dấu ngoặc nhọn ở vị trí i tới ngoặc đóng khớp với
// nó. Đếm ngoặc thật chứ không đoán theo vị trí lời khai kế tiếp: bản đầu của
// phép kiểm này lấy thân hàm "từ đây tới lời khai sau", và nó nuốt trọn cả khối
// LOG_COLS vào thân của chargedCell, nên phép kiểm báo đỏ OAN trên mã đúng.
func thânNgoặc(s string, i int) string {
	if i < 0 || i >= len(s) || s[i] != '{' {
		return ""
	}
	sâu := 0
	for j := i; j < len(s); j++ {
		switch s[j] {
		case '{':
			sâu++
		case '}':
			sâu--
			if sâu == 0 {
				return s[i : j+1]
			}
		}
	}
	return s[i:]
}

// trườngCủaHàm dựng bản đồ tên hàm sang những trường l.* nó đọc, rồi lan truyền
// qua các lời gọi cho tới khi không thêm được gì nữa: oTongToken gọi tokenDem
// gọi fmtK, tức phụ thuộc nằm sâu hai bậc.
func trườngCủaHàm(trang string) map[string]map[string]bool {
	thân := map[string]string{}
	for _, m := range reKhaiHàm.FindAllStringSubmatchIndex(trang, -1) {
		tên := ""
		for _, nhóm := range [][2]int{{2, 3}, {4, 5}} {
			if m[nhóm[0]] >= 0 {
				tên = trang[m[nhóm[0]]:m[nhóm[1]]]
			}
		}
		if tên == "" {
			continue
		}
		sau := trang[m[1]:]
		if m[4] >= 0 {
			// Hàm mũi tên: thân là khối ngoặc sau "=>", hoặc hết dòng nếu nó là
			// một biểu thức một dòng.
			k := strings.Index(sau, "=>")
			if k < 0 {
				continue
			}
			còn := strings.TrimLeft(sau[k+2:], " \t")
			nếu := strings.Index(sau[k+2:], "{")
			if strings.HasPrefix(còn, "{") && nếu >= 0 {
				thân[tên] = thânNgoặc(sau, k+2+nếu)
				continue
			}
			hết := strings.Index(sau[k:], "\n")
			if hết < 0 {
				hết = len(sau) - k
			}
			thân[tên] = sau[k : k+hết]
			continue
		}
		// Hàm khai bằng từ khoá function: thân là khối ngoặc đầu tiên sau đó.
		if i := strings.Index(sau, "{"); i >= 0 {
			thân[tên] = thânNgoặc(sau, i)
		}
	}

	ra := map[string]map[string]bool{}
	gọi := map[string]map[string]bool{}
	for tên, t := range thân {
		ra[tên] = map[string]bool{}
		for _, m := range reĐọcTrường.FindAllStringSubmatch(t, -1) {
			ra[tên][m[1]] = true
		}
		gọi[tên] = map[string]bool{}
		for _, m := range reĐịnhDanh.FindAllStringSubmatch(t, -1) {
			if m[1] != tên {
				gọi[tên][m[1]] = true
			}
		}
	}
	for đổi := true; đổi; {
		đổi = false
		for tên := range ra {
			for bị := range gọi[tên] {
				for f := range ra[bị] {
					if !ra[tên][f] {
						ra[tên][f] = true
						đổi = true
					}
				}
			}
		}
	}
	return ra
}

func TestMoiCotKhaiDuTruongHamVeDoc(t *testing.T) {
	trang := pageWithLabels(ngonngu.Việt)
	khối := trang[strings.Index(trang, "const LOG_COLS = ["):]
	khối = khối[:strings.Index(khối, "\n];")]
	if len(khối) < 200 {
		t.Fatal("không khoanh được khối LOG_COLS trong trang")
	}
	củaHàm := trườngCủaHàm(trang)

	// Trường nào THẬT SỰ có trong JSON: đọc từ thẻ json của logRow, nên một tên
	// gõ sai ở bản đồ cột cũng bị bắt.
	cóThật := map[string]bool{}
	kiểu := reflect.TypeOf(logRow{})
	for i := 0; i < kiểu.NumField(); i++ {
		if tên := strings.Split(kiểu.Field(i).Tag.Get("json"), ",")[0]; tên != "" {
			cóThật[tên] = true
		}
	}
	for cột, ds := range logColumnFields {
		for _, f := range ds {
			if !cóThật[f] {
				t.Errorf("cột %q khai trường %q mà logRow không có trường ấy", cột, f)
			}
		}
	}

	khung := map[string]bool{}
	for _, f := range logFrameFields {
		khung[f] = true
	}

	mục := reMụcCột.FindAllStringSubmatchIndex(khối, -1)
	if len(mục) < 15 {
		t.Fatalf("chỉ thấy %d cột trong LOG_COLS, bảng này có 19", len(mục))
	}
	for i, m := range mục {
		id := khối[m[2]:m[3]]
		hết := len(khối)
		if i+1 < len(mục) {
			hết = mục[i+1][0]
		}
		thânMục := khối[m[0]:hết]

		cần := map[string]bool{}
		for _, g := range reĐọcTrường.FindAllStringSubmatch(thânMục, -1) {
			cần[g[1]] = true
		}
		for _, g := range reĐịnhDanh.FindAllStringSubmatch(thânMục, -1) {
			for f := range củaHàm[g[1]] {
				cần[f] = true
			}
		}

		khai := map[string]bool{}
		for _, f := range logColumnFields[id] {
			khai[f] = true
		}
		thiếu := make([]string, 0, 4)
		for f := range cần {
			if !khai[f] && !khung[f] && cóThật[f] {
				thiếu = append(thiếu, f)
			}
		}
		sort.Strings(thiếu)
		if len(thiếu) > 0 {
			t.Errorf("cột %q: hàm vẽ đọc %v mà bản đồ cột không khai;"+
				" restrictLogs sẽ xoá chúng và ô ấy in ra số 0",
				id, thiếu)
		}
	}
}

// TestBoMacDinhKhongLoNhaCungCap canh bộ cột MẶC ĐỊNH.
//
// Người vận hành trên máy thật đã bỏ cột nhà cung cấp, nhưng một bản cài mới
// chạy bằng bộ mặc định, và bộ ấy từng bật provider - tức lộ tên nhà bán lại
// ngay từ lượt đăng nhập đầu tiên. Cột vẫn còn trong danh sách để người vận
// hành tự bật; nó chỉ không được BẬT SẴN.
func TestBoMacDinhKhongLoNhaCungCap(t *testing.T) {
	for _, cột := range DefaultUserLogColumns {
		if cột == "provider" {
			t.Errorf("bộ cột mặc định có %q: trang người dùng lộ nhà cung cấp"+
				" khi người vận hành chưa đặt gì", cột)
		}
	}
	if _, có := logColumnFields["provider"]; !có {
		t.Error("cột provider mất khỏi danh sách: người vận hành không bật lại được")
	}
}
