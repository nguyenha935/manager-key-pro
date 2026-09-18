// Package quota giữ hạn mức mà NHÀ CUNG CẤP công bố cho từng credential.
//
// Khác hẳn trần thủ công đã có. Trần thủ công là con số người vận hành tự đặt,
// và MKP tự đếm mức dùng của chính nó. Ở đây con số là của nhà cung cấp, nên
// nó biết cả phần đã tiêu qua đường khác: một credential dùng chung với máy
// khác, hay chính Cậu gọi tay, đều nằm trong con số ấy.
//
// Ba nguồn nạp cùng đổ vào MỘT khuôn:
//
//   - Chủ động: gọi API hạn mức của nhà cung cấp bằng access token của
//     credential. Chính xác nhất, nhưng tốn một lời gọi.
//   - Bị động: đọc tiêu đề phản hồi mà nhà cung cấp gửi kèm mỗi lượt. Không
//     tốn gì cả, nhưng chỉ vài nhà cung cấp gửi.
//   - Tại chỗ: đếm từ bảng chốt tiền của chính MKP, neo vào mốc làm mới của
//     lần đọc thật gần nhất. Chỉ dùng khi nhà cung cấp KHÔNG khai mức đã dùng.
package quota

import (
	"math"
	"strings"
	"time"
)

// Dimension là đại lượng của hạn mức. Nó PHẢI đi kèm con số.
//
// Hai nhà cung cấp cùng cho "phần trăm" mà không cùng nghĩa: codex cho phần
// trăm của gói thuê bao, còn tiêu đề của họ Anthropic cho phần trăm số LƯỢT
// GỌI còn lại trong một cửa sổ giờ. Gộp hai thứ vào một con số trần trụi là
// lặp lại đúng lỗi cột token vào từng gộp ba đơn giá làm một.
type Dimension string

const (
	// DimRequest: đơn vị là lượt gọi. kiro AGENTIC_REQUEST, tiêu đề
	// Anthropic-Ratelimit-Requests-*.
	DimRequest Dimension = "request"
	// DimToken: đơn vị là token.
	DimToken Dimension = "token"
	// DimPercent: nhà cung cấp CHỈ cho phần trăm, không cho mẫu số. codex,
	// antigravity. Không trừ tại chỗ được, vì không biết một lượt bằng bao
	// nhiêu phần trăm.
	DimPercent Dimension = "percent"
	// DimCurrency: số dư tiền, không phải hạn mức theo cửa sổ.
	DimCurrency Dimension = "currency"
)

// Observation là một lần đọc hạn mức của một credential.
//
// TRỐNG KHÁC VỚI SỐ KHÔNG, và đây là chỗ dễ sai nhất của cả gói này.
// RemainingPercent là con trỏ chứ không phải số: nil nghĩa là nhà cung cấp
// KHÔNG khai trường đó, còn 0 nghĩa là nhà cung cấp khai đã cạn. Lẫn hai thứ
// là chặn sạch mọi credential mà API im lặng.
//
// OmniRoute đã trả giá cho bài học này và đặt hẳn một cờ `fractionReported`
// trong khuôn của họ, với bình luận: "False means the API didn't include the
// field and the 0 value here is a sentinel, NOT a confirmed-exhausted state."
// Ở đây dùng con trỏ nil thay cho một cờ riêng, vì một cờ tách rời con số sớm
// muộn cũng lệch với con số.
type Observation struct {
	AuthID string
	// Scope là TÊN BỂ, không phải tên model. Rỗng là hạn mức của cả
	// credential; khác rỗng là tên bể mà nhà cung cấp tự đặt.
	//
	// Số đo trên dữ liệu thật ngày 2026-09-18, mọi giá trị đang có: rỗng,
	// "requests" (tiêu đề Anthropic), "primary" và "secondary" và "credits"
	// (codex), "CREDIT" (kiro), "3p-5h" và "3p-weekly" và "gemini-5h" và
	// "gemini-weekly" (antigravity). Đó là tên CỬA SỔ hoặc tên HỌ model, nên
	// KHÔNG có phép ghép nào từ scope sang model của một request mà không phải
	// đoán. Bản trước chú thích rằng khác rỗng là tên model; điều đó sai, và
	// một phép canh tin theo nó sẽ chặn oan hoặc cho qua oan mà không ai truy
	// được vì sao.
	Scope string

	// Used và Total chỉ có nghĩa khi Dimension là request hoặc token. Total
	// bằng 0 nghĩa là nhà cung cấp không cho mẫu số.
	Used  float64
	Total float64
	// RemainingPercent: nil là KHÔNG CÓ SỐ, xem bình luận của khuôn.
	RemainingPercent *float64
	Unlimited        bool

	Dimension Dimension
	// Source nói con số đến từ đâu: "probe:kiro", "header:codex", "local".
	// Giao diện phải hiện nó, để người vận hành phân biệt số nhà cung cấp khai
	// với số MKP tự suy.
	Source string

	// ResetAt là mốc hạn mức về đầy, theo milli giây. 0 là không có mốc.
	//
	// Nó là HẠN DÙNG của bản chụp này, không phải một TTL tự đặt. 9router chốt
	// như vậy và đó là cách đúng: nhà cung cấp biết chu kỳ của họ, ta không.
	ResetAt int64
	// ObservedAt là lúc đọc được con số, theo milli giây.
	ObservedAt int64
}

// PercentUsed trả phần trăm ĐÃ DÙNG, và false khi không có số.
//
// Đây là con số duy nhất trần quota_percent đem so, nên mọi nhà cung cấp phải
// quy về được nó. Ba đường vào:
//
//  1. Nhà cung cấp khai phần trăm còn lại: lấy 100 trừ đi.
//  2. Nhà cung cấp khai used và total tuyệt đối: một phép chia.
//  3. Không khai gì: không có số, và người gọi PHẢI coi là "chưa biết", không
//     được coi là 0 hay 100.
func (o Observation) PercentUsed() (float64, bool) {
	if o.Unlimited {
		return 0, true
	}
	if o.RemainingPercent != nil {
		return clampPercent(100 - *o.RemainingPercent), true
	}
	if o.Total > 0 {
		return clampPercent(o.Used / o.Total * 100), true
	}
	return 0, false
}

// Stale nói bản chụp đã hết hạn, tức đã qua mốc làm mới của nhà cung cấp.
//
// Bản chụp hết hạn KHÔNG được dùng để chặn: qua mốc reset thì hạn mức đã về
// đầy, nên một con số 100 phần trăm của kỳ trước mà vẫn chặn là chặn oan trọn
// một kỳ mới.
func (o Observation) Stale(now int64) bool {
	if o.ResetAt > 0 {
		return now >= o.ResetAt
	}
	// Không có mốc reset thì không biết chu kỳ, nên phải có một hạn trần để
	// một con số bỏ quên không chặn mãi. Hai mươi bốn giờ: dài hơn mọi cửa sổ
	// ngắn đã gặp (codex 5 giờ), ngắn hơn mọi cửa sổ dài (tuần, tháng), nên nó
	// chỉ cắt đúng những bản chụp thật sự bị bỏ rơi.
	return o.ObservedAt <= 0 || now-o.ObservedAt > int64(24*time.Hour/time.Millisecond)
}

// FromUsedTotal dựng một quan sát từ mức đã dùng và tổng hạn mức tuyệt đối.
//
// Đây là phép tính Cậu nói: không phải phần trăm thì tính phần trăm trên tổng
// số. OmniRoute gói đúng phép này thành createQuotaFromUsage, và gói ở đây
// cùng một chỗ để không nhà cung cấp nào tự chia lại theo cách riêng.
func FromUsedTotal(used, total float64, dim Dimension) Observation {
	out := Observation{Dimension: dim}
	if total <= 0 {
		// Không có mẫu số thì không có phần trăm. Giữ used lại để giao diện
		// vẫn hiện được con số thô.
		out.Used = math.Max(0, used)
		return out
	}
	out.Total = total
	out.Used = math.Min(math.Max(0, used), total)
	remaining := clampPercent((total - out.Used) / total * 100)
	out.RemainingPercent = &remaining
	return out
}

// FromRemainingPercent dựng một quan sát từ phần trăm còn lại nhà cung cấp
// khai thẳng, khi họ không cho mẫu số.
func FromRemainingPercent(remaining float64, dim Dimension) Observation {
	v := clampPercent(remaining)
	return Observation{RemainingPercent: &v, Dimension: dim}
}

// NoReading là quan sát "đã hỏi, nhà cung cấp không khai". Nó KHÁC với không
// hỏi, và khác với khai đã cạn.
func NoReading(dim Dimension) Observation { return Observation{Dimension: dim} }

func clampPercent(v float64) float64 {
	if math.IsNaN(v) || v < 0 {
		return 0
	}
	if v > 100 {
		return 100
	}
	return v
}

// ParseResetTime đọc mốc làm mới nhà cung cấp gửi, ra milli giây.
//
// Bốn dạng đã gặp thật, nên cả bốn phải đọc được: mốc RFC 3339, số giây từ
// 1970, số milli giây từ 1970, và chuỗi chỉ gồm chữ số của một trong hai dạng
// số ấy. Mốc bằng hoặc trước 1970 nghĩa là KHÔNG có lịch làm mới, không phải
// là một mốc đã qua.
func ParseResetTime(raw string) int64 {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return 0
	}
	if isAllDigits(raw) {
		n := parseInt64(raw)
		if n <= 0 {
			return 0
		}
		// Dưới 1e12 là giây; cùng ngưỡng hai bản tham khảo dùng.
		if n < 1e12 {
			return n * 1000
		}
		return n
	}
	at, err := time.Parse(time.RFC3339Nano, raw)
	if err != nil || at.UnixMilli() <= 0 {
		return 0
	}
	return at.UnixMilli()
}

// ResetAfterSeconds đổi "còn bao nhiêu giây nữa thì làm mới" thành một mốc.
func ResetAfterSeconds(seconds float64, now int64) int64 {
	if seconds <= 0 || now <= 0 {
		return 0
	}
	return now + int64(seconds*1000)
}

func isAllDigits(s string) bool {
	for _, c := range s {
		if c < '0' || c > '9' {
			return false
		}
	}
	return len(s) > 0
}

func parseInt64(s string) int64 {
	var out int64
	for _, c := range s {
		d := int64(c - '0')
		if out > (math.MaxInt64-d)/10 {
			return 0
		}
		out = out*10 + d
	}
	return out
}
