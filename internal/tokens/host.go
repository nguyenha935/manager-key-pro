package tokens

import "fmt"

// Bản ghi máy chủ phân xử CHIỀU VÀO.
//
// Khung phản hồi đã qua một phép dịch, và phép dịch ấy bỏ bớt phần chia đệm của
// nhà cung cấp hoặc bỏ hẳn chiều vào; bản ghi mức dùng thì mang số thô của nhà
// cung cấp. Đo trên CPA 8.1.2 ngày 2026-12-22: năm trong mười cặp định dạng và
// nguồn không đưa phần đệm GHI tới khung, và trên hệ đang chạy một nguồn plugin
// có hơn ba nghìn lượt bị thu phần ấy theo giá vào thường, trong khi tổng chiều
// vào hai bên bằng nhau ở mọi lượt.
//
// Các ghi chú dưới đây nói bản ghi đã đổi gì trên dòng chốt, để đếm được từng ca.
const (
	// NoteHostInput: khung khai tổng vào thấp hơn bản ghi.
	NoteHostInput = "khung phản hồi khai tổng vào thấp hơn bản ghi của máy chủ; đã lấy tổng của bản ghi"
	// NoteHostSplit: tổng vào bằng nhau, khung thiếu phần chia đệm.
	NoteHostSplit = "khung phản hồi không chia đủ phần đệm; đã chia chiều vào theo bản ghi của máy chủ"
	// NoteHostDouble: khung cộng phần đệm ghi vào token vào thêm một lần.
	NoteHostDouble = "khung phản hồi tính phần đệm ghi hai lần; đã bớt một lần theo bản ghi của máy chủ"
	// NoteHostMissing: khung không có lời khai chiều vào nào dùng được.
	NoteHostMissing = "khung phản hồi không khai token vào dùng được; đã lấy theo bản ghi của máy chủ"
)

// HostClaim trả lời khai được quyền phân xử của một bản ghi, nil khi không được.
//
// Chỉ nhận bản ghi KHAI TRỌN: qua được kiểm chéo với thân request (nguồn
// upstream), và đẳng thức tổng khớp, tức đã biết chắc phần đệm nằm trong hay
// nằm ngoài token vào của nó. Hai lối khai ấy cùng có mặt trong bản ghi: nguồn
// claude tách phần đệm ra, mọi nguồn khác gộp vào.
func HostClaim(host Result) *Shape {
	if host.Source != SourceUpstream || host.Shape.Quality != QualityComplete || host.Shape.input() <= 0 {
		return nil
	}
	return &host.Shape
}

// input là tổng chiều vào, gồm cả phần đệm.
func (s Shape) input() int64 { return s.UncachedInput + s.CacheRead + s.CacheWrite }

// setInput thay ba ô chiều vào bằng ba ô của h.
//
// Phần tổng chưa quy được về khoản nào mà nay chiều vào giải thích được thì thôi
// là chưa phân loại: để nguyên là vừa thu nó, vừa ghi nợ nó.
func (s *Shape) setInput(h Shape) {
	thêm := h.input() - s.input()
	s.UncachedInput, s.CacheRead, s.CacheWrite = h.UncachedInput, h.CacheRead, h.CacheWrite
	if thêm > 0 {
		s.Unclassified = max64(0, s.Unclassified-thêm)
	}
	s.Total = s.Billable() + s.Unclassified
	if s.Unclassified == 0 {
		s.Quality = QualityComplete
	}
}

// takeHostInput để bản ghi máy chủ phân xử ba ô chiều vào của một khung CÓ lời
// khai, và trả ghi chú khi nó đổi gì. Người gọi bảo đảm bản ghi là của lượt
// thành công duy nhất đã ghép chắc chắn.
//
// Chiều ra hai bên phải bằng nhau trước đã. Đo ngày 2026-09-25: khớp 437 trên 437
// lượt. Lệch thì hai bên nói về hai thứ khác nhau: đường ảnh của codex (khung khai
// token của ảnh, bản ghi khai token của model chữ đứng sau), hay bản ghi của lượt gọi
// trước đó trong cùng request, còn bản ghi của lượt đã phục vụ thì chưa tới.
//
// Sau đó bản ghi phải GIẢI THÍCH ĐƯỢC khung:
//
//	tổng bằng nhau    cùng một lượng token, chỉ khác cách chia;
//	bản ghi lớn hơn   khung thiếu một phần;
//	bản ghi nhỏ hơn   chỉ khi phần chênh đúng bằng phần đệm ghi, tức khung đã
//	                  cộng nó hai lần (máy chủ trước 8.1.2 trừ đệm đọc mà quên
//	                  trừ đệm ghi khi dịch sang Claude).
//
// Ngoài ba ca ấy khung giữ nguyên. Đã phân xử thì chiều vào bằng ĐÚNG tổng của
// bản ghi, không bao giờ hơn.
//
// Bản ghi chia ÍT chi tiết hơn khung thì phần chia của khung giữ nguyên. Đệm ghi
// được so riêng, còn đệm đọc so chung với nó, vì có khung gọi cả hai bằng một
// tên (cachedContentTokenCount) nhưng không khung nào gọi phần đọc là phần ghi.
func (s *Shape) takeHostInput(h Shape, outputClaimed bool) string {
	if outputClaimed && h.Output+h.Reasoning != s.Output+s.Reasoning {
		return ""
	}
	khung, máy := s.input(), h.input()
	đủChiTiết := h.CacheWrite >= s.CacheWrite &&
		h.CacheRead+h.CacheWrite >= s.CacheRead+s.CacheWrite
	switch {
	case máy == khung:
		if !đủChiTiết || (h.CacheRead == s.CacheRead && h.CacheWrite == s.CacheWrite) {
			return ""
		}
		s.setInput(h)
		return NoteHostSplit
	case máy > khung:
		if !đủChiTiết {
			// Mọi dòng thiếu đo được đều thiếu đúng phần vào tươi.
			h.UncachedInput = máy - s.CacheRead - s.CacheWrite
			h.CacheRead, h.CacheWrite = s.CacheRead, s.CacheWrite
		}
		s.setInput(h)
		return fmt.Sprintf("%s (%d so với %d)", NoteHostInput, máy, khung)
	case khung-máy == s.CacheWrite && s.UncachedInput >= s.CacheWrite &&
		h.CacheRead == s.CacheRead && (h.CacheWrite == s.CacheWrite || h.CacheWrite == 0):
		h.UncachedInput = s.UncachedInput - s.CacheWrite
		h.CacheWrite = s.CacheWrite
		s.setInput(h)
		return NoteHostDouble
	}
	return ""
}

// JoinNote nối hai ghi chú của dòng chốt bằng dấu chấm phẩy.
func JoinNote(a, b string) string {
	switch {
	case a == "":
		return b
	case b == "":
		return a
	}
	return a + "; " + b
}
