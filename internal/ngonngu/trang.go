package ngonngu

import (
	"regexp"
	"strings"
	"sync"
	"unicode/utf8"
)

// Trang dựng bản một thứ tiếng của một trang nhúng sẵn đã thay đủ các chỗ dành sẵn.
//
// Chữ trong trang nằm ở hai nơi: giữa các thẻ HTML, và trong chuỗi của JavaScript. Phần mã
// được đọc bằng một bộ tách chuỗi đủ hiểu chú thích và biểu thức chính quy, nên không phép
// thay nào chạm tới tên biến hay lời giải thích.
func Trang(ngữ, html string) string {
	if ngữ == Việt {
		return html
	}
	t := nạp(ngữ)
	html = strings.Replace(html, `<html lang="vi"`, `<html lang="`+ngữ+`"`, 1)
	html = strings.Replace(html, "var NGU = 'vi'", "var NGU = '"+ngữ+"'", 1)
	var b strings.Builder
	cuối := 0
	for _, m := range khốiMã.FindAllStringSubmatchIndex(html, -1) {
		b.WriteString(t.đổiHTML(html[cuối:m[0]]))
		b.WriteString(html[m[0]:m[4]])
		if html[m[2]:m[3]] == "script" {
			b.WriteString(t.đổiMã(html[m[4]:m[5]]))
		} else {
			b.WriteString(html[m[4]:m[5]])
		}
		b.WriteString(html[m[5]:m[1]])
		cuối = m[1]
	}
	b.WriteString(t.đổiHTML(html[cuối:]))
	return b.String()
}

// CácBản giữ mọi bản thứ tiếng của một trang, mỗi bản dựng ở lần mở đầu của nó: trang là
// hằng số của bản dựng nên dựng lại chỉ tốn việc mà không đổi kết quả.
func CácBản(gốc func() string) func(ngữ string) string {
	gốc = sync.OnceValue(gốc)
	bản := map[string]func() string{}
	for _, ngữ := range ThứTiếng {
		bản[ngữ] = sync.OnceValue(func() string { return Trang(ngữ, gốc()) })
	}
	return func(ngữ string) string { return bản[ChuẩnHoá(ngữ)]() }
}

var (
	khốiMã      = regexp.MustCompile(`(?s)<(script|style)\b[^>]*>(.*?)</(?:script|style)>`)
	chúThích    = regexp.MustCompile(`(?s)<!--.*?-->`)
	chỗNgắt     = regexp.MustCompile(`[<>"]|\\n`)
	đứngTrước   = "(,=:[!&|?{};\n"
	từĐứngTrước = regexp.MustCompile(`(?:return|typeof)\s*$`)
)

func (t *kho) đổiHTML(s string) string { return t.đổiMảnh(chúThích.ReplaceAllString(s, "")) }

func (t *kho) đổiMã(js string) string {
	for _, đ := range t.Đoạn {
		js = strings.ReplaceAll(js, đ[0], đ[1])
	}
	var b strings.Builder
	cuối := 0
	for _, c := range chuỗiCủaMã(js) {
		b.WriteString(js[cuối:c[0]])
		b.WriteString(t.đổiMảnh(js[c[0]:c[1]]))
		cuối = c[1]
	}
	b.WriteString(js[cuối:])
	return b.String()
}

// đổiMảnh dịch từng mảnh chữ nằm giữa dấu ngoặc nhọn, dấu nháy kép và dấu xuống dòng.
func (t *kho) đổiMảnh(s string) string {
	var b strings.Builder
	cuối := 0
	đổi := func(mảnh string) {
		if ra, có := t.Trang[mảnh]; có {
			b.WriteString(ra)
			return
		}
		lõi := strings.TrimSpace(mảnh)
		ra, có := t.Câu[lõi]
		if !có {
			ra, có = t.Trang[lõi]
		}
		if !có || lõi == "" {
			b.WriteString(mảnh)
			return
		}
		i := strings.Index(mảnh, lõi)
		b.WriteString(nốiMảnh(mảnh[:i], ra, mảnh[i+len(lõi):]))
	}
	for _, m := range chỗNgắt.FindAllStringIndex(s, -1) {
		đổi(s[cuối:m[0]])
		b.WriteString(s[m[0]:m[1]])
		cuối = m[1]
	}
	đổi(s[cuối:])
	return b.String()
}

// nốiMảnh đặt lại khoảng trắng hai đầu của mảnh gốc. Dấu câu toàn khổ của chữ Hán tự chừa chỗ,
// nên khoảng trắng kề nó là thừa.
func nốiMảnh(trước, ra, sau string) string {
	if đầu, _ := utf8.DecodeRuneInString(ra); strings.ContainsRune("，。：；）、", đầu) {
		trước = strings.TrimRight(trước, " ")
	}
	if cuối, _ := utf8.DecodeLastRuneInString(ra); strings.ContainsRune("，。：；（、", cuối) {
		sau = strings.TrimLeft(sau, " ")
	}
	return trước + ra + sau
}

// chuỗiCủaMã trả vị trí phần trong của mọi chuỗi trong một đoạn JavaScript.
func chuỗiCủaMã(s string) [][2]int {
	var ra [][2]int
	trước := byte('\n')
	for i := 0; i < len(s); {
		c := s[i]
		switch {
		case strings.HasPrefix(s[i:], "//"):
			if j := strings.IndexByte(s[i:], '\n'); j >= 0 {
				i += j
			} else {
				i = len(s)
			}
			continue
		case strings.HasPrefix(s[i:], "/*"):
			j := strings.Index(s[i+2:], "*/")
			if j < 0 {
				return ra
			}
			i += j + 4
			continue
		case c == '\'' || c == '"' || c == '`':
			j := i + 1
			for j < len(s) && s[j] != c {
				if s[j] == '\\' {
					j++
				}
				j++
			}
			ra = append(ra, [2]int{i + 1, min(j, len(s))})
			i = j + 1
			trước = c
			continue
		case c == '/' && (strings.IndexByte(đứngTrước, trước) >= 0 || từĐứngTrước.MatchString(s[max(0, i-10):i])):
			trongLớp := false
			j := i + 1
			for ; j < len(s) && (s[j] != '/' || trongLớp); j++ {
				switch s[j] {
				case '\\':
					j++
				case '[':
					trongLớp = true
				case ']':
					trongLớp = false
				}
			}
			i = j + 1
			trước = '/'
			continue
		}
		if c != ' ' && c != '\t' && c != '\n' && c != '\r' {
			trước = c
		}
		i++
	}
	return ra
}
