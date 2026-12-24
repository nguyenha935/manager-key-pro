// Package ngonngu đưa hai trang nhúng sẵn, câu chữ của máy chủ và nhật ký sang thứ tiếng khác.
//
// Mã nguồn chỉ viết MỘT thứ tiếng: tiếng Việt. Mỗi thứ tiếng khác là một tệp từ điển
// (en.json, zh-CN.json, zh-TW.json), nên không có hai bộ trang để chúng lệch nhau. Phép kiểm
// của gói đọc lại toàn bộ mã nguồn và đỏ khi có một câu thiếu bản dịch ở bất kỳ thứ tiếng nào.
package ngonngu

import (
	"embed"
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

// Các thứ tiếng MKP có, viết đúng như mã ngôn ngữ của panel CPA.
const (
	Việt      = "vi"
	Anh       = "en"
	TrungGiản = "zh-CN"
	TrungPhồn = "zh-TW"
)

// ThứTiếng là mọi thứ tiếng, tiếng gốc đứng đầu.
var ThứTiếng = []string{Việt, Anh, TrungGiản, TrungPhồn}

// CàiĐặt là khoá trong bảng settings: thứ tiếng của trang người dùng khi khách chưa tự
// chọn, của câu lỗi trả cho trình khách, và của tin bot Telegram.
const CàiĐặt = "ui_language"

//go:embed en.json zh-CN.json zh-TW.json
var tệp embed.FS

// từĐiển là nội dung một tệp từ điển.
type từĐiển struct {
	// Câu là bản dịch của từng câu nguyên vẹn, viết đúng như trong mã nguồn. Câu của Go
	// giữ các ký hiệu định dạng (%s, %d, %w).
	Câu map[string]string `json:"cau"`
	// Trang là chữ không dấu chỉ có nghĩa trong hai trang ("Ra", "Theo"). Để riêng vì phép
	// dịch lúc chạy không được đụng tới một tên người dùng tình cờ giống hệt. Khoá có khoảng
	// trắng ở đầu hay cuối (" key") chỉ khớp mảnh có đúng khoảng trắng ấy, nên không đụng tới
	// chuỗi 'key' mà mã dùng làm mã hiệu.
	Trang map[string]string `json:"trang"`
	// Nối là chữ không dấu chỉ có nghĩa khi đứng trong một câu máy chủ ghép lúc chạy
	// (" qua ", " token ra").
	Nối map[string]string `json:"noi"`
	// Đoạn là các đoạn mã JavaScript phải viết lại khi trật tự từ hay số ít, số nhiều của thứ
	// tiếng ấy không ghép được từ từng mảnh. Thay trước khi dịch từng mảnh.
	Đoạn [][2]string `json:"doan"`
}

// khuôn là một câu Go có chỗ điền: phần chữ cố định và bản dịch của nó.
type khuôn struct {
	tĩnh []string // chữ giữa các chỗ điền; len = số chỗ điền + 1
	dài  int
	đích []mảnhĐích
}

// mảnh là một cụm từ và bản dịch của nó, để dịch câu ghép mà không khuôn nào nhận ra.
type mảnh struct{ vi, dịch string }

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

// nạp trả từ điển của một thứ tiếng, dựng ở lần hỏi đầu: hệ chạy một thứ tiếng thì không
// giữ từ điển của các thứ tiếng kia trong bộ nhớ.
var nạp = nạpTừ(func(ngữ string) []byte {
	b, err := tệp.ReadFile(ngữ + ".json")
	if err != nil {
		panic("ngonngu: thiếu từ điển: " + err.Error())
	}
	return b
})

func nạpTừ(đọc func(ngữ string) []byte) func(string) *kho {
	theoNgữ := map[string]func() *kho{}
	for _, ngữ := range ThứTiếng[1:] {
		theoNgữ[ngữ] = sync.OnceValue(func() *kho { return dựngKho(ngữ, đọc(ngữ)) })
	}
	return func(ngữ string) *kho { return theoNgữ[ngữ]() }
}

func dựngKho(ngữ string, thân []byte) *kho {
	var t từĐiển
	if err := json.Unmarshal(thân, &t); err != nil {
		panic("ngonngu: từ điển " + ngữ + " hỏng: " + err.Error())
	}
	var ks []khuôn
	trầnTrụi := map[string]string{}
	for vi, dịch := range t.Câu {
		if !strings.Contains(vi, "%") {
			continue
		}
		tĩnh, _ := táchKhuôn(vi)
		chữ, ô := táchKhuôn(dịch)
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
const rìa = " \n;,:.·()…→，。：；（）、"

// gomMảnh lấy mọi cụm từ dịch được một đối một: cả câu, và phần chữ giữa hai chỗ điền khi
// bản dịch giữ nguyên thứ tự.
func gomMảnh(t từĐiển) []mảnh {
	có := map[string]string{}
	thêm := func(vi, dịch string) {
		vi, dịch = strings.Trim(vi, rìa), strings.Trim(dịch, rìa)
		if vi == "" || dịch == "" || !cóDấu(vi) || cóDấu(dịch) {
			return
		}
		if cũ, trùng := có[vi]; !trùng || len(dịch) < len(cũ) || (len(dịch) == len(cũ) && dịch < cũ) {
			có[vi] = dịch
		}
	}
	for vi, dịch := range t.Câu {
		a, ô := táchKhuôn(vi)
		b, ôĐích := táchKhuôn(dịch)
		if len(a) != len(b) || !slices.Equal(ô, ôĐích) {
			continue
		}
		for i := range a {
			thêm(a[i], b[i])
		}
	}
	// Cả câu thắng một phần của câu khác. Sổ thao tác viết thường một nhãn khi đưa vào câu
	// ("trạng thái đang dùng → hết hạn"), nên mỗi câu có thêm bản viết thường chữ đầu.
	thường := map[string]string{}
	for vi, dịch := range t.Câu {
		if !strings.Contains(vi, "%") && strings.Trim(vi, rìa) == vi {
			có[vi] = dịch
			thường[hạChữĐầu(vi)] = hạChữĐầu(dịch)
		}
	}
	for vi, dịch := range thường {
		if _, đã := có[vi]; !đã {
			có[vi] = dịch
		}
	}
	maps.Copy(có, t.Nối)
	ra := make([]mảnh, 0, len(có))
	for vi, dịch := range có {
		ra = append(ra, mảnh{vi, dịch})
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

// sốÍt bỏ chữ s của danh từ tiếng Anh đứng sau số 1: câu gốc không đổi danh từ theo số.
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
				b.WriteString(m.dịch)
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

type câuĐãHỏi struct{ ngữ, câu string }

// Dịch đổi một câu máy chủ sinh ra lúc chạy sang thứ tiếng ngữ. Câu ghép được dịch cả phần
// điền vào, vì lỗi của Go gói câu này trong câu kia. Không nhận ra thì trả nguyên: thà để
// lẫn một câu tiếng Việt còn hơn nói sai.
func Dịch(ngữ, s string) string {
	if ngữ == Việt || !cóDấu(s) || len(s) > câuDàiNhất {
		return s
	}
	khoá := câuĐãHỏi{ngữ, s}
	if v, có := nhớ.Load(khoá); có {
		return v.(string)
	}
	ra := dịchMới(ngữ, s)
	if đangGiữ.Load() < nhớNhiều {
		if _, có := nhớ.LoadOrStore(khoá, ra); !có {
			đangGiữ.Add(1)
		}
	}
	return ra
}

func dịchMới(ngữ, s string) string {
	// Lượt đầu chỉ dùng câu và khuôn nguyên vẹn; thay từng cụm từ là lượt sau, khi lượt đầu
	// còn sót.
	t := nạp(ngữ)
	ra := t.dịch(s, 0, false)
	if cóDấu(ra) {
		if ghép := t.dịch(s, 0, true); đếmDấu(ghép) < đếmDấu(ra) {
			ra = ghép
		}
	}
	if ra == s {
		return s
	}
	if ngữ == Anh {
		return sốÍt.ReplaceAllString(ra, "${1}1 $2")
	}
	return khítHánTự(ra)
}

// giữaHánTự là khoảng trắng của câu gốc còn lại giữa hai chữ Hán khi ghép từng cụm từ.
var giữaHánTự = regexp.MustCompile(`([\p{Han}，。：；（）、]) +([\p{Han}，。：；（）、])`)

func khítHánTự(s string) string {
	// Hai lượt: các chỗ sát nhau dùng chung một chữ nên một lượt bỏ sót chỗ thứ hai.
	return giữaHánTự.ReplaceAllString(giữaHánTự.ReplaceAllString(s, "$1$2"), "$1$2")
}

func (t *kho) dịch(s string, sâu int, ghép bool) string {
	if !cóDấu(s) {
		return s
	}
	if ra, có := t.Câu[s]; có {
		return ra
	}
	if lõi := strings.TrimSpace(s); lõi != s && lõi != "" {
		i := strings.Index(s, lõi)
		return s[:i] + t.dịch(lõi, sâu, ghép) + s[i+len(lõi):]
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
	// Lỗi của Go gói câu này trong câu kia, ngăn bằng ": ". Phần đầu có thể là một tên tuyến
	// hay tên bộ phận không cần dịch ("live: ...").
	if đầu, đuôi, có := strings.Cut(s, ": "); có {
		dịchĐầu, biết := t.Câu[đầu]
		if !biết && !cóDấu(đầu) {
			dịchĐầu, biết = đầu, true
		}
		haiChấm := ": "
		if cuối, _ := utf8.DecodeLastRuneInString(dịchĐầu); unicode.Is(unicode.Han, cuối) {
			haiChấm = "："
		}
		if biết && thử(dịchĐầu+haiChấm+t.dịch(đuôi, sâu+1, ghép)) {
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
				b.WriteString(t.dịch(phần[m.ô], sâu+1, ghép))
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
func JSON(ngữ string, thân []byte) []byte {
	if ngữ == Việt || !cóDấu(string(thân)) {
		return thân
	}
	d := json.NewDecoder(strings.NewReader(string(thân)))
	d.UseNumber()
	var v any
	if err := d.Decode(&v); err != nil {
		return thân
	}
	ra, err := json.Marshal(đi(ngữ, v, ""))
	if err != nil {
		return thân
	}
	return ra
}

// sốViệt là một con số sổ thao tác đã viết theo kiểu Việt: 1.234.567 hay 0,9.
var sốViệt = regexp.MustCompile(`\d{1,3}(?:\.\d{3})+(?:,\d+)?\b|\b\d+,\d+\b`)

// sốKiểuAnh đổi dấu ngăn của các con số ấy; tiếng Trung viết số cũng theo kiểu này. Bốn nhóm số liền nhau là một địa chỉ IP.
func sốKiểuAnh(s string) string {
	return sốViệt.ReplaceAllStringFunc(s, func(n string) string {
		if strings.Count(n, ".") == 3 {
			return n
		}
		return strings.NewReplacer(".", ",", ",", ".").Replace(n)
	})
}

func đi(ngữ string, v any, trường string) any {
	switch x := v.(type) {
	case string:
		if chữCủaNgười[trường] {
			return x
		}
		if nhãn, có := nạp(ngữ).Trang[x]; có && (trường == "unit_label" || trường == "group_label") {
			return nhãn
		}
		if chữCóThểCủaNgười[trường] {
			if nhãn, có := nạp(ngữ).Câu[x]; có {
				return nhãn
			}
			// Ghi chú do MKP ghép dịch được trọn; ghi chú người dùng gõ thì không, và giữ nguyên.
			if ra := Dịch(ngữ, x); trường == "note" && !cóDấu(ra) {
				return ra
			}
			return x
		}
		if trường == "detail" {
			return sốKiểuAnh(Dịch(ngữ, x))
		}
		return Dịch(ngữ, x)
	case []any:
		for i := range x {
			x[i] = đi(ngữ, x[i], trường)
		}
	case map[string]any:
		for k := range x {
			x[k] = đi(ngữ, x[k], k)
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

// Nhận đưa một mã ngôn ngữ về một thứ tiếng MKP có. Cách gộp các vùng nói tiếng Trung giống
// panel CPA, để hai trang mở cạnh nhau không nói hai thứ tiếng.
func Nhận(ngữ string) (string, bool) {
	ngữ = strings.ToLower(strings.TrimSpace(ngữ))
	for _, vùng := range []string{"zh-tw", "zh-hk", "zh-mo", "zh-hant"} {
		if strings.HasPrefix(ngữ, vùng) {
			return TrungPhồn, true
		}
	}
	gốc, _, _ := strings.Cut(ngữ, "-")
	switch gốc {
	case "zh":
		return TrungGiản, true
	case Việt, Anh:
		return gốc, true
	}
	return "", false
}

// ChuẩnHoá như Nhận, và lấy tiếng Anh khi MKP không có thứ tiếng ấy.
func ChuẩnHoá(ngữ string) string {
	if có, được := Nhận(ngữ); được {
		return có
	}
	return Anh
}

// Khách là câu gửi cho khách ngoài hai trang: lỗi trả cho trình khách, tin của bot.
func Khách(s string) string { return Dịch(Chung(), s) }
