package ngonngu

import (
	"io"
	"strings"
)

// dấuNhậtKý đứng trước mọi dòng MKP ghi vào nhật ký chung của CPA.
const dấuNhậtKý = "[mkp] "

// chưaBiết là thứ tiếng của những câu nói ra trước khi mở được tệp dữ liệu, tức trước
// khi biết hệ chọn thứ tiếng nào.
const chưaBiết = Anh

// NhậtKý dịch một câu máy chủ nói với người vận hành ngoài hai trang.
func NhậtKý(s string) string {
	ngữ, đãĐặt := chung.Load().(string)
	if !đãĐặt {
		ngữ = chưaBiết
	}
	// Không qua chỗ nhớ của Dịch: dòng nhật ký mang mã request nên gần như không lặp lại, và
	// nó sẽ đẩy những câu hay gặp của hai trang ra ngoài.
	if ngữ == Việt || !cóDấu(s) || len(s) > câuDàiNhất {
		return s
	}
	return dịchMới(ngữ, s)
}

// GhiNhậtKý là chỗ ghi cho gói log: mỗi dòng của MKP ra đúng thứ tiếng chung của hệ.
type GhiNhậtKý struct{ Ra io.Writer }

func (g GhiNhậtKý) Write(p []byte) (int, error) {
	dòng := string(p)
	if i := strings.Index(dòng, dấuNhậtKý); i >= 0 {
		i += len(dấuNhậtKý)
		thân, đuôi := strings.TrimSuffix(dòng[i:], "\n"), ""
		if i+len(thân) < len(dòng) {
			đuôi = "\n"
		}
		dòng = dòng[:i] + NhậtKý(thân) + đuôi
	}
	if _, err := io.WriteString(g.Ra, dòng); err != nil {
		return 0, err
	}
	return len(p), nil
}
