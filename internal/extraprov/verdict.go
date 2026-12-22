package extraprov

import (
	"net/http"
	"slices"
	"time"
)

// Verdict nói một câu trả lời của nhà cung cấp là chuyện của AI. Bốn đường API bổ sung
// dùng chung một luật, cả lúc gọi thử lẫn lúc phục vụ khách:
//
//	lỗi của KHOÁ không nói gì về model: khoá nghỉ, model vẫn chạy bằng khoá khác;
//	lỗi của KHÁCH không nói gì về khoá lẫn model: không khoá nào nghỉ, không model nào tắt.
type Verdict int

const (
	// VerdictOK: câu trả lời dùng được.
	VerdictOK Verdict = iota
	// VerdictTransient: quá tải, hết hạn mức tạm thời, lỗi mạng, câu trả lời hỏng khuôn.
	VerdictTransient
	// VerdictCredential: khoá sai, bị thu quyền, hết tiền.
	VerdictCredential
	// VerdictModel: khoá này không gọi được model ấy. Khoá khác thì có khi được.
	VerdictModel
	// VerdictClient: lỗi của chính request, khoá nào cũng sẽ trả đúng như vậy.
	VerdictClient
	// VerdictUnclear: không quy được cho ai. Thử khoá khác, không cho khoá nghỉ, không
	// ghi gì về model.
	VerdictUnclear
)

// VerdictOf phân loại một mã HTTP. ok là câu trả lời dùng được. pointsAway là request của
// khách trỏ tới một tệp nằm chỗ khác: khi ấy 403 và 404 có khi nói về tệp chứ không về
// khoá hay model.
func VerdictOf(status int, ok, pointsAway bool) Verdict {
	switch {
	case ok:
		return VerdictOK
	case status < http.StatusBadRequest, status == http.StatusTooManyRequests,
		status == http.StatusRequestTimeout, status >= http.StatusInternalServerError:
		return VerdictTransient
	case pointsAway && (status == http.StatusForbidden || status == http.StatusNotFound):
		return VerdictUnclear
	case status == http.StatusUnauthorized, status == http.StatusPaymentRequired, status == http.StatusForbidden:
		return VerdictCredential
	case status == http.StatusNotFound, status == http.StatusMethodNotAllowed:
		return VerdictModel
	}
	return VerdictClient
}

// Answer là câu trả lời của một giao thức.
type Answer struct {
	Status  int
	Verdict Verdict
}

// Overall gộp kết quả của MỘT khoá qua nhiều giao thức thành một, và trả vị trí của kết
// quả đại diện. probe là lượt gọi thử: request là của plugin nên không có lỗi của khách.
//
// Một giao thức nhận khoá rồi chê request (400) thì các đường sau nó chỉ là đường đoán:
// 404 hay 401 của chúng không nói gì thêm. Hai trường hợp không kết luận được:
//
//   - đường đoán còn bận (429, 5xx, không phải 200 hỏng khuôn): có nhà đặt model này ở
//     đúng đường ấy và trả 400 ở mọi đường khác;
//   - 404 rồi mới 400: hoặc 404 là đường sai còn 400 là lỗi của khách, hoặc khoá này
//     không có model còn 400 là câu "không có đường này".
func Overall(answers []Answer, probe bool) (int, Verdict) {
	first := func(want ...Verdict) int {
		return slices.IndexFunc(answers, func(a Answer) bool { return slices.Contains(want, a.Verdict) })
	}
	if i := first(VerdictOK); i >= 0 {
		return i, VerdictOK
	}
	if client := first(VerdictClient); client >= 0 {
		busy := slices.IndexFunc(answers, func(a Answer) bool {
			return a.Verdict == VerdictUnclear || a.Verdict == VerdictTransient && a.Status != http.StatusOK
		})
		model := first(VerdictModel)
		switch {
		case busy >= 0:
			return busy, VerdictUnclear
		case model < 0 || model > client:
			return client, VerdictClient
		case probe:
			return client, VerdictModel
		}
		return client, VerdictUnclear
	}
	for _, i := range []int{first(VerdictTransient, VerdictUnclear), first(VerdictCredential)} {
		if i >= 0 {
			return i, answers[i].Verdict
		}
	}
	return 0, VerdictModel
}

// Thời gian nghỉ của một khoá.
const (
	restShort      = 30 * time.Second
	restRateLimit  = time.Minute
	restCredential = 10 * time.Minute
)

// RestFor là thời gian khoá nghỉ sau một câu trả lời hỏng, 0 là không nghỉ. lastAwake là
// khoá này đang là khoá duy nhất còn thức của model.
//
// 401 và 402 nói chắc về khoá. 403 thì không: có nhà trả nó cho nội dung bị chặn. Khoá
// cuối cùng mà nghỉ lâu vì một 403 như vậy là một khách làm mọi khách mất model.
func RestFor(v Verdict, status int, retryAfter time.Duration, lastAwake bool) time.Duration {
	switch {
	case v == VerdictCredential && status == http.StatusForbidden && lastAwake:
		return restShort
	case v == VerdictCredential:
		return restCredential
	case v != VerdictTransient:
		return 0
	case retryAfter > 0:
		return min(retryAfter, restCredential)
	case status == http.StatusTooManyRequests:
		return restRateLimit
	}
	return restShort
}
