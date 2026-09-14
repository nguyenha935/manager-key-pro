package plans

import "fmt"

// CHU KỲ CỦA GÓI HỒI THEO THỜI GIAN, TÍNH CHỨ KHÔNG NHỚ.
//
// Bản trước lưu cửa sổ đang chạy thành hai cột cycle_start và cycle_end, và một
// hàm riêng phải chạy để đẩy chúng tới. Ai quên gọi hàm đó trước khi đọc thì
// một gói vừa qua ranh giới bị coi là cạn sạch. Đường quản trị có gọi, đường
// request thì không, nên đo được 57 lần từ chối oan trên cả ba key dùng gói
// chu kỳ, mỗi lần đều nằm ngay sau một ranh giới.
//
// Ở đây cửa sổ đang chạy là một HÀM THUẦN của (mốc neo, độ dài, bây giờ). Nó
// không thể cũ, vì không có gì được nhớ. Phần đã dùng vẫn lưu thành số cho rẻ,
// nhưng nó mang theo NHÃN chu kỳ của chính nó: nhãn cũ hơn cửa sổ đang chạy thì
// phần đã dùng hiệu lực là 0, bất kể con số lưu là bao nhiêu.
//
// Nhờ vậy phép làm mới tụt xuống thành việc dọn dẹp. Quên chạy nó thì số liệu
// hiển thị cũ đi một nhịp, chứ không ai bị từ chối oan.

// CycleWindowMs đổi độ dài cửa sổ ra mili giây. Trả 0 khi dòng không có chu kỳ.
func CycleWindowMs(windowHours int64) int64 {
	if windowHours <= 0 {
		return 0
	}
	return windowHours * 3600_000
}

// CurrentCycleStart trả mốc mở cửa sổ đang chạy tại thời điểm now.
//
// anchor là một mốc mở cửa sổ bất kỳ đã biết, không cần là mốc đầu tiên: mọi
// mốc mở đều cách nhau đúng một bội số của độ dài cửa sổ, nên phép chia lấy
// nguyên đưa về cùng một đáp án.
//
// Dòng không có chu kỳ trả về chính anchor, để người gọi không phải phân nhánh.
func CurrentCycleStart(anchor, windowHours, now int64) int64 {
	window := CycleWindowMs(windowHours)
	if window <= 0 || anchor <= 0 || now <= anchor {
		return anchor
	}
	return anchor + ((now-anchor)/window)*window
}

// CurrentCycleStart của một dòng cụ thể.
func (p KeyPackage) CurrentCycleStart(now int64) int64 {
	if p.QuotaMode != ModeRolling {
		return p.CycleStart
	}
	return CurrentCycleStart(p.CycleStart, p.WindowHours, now)
}

// CurrentCycleEnd trả mốc đóng cửa sổ đang chạy. Bằng 0 khi dòng không có chu kỳ.
func (p KeyPackage) CurrentCycleEnd(now int64) int64 {
	window := CycleWindowMs(p.WindowHours)
	if p.QuotaMode != ModeRolling || window <= 0 || p.CycleStart <= 0 {
		return 0
	}
	return p.CurrentCycleStart(now) + window
}

// EffectiveUsed là phần đã dùng THUỘC cửa sổ đang chạy.
//
// Đây là con số duy nhất được phép đem đi canh. Đọc thẳng UsedRaw là đọc một
// con số có thể thuộc về một cửa sổ đã đóng.
func (p KeyPackage) EffectiveUsed(now int64) int64 {
	if p.QuotaMode != ModeRolling || CycleWindowMs(p.WindowHours) <= 0 {
		return p.UsedRaw
	}
	if p.UsedCycle < p.CurrentCycleStart(now) {
		return 0
	}
	return p.UsedRaw
}

// ---------------------------------------------------------------- phía SQL
//
// Vài phép canh phải nằm TRONG câu cập nhật để hai request song song không cùng
// đẩy vượt trần. Chúng cần đúng phép tính trên, viết bằng SQL.

// sqlCycleStart là biểu thức tính mốc mở cửa sổ đang chạy của hàng key_packages
// đang được duyệt. Nó cần đúng MỘT tham số: mốc thời gian now.
const sqlCycleStart = `(CASE
	WHEN quota_mode <> 'rolling' OR window_hours <= 0 OR cycle_start <= 0 OR ? <= cycle_start
	THEN cycle_start
	ELSE cycle_start + ((? - cycle_start) / (window_hours * 3600000)) * (window_hours * 3600000)
END)`

// cycleStartArgs trả bộ tham số cho sqlCycleStart. Biểu thức hỏi now hai lần,
// nên gói lại để không nơi nào đếm nhầm số dấu hỏi.
func cycleStartArgs(now int64) []any { return []any{now, now} }

// sqlUsedEffective là phần đã dùng thuộc cửa sổ đang chạy, viết bằng SQL. Nó
// cần đúng bộ tham số của sqlCycleStart.
var sqlUsedEffective = fmt.Sprintf(
	`(CASE WHEN used_cycle < %s THEN 0 ELSE used_amount END)`, sqlCycleStart)

// usedEffectiveArgs trả bộ tham số cho sqlUsedEffective.
func usedEffectiveArgs(now int64) []any { return cycleStartArgs(now) }

// concat gom tham số truy vấn từ nhiều mẩu thành một lát phẳng.
//
// Nó tồn tại vì các biểu thức chu kỳ mang sẵn tham số của chúng, và ghép tay
// từng dấu hỏi là đúng loại lỗi không ai đọc ra được khi soi mã.
func concat(parts ...any) []any {
	out := make([]any, 0, len(parts)+4)
	for _, part := range parts {
		if many, ok := part.([]any); ok {
			out = append(out, many...)
			continue
		}
		out = append(out, part)
	}
	return out
}
