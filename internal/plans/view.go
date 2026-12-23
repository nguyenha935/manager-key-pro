package plans

import (
	"fmt"

	"github.com/nguyenha935/manager-key-pro/internal/store"
)

// Bề mặt đọc của hạn mức. Đây là chỗ DUY NHẤT suy ra nhãn, tông màu và phần
// trăm đã dùng.
//
// Nó tồn tại vì trang quản trị và trang người dùng của bản trước mỗi bên giữ
// một bản sao của cùng phép suy đó, và hai bản sao trôi ra khỏi nhau: hai trang
// cạnh nhau nói hai điều về cùng một key. Suy một lần ở máy chủ cũng là thứ giữ
// cho không mẩu nào của phép suy này rơi vào JavaScript.
//
// Tông màu (success | warn | danger | muted) đi kèm mọi nhãn, để giao diện
// không bao giờ phải so khớp chữ: dịch một nhãn không được làm hỏng màu huy hiệu.

// Nhãn trạng thái của key.
const (
	StateActive            = "Đang dùng"
	StateSuspended         = "Tạm ngưng"
	StateRevoked           = "Đã thu hồi"
	StateExpired           = "Hết hạn"
	StateQuotaExhausted    = "Hết hạn mức"
	StateWaitingRenewal    = "Chờ gia hạn"
	StateNoPackage         = "Chưa có gói"
	StateInvalidAssignment = "Gán gói không hợp lệ"
)

// Nhãn trạng thái của một gói trong chuỗi dự phòng.
//
// Một key có nhiều gói thì tiêu chúng theo thứ tự, nên một gói mới chỉ đứng kế
// tiếp là gói DỰ BỊ — không phải một vấn đề, và nhất là không phải chuyện key
// hết hạn mức, thứ duy nhất mà lối nói một-gói của bản trước diễn đạt được.
//
// "Đang dùng", "Hết hạn mức" và "Chờ gia hạn" cố ý dùng lại đúng chữ của mức
// key: một gói đang trả tiền và một key đang chạy nói cùng một điều với người
// đọc, và cho chúng hai chuỗi riêng chỉ mời hai chuỗi đó trôi khỏi nhau.
const (
	PlanServing   = StateActive
	PlanStandby   = "Dự bị"
	PlanExhausted = StateQuotaExhausted
	PlanWaiting   = StateWaitingRenewal
	PlanDisabled  = "Đã tắt"
	// PlanExpired: gói đã qua hạn dùng. Bản trước gọi nó "Hết hạn mức", tức
	// bảo người đọc nạp thêm cho một gói mà nạp thêm không cứu được.
	PlanExpired = StateExpired

	// Một dòng có trần đúng bằng 0 thì không bao giờ đi qua được; nói "hết hạn
	// mức" sẽ khiến người đọc ngồi chờ một lần nạp thêm không giúp được gì.
	LineBlocked = "Bị chặn (hạn mức 0)"
	LineRemoved = "Đã bỏ"
)

// KeyFacts là phần vòng đời của key mà bề mặt đọc cần biết. Hạn mức không quyết
// được những điều này, nên chúng đi vào từ ngoài.
type KeyFacts struct {
	ID        string
	Status    string
	ExpiresAt int64 // -1 là không hết hạn
}

// LineView là một dòng hạn mức đã rút gọn về đúng thứ màn hình hiện.
type LineView struct {
	ID          string `json:"id"`
	Unit        string `json:"unit"`
	UnitLabel   string `json:"unit_label"`
	PeriodHours int64  `json:"period_hours"`
	PeriodLabel string `json:"period_label"`
	Total       *int64 `json:"total_amount"`
	Used        int64  `json:"used_amount"`
	Remaining   *int64 `json:"remaining"`
	Unlimited   bool   `json:"unlimited"`
	UsedPercent int    `json:"used_percent"`
	// Over là phần đã dùng VƯỢT trần, 0 khi chưa vượt. Cổng nhận cho chạy khi
	// dòng còn chỗ và lượt cuối được tính trọn, nên một dòng có thể vượt trần
	// đúng bằng phần của lượt cuối ấy. Màn hình nói ra con số thay vì giấu nó
	// sau thanh đo đã đầy.
	Over int64 `json:"over,omitempty"`
	// ScopeModels là phạm vi model của dòng; rỗng là mọi model.
	ScopeModels []string `json:"scope_models"`
	// ScopeRefs là phạm vi nguồn của dòng; rỗng là mọi nguồn.
	ScopeRefs []string `json:"scope_refs"`
	// Blocking đánh dấu dòng đang chặn gói này, tức trần nào chạm trước. Đúng
	// một dòng mang dấu đó khi gói đã cạn.
	Blocking    bool   `json:"blocking"`
	ReopensAt   int64  `json:"reopens_at,omitempty"`
	CycleStart  int64  `json:"cycle_start,omitempty"`
	CycleEnd    int64  `json:"cycle_end,omitempty"`
	ValidUntil  int64  `json:"valid_until,omitempty"`
	Status      string `json:"status"`
	StatusLabel string `json:"status_label"`
	StatusTone  string `json:"status_tone"`
}

// PlanView là một gói đang gắn vào key: kiểu tổng, chỗ đứng trong chuỗi dự
// phòng, và mọi dòng hạn mức bên trong.
type PlanView struct {
	GroupID   string `json:"group_id"`
	PackageID string `json:"package_id,omitempty"`
	// Label là tên gói người vận hành đọc được. Một mã nhóm không nói lên gì.
	Label     string `json:"label"`
	Mode      string `json:"mode"`
	ModeLabel string `json:"mode_label"`
	Priority  int    `json:"priority"`
	// Position là thứ hạng 1-based của gói trong chuỗi như đang hiện, để màn
	// hình nói được "gói 2/3" mà không phải tính lại thứ tự.
	Position int    `json:"position"`
	State    string `json:"state"`
	Tone     string `json:"tone"`
	// BlockedBy gọi tên dòng đã chặn gói này, rỗng khi gói còn chỗ.
	BlockedBy string     `json:"blocked_by,omitempty"`
	ReopensAt int64      `json:"reopens_at,omitempty"`
	Lines     []LineView `json:"lines"`
	CreatedAt int64      `json:"created_at,omitempty"`
	// ValidUntil là HẠN DÙNG của gói, vắng mặt khi gói không có hạn. Nó nằm ở
	// mức gói chứ không ở từng dòng, vì hết hạn là cả gói thôi phục vụ.
	ValidUntil int64 `json:"valid_until,omitempty"`

	// Retired: gói của dòng này đã NGỪNG BÁN. Nó KHÔNG có nghĩa dòng hết dùng
	// được — đó là điểm dễ hiểu sai nhất của cả vòng đời: ngừng bán là ngừng
	// bán, còn hạn mức thì vẫn phục vụ tới khi cạn. Màn hình làm xám để người
	// giữ key biết gói này không mua thêm được nữa.
	Retired bool `json:"retired"`
	// PurgeOnExhaust: admin đã xoá gói, và dòng này tự mất khi cạn.
	PurgeOnExhaust bool `json:"purge_on_exhaust"`

	// Models là gate model của GÓI (pkg_models trên grant): request do gói này
	// trả tiền phải khớp danh sách ấy, ngoài danh sách của key. Rỗng là gói
	// không giới hạn model.
	//
	// KHÔNG có RPM của gói ở đây: pkg_rpm được ghi lúc bán nhưng không gate nào
	// đọc nó. Trần số lượt mỗi phút có thật là của KEY (gói chỉ gieo nó vào key
	// lúc bán key mới), và màn hình không được hứa một giới hạn không có thật.
	Models []string `json:"models,omitempty"`
}

// View là toàn bộ phần hạn mức mà một màn hình hiện về một key.
type View struct {
	KeyID     string `json:"key_id"`
	Status    string `json:"status"`
	State     string `json:"state"`
	StateTone string `json:"state_tone"`
	ExpiresAt int64  `json:"expires_at"`
	// ServingPlan là gói sẽ trả cho request kế tiếp, rỗng khi không gói nào trả
	// được.
	ServingPlan string     `json:"serving_plan,omitempty"`
	Plans       []PlanView `json:"plans"`
}

// LineStatusLabel gọi tên trạng thái của một dòng.
func LineStatusLabel(line KeyPackage) string {
	switch line.Status {
	case StatusActive:
		if line.IsBlocked() {
			return LineBlocked
		}
		return StateActive
	case StatusExhausted:
		return StateQuotaExhausted
	case StatusExpired:
		return StateExpired
	case StatusAwaitingRenewal:
		return StateWaitingRenewal
	case StatusDisabled:
		return PlanDisabled
	case StatusRemoved:
		return LineRemoved
	default:
		return line.Status
	}
}

// Tone đổi một nhãn thành tông màu huy hiệu.
func Tone(label string) string {
	switch label {
	case StateActive: // trùng PlanServing
		return "success"
	case StateWaitingRenewal, StateSuspended, StateNoPackage, PlanStandby:
		return "warn"
	case StateRevoked, StateExpired, StateQuotaExhausted, StateInvalidAssignment, LineBlocked:
		return "danger"
	default:
		return "muted"
	}
}

// ModeLabel gọi tên một trong hai kiểu tổng.
//
// KHÔNG còn "Trọn đời": gói trọn đời vẫn có hạn dùng, nên chữ ấy đọc ra như
// gói dùng mãi, đúng chỗ người đọc nhầm (2026-10-05). Kiểu tổng chỉ nói hạn
// mức có đặt lại hay không.
func ModeLabel(mode string) string {
	switch mode {
	case ModeRolling:
		return "Đặt lại theo chu kỳ"
	case ModeLifetime:
		return "Hạn mức một lần"
	default:
		return mode
	}
}

// UnitLabel gọi tên đơn vị đo của một dòng.
//
// VIẾT HOA CHỮ ĐẦU, vì đây là chữ đứng một mình trên màn hình - tên của dòng
// hạn mức. Bản trước trả "credit" viết thường và nó hiện đúng như vậy trên cả
// hai trang; luật của dự án là mọi câu hiển thị viết hoa chữ đầu.
func UnitLabel(dimension string) string {
	switch dimension {
	case DimensionToken:
		return "Token"
	case DimensionRequest:
		return "Request"
	case DimensionCredit:
		return "Credit"
	default:
		return dimension
	}
}

// PeriodLabel gọi tên chu kỳ của một dòng. Chu kỳ rỗng không phải một giá trị
// còn thiếu: đó là dòng không có chu kỳ, hình dạng của một gói trọn đời.
//
// NÓI RÕ ĐÓ LÀ HẠN MỨC. Bản trước trả đúng "1 giờ", và trên màn hình nó đứng
// một mình dưới tên dòng nên không ai đọc ra nghĩa: một giờ cái gì. Cách nói
// của các nhà cung cấp là "5-hour limit" và "Weekly limit", tức con số luôn đi
// kèm chữ chỉ nó là một hạn mức.
//
// Và nói rõ đó là NHỊP ĐẶT LẠI: "Hạn mức 1 ngày" đứng một mình đọc ra như gói
// dùng được một ngày, trong khi thẻ gói không có chỗ nào ghi hạn dùng (người vận hành báo
// 2026-10-05). "Mỗi" là chữ tách hai nghĩa đó.
func PeriodLabel(hours int64) string {
	switch {
	case hours <= 0:
		return "Hạn mức cả gói"
	case hours%(24*30) == 0:
		return "Hạn mức mỗi " + soLan(hours/(24*30), "tháng")
	case hours%24 == 0:
		return "Hạn mức mỗi " + soLan(hours/24, "ngày")
	default:
		return "Hạn mức mỗi " + soLan(hours, "giờ")
	}
}

// soLan viết "ngày" cho 1 và "3 ngày" cho số lớn hơn: "mỗi 1 ngày" là cách nói
// không ai dùng.
func soLan(n int64, donVi string) string {
	if n == 1 {
		return donVi
	}
	return fmt.Sprintf("%d %s", n, donVi)
}

// toLineView suy các trường hiển thị của một dòng. Phần trăm đã dùng tính ở
// đây vì bốn chỗ khác nhau của bản trước cùng tính nó trong JavaScript, và cho
// ba câu trả lời khác nhau ở dòng không giới hạn.
func toLineView(line KeyPackage, now int64) LineView {
	// Màn hình đọc CỬA SỔ ĐANG CHẠY, không đọc hai cột đã lưu: quên dọn thì hai
	// cột ấy chỉ cũ đi một nhịp, còn con số người vận hành nhìn phải luôn nói về
	// cửa sổ thật.
	view := LineView{
		ID: line.ID, Unit: line.Dimension, UnitLabel: UnitLabel(line.Dimension),
		PeriodHours: line.WindowHours, PeriodLabel: PeriodLabel(line.WindowHours),
		Total: line.TotalAmount, Used: line.EffectiveUsed(now), Unlimited: line.IsUnlimited(),
		CycleStart: line.CurrentCycleStart(now), CycleEnd: line.CurrentCycleEnd(now),
		Status: line.Status, StatusLabel: LineStatusLabel(line),
		ScopeModels: line.ScopeModels,
		ScopeRefs:   line.ScopeRefs,
	}
	if line.ValidUntil > 0 {
		view.ValidUntil = line.ValidUntil
	}
	view.StatusTone = Tone(view.StatusLabel)
	if line.IsUnlimited() {
		// Dòng không giới hạn không có thanh nào để đầy; để phần trăm ở 0 là
		// thứ giữ cho thanh tiến trình khỏi vẽ một thanh đầy.
		return view
	}
	remaining := line.RemainingAt(now)
	view.Remaining = &remaining
	if total := *line.TotalAmount; total > 0 {
		percent := int(line.EffectiveUsed(now) * 100 / total)
		if percent > 100 {
			percent = 100
		}
		view.UsedPercent = percent
		if over := line.EffectiveUsed(now) - total; over > 0 {
			view.Over = over
		}
	} else {
		// Trần 0 là quy ước chặn hẳn, và nó đọc ra như một thanh đã đầy.
		view.UsedPercent = 100
	}
	if reopens := line.ReopensAt(now); reopens > 0 {
		view.ReopensAt = reopens
	}
	return view
}

// PlansAt đổi chuỗi nhóm thành chuỗi hiển thị, giữ nguyên thứ tự dự phòng.
//
// Các trạng thái ở đây là thứ làm cho một key nhiều gói đọc được: gói ĐẦU TIÊN
// còn chỗ là gói đang dùng, các gói còn chỗ phía sau là dự bị, và key chỉ hết
// hạn mức khi không gói nào phục vụ được. Đánh dấu một gói dự bị là có vấn đề
// chính là điều lối nói một-gói của bản trước đã làm, và nó khiến một key khoẻ
// mạnh trông như đang hỏng.
func PlansAt(groups []Group, now int64) []PlanView {
	out := make([]PlanView, 0, len(groups))
	servingFound := false
	for i, group := range groups {
		// Dòng đã tắt vẫn hiện, nhưng mọi phép suy trạng thái chỉ nhìn các dòng
		// đang canh request: cổng chặn không thấy dòng đã tắt thì nhãn cũng không.
		live := group.hiệuLực()
		plan := PlanView{
			GroupID: group.ID, PackageID: group.PackageID,
			Mode: group.QuotaMode, ModeLabel: ModeLabel(group.QuotaMode),
			Priority: group.Priority, Position: i + 1,
			Lines: make([]LineView, 0, len(group.Members)),
		}
		if deadline := live.Deadline(); deadline > 0 {
			plan.ValidUntil = deadline
		}
		if len(group.Members) > 0 {
			plan.CreatedAt = group.CreatedAt()
			if plan.Mode == "" {
				plan.Mode = group.Members[0].QuotaMode
				plan.ModeLabel = ModeLabel(plan.Mode)
			}
			// MỘT thành viên mang cờ là đủ: nhóm là một phép VÀ, cạn một dòng
			// là cả nhóm không phục vụ được, nên cả nhóm sẽ mất theo.
			for _, m := range group.Members {
				if m.PurgeOnExhaust {
					plan.PurgeOnExhaust = true
					break
				}
			}
			// Gate model nằm trên TỪNG thành viên và cổng gọi đòi mọi thành viên
			// cho qua. Các thành viên của một nhóm được cắt từ cùng một gói lúc
			// bán (nhóm gắn tay thì không có gate), nên danh sách của thành viên
			// đầu có khai là danh sách của cả nhóm.
			for _, m := range group.Members {
				if len(m.PkgModels) > 0 {
					plan.Models = m.PkgModels
					break
				}
			}
		}
		for _, member := range group.Members {
			if member.Status == StatusRemoved {
				continue
			}
			plan.Lines = append(plan.Lines, toLineView(member, now))
		}
		if len(plan.Lines) == 0 {
			continue
		}
		// Mọi dòng của gói đều đã tắt: gói không phục vụ, không chặn, và không
		// có gì để chờ. Nó còn trên màn hình chỉ để người vận hành bật lại.
		if len(live.Members) == 0 {
			plan.State = PlanDisabled
			plan.Tone = Tone(plan.State)
			out = append(out, plan)
			continue
		}

		// BẢN SUY, không phải bản của đường tính tiền: nhãn phải đúng kể cả
		// khi chưa ai chạy lượt dọn cột trạng thái. Lý do đầy đủ ở
		// Group.BlockingLineDerived.
		blocked := live.BlockingLineDerived(now)
		switch {
		case blocked == nil && !servingFound:
			plan.State = PlanServing
			servingFound = true
		case blocked == nil:
			plan.State = PlanStandby
		case live.ExpiredAt(now):
			// Hết hạn đứng trên mọi lý do khác: nạp thêm hay chờ chu kỳ kế đều
			// không cứu được, nên không dòng nào mang dấu "đang chặn" và không có
			// mốc "đặt lại" nào để hứa.
			plan.State = PlanExpired
		default:
			plan.State = PlanExhausted
			for at := range plan.Lines {
				if plan.Lines[at].ID == blocked.ID {
					plan.Lines[at].Blocking = true
					// Dấu giữa là dấu chấm giữa, không phải gạch chéo:
					// hai nhãn giờ là hai câu ("Credit", "Hạn mức 1 giờ") nên
					// gạch chéo đọc ra như một phép chia.
					plan.BlockedBy = fmt.Sprintf("%s · %s",
						plan.Lines[at].UnitLabel, plan.Lines[at].PeriodLabel)
				}
			}
			// "Chờ gia hạn" SUY RA, không đọc cột.
			//
			// Cột awaiting_renewal là dấu của một cửa sổ đã đóng, và nó nằm lại
			// tới khi có ai chạy lượt dọn; đọc nó là nói "chờ gia hạn" về một
			// dòng mà cổng vào cho qua ngay request đầu. Điều kiện thật là: dòng
			// hồi theo chu kỳ, có chu kỳ, và đã cạn trong cửa sổ ĐANG CHẠY — khi
			// đó nó thật sự đang chờ cửa sổ kế mở.
			if blocked.QuotaMode == ModeRolling && blocked.WindowHours > 0 &&
				!blocked.HasRoomAt(now) {
				plan.State = PlanWaiting
			}
			// Một dòng rolling không có chu kỳ thì không bao giờ làm mới được,
			// nên đó không phải gói đã cạn mà là gói bị gán sai, và chỉ admin gỡ
			// được. Nói "hết hạn mức" sẽ khiến chủ key ngồi chờ vô ích.
			if blocked.QuotaMode == ModeRolling && blocked.WindowHours <= 0 {
				plan.State = StateInvalidAssignment
			}
			if reopens := blocked.ReopensAt(now); reopens > 0 {
				plan.ReopensAt = reopens
			}
		}
		plan.Tone = Tone(plan.State)
		out = append(out, plan)
	}
	return out
}

// KeyState là nhãn duy nhất mô tả một key.
//
// Vòng đời của key thắng hạn mức: một key đã thu hồi là đã thu hồi, gói của nó
// nói gì không quan trọng. Sau đó mới tới chuỗi gói, và chỉ cần MỘT gói còn
// phục vụ được là key "Đang dùng" — đó cũng chính là ý nghĩa của dự phòng, nói
// ở tầng hiển thị.
func KeyState(key KeyFacts, plans []PlanView, now int64) string {
	switch key.Status {
	case "banned", "revoked":
		return StateRevoked
	case "disabled", "suspended":
		return StateSuspended
	case "expired":
		return StateExpired
	}
	if key.ExpiresAt > 0 && key.ExpiresAt <= now {
		return StateExpired
	}
	// Gói đã tắt hết dòng không canh gì: với cổng chặn nó như chưa gắn.
	hiệuLực := make([]PlanView, 0, len(plans))
	for _, plan := range plans {
		if plan.State != PlanDisabled {
			hiệuLực = append(hiệuLực, plan)
		}
	}
	plans = hiệuLực
	if len(plans) == 0 {
		return StateNoPackage
	}
	waiting := false
	invalid := false
	allExpired := true
	for _, plan := range plans {
		switch plan.State {
		case PlanServing, PlanStandby:
			return StateActive
		case PlanWaiting:
			waiting = true
		case StateInvalidAssignment:
			invalid = true
		}
		if plan.State != PlanExpired {
			allExpired = false
		}
	}
	// Mọi gói đều quá hạn dùng: "Hết hạn mức" sẽ bảo người đọc nạp thêm, mà nạp
	// thêm không mở lại được gói đã hết hạn.
	if allExpired {
		return StateExpired
	}
	// "Chờ gia hạn" đứng trên "gán sai": nếu trên key có thứ sẽ tự quay lại thì
	// đó là điều chủ key cần biết trước.
	if waiting {
		return StateWaitingRenewal
	}
	if invalid {
		return StateInvalidAssignment
	}
	return StateQuotaExhausted
}

// BuildView dựng trọn bề mặt đọc của một key.
//
// Chu kỳ được đẩy và trạng thái dẫn xuất được tính lại TRƯỚC, đúng thứ tự mà
// cổng chặn dùng trước khi nó quyết: một màn hình không bao giờ được nói "hết
// hạn mức" cho một cửa sổ đã quay vòng xong.
func BuildView(db *store.DB, key KeyFacts, now int64) (View, error) {
	if errRenew := RenewDue(db, key.ID, now); errRenew != nil {
		return View{}, fmt.Errorf("làm mới chu kỳ tới hạn: %w", errRenew)
	}
	if errMark := MarkStates(db, key.ID, now); errMark != nil {
		return View{}, fmt.Errorf("tính lại trạng thái: %w", errMark)
	}
	rows, errList := List(db, key.ID)
	if errList != nil {
		return View{}, fmt.Errorf("đọc chuỗi gói: %w", errList)
	}

	plans := PlansAt(GroupsForView(key.ID, rows), now)
	if errLabel := labelPlans(db, plans); errLabel != nil {
		return View{}, errLabel
	}
	view := View{
		KeyID: key.ID, Status: key.Status, ExpiresAt: key.ExpiresAt, Plans: plans,
	}
	for _, plan := range plans {
		if plan.State == PlanServing {
			view.ServingPlan = plan.GroupID
			break
		}
	}
	view.State = KeyState(key, plans, now)
	view.StateTone = Tone(view.State)
	return view, nil
}

// labelPlans gắn tên gói cho từng nhóm. Gói gắn tay (không từ danh mục) và gói
// đã xoá khỏi danh mục vẫn phải có một cái tên: người vận hành nhìn vào bảng
// key phải biết mình đang nhìn cái gì.
// nhãnGói là bảng tên gói, đọc MỘT lần.
//
// Tách ra khỏi labelPlans vì đường danh sách dựng view cho nhiều key: gọi
// labelPlans cho từng key là quét trọn bảng packages đúng bấy nhiêu lần, cho
// một bảng không đổi giữa các lần quét.
type nhãnGói struct {
	tên      map[string]string
	ngừngBán map[string]bool
}

func đọcNhãnGói(db *store.DB) (nhãnGói, error) {
	out := nhãnGói{tên: map[string]string{}, ngừngBán: map[string]bool{}}
	rows, errQuery := db.SQL().Query(`SELECT id, name, retired_at FROM packages`)
	if errQuery != nil {
		return nhãnGói{}, fmt.Errorf("đọc tên gói: %w", errQuery)
	}
	defer func() { _ = rows.Close() }()
	for rows.Next() {
		var id, name string
		var retiredAt int64
		if errScan := rows.Scan(&id, &name, &retiredAt); errScan != nil {
			return nhãnGói{}, fmt.Errorf("đọc hàng tên gói: %w", errScan)
		}
		out.tên[id] = name
		out.ngừngBán[id] = retiredAt > 0
	}
	if errRows := rows.Err(); errRows != nil {
		return nhãnGói{}, fmt.Errorf("duyệt tên gói: %w", errRows)
	}
	return out, nil
}

func labelPlans(db *store.DB, plans []PlanView) error {
	bảng, errLabels := đọcNhãnGói(db)
	if errLabels != nil {
		return errLabels
	}
	gánNhãn(plans, bảng)
	return nil
}

func gánNhãn(plans []PlanView, bảng nhãnGói) {
	names, ngừngBán := bảng.tên, bảng.ngừngBán
	for i := range plans {
		switch {
		case plans[i].PackageID == "":
			// "Gói Custom", không phải "Gói gắn tay": tên này hiện ở MỌI màn
			// hình, kể cả trang người dùng và trang kiểm tra key, nên nó là
			// tên sản phẩm chứ không phải ghi chú nội bộ.
			plans[i].Label = "Gói Custom"
		case names[plans[i].PackageID] != "":
			plans[i].Label = names[plans[i].PackageID]
			plans[i].Retired = ngừngBán[plans[i].PackageID]
		default:
			plans[i].Label = "Gói đã xoá khỏi danh mục"
			// Hàng gói đã mất hẳn: dòng này chắc chắn không mua thêm được.
			plans[i].Retired = true
		}
	}
}
