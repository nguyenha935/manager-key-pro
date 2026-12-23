// Package ngonngu đưa hai trang nhúng sẵn và câu chữ của máy chủ sang tiếng Anh.
//
// Mã nguồn chỉ viết MỘT thứ tiếng: tiếng Việt. Bản tiếng Anh dựng từ chính mã ấy cộng
// en.json, nên không có hai bộ trang để chúng lệch nhau. Phép kiểm của gói đọc lại toàn bộ
// mã nguồn và đỏ khi có một câu chưa có bản dịch.
package ngonngu

import (
	_ "embed"
	"encoding/json"
	"maps"
	"regexp"
	"slices"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"unicode"
	"unicode/utf8"
)

// Hai thứ tiếng MKP có.
const (
	Việt = "vi"
	Anh  = "en"
)

// CàiĐặt là khoá trong bảng settings: thứ tiếng của trang người dùng khi khách chưa tự
// chọn, của câu lỗi trả cho trình khách, và của tin bot Telegram.
const CàiĐặt = "ui_language"

//go:embed en.json
var enJSON []byte

// từĐiển là nội dung en.json.
type từĐiển struct {
	// Câu là bản dịch của từng câu nguyên vẹn, viết đúng như trong mã nguồn. Câu của Go
	// giữ các ký hiệu định dạng (%s, %d, %w).
	Câu map[string]string `json:"cau"`
	// Trang là chữ không dấu chỉ có nghĩa trong hai trang ("Ra", "Theo"). Để riêng vì phép
	// dịch lúc chạy không được đụng tới một tên người dùng tình cờ giống hệt.
	Trang map[string]string `json:"trang"`
	// Nối là chữ không dấu chỉ có nghĩa khi đứng trong một câu máy chủ ghép lúc chạy
	// (" qua ", " token ra").
	Nối map[string]string `json:"noi"`
	// Đoạn là các đoạn mã JavaScript phải viết lại khi trật tự từ hay số ít, số nhiều của
	// tiếng Anh không ghép được từ từng mảnh. Thay trước khi dịch từng mảnh.
	Đoạn [][2]string `json:"doan"`
}

// khuôn là một câu Go có chỗ điền: phần chữ cố định và bản dịch của nó.
type khuôn struct {
	tĩnh []string // chữ giữa các chỗ điền; len = số chỗ điền + 1
	dài  int
	đích []mảnhĐích
}

// mảnh là một cụm từ và bản dịch của nó, để dịch câu ghép mà không khuôn nào nhận ra.
type mảnh struct{ vi, en string }

// kho là từ điển đã dựng sẵn cho lúc chạy.
type kho struct {
	từĐiển
	khuôn []khuôn
	mảnh  []mảnh
}

// mảnhĐích là một đoạn chữ của bản dịch, theo sau là chỗ điền thứ ô (-1 là hết).
type mảnhĐích struct {
	chữ string
	ô   int
}

var nạp = nạpMới()

func nạpMới() func() *kho { return sync.OnceValue(đọcTừĐiển) }

func đọcTừĐiển() *kho {
	var t từĐiển
	if err := json.Unmarshal(enJSON, &t); err != nil {
		panic("ngonngu: en.json hỏng: " + err.Error())
	}
	var ks []khuôn
	trầnTrụi := map[string]string{}
	for vi, en := range t.Câu {
		if !strings.Contains(vi, "%") {
			continue
		}
		tĩnh, _ := táchKhuôn(vi)
		chữ, ô := táchKhuôn(en)
		if len(tĩnh) == 1 {
			if strings.Contains(vi, "%%") {
				trầnTrụi[tĩnh[0]] = chữ[0] // lúc chạy câu mang một dấu %
			}
			continue
		}
		k := khuôn{tĩnh: tĩnh}
		for i, c := range chữ {
			m := mảnhĐích{c, -1}
			if i < len(ô) {
				m.ô = ô[i]
			}
			k.đích = append(k.đích, m)
		}
		for _, c := range tĩnh {
			k.dài += len(c)
		}
		ks = append(ks, k)
	}
	maps.Copy(t.Câu, trầnTrụi)
	// Khuôn nhiều chữ cố định hơn thử trước: "%s: %w" khớp với gần như mọi câu.
	sort.Slice(ks, func(i, j int) bool {
		if ks[i].dài != ks[j].dài {
			return ks[i].dài > ks[j].dài
		}
		return strings.Join(ks[i].tĩnh, "\x00") < strings.Join(ks[j].tĩnh, "\x00")
	})
	return &kho{từĐiển: t, khuôn: ks, mảnh: gomMảnh(t)}
}

// rìa là dấu câu bao quanh một cụm từ.
const rìa = " \n;,:.·()…→"

// gomMảnh lấy mọi cụm từ dịch được một đối một: cả câu, và phần chữ giữa hai chỗ điền khi
// bản dịch giữ nguyên thứ tự.
func gomMảnh(t từĐiển) []mảnh {
	có := map[string]string{}
	thêm := func(vi, en string) {
		vi, en = strings.Trim(vi, rìa), strings.Trim(en, rìa)
		if vi == "" || en == "" || !cóDấu(vi) || cóDấu(en) {
			return
		}
		if cũ, trùng := có[vi]; !trùng || len(en) < len(cũ) || (len(en) == len(cũ) && en < cũ) {
			có[vi] = en
		}
	}
	for vi, en := range t.Câu {
		a, ô := táchKhuôn(vi)
		b, ôEn := táchKhuôn(en)
		if len(a) != len(b) || !slices.Equal(ô, ôEn) {
			continue
		}
		for i := range a {
			thêm(a[i], b[i])
		}
	}
	// Cả câu thắng một phần của câu khác. Sổ thao tác viết thường một nhãn khi đưa vào câu
	// ("trạng thái đang dùng → hết hạn"), nên mỗi câu có thêm bản viết thường chữ đầu.
	thường := map[string]string{}
	for vi, en := range t.Câu {
		if !strings.Contains(vi, "%") && strings.Trim(vi, rìa) == vi {
			có[vi] = en
			thường[hạChữĐầu(vi)] = hạChữĐầu(en)
		}
	}
	for vi, en := range thường {
		if _, đã := có[vi]; !đã {
			có[vi] = en
		}
	}
	maps.Copy(có, t.Nối)
	ra := make([]mảnh, 0, len(có))
	for vi, en := range có {
		ra = append(ra, mảnh{vi, en})
	}
	// Cụm dài trước: "nhà cung cấp khai" phải thắng "nhà cung cấp".
	sort.Slice(ra, func(i, j int) bool {
		if len(ra[i].vi) != len(ra[j].vi) {
			return len(ra[i].vi) > len(ra[j].vi)
		}
		return ra[i].vi < ra[j].vi
	})
	return ra
}

// sốÍt bỏ chữ s của danh từ đứng sau số 1: câu gốc không đổi danh từ theo số.
var sốÍt = regexp.MustCompile(`(^|[^\d.,])1 ((?:new )?(?:second|minute|hour|day|month|request|call|attempt|token|key|plan|limit|row|line|model|credential|source|order|user|seat|item))s\b`)

func hạChữĐầu(s string) string {
	đầu, n := utf8.DecodeRuneInString(s)
	return string(unicode.ToLower(đầu)) + s[n:]
}

// thayMảnh thay từng cụm từ nhận ra được, chỉ ở ranh giới từ. Một từ lẻ ("có", "không") chỉ
// thay khi nó đứng riêng: giữa một câu lạ nó có nghĩa khác.
func thayMảnh(s string, ds []mảnh) string {
	for _, m := range ds {
		if !strings.Contains(s, m.vi) {
			continue
		}
		var b strings.Builder
		từ := 0
		for từ < len(s) {
			i := strings.Index(s[từ:], m.vi)
			if i < 0 {
				break
			}
			i += từ
			sau := i + len(m.vi)
			b.WriteString(s[từ:i])
			trước, tiếp := s[:i], s[sau:]
			if !strings.Contains(m.vi, " ") {
				trước, tiếp = strings.TrimRight(trước, " "), strings.TrimLeft(tiếp, " ")
			}
			if giữaTừ(trước, m.vi) || giữaTừ(m.vi, tiếp) {
				b.WriteString(m.vi)
			} else {
				b.WriteString(m.en)
			}
			từ = sau
		}
		b.WriteString(s[từ:])
		s = b.String()
	}
	return s
}

// giữaTừ nói chỗ nối của a và b có nằm giữa một từ không.
func giữaTừ(a, b string) bool {
	x, _ := utf8.DecodeLastRuneInString(a)
	y, _ := utf8.DecodeRuneInString(b)
	return a != "" && b != "" && unicode.IsLetter(x) && unicode.IsLetter(y)
}

// táchKhuôn cắt một chuỗi định dạng thành phần chữ và số thứ tự các chỗ điền.
func táchKhuôn(s string) (chữ []string, ô []int) {
	var b strings.Builder
	kế := 0
	for i := 0; i < len(s); i++ {
		if s[i] != '%' || i+1 == len(s) {
			b.WriteByte(s[i])
			continue
		}
		if s[i+1] == '%' {
			b.WriteByte('%')
			i++
			continue
		}
		j, số := i+1, 0
		if s[j] == '[' {
			for j++; j < len(s) && s[j] != ']'; j++ {
				số = số*10 + int(s[j]-'0')
			}
			j++
		}
		for j < len(s) && strings.IndexByte("-+#0123456789.", s[j]) >= 0 {
			j++
		}
		if j == len(s) || !unicode.IsLetter(rune(s[j])) {
			b.WriteByte('%')
			continue
		}
		if số > 0 {
			kế = số - 1
		}
		chữ, ô = append(chữ, b.String()), append(ô, kế)
		b.Reset()
		kế++
		i = j
	}
	return append(chữ, b.String()), ô
}

// khớp lấy phần đã điền vào từng chỗ, nil khi câu không thuộc khuôn này.
func (k khuôn) khớp(s string) []string {
	cuối := len(k.tĩnh) - 1
	if !strings.HasPrefix(s, k.tĩnh[0]) || !strings.HasSuffix(s, k.tĩnh[cuối]) ||
		len(s) < k.dài {
		return nil
	}
	s = s[len(k.tĩnh[0]) : len(s)-len(k.tĩnh[cuối])]
	ra := make([]string, 0, cuối)
	for _, c := range k.tĩnh[1:cuối] {
		i := strings.Index(s, c)
		if c == "" || i < 0 {
			return nil
		}
		ra = append(ra, s[:i])
		s = s[i+len(c):]
	}
	return append(ra, s)
}

// cóDấu nói chuỗi có chữ tiếng Việt hay không.
func cóDấu(s string) bool {
	for _, r := range s {
		if (r >= 0xC0 && r < 0x250 && r != '×' && r != '÷') || (r >= 0x1EA0 && r < 0x1F00) {
			return true
		}
	}
	return false
}

func đếmDấu(s string) (n int) {
	for _, r := range s {
		if cóDấu(string(r)) {
			n++
		}
	}
	return n
}

const (
	sâuNhất    = 4
	nhớNhiều   = 4096
	câuDàiNhất = 4096
)

var (
	nhớ     sync.Map
	đangGiữ atomic.Int64
)

// Dịch đổi một câu máy chủ sinh ra lúc chạy sang tiếng Anh. Câu ghép được dịch cả phần
// điền vào, vì lỗi của Go gói câu này trong câu kia. Không nhận ra thì trả nguyên: thà để
// lẫn một câu tiếng Việt còn hơn nói sai.
func Dịch(s string) string {
	if !cóDấu(s) || len(s) > câuDàiNhất {
		return s
	}
	if v, có := nhớ.Load(s); có {
		return v.(string)
	}
	// Lượt đầu chỉ dùng câu và khuôn nguyên vẹn; thay từng cụm từ là lượt sau, khi lượt đầu
	// còn sót.
	ra := dịch(s, 0, false)
	if cóDấu(ra) {
		if ghép := dịch(s, 0, true); đếmDấu(ghép) < đếmDấu(ra) {
			ra = ghép
		}
	}
	if ra != s {
		ra = sốÍt.ReplaceAllString(ra, "${1}1 $2")
	}
	if đangGiữ.Load() < nhớNhiều {
		if _, có := nhớ.LoadOrStore(s, ra); !có {
			đangGiữ.Add(1)
		}
	}
	return ra
}

func dịch(s string, sâu int, ghép bool) string {
	if !cóDấu(s) {
		return s
	}
	t := nạp()
	if en, có := t.Câu[s]; có {
		return en
	}
	if lõi := strings.TrimSpace(s); lõi != s && lõi != "" {
		i := strings.Index(s, lõi)
		return s[:i] + dịch(lõi, sâu, ghép) + s[i+len(lõi):]
	}
	if sâu >= sâuNhất {
		return s
	}
	// Không khuôn nào dịch trọn thì lấy cách còn sót ít chữ tiếng Việt nhất: phần sót thường
	// là tên do người dùng đặt.
	hay, sót := s, đếmDấu(s)
	thử := func(ra string) bool {
		if n := đếmDấu(ra); n < sót {
			hay, sót = ra, n
		}
		return sót == 0
	}
	// Lỗi của Go gói câu này trong câu kia, ngăn bằng ": ".
	if đầu, đuôi, có := strings.Cut(s, ": "); có {
		if en, có := t.Câu[đầu]; có && thử(en+": "+dịch(đuôi, sâu+1, ghép)) {
			return hay
		}
	}
	for _, k := range t.khuôn {
		phần := k.khớp(s)
		if phần == nil {
			continue
		}
		var b strings.Builder
		for _, m := range k.đích {
			b.WriteString(m.chữ)
			if m.ô >= 0 && m.ô < len(phần) {
				b.WriteString(dịch(phần[m.ô], sâu+1, ghép))
			}
		}
		if thử(b.String()) {
			return hay
		}
	}
	if ghép {
		thử(thayMảnh(s, t.mảnh))
	}
	return hay
}

// chữCủaNgười là các trường mang chữ người dùng tự gõ hoặc nội dung hỏi đáp: không dịch.
var chữCủaNgười = map[string]bool{
	"username": true, "user_name": true, "key_name": true, "package_name": true,
	"description": true, "request_excerpt": true, "response_excerpt": true, "from_user": true,
	"plaintext": true, "auth_label": true, "failure_body": true, "telegram_name": true,
	"telegram_username": true, "target_label": true,
	"first_name": true, "last_name": true, "referred_by_name": true, "user": true, "email": true,
	"alias": true, "model": true, "models": true, "config_path": true, "path": true, "trace_id": true,
}

// chữCóThểCủaNgười là các trường khi thì mang nhãn của MKP, khi thì mang chữ người dùng gõ:
// chỉ đổi khi cả câu trùng khít một nhãn.
var chữCóThểCủaNgười = map[string]bool{
	"name": true, "label": true, "note": true, "plan": true, "package": true, "key": true,
	"display_name": true, "profile_label": true, "key_from_label": true, "credential": true, "values": true,
}

// JSON dịch mọi chuỗi của một câu trả lời JSON. Thân không phải JSON thì đi nguyên.
func JSON(thân []byte) []byte {
	if !cóDấu(string(thân)) {
		return thân
	}
	d := json.NewDecoder(strings.NewReader(string(thân)))
	d.UseNumber()
	var v any
	if err := d.Decode(&v); err != nil {
		return thân
	}
	ra, err := json.Marshal(đi(v, ""))
	if err != nil {
		return thân
	}
	return ra
}

// sốViệt là một con số sổ thao tác đã viết theo kiểu Việt: 1.234.567 hay 0,9.
var sốViệt = regexp.MustCompile(`\d{1,3}(?:\.\d{3})+(?:,\d+)?\b|\b\d+,\d+\b`)

// sốKiểuAnh đổi dấu ngăn của các con số ấy. Bốn nhóm số liền nhau là một địa chỉ IP.
func sốKiểuAnh(s string) string {
	return sốViệt.ReplaceAllStringFunc(s, func(n string) string {
		if strings.Count(n, ".") == 3 {
			return n
		}
		return strings.NewReplacer(".", ",", ",", ".").Replace(n)
	})
}

func đi(v any, trường string) any {
	switch x := v.(type) {
	case string:
		if chữCủaNgười[trường] {
			return x
		}
		if en, có := nạp().Trang[x]; có && trường == "unit_label" {
			return en
		}
		if chữCóThểCủaNgười[trường] {
			if en, có := nạp().Câu[x]; có {
				return en
			}
			// Ghi chú do MKP ghép dịch được trọn; ghi chú người dùng gõ thì không, và giữ nguyên.
			if ra := Dịch(x); trường == "note" && !cóDấu(ra) {
				return ra
			}
			return x
		}
		if trường == "detail" {
			return sốKiểuAnh(Dịch(x))
		}
		return Dịch(x)
	case []any:
		for i := range x {
			x[i] = đi(x[i], trường)
		}
	case map[string]any:
		for k := range x {
			x[k] = đi(x[k], k)
		}
	}
	return v
}

var chung atomic.Value

// Đặt chọn thứ tiếng chung của hệ, đọc từ cài đặt CàiĐặt lúc khởi động và mỗi lần lưu.
func Đặt(ngữ string) { chung.Store(ChuẩnHoá(ngữ)) }

// Chung là thứ tiếng chung đang áp.
func Chung() string {
	if s, ok := chung.Load().(string); ok {
		return s
	}
	return Việt
}

// ChuẩnHoá đưa một mã ngôn ngữ về một trong hai thứ tiếng có thật.
func ChuẩnHoá(ngữ string) string {
	if strings.HasPrefix(strings.ToLower(strings.TrimSpace(ngữ)), Anh) {
		return Anh
	}
	return Việt
}

// Khách là câu gửi cho khách ngoài hai trang: lỗi trả cho trình khách, tin của bot.
func Khách(s string) string {
	if Chung() == Anh {
		return Dịch(s)
	}
	return s
}
