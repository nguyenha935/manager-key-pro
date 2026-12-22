package pricing

import (
	"fmt"
	"sort"
	"strings"

	"github.com/nguyenha935/manager-key-pro/internal/store"
)

// TỰ MAP GIÁ: khi không nguồn nào niêm yết một model, tìm model gần nhất CÙNG
// HỌ và CÙNG ĐỊNH DẠNG rồi trỏ về đó.
//
// Đây là phép đoán, và nó được phép tồn tại vì hai lẽ. Thứ nhất, đường tra giá
// chính vẫn không đoán một chữ nào: phép map này ghi ra một hàng trong bảng tên
// gọi khác, người vận hành nhìn thấy, sửa được, xoá được. Thứ hai, lựa chọn còn
// lại không phải là "tính đúng" mà là "phục vụ không công", nên câu hỏi thật là
// đoán gần hay không thu gì.
//
// Điều gói này KHÔNG làm là đoán âm thầm. Mọi phép map đều mang theo lý do đầy
// đủ, và cái giá của một phép đoán sai phải NHÌN THẤY ĐƯỢC.

// maxCoherentPool và maxCoherentSpread định nghĩa một hồ "đồng giá": đủ chật và
// đủ đều để chọn ai cũng không xê dịch tiền bao nhiêu.
//
// Việc của ngưỡng không phải đo độ giống, mà là chặn một lựa chọn vừa QUAN
// TRỌNG vừa sai. Hồ chật và đồng giá thì một tín hiệu tên yếu vẫn dùng được;
// hồ rộng thì phải đòi tín hiệu mạnh.
const (
	maxCoherentPool   = 8
	maxCoherentSpread = 4.0
)

// minStrongPrefix là độ dài tiền tố token chung đủ để nhận một phép map trong
// hồ bất kỳ: một token họ cộng ít nhất một token dẫn đầu nữa.
const minStrongPrefix = 2

// modelClasses là các từ chỉ HẠNG của một model trong dòng sản phẩm của nó.
//
// Hai tên mang hạng khác nhau là hai model khác giá, dù chung mọi token còn
// lại. Đo trên bảng giá thật ngày 2026-09-27: trong cùng một nguồn, 323 cặp tên
// chỉ khác nhau đúng một từ dưới đây thì 321 cặp khác giá, flash với pro chênh
// trung vị 4 lần. Bỏ "air" (1 trên 2 cặp cùng giá) và "ultra" (3 trên 9).
//
// Thiếu phép xét này, deepseek-v4.1-pro từng được map về deepseek-v4.1-flash vì
// chung ba token đầu, trong khi deepseek-v4-pro cùng hạng có sẵn giá.
var modelClasses = map[string]bool{
	"pro": true, "flash": true, "mini": true, "nano": true, "lite": true,
	"max": true, "plus": true, "turbo": true, "small": true, "large": true,
	"haiku": true, "sonnet": true, "opus": true,
}

// classConflict cho biết hai tên đều mang hạng mà hạng khác nhau.
//
// Tên không mang hạng nào thì không lệch với ai: "qwen-image" là bản gốc của
// "qwen-image-3.0-pro" chứ không phải một hạng khác của nó.
func classConflict(a, b []string) bool {
	ca, cb := classesOf(a), classesOf(b)
	return ca != "" && cb != "" && ca != cb
}

func classesOf(tokens []string) string {
	var out []string
	for _, t := range tokens {
		if modelClasses[t] {
			out = append(out, t)
		}
	}
	sort.Strings(out)
	return strings.Join(out, ",")
}

// AutoMatch là một phép map kèm TRỌN lý do, để màn hình giải thích được và
// người vận hành phán xét được mà không phải chạy lại thuật toán trong đầu.
type AutoMatch struct {
	// Model là tên chưa có giá, đã chuẩn hoá.
	Model string `json:"model"`
	// Target là tên đích đã có giá.
	Target string `json:"target"`
	Family string `json:"family"`
	Format Format `json:"format"`
	// PoolSize là số ứng viên cùng họ và cùng định dạng.
	PoolSize int `json:"pool_size"`
	// Spread là tỷ lệ giữa giá ra cao nhất và thấp nhất trong hồ. Bằng 1 nghĩa
	// là mọi ứng viên cùng giá, tức chọn ai cũng như nhau.
	Spread float64 `json:"spread"`
	// Prefix, Shared, LengthGap là ba điểm đã chấm, giữ lại để tranh luận được
	// về một phép map cụ thể.
	Prefix    int `json:"prefix"`
	Shared    int `json:"shared"`
	LengthGap int `json:"length_gap"`
}

// Reason viết lý do thành một câu đọc được.
func (m AutoMatch) Reason() string {
	return fmt.Sprintf("họ %s, định dạng %s, %d ứng viên, chênh %.2g lần, khớp %d token đầu",
		m.Family, m.Format, m.PoolSize, m.Spread, m.Prefix)
}

// matchTokens cắt tên thành token để CHẤM ĐIỂM, khác nameTokens ở một điểm:
// dấu chấm được coi như dấu gạch.
//
// Không có phép đổi này thì "gemini-3.1-pro" và "gemini-3-1-pro" chỉ khớp được
// một token đầu, trong khi chúng là hai cách viết của cùng một tên. Bảng giá
// thật mang cả hai dạng.
func matchTokens(model string) []string {
	return nameTokens(strings.ReplaceAll(model, ".", "-"))
}

// candidate là một ứng viên đã biết giá.
type candidate struct {
	name   string
	tokens []string
	// output là giá token ra, đơn vị micro cho một triệu token. Dùng để đo độ
	// trải của hồ và để phá hoà.
	output float64
}

// Pool là tập tên đã có giá, nạp một lần rồi dùng cho nhiều lượt map.
//
// Nạp một lần là chuyện bắt buộc về chi phí: lượt quét hỏi cho hàng chục model,
// và mỗi lượt hỏi mà quét lại cả bảng giá thì phép quét thành phép nhân.
type Pool struct {
	names []string
}

// LoadPool đọc mọi tên có mặt trong bảng giá.
//
// Tên được bỏ tiền tố nhà bán lại nhưng GIỮ hậu tố tầng, vì tên giữ hậu tố mới
// là tên thật sự có hàng giá; phép cắt tầng chỉ dùng lúc nhận họ và định dạng.
func LoadPool(db *store.DB) (Pool, error) {
	rows, errQuery := db.SQL().Query(`
		SELECT DISTINCT model FROM pricing_base
		 UNION
		SELECT model FROM pricing WHERE origin = 'admin'`)
	if errQuery != nil {
		return Pool{}, fmt.Errorf("đọc tên trong bảng giá: %w", errQuery)
	}
	defer func() { _ = rows.Close() }()

	seen := map[string]bool{}
	out := make([]string, 0, 3000)
	for rows.Next() {
		var model string
		if errScan := rows.Scan(&model); errScan != nil {
			return Pool{}, fmt.Errorf("đọc hàng tên model: %w", errScan)
		}
		name := trimReseller(model)
		if name == "" || seen[name] {
			continue
		}
		seen[name] = true
		out = append(out, name)
	}
	if errRows := rows.Err(); errRows != nil {
		return Pool{}, fmt.Errorf("duyệt tên model: %w", errRows)
	}
	sort.Strings(out)
	return Pool{names: out}, nil
}

// trimReseller bỏ phần trước dấu gạch chéo cuối cùng.
func trimReseller(model string) string {
	name := Canonical(model)
	if i := strings.LastIndexByte(name, '/'); i >= 0 {
		name = name[i+1:]
	}
	return strings.Trim(name, "-")
}

// candidateRate đọc giá của một ứng viên mà KHÔNG đi qua bảng tên gọi khác.
//
// Bỏ qua alias là có chủ đích: hồ ứng viên phải là các model có giá THẬT, và
// một ứng viên mà giá của nó lại đến từ một phép map tự động khác sẽ dựng nên
// chuỗi đoán nối đoán. Nó cũng loại hẳn khả năng hai hàng auto trỏ vòng nhau.
//
// Hàng admin chỉ sửa vài ô mà không có giá nền thì chưa có giá, nên không làm
// ứng viên: trỏ một model về nó là để model ấy phục vụ miễn phí.
func candidateRate(db *store.DB, name string) (Rate, bool) {
	p, ok := ownPrice(db.SQL(), name)
	return p.Rate, ok
}

// AutoMatchFor tìm model đã có giá gần nhất với một model chưa có giá.
//
// ok bằng false nghĩa là không ứng viên nào đủ an toàn, và người gọi nên để
// model đó đi đường miễn phí.
func AutoMatchFor(db *store.DB, model string) (AutoMatch, bool, error) {
	pool, err := LoadPool(db)
	if err != nil {
		return AutoMatch{}, false, err
	}
	match, ok := AutoMatchIn(db, pool, model)
	return match, ok, nil
}

// AutoMatchIn là AutoMatchFor trên một hồ đã nạp sẵn.
func AutoMatchIn(db *store.DB, pool Pool, model string) (AutoMatch, bool) {
	want := Canonical(model)
	if want == "" {
		return AutoMatch{}, false
	}
	family, format := FamilyOf(want), FormatOf(want)
	if family == "" {
		return AutoMatch{}, false
	}
	wantTokens := matchTokens(want)
	self := trimReseller(want)

	list := make([]candidate, 0, 16)
	for _, name := range pool.names {
		// Chỉ bỏ ĐÚNG tên ấy. Tên khác ở hậu tố tầng (kimi-k9 và kimi-k9-thinking) là
		// ứng viên gần nhất, không phải chính nó.
		if name == self {
			continue
		}
		if FamilyOf(name) != family || FormatOf(name) != format {
			continue
		}
		rate, ok := candidateRate(db, name)
		if !ok {
			continue
		}
		list = append(list, candidate{name: name, tokens: matchTokens(name), output: rate.OutputPerMtok})
	}
	if len(list) == 0 {
		return AutoMatch{}, false
	}

	// Ứng viên CÙNG HẠNG được xét trước. Chỉ khi không ứng viên cùng hạng nào đủ
	// an toàn mới xét cả ứng viên lệch hạng như trước, vì đoán lệch hạng vẫn gần
	// hơn phục vụ không công; nhờ vậy phép xét hạng không bao giờ đẩy một model
	// đang map được sang đường miễn phí.
	sameClass, overall := -1, -1
	for i := range list {
		if overall < 0 || compareCandidates(list[i], list[overall], wantTokens) {
			overall = i
		}
		if classConflict(wantTokens, list[i].tokens) {
			continue
		}
		if sameClass < 0 || compareCandidates(list[i], list[sameClass], wantTokens) {
			sameClass = i
		}
	}
	spread := spreadOf(list)
	for _, i := range []int{sameClass, overall} {
		if i < 0 {
			continue
		}
		winner := list[i]
		match := AutoMatch{
			Model: want, Target: winner.name, Family: family, Format: format,
			PoolSize: len(list), Spread: spread,
			Prefix:    commonPrefix(wantTokens, winner.tokens),
			Shared:    sharedTokens(wantTokens, winner.tokens),
			LengthGap: lengthGap(wantTokens, winner.tokens),
		}
		if match.Prefix >= minStrongPrefix {
			return match, true
		}
		if len(list) <= maxCoherentPool && match.Spread <= maxCoherentSpread {
			return match, true
		}
	}
	return AutoMatch{}, false
}

// compareCandidates trả true khi a hơn b.
//
// Ba điểm theo thứ tự, rồi hai vế phá hoà. Vế phá hoà cuối là thứ tự từ điển,
// và nó bắt buộc phải có: thiếu nó thì hai ứng viên bằng điểm bằng giá sẽ được
// chọn theo thứ tự duyệt, và cùng một cơ sở dữ liệu cho hai đáp án khác nhau ở
// hai lần chạy.
func compareCandidates(a, b candidate, want []string) bool {
	if pa, pb := commonPrefix(want, a.tokens), commonPrefix(want, b.tokens); pa != pb {
		return pa > pb
	}
	if sa, sb := sharedTokens(want, a.tokens), sharedTokens(want, b.tokens); sa != sb {
		return sa > sb
	}
	if ga, gb := lengthGap(want, a.tokens), lengthGap(want, b.tokens); ga != gb {
		return ga > gb
	}
	// Bằng điểm thì chọn GIÁ CAO HƠN.
	//
	// Quyết theo mức độ PHÁT HIỆN ĐƯỢC của sai số, không theo độ lớn của nó.
	// Thu thừa thì khách nhìn thấy số tiền và sẽ kêu, và hàng map nằm ngay trên
	// màn hình bảng giá để sửa. Thu thiếu thì không ai đi khiếu nại vì bị thu
	// ít, nên khoản lỗ chạy tới khi có người đối soát.
	if a.output != b.output {
		return a.output > b.output
	}
	return a.name < b.name
}

// commonPrefix đếm số token đầu khớp nhau.
func commonPrefix(a, b []string) int {
	n := 0
	for n < len(a) && n < len(b) && a[n] == b[n] {
		n++
	}
	return n
}

// sharedTokens đếm số token chung, không kể thứ tự.
func sharedTokens(a, b []string) int {
	inB := make(map[string]bool, len(b))
	for _, t := range b {
		inB[t] = true
	}
	n := 0
	for _, t := range a {
		if inB[t] {
			n++
		}
	}
	return n
}

// lengthGap trả số ÂM của chênh lệch số token, để so bằng phép lớn hơn như hai
// điểm kia.
func lengthGap(a, b []string) int {
	d := len(a) - len(b)
	if d < 0 {
		d = -d
	}
	return -d
}

// spreadOf đo độ trải giá ra của hồ: giá cao nhất chia giá thấp nhất.
//
// Ứng viên giá 0 không tham gia phép đo, vì chia cho 0 không nói gì và một model
// miễn phí không nói gì về độ trải của những model có giá.
func spreadOf(list []candidate) float64 {
	low, high := 0.0, 0.0
	for _, c := range list {
		if c.output <= 0 {
			continue
		}
		if low == 0 || c.output < low {
			low = c.output
		}
		if c.output > high {
			high = c.output
		}
	}
	if low == 0 {
		return 1
	}
	return high / low
}
