package outcome

import (
	"encoding/json"
	"sort"
)

// Label là chữ hiển thị cho một mã lỗi.
//
// Bảng dịch nằm ở tầng Go, không nằm trong tệp giao diện. Bản trước có HAI bảng
// dịch viết tay, một cho trang quản trị và một cho trang người dùng, và chúng
// lệch nhau: ba mã chỉ có ở bảng thứ nhất nên trang người dùng in ra nguyên
// chuỗi tiếng Anh. Ở đây một bảng duy nhất, và nó được nhúng vào cả hai trang
// lúc phục vụ.
type Label struct {
	// Short là chữ trên huy hiệu ở bảng danh sách. Ngắn, không quá 15 ký tự.
	Short string `json:"short"`
	// Long là chữ đầy đủ ở màn hình chi tiết.
	Long string `json:"long"`
	// Why giải thích nguyên nhân cho người vận hành. Rỗng khi mã đã tự rõ.
	Why string `json:"why"`
	// Tone quyết định màu: warn là chuyện của người dùng hoặc hạn mức, error là
	// chuyện của nhà cung cấp, muted là chuyện bình thường.
	Tone string `json:"tone"`
	// Billed cho biết mã này CÓ trừ tiền hay không. Chỉ một mã có.
	Billed bool `json:"billed"`
}

var labels = map[Code]Label{
	CodeKeyDisabled:     {"Key đã tắt", "Key đã bị tắt", "", "warn", false},
	CodeKeyExpired:      {"Key hết hạn", "Key đã hết hạn", "", "warn", false},
	CodeUserBlocked:     {"Tài khoản khoá", "Tài khoản bị khoá", "", "warn", false},
	CodeModelNotAllowed: {"Model bị chặn", "Model không nằm trong danh sách cho phép của key", "", "warn", false},
	CodeModelNotServed: {"Không phục vụ", "Máy chủ không phục vụ model này",
		"Không nhà cung cấp nào đang bật model này.", "warn", false},
	CodeIPNotAllowed: {"IP bị chặn", "Địa chỉ gọi không nằm trong danh sách cho phép", "", "warn", false},
	CodeRateLimited:  {"Gọi quá nhanh", "Vượt số lượt cho phép mỗi phút", "", "warn", false},
	CodeQuotaExhausted: {"Hết hạn mức", "Đã dùng hết hạn mức của key",
		"Mọi gói gắn vào key đều đã cạn, và key không cho tính tiếp vào ví.", "warn", false},
	CodeInsufficientBalance: {"Ví không đủ", "Số dư ví không đủ để nhận yêu cầu", "", "warn", false},
	// Mã này không còn được sinh ra: hệ đã chuyển sang PHỤC VỤ MIỄN PHÍ model
	// chưa có giá thay vì chặn. Nhãn phải nói đúng chuyện đã xảy ra, vì 7 hàng
	// cũ trên hệ thật vẫn mang mã này và người vận hành đọc log cũ sẽ hiểu sai.
	CodeModelUnpriced: {"Chưa có giá", "Model chưa có giá, đã bị chặn (hành vi cũ)",
		"Hệ từng từ chối khi chưa biết tính tiền thế nào. Nay nó phục vụ miễn phí" +
			" và ghi vào màn hình bảng giá, nên mã này chỉ còn trong log cũ.", "warn", false},
	CodeAccountingUnavailable: {"Lỗi hệ thống", "Không kiểm được hạn mức",
		"Không đọc được sổ hạn mức nên từ chối, thay vì phục vụ mà không tính tiền.", "error", false},

	CodeProviderNotAllowed: {"NCC bị chặn", "Nhà cung cấp không nằm trong danh sách cho phép", "", "warn", false},
	CodeBindingUnavailable: {"Hết credential", "Không credential nào được gán còn dùng được", "", "error", false},
	CodeAllowedUnavailable: {"Credential nghỉ", "Mọi credential key được phép dùng đều đang không dùng được",
		"Danh sách cho phép của key vẫn trỏ tới credential có thật, nhưng lúc này máy chủ" +
			" không đưa ra cái nào: chúng đang nghỉ, hết hạn mức hoặc bị tắt.", "error", false},

	CodePackageNoCredential: {"Gói hết nguồn", "Gói không còn credential nào dùng được",
		"Gói vẫn còn hạn mức, nhưng mọi credential nó cho phép đều đã mất khỏi" +
			" danh mục hoặc đã chạm trần của chính gói.", "error", false},
	CodePackageModelNotAllowed: {"Gói chặn model", "Model không nằm trong danh sách của gói",
		"Đây là gate của gói, không phải của key: key có thể cho phép model này" +
			" mà gói đang trả tiền thì không.", "warn", false},
	CodePackageScopeEmpty: {"Gói hết nguồn", "Không ứng viên nào thuộc phạm vi của gói",
		"Cổng nhận đã chọn gói, nhưng tới lúc chọn credential thì máy chủ không" +
			" đưa ra ứng viên nào của gói ấy. Hạn mức đã giữ được hoàn lại.", "error", false},

	CodeSourceCapReached: {"Nguồn chạm trần", "Mọi credential dùng được đều đã chạm trần trên nguồn",
		"Trần trên nguồn là sức chứa của chính credential hoặc cả nhà cung cấp, tính" +
			" chung cho mọi key. Nâng trần hoặc chờ cửa sổ trượt nhả bớt.", "error", false},

	CodeInterruptedAfterOutput: {"Stream canceled", "Luồng đứt sau khi đã có đầu ra",
		"Luồng đã trả chữ, suy luận hoặc lệnh gọi công cụ rồi đứt trước khung usage" +
			" cuối. Phần đã trả vẫn tính, theo lời khai nếu có, không thì theo số tự đếm.", "warn", true},
	CodeClientCanceled:      {"Đã huỷ", "Người gọi đóng kết nối trước khi có kết quả", "", "muted", false},
	CodeUpstreamRateLimited: {"NCC quá tải", "Nhà cung cấp chặn vì gọi quá nhanh", "", "error", false},
	CodeUpstreamAuth:        {"NCC từ chối", "Nhà cung cấp từ chối credential", "", "error", false},
	CodeUpstreamTimeout:     {"Quá thời gian", "Nhà cung cấp không trả lời kịp", "", "error", false},
	CodeUpstreamOverloaded:  {"NCC quá tải", "Nhà cung cấp đang quá tải", "", "error", false},
	CodeUpstreamError:       {"NCC lỗi", "Nhà cung cấp báo lỗi", "", "error", false},
	CodeUpstreamRejected:    {"NCC từ chối", "Nhà cung cấp từ chối yêu cầu", "", "error", false},
	CodeNoOutput: {"Trả rỗng", "Nhà cung cấp kết thúc lượt mà không trả khối nội dung nào",
		"Luồng kết thúc bình thường nhưng không có chữ, suy luận hay lệnh gọi công cụ" +
			" nào, nên trình khách không nhận được gì và lượt này không thu.", "error", false},
	CodePluginRestarted: {"Khởi động lại", "Tiến trình khởi động lại giữa chừng",
		"Yêu cầu đang chạy khi tiến trình dừng, nên được đóng lại và hoàn hạn mức.", "muted", false},
}

// LabelOf trả chữ hiển thị của một mã.
func LabelOf(code Code) (Label, bool) {
	l, ok := labels[code]
	return l, ok
}

// AllCodes trả mọi mã đã khai, sắp theo thứ tự chữ cái.
func AllCodes() []Code {
	out := make([]Code, 0, len(labels))
	for c := range labels {
		out = append(out, c)
	}
	sort.Slice(out, func(i, j int) bool { return out[i] < out[j] })
	return out
}

// LabelsJSON trả bảng dịch dưới dạng JSON để nhúng vào trang.
//
// Một nguồn cho cả trang quản trị lẫn trang người dùng: bản trước có hai bảng
// viết tay lệch nhau, nên cùng một mã hiện hai chữ khác nhau, và ba mã không có
// trong bảng thứ hai thì in ra chuỗi tiếng Anh thô.
func LabelsJSON() []byte {
	out := make(map[string]Label, len(labels))
	for c, l := range labels {
		out[string(c)] = l
	}
	raw, _ := json.Marshal(out)
	return raw
}
