package policy

import "github.com/nguyenha935/manager-key-pro/internal/outcome"

// Verdict là câu trả lời của MỘT phép canh.
//
// VÌ SAO CÓ KIỂU NÀY. Trước đợt này mỗi phép canh trả một bộ bốn trần trụi
// (bool, Code, string, int) KHÔNG mang mã HTTP, và mã ấy được gán tay ở từng
// lời gọi bên ngoài gói. Hệ quả: muốn biết một mã lỗi ra HTTP nào thì phải đi
// đọc nơi gọi chứ không đọc được ở chỗ định nghĩa, và hai nơi gọi cùng một phép
// canh có thể gán hai mã khác nhau mà không ai thấy.
//
// Mã HTTP nay nằm ngay tại chỗ phép canh được khai, cùng với lý do của nó.
type Verdict struct {
	Allowed    bool
	Code       outcome.Code
	Message    string
	HTTPStatus int
	RetryAfter int
}

// Pass là câu trả lời cho qua.
func Pass() Verdict { return Verdict{Allowed: true} }

// Block dựng một lần chặn.
func Block(code outcome.Code, message string, status int) Verdict {
	return Verdict{Code: code, Message: message, HTTPStatus: status}
}

// GateInput là mọi thứ một phép canh được nhìn thấy.
//
// Thêm một kiểu giới hạn mới cần dữ liệu ngoài hàng key thì THÊM TRƯỜNG Ở ĐÂY,
// và đó là một trong ba chỗ phải sửa. Trước đợt này con số ấy là 11 tệp và 16
// tới 20 điểm sửa, vì phép canh, thứ tự, mã HTTP, và nhãn nằm rải bốn nơi.
type GateInput struct {
	Key           Key
	UserStatus    string
	UserMissing   bool
	UserReadError bool
	Model         string
	ResolvedModel string
	ClientIP      string
	IsCount       bool
	// Served trả (máy chủ có phục vụ, đã biết chắc chưa). Nil nghĩa chưa có
	// bằng chứng nào, và khi đó phép canh cho qua.
	Served func(string) (bool, bool)
}

// Gate là một phép canh đã đặt tên, kèm thứ tự và lý do nó đứng ở đó.
type Gate struct {
	Name string
	// SkipOnCount đánh dấu phép canh không áp cho lượt đếm token.
	SkipOnCount bool
	Check       func(GateInput) Verdict
}

// Gates là TOÀN BỘ cổng chặn của đường request, theo đúng thứ tự thi hành.
//
// Thứ tự không tuỳ ý. Trạng thái key đứng đầu vì nó rẻ nhất và dứt khoát nhất.
// Trạng thái chủ key ngay sau, vì một tài khoản bị cấm thì mọi key của nó phải
// im. Danh sách model đứng trước danh sách địa chỉ vì nó bắt được nhiều lỗi cấu
// hình hơn. Số lượt mỗi phút đứng CUỐI vì nó có tác dụng phụ: nó ghi nhận một
// lượt, nên chạy nó rồi mới chặn vì lý do khác là tính oan cho key.
//
// Thêm một kiểu giới hạn mới = một hàm canh + một dòng ở đây.
var Gates = []Gate{
	{Name: "trạng thái key", Check: func(in GateInput) Verdict {
		return CheckKeyStatus(in.Key, nowMillis())
	}},
	{Name: "trạng thái chủ key", Check: checkOwner},
	{Name: "model được phép", Check: func(in GateInput) Verdict {
		return CheckModel(in.Key, in.Model, in.ResolvedModel)
	}},
	{Name: "model máy chủ có phục vụ", Check: func(in GateInput) Verdict {
		return CheckModelServed(in.Model, in.ResolvedModel, in.Served)
	}},
	{Name: "địa chỉ được phép", Check: func(in GateInput) Verdict {
		return CheckIP(in.Key, in.ClientIP)
	}},
	{Name: "số lượt mỗi phút", SkipOnCount: true, Check: func(in GateInput) Verdict {
		return CheckRPM(in.Key)
	}},
}

// Decide chạy trọn chuỗi cổng và trả lần chặn ĐẦU TIÊN.
func Decide(in GateInput) Verdict {
	for _, gate := range Gates {
		if gate.SkipOnCount && in.IsCount {
			continue
		}
		if v := gate.Check(in); !v.Allowed {
			return v
		}
	}
	return Pass()
}

// checkOwner canh trạng thái chủ key.
//
// Lỗi đọc tạm thời thì CHO QUA: chặn ở đây biến một lần nghẽn cơ sở dữ liệu
// thành mất toàn bộ lưu lượng, mà trạng thái key thì vừa canh ở cổng trước.
// Chủ key KHÔNG TỒN TẠI thì chặn, vì đó không phải lỗi tạm thời.
func checkOwner(in GateInput) Verdict {
	if in.UserReadError {
		return Pass()
	}
	if in.UserMissing {
		return Block(outcome.CodeUserBlocked, "chủ key không còn tồn tại", 403)
	}
	return CheckUserStatus(in.UserStatus)
}
