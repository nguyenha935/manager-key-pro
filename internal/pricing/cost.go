package pricing

import (
	"encoding/json"
	"math"

	"github.com/nguyenha935/manager-key-pro/internal/tokens"
)

// Cost tính tiền của một lượt, đơn vị micro-credit.
//
// Đây là phép nhân thẳng, không có nhánh rẽ nào. Sở dĩ được vậy là vì lớp token
// đã chia số liệu thành năm khoản KHÔNG chồng lấn trước khi tới đây, nên mỗi
// khoản chỉ việc nhân với đơn giá của nó. Bản trước để phép chia khoản nằm lẫn
// trong phép nhân giá, và đó là chỗ sinh ra ba công thức khác nhau ở ba nơi.
//
// Phần không phân loại được KHÔNG tính tiền: nó nằm trong Shape để nhìn thấy
// được, chứ không phải để thu.
func Cost(shape tokens.Shape, rate Rate, multiplier float64) int64 {
	if rate.Free {
		return 0
	}
	if rate.PerCallCredit > 0 {
		return roundMicro(rate.PerCallCredit * 1_000_000 * multiplier)
	}
	sum := perMtok(shape.UncachedInput, rate.InputPerMtok) +
		perMtok(shape.CacheRead, rate.CacheReadPerMtok) +
		perMtok(shape.CacheWrite, rate.CacheWritePerMtok) +
		perMtok(shape.Output, rate.OutputPerMtok) +
		perMtok(shape.Reasoning, rate.ReasoningPerMtok)
	return roundMicro(sum * multiplier)
}

func perMtok(tokenCount int64, ratePerMtok float64) float64 {
	if tokenCount <= 0 || ratePerMtok <= 0 {
		return 0
	}
	return float64(tokenCount) * ratePerMtok / 1_000_000
}

// roundMicro làm tròn LÊN.
//
// Một lượt có tính tiền mà ra 0 micro là một lượt miễn phí, và hàng nghìn lượt
// như vậy cộng lại vẫn là 0. Làm tròn lên giữ cho mọi lượt đã phục vụ đều để
// lại ít nhất một micro.
func roundMicro(v float64) int64 {
	if math.IsNaN(v) || math.IsInf(v, 0) || v <= 0 {
		return 0
	}
	n := int64(math.Ceil(v))
	if n < 1 {
		return 1
	}
	return n
}

// HoldAmount là số tiền hold lúc nhận request, khi hold bằng ví.
//
// Chưa gọi nhà cung cấp thì chưa biết sẽ tốn bao nhiêu, nên con số này là một
// phỏng đoán có chủ đích, và nó được hoàn lại đúng phần chênh ngay trong giao
// dịch chốt tiền. Nó chỉ cần đủ lớn để chặn người dùng hết tiền gọi liên tục.
//
// ĐÚNG MỘT HỆ SỐ, không hai. rate.HoldMultiplier đã là hệ số hiệu lực: hoặc
// con số model ấy đặt riêng, hoặc hệ số mặc định của cả hệ khi model không đặt.
// Bản trước có thêm một hệ số thứ hai ở trang khác nhân chồng lên, nên không ai
// đọc được con số cuối cùng từ một chỗ nào cả.
//
// BẰNG 0 NGHĨA LÀ KHÔNG HOLD, và đó là một lựa chọn hợp lệ chứ không phải một
// giá trị hỏng: người vận hành nào tin khách của mình thì thôi thu trước.
func HoldAmount(rate Rate) int64 {
	// Miễn phí thì không giữ một đồng nào. Thiếu vế này, một model miễn phí vẫn
	// giữ nửa credit của ví, và người số dư 0 — đúng nhóm hay chạm vào model
	// miễn phí nhất — vẫn bị chặn ngay ở cửa.
	if rate.Free || rate.HoldMultiplier <= 0 {
		return 0
	}
	if rate.PerCallCredit > 0 {
		return roundMicro(rate.PerCallCredit * 1_000_000 * rate.HoldMultiplier)
	}
	// Nửa credit nhân hệ số hiệu lực. Con số nền không phụ thuộc model vì phần
	// phụ thuộc model đã nằm trong hệ số.
	return roundMicro(500_000 * rate.HoldMultiplier)
}

// SettingHoldDefault là khoá cài đặt giữ hệ số hold MẶC ĐỊNH của cả hệ.
//
// Mặc định, không phải một hệ số thứ hai: model nào đặt riêng thì con số riêng
// ấy THAY nó, chứ không nhân chồng lên. Bản trước nhân chồng, nên một model đặt
// 2 trong khi hệ đặt 3 thật ra hold gấp 6, và không màn hình nào nói ra.
//
// Hằng này nằm ở gói giá chứ không ở gói lõi vì HAI gói cần nó: gói lõi để đọc
// giá trị lúc nhận request, và gói cổng quản trị để trả nó kèm bảng giá. Gói
// lõi nhập gói cổng, nên hằng không thể ở gói lõi mà không sinh vòng nhập.
const SettingHoldDefault = "hold_multiplier_default"

// DefaultHoldMultiplier là hệ số hold khi người vận hành chưa đặt gì.
//
// Bằng 1,5 vì đó là con số bản trước gán cứng cho mọi model ở đường tra giá
// nền. Giữ nguyên để bản nâng cấp không đổi một đồng hold nào: đo được bảng
// pricing chỉ có một hàng và hàng ấy cũng mang đúng 1,5.
const DefaultHoldMultiplier = 1.5

// TokenRatio là cặp tỷ lệ quy đổi ký tự sang token của một dòng chốt.
//
// Gói giá khai lại kiểu này thay vì nhập gói token, vì gói token nhập gói giá ở
// đường ngược lại. Chỉ hai con số, nên chép rẻ hơn là vòng nhập.
type TokenRatio struct {
	Input  float64 `json:"input,omitempty"`
	Output float64 `json:"output,omitempty"`
	Source string  `json:"source,omitempty"`
}

// Snapshot là ảnh chụp đơn giá đã dùng, cất vào hàng chốt tiền.
//
// Sửa bảng giá về sau không được làm đổi con số đã chốt, và phép tính đã chốt
// phải dựng lại được từ chính hàng đó. Vì vậy đơn giá được cất cùng, chứ không
// tra lại lúc đọc.
func Snapshot(r Resolved, multiplier float64, ratio TokenRatio) string {
	raw, err := json.Marshal(struct {
		Rate
		Model      string  `json:"model"`
		Matched    string  `json:"matched"`
		Origin     string  `json:"origin"`
		Revision   string  `json:"revision,omitempty"`
		Multiplier float64 `json:"multiplier"`
		// Tỷ lệ quy đổi ký tự sang token ĐÃ DÙNG cho dòng này. Nó đổi theo dữ
		// liệu của hệ, nên thiếu nó thì một dòng chốt cũ không dựng lại được
		// phép tính: đơn giá thì có ảnh chụp, còn số token thì không.
		TokenRatio TokenRatio `json:"token_ratio,omitempty"`
	}{r.Rate, r.Model, r.Matched, r.Origin, r.Revision, multiplier, ratio})
	if err != nil {
		return ""
	}
	return string(raw)
}

// ParseSnapshot đọc lại ảnh chụp đơn giá của một hàng đã chốt.
func ParseSnapshot(raw string) (Rate, bool) {
	if raw == "" {
		return Rate{}, false
	}
	var out struct {
		Rate
	}
	if err := json.Unmarshal([]byte(raw), &out); err != nil {
		return Rate{}, false
	}
	return out.Rate, true
}
