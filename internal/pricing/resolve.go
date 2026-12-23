// Package pricing trả lời đúng một câu hỏi: model này tính giá bao nhiêu.
//
// Bản trước trả lời câu đó bằng năm tầng, trong đó tầng cuối là 51 mẫu khớp
// theo HỌ MODEL ship cứng trong mã. Tầng đó là lý do một model mới, đắt gấp
// đôi, vẫn lặng lẽ được tính theo giá của model cũ cùng họ, và người vận hành
// không bao giờ thấy nó xuất hiện ở màn hình "chưa có giá".
//
// Ở đây không có phép đoán theo họ trên đường tra giá. Một tên chưa ai niêm
// yết giá thì được ghi vào bảng chưa có giá, để người vận hành đặt giá hoặc
// khai một tên gọi khác trỏ về model đã có giá.
//
// Cửa tính tiền KHÔNG chặn một model như vậy nữa: nó phục vụ MIỄN PHÍ và nói
// rõ ra (xem ResolveForBilling). Chặn một model chỉ vì bảng giá công khai chưa
// kịp niêm yết là bắt người dùng chịu một thiếu sót của phía vận hành, còn
// phục vụ rồi âm thầm tính 0 mà không nói gì mới là điều gói này cấm.
package pricing

import (
	"database/sql"
	"errors"
	"fmt"
	"math"
	"slices"
	"sort"
	"strconv"
	"strings"

	"github.com/nguyenha935/manager-key-pro/internal/store"
	"github.com/nguyenha935/manager-key-pro/internal/tokens"
)

// ErrUnpriced nghĩa là không nguồn nào nêu giá đầy đủ cho model.
var ErrUnpriced = errors.New("model chưa có giá")

// Rate là đơn giá đã giải, tính bằng micro-credit cho mỗi triệu token.
type Rate struct {
	InputPerMtok      float64 `json:"input_per_mtok"`
	OutputPerMtok     float64 `json:"output_per_mtok"`
	ReasoningPerMtok  float64 `json:"reasoning_per_mtok"`
	CacheReadPerMtok  float64 `json:"cache_read_per_mtok"`
	CacheWritePerMtok float64 `json:"cache_write_per_mtok"`
	// Khác 0 nghĩa là tính theo lượt gọi thay vì theo token, đơn vị micro-credit
	// cho mỗi lượt (cùng hệ đơn vị micro-credit với các trường trên).
	PerCallCredit  float64 `json:"per_call_credit"`
	HoldMultiplier float64 `json:"hold_multiplier"`
	// Tiers là các bậc giá của request dài, theo ngưỡng tăng dần. Applied là bậc
	// đã tính tiền cho một lượt, chỉ có trong ảnh chụp của dòng chốt, xem For.
	Tiers   []PriceTier `json:"tiers,omitempty"`
	Applied *PriceTier  `json:"applied_tier,omitempty"`
	// Free đánh dấu một đơn giá miễn phí CÓ CHỦ ĐÍCH.
	//
	// Nó tồn tại để phân biệt "không thu vì đã quyết định như vậy" với "ra 0
	// đồng vì một cái giá bị thiếu". Valid vẫn từ chối một đơn giá toàn số 0 kể
	// cả khi cờ này bật, nên một hàng LƯU TRONG BẢNG không cách nào trở thành
	// miễn phí do tai nạn; chỉ đơn giá dựng trong mã mới đi qua được.
	Free bool `json:"free,omitempty"`
}

// PriceTier là bộ giá áp cho CẢ request khi tổng token vào lớn hơn Above, cùng
// đơn vị với Rate.
type PriceTier struct {
	Above             int64   `json:"above"`
	InputPerMtok      float64 `json:"input_per_mtok"`
	OutputPerMtok     float64 `json:"output_per_mtok"`
	ReasoningPerMtok  float64 `json:"reasoning_per_mtok"`
	CacheReadPerMtok  float64 `json:"cache_read_per_mtok"`
	CacheWritePerMtok float64 `json:"cache_write_per_mtok"`
}

// Resolved là đơn giá kèm xuất xứ, để màn hình bảng giá nói được vì sao một
// hàng có con số đó.
type Resolved struct {
	Rate
	// Model là tên đã hỏi, giữ nguyên dạng người gọi gửi.
	Model string `json:"model"`
	// Matched là tên thật sự khớp trong bảng. Khác Model khi phải nới tên hoặc
	// đi qua một tên gọi khác.
	Matched string `json:"matched"`
	// Origin: admin | alias:<đích> | base:<nguồn> | free | unpriced-free.
	// "admin+" đứng trước alias hay base nghĩa là người vận hành chỉ đặt vài ô,
	// các ô còn lại do nơi đứng sau dấu cộng cấp.
	Origin   string `json:"origin"`
	Revision string `json:"revision,omitempty"`
	// CacheReadFrom và CacheWriteFrom chỉ khác rỗng khi ô giá cache ấy KHÔNG
	// đến từ nguồn thắng: mượn của một nguồn khác, hoặc suy từ tỷ lệ.
	//
	// Không có hai trường này thì ba lỗi của bản trước không nhìn thấy được
	// bằng mắt, và chúng đã sống lặng lẽ đúng vì vậy.
	CacheReadFrom  string `json:"cache_read_from,omitempty"`
	CacheWriteFrom string `json:"cache_write_from,omitempty"`
	// HoldFrom là model mang hệ số hold đặt riêng đang áp; rỗng là hệ số mặc định
	// của cả hệ. Nó khác Model khi hệ số đến từ tên đã cắt hậu tố hoặc từ đích
	// của một tên gọi khác.
	HoldFrom string `json:"hold_from,omitempty"`
	// source gọi tên nơi cấp giá token vào, để ghi xuất xứ cho một ô cache mượn
	// của nơi ấy khi giá vào do người vận hành đặt.
	source string
}

// Hai tỷ lệ suy giá cache khi KHÔNG nguồn nào nêu.
//
// Đo trên bảng giá đã đồng bộ, không chọn theo cảm giác: trung vị của
// cached/input là 0,125 trên 3.111 hàng biết cả hai; trung vị của
// cache_creation/input là 1,25 trên 932 hàng, và 1,25 cũng là giá trị hay gặp
// nhất (638 hàng).
//
// Bản trước dùng 1,0 cho CẢ HAI và bình luận gọi đó là "mức trung tính". Dữ
// liệu bác bỏ: trong 953 hàng biết cả hai giá thì 909 hàng hai giá KHÁC NHAU,
// chênh tới 50 đến 80 lần. Lấy giá token vào làm giá đọc cache là thu thừa
// khoảng tám lần; lấy nó làm giá ghi cache là thu thiếu khoảng 20 phần trăm.
const (
	cacheReadRatio  = 0.125
	cacheWriteRatio = 1.25
)

// cacheFromRatio là xuất xứ của một ô cache không ai niêm yết.
const cacheFromRatio = "suy từ giá token vào"

// adminPrice là hàng giá người vận hành đặt cho một tên. Ô NULL nghĩa là "chưa
// đặt": giá trị của nó do nơi vốn cấp giá cho model quyết định.
type adminPrice struct {
	name                  string
	in, out, reason       sql.NullFloat64
	cacheRead, cacheWrite sql.NullFloat64
	perCall               sql.NullFloat64
	// hold NULL là theo mặc định của cả hệ. Trước đây cột NOT NULL DEFAULT 1.5
	// nên "chưa đặt" và "đặt đúng 1,5" là một, và một model từng lưu giá qua form
	// là bị ghim vào con số form mang theo, không bao giờ đi theo mặc định nữa.
	hold     sql.NullFloat64
	revision string
	// full nói hàng này tự nó đã là một bảng giá: có cả vào lẫn ra, HOẶC có giá
	// cố định mỗi lượt, HOẶC là model một chiều (embedding, rerank) có giá vào.
	// Hàng không đủ chỉ là lời sửa vài ô, không có nơi cấp giá thì không thành giá.
	full bool
}

// Hai xuất xứ của một đơn giá bằng không. Chúng là HAI NGUYÊN NHÂN khác nhau
// nên mang hai tên khác nhau: gộp lại thì màn hình không phân biệt được một
// quyết định với một thiếu sót.
const (
	// OriginFree: người vận hành cố ý đặt giá 0 cho model này.
	OriginFree = "free"
	// OriginUnpricedFree: không nguồn nào nêu giá, vẫn phục vụ. Đây là trạng
	// thái BÁO ĐỘNG, không phải trạng thái nghỉ.
	OriginUnpricedFree = "unpriced-free"
)

// IsFree cho biết lượt này không thu tiền.
func (r Resolved) IsFree() bool { return r.Rate.Free }

// FreeRate dựng đơn giá miễn phí. Hệ số giữ chỗ là 1 cho trung tính; phần giữ
// chỗ bằng tiền đã bị HoldAmount đưa về 0 nên hệ số không còn chỗ nào dùng tới,
// nhưng để 0 thì nó rơi ra ngoài khoảng Valid đòi và làm mọi phép đọc lại ảnh
// chụp trông như hỏng.
func FreeRate() Rate { return Rate{HoldMultiplier: 1, Free: true} }

// ResolveForBilling là cửa của ĐƯỜNG TÍNH TIỀN: không nguồn nào có giá thì trả
// một đơn giá miễn phí thay vì lỗi.
//
// Tách khỏi Resolve chứ không sửa Resolve, và đây là điều bắt buộc: màn hình
// "chưa có giá" lọc danh sách bằng chính Resolve rồi XOÁ hàng nào giải được
// (xem Unpriced). Nếu Resolve thôi báo lỗi thì danh sách ấy tự dọn sạch và
// người vận hành mất đúng cái danh sách việc phải làm.
//
// Lỗi trả về ở đây chỉ còn là lỗi đọc cơ sở dữ liệu, không phải "chưa có giá".
func ResolveForBilling(db *store.DB, model string) (Resolved, error) {
	resolved, err := Resolve(db, model)
	if err == nil {
		return resolved, nil
	}
	if !errors.Is(err, ErrUnpriced) {
		return Resolved{}, err
	}
	return Resolved{Rate: FreeRate(), Model: model, Origin: OriginUnpricedFree}, nil
}

// Resolve tìm đơn giá hiệu lực của một model.
//
// Vòng đi theo TÊN, từ tên chính xác tới các tên đã nới, và với mỗi tên thử
// đủ ba bậc trước khi sang tên kế:
//
//  1. pricing_alias  đổi tên rồi giải tiếp theo tên đích
//  2. pricing        bảng người vận hành đặt, kể cả hàng giá mồi
//  3. pricing_base   giá đã đồng bộ, nhà phát hành thắng nhà bán lại
//
// Hết danh sách tên mà không bậc nào giải được thì ErrUnpriced. Thứ tự này là
// cách giữ đúng luật "tên chính xác luôn thắng tên đã cắt hậu tố": gom alias
// thành một vòng riêng chạy trước sẽ phá luật ấy.
//
// Hàng admin thiếu giá không dừng vòng: các ô đã gõ được nhớ lại và đặt lên giá
// của nơi cấp đầu tiên tìm thấy sau đó, dù là hàng đồng bộ, tên đã cắt hậu tố
// hay đích của tên gọi khác.
func Resolve(db *store.DB, model string) (Resolved, error) {
	return resolve(db.SQL(), model, 0)
}

// ResolveTx là Resolve đọc trong một giao dịch đang mở, để lúc lưu giá hỏi được
// "lưu xong thì thu bao nhiêu" rồi hoàn tác nếu câu trả lời không dùng được.
func ResolveTx(tx *sql.Tx, model string) (Resolved, error) {
	return resolve(tx, model, 0)
}

// reader là phần đọc chung của kho dữ liệu và của một giao dịch.
type reader interface {
	Query(query string, args ...any) (*sql.Rows, error)
	QueryRow(query string, args ...any) *sql.Row
}

// resolve mang thêm bậc đệ quy để một chuỗi tên gọi vòng tròn không treo máy.
func resolve(db reader, model string, depth int) (Resolved, error) {
	canonical := Canonical(model)
	if canonical == "" {
		return Resolved{Model: model, Origin: "unpriced"}, ErrUnpriced
	}
	names := Candidates(canonical)

	// MỘT VÒNG CHO CẢ BA BẬC, và vòng đi theo TÊN.
	//
	// Bản trước có một vòng alias riêng chạy hết danh sách tên TRƯỚC khi bảng
	// giá được hỏi lần nào, nên một alias đặt ở tên ĐÃ CẮT HẬU TỐ thắng giá
	// admin của tên ĐẦY ĐỦ: tra "model-x-high" sinh danh sách
	// ["model-x-high", "model-x", ...], vòng alias khớp "model-x" và đi sang
	// model khác, còn giá admin của "model-x-high" không bao giờ được đọc tới.
	// Nó biến "lời người vận hành nói thẳng về model A" thành "lời nói thẳng về
	// model B mà họ không hề nhắc", và nó trái đúng câu ARCHITECTURE.md tuyên
	// bố: tên chính xác luôn thắng tên đã cắt hậu tố.
	//
	// Thứ tự mới: với TỪNG tên, thử alias rồi admin rồi base, xong mới sang tên
	// kế. Alias đặt ở chính tên chính xác vẫn thắng - đó là ý định thật.

	// own là các hàng admin đã gặp trên đường tìm, tên gần nhất đứng trước.
	var own []adminPrice
	for _, name := range names {
		admin, hasAdmin := adminRow(db, name)
		if depth < 4 {
			target, errAlias := aliasTarget(db, name)
			if errAlias == nil && target != "" {
				// Hàng ĐỦ giá ở chính tên này nhường tên gọi khác: lưu giá đủ thì bỏ
				// tên gọi khác, nên cả hai cùng còn nghĩa là tên gọi khác khai sau.
				if hasAdmin && !admin.full {
					own = append(own, admin)
				}
				out, errTiep := resolve(db, target, depth+1)
				out.Origin = "alias:" + target
				return withAdmin(db, model, own, out, errTiep == nil)
			}
		}
		if hasAdmin {
			own = append(own, admin)
			if admin.full && admin.settled() {
				break
			}
		}
		if base, hasBase := baseRow(db, name); hasBase {
			return withAdmin(db, model, own, base, true)
		}
	}
	return withAdmin(db, model, own, Resolved{}, false)
}

// withAdmin đặt các hàng admin lên giá của nơi cấp, hàng gần tên đã hỏi nhất đặt
// sau cùng nên thắng. Không có nơi cấp thì hàng đủ giá đầu tiên tự làm giá; các
// hàng thiếu giá đứng trước nó không có gì để sửa.
func withAdmin(db reader, model string, own []adminPrice, out Resolved, priced bool) (Resolved, error) {
	for i := len(own) - 1; i >= 0; i-- {
		if priced || own[i].full {
			out, priced = own[i].over(db, out), true
		}
	}
	if !priced || !Valid(out.Rate) {
		return Resolved{Model: model, Origin: "unpriced"}, ErrUnpriced
	}
	out.Model = model
	return out, nil
}

// over trả giá s sau khi các ô người vận hành đã gõ đè lên nó. s rỗng là không
// có nơi cấp nào, và chỉ hàng đủ giá được gọi với s rỗng.
func (a adminPrice) over(db reader, s Resolved) Resolved {
	out := s
	r := &out.Rate
	switch {
	case a.hold.Valid:
		r.HoldMultiplier, out.HoldFrom = a.hold.Float64, a.name
	case a.full:
		r.HoldMultiplier, out.HoldFrom = holdDefault(db), ""
	}
	switch {
	case a.perCall.Valid:
		r.PerCallCredit = a.perCall.Float64
	case a.full:
		// Đủ giá token nghĩa là tính theo token, dù nơi cấp tính theo lượt.
		r.PerCallCredit = 0
	}
	if a.out.Valid {
		r.OutputPerMtok, r.ReasoningPerMtok = a.out.Float64, a.out.Float64
	}
	if a.reason.Valid {
		r.ReasoningPerMtok = a.reason.Float64
	}
	if a.in.Valid || s.source == "" {
		r.InputPerMtok = a.in.Float64
		r.CacheReadPerMtok, out.CacheReadFrom = borrowCache(s, s.CacheReadPerMtok, s.CacheReadFrom, a.in.Float64, cacheReadRatio)
		r.CacheWritePerMtok, out.CacheWriteFrom = borrowCache(s, s.CacheWritePerMtok, s.CacheWriteFrom, a.in.Float64, cacheWriteRatio)
		out.source = "giá admin của " + a.name
	}
	if a.cacheRead.Valid {
		r.CacheReadPerMtok, out.CacheReadFrom = a.cacheRead.Float64, ""
	}
	if a.cacheWrite.Valid {
		r.CacheWritePerMtok, out.CacheWriteFrom = a.cacheWrite.Float64, ""
	}
	// Giá vào hay giá ra người vận hành đặt là một giá phẳng cho mọi độ dài, nên
	// nó thay luôn các bậc. Chỉ đặt ô khác thì bậc còn, và ô đã gõ thắng ở mọi bậc.
	r.Tiers = nil
	if !a.in.Valid && !a.out.Valid && !a.perCall.Valid {
		r.Tiers = slices.Clone(s.Tiers)
	}
	for i := range r.Tiers {
		t := &r.Tiers[i]
		if a.reason.Valid {
			t.ReasoningPerMtok = a.reason.Float64
		}
		if a.cacheRead.Valid {
			t.CacheReadPerMtok = a.cacheRead.Float64
		}
		if a.cacheWrite.Valid {
			t.CacheWritePerMtok = a.cacheWrite.Float64
		}
	}
	if a.full {
		out.Origin, out.Matched, out.Revision = "admin", a.name, a.revision
	} else if !strings.HasPrefix(s.Origin, "admin") {
		out.Origin = "admin+" + s.Origin
	}
	return out
}

// settled nói hàng đủ giá này không còn ô nào phải hỏi nơi khác, để đường tra
// giá của nó dừng ngay tại đó.
func (a adminPrice) settled() bool {
	return a.perCall.Valid || (a.cacheRead.Valid && a.cacheWrite.Valid)
}

func aliasTarget(db reader, name string) (string, error) {
	var target string
	err := db.QueryRow(`SELECT target FROM pricing_alias WHERE alias = ?`, name).Scan(&target)
	if errors.Is(err, sql.ErrNoRows) {
		return "", nil
	}
	if err != nil {
		return "", err
	}
	return Canonical(target), nil
}

// adminRow đọc giá người vận hành đặt.
//
// Mọi ô đều NULL-được: NULL nghĩa "chưa đặt", số 0 nghĩa "cố ý miễn phí". Bản
// trước khai hai ô cache NOT NULL DEFAULT 0, nên hai nghĩa ấy gộp làm một và
// người vận hành quên điền là toàn bộ token cache được phục vụ không công, không
// một lời cảnh báo.
func adminRow(db reader, name string) (adminPrice, bool) {
	a := adminPrice{name: name}
	var updated int64
	err := db.QueryRow(`
		SELECT input_per_mtok, output_per_mtok, reasoning_per_mtok,
		       cache_read_per_mtok, cache_write_per_mtok, per_call_credit,
		       hold_multiplier, updated_at
		  FROM pricing WHERE model = ? AND origin = 'admin'`, name).
		Scan(&a.in, &a.out, &a.reason, &a.cacheRead, &a.cacheWrite, &a.perCall,
			&a.hold, &updated)
	if err != nil {
		return adminPrice{}, false
	}
	a.revision = fmt.Sprintf("%d", updated)
	// Giá mỗi lượt bằng 0 không phải một giá mỗi lượt.
	a.perCall.Valid = a.perCall.Valid && a.perCall.Float64 > 0
	if !a.in.Valid && !a.out.Valid && !a.reason.Valid && !a.cacheRead.Valid &&
		!a.cacheWrite.Valid && !a.perCall.Valid && !a.hold.Valid {
		return adminPrice{}, false
	}
	oneSided := FormatOf(name) == FormatEmbedding || FormatOf(name) == FormatRerank
	a.full = a.perCall.Valid || (a.in.Valid && (a.out.Valid || oneSided))
	// Phép canh đơn giá CHỈ áp cho hàng tự nó là một bảng giá. Hàng chỉ sửa vài
	// ô thì được canh sau khi đã đặt lên giá của nơi cấp.
	if a.full && !Valid(Rate{
		InputPerMtok: a.in.Float64, OutputPerMtok: a.out.Float64, ReasoningPerMtok: a.reason.Float64,
		CacheReadPerMtok: a.cacheRead.Float64, CacheWritePerMtok: a.cacheWrite.Float64,
		PerCallCredit: a.perCall.Float64, HoldMultiplier: a.hold.Float64,
	}) {
		return adminPrice{}, false
	}
	return a, true
}

// borrowCache điền một ô cache để trống khi giá vào do người vận hành đặt.
//
// Chỉ mượn con số của nơi cấp giá khi đó là giá THẬT SỰ được niêm yết. Nếu chính
// nơi ấy cũng phải suy ra, thì suy lại từ giá vào vừa đặt: giá vào ấy có thể khác
// hẳn giá nguồn, nên bê nguyên con số tuyệt đối kia sang là gán một tỷ lệ chưa
// ai chọn.
func borrowCache(s Resolved, value float64, from string, input, ratio float64) (float64, string) {
	switch {
	case s.source == "" || from == cacheFromRatio:
		return math.Round(input * ratio), cacheFromRatio
	case from == cacheWriteFree:
		return input, cacheWriteFree
	}
	if from == "" {
		from = "nguồn " + s.source
	}
	return value, from
}

// ownPrice là giá của ĐÚNG một tên, không đi qua tên gọi khác hay tên đã nới.
func ownPrice(db reader, name string) (Resolved, bool) {
	base, priced := baseRow(db, name)
	var own []adminPrice
	if admin, ok := adminRow(db, name); ok {
		own = append(own, admin)
	}
	out, err := withAdmin(db, name, own, base, priced)
	return out, err == nil
}

// baseRow gộp giá từ các nguồn đã đồng bộ, theo TỪNG Ô.
//
// Bản trước chọn nguyên một HÀNG thắng rồi lấy trọn giá của nó. Hệ quả đo được:
// 653 dòng chốt tiền mang đơn giá ghi cache bằng đúng giá token vào, trong đó
// gpt-5.6-terra 127 lượt, trong khi pricing_base vẫn giữ sẵn hàng models.dev có
// tỷ lệ ghi cache thật là 1,25 lần. Hàng thắng thiếu một ô thì giá thật của ô
// đó bị vứt.
//
// Hai luật xếp giá, theo đúng thứ tự:
//
//  1. CHỈ bậc tin cậy cao nhất có mặt được góp giá. Xem sourceTier để biết vì
//     sao danh mục công khai thắng endpoint của router bán lại.
//  2. Trong cùng bậc, mỗi ô lấy MỨC CAO NHẤT trong các nguồn có số cho ô đó.
//
// Hàng thiếu một trong hai chiều vào ra vẫn bị bỏ qua: nửa cái giá không phải
// là giá.
func baseRow(db reader, name string) (Resolved, bool) {
	// Nguồn đã đồng bộ niêm yết cùng một model dưới nhiều tên có tiền tố đường
	// dẫn — "deepinfra/nvidia/nvidia-nemotron-3.5-lightning" — và không phải tên
	// nào cũng có bản trần. Khớp cả phần sau gạch chéo cuối, để một model chỉ được
	// niêm yết qua nhà bán lại vẫn tra ra.
	rows, err := db.Query(`
		SELECT source, model, input_per_mtok, output_per_mtok,
		       cached_per_mtok, cache_creation_per_mtok, per_call_credit, synced_at
		  FROM pricing_base WHERE model = ? OR model LIKE ?`, name, "%/"+name)
	if err != nil {
		return Resolved{}, false
	}
	defer func() { _ = rows.Close() }()

	type candidate struct {
		BaseRow
		exact  bool
		synced int64
	}
	list := make([]candidate, 0, 4)
	for rows.Next() {
		var c candidate
		if errScan := rows.Scan(&c.Source, &c.Model, &c.InputPerMtok, &c.OutputPerMtok, &c.CachedPerMtok,
			&c.CacheCreationPerMtok, &c.PerCallCredit, &c.synced); errScan != nil {
			continue
		}
		c.exact = c.Model == name
		if c.InputPerMtok == nil || c.OutputPerMtok == nil {
			if c.PerCallCredit == nil || *c.PerCallCredit <= 0 {
				continue
			}
			// Nửa giá token không phải là giá, kể cả ở hàng tính theo lượt.
			c.InputPerMtok, c.OutputPerMtok = nil, nil
		}
		list = append(list, c)
	}
	_ = rows.Close()
	if len(list) == 0 {
		return Resolved{}, false
	}

	// CHỈ dùng bậc cao nhất có mặt. Một model có giá ở danh mục công khai thì
	// giá của router bán lại không được góp một ô nào, kể cả ô mà danh mục công
	// khai để trống: trộn hai bậc trong một hàng giá cho ra một bộ số không
	// nhà cung cấp nào từng công bố.
	tier := sourceTier(list[0].Source)
	for _, c := range list[1:] {
		if t := sourceTier(c.Source); t < tier {
			tier = t
		}
	}
	same := make([]candidate, 0, len(list))
	for _, c := range list {
		if sourceTier(c.Source) == tier {
			same = append(same, c)
		}
	}
	// TRONG BẬC ĐÓ, HÀNG MANG ĐÚNG TÊN MODEL THẮNG HÀNG CỦA NHÀ BÁN LẠI.
	//
	// Hàng có tiền tố ("tee/…", "nebius/…") được khớp để tra ra model CHỈ được
	// niêm yết qua nhà bán lại, không phải để góp giá khi đã có hàng mang đúng
	// tên. Gộp chúng vào là để giá của nhà bán lại đắt nhất quyết định: ngày
	// 2026-09-27 deepseek-v4.1-flash có 24 hàng trong ba danh mục, và mức cao
	// nhất là của tee/ (0,65 vào) và nebius/ (0,3 đọc cache) thay cho giá công
	// bố 0,15 và 0,015.
	exact := make([]candidate, 0, len(same))
	for _, c := range same {
		if c.exact {
			exact = append(exact, c)
		}
	}
	if len(exact) > 0 {
		same = exact
	}
	// Thứ tự ổn định để tên ghi vào Origin không đổi giữa hai lần chạy.
	sort.SliceStable(same, func(i, j int) bool {
		a, b := same[i], same[j]
		if ra, rb := sourceRank(a.Source), sourceRank(b.Source); ra != rb {
			return ra < rb
		}
		return a.Source < b.Source
	})

	// TRONG CÙNG BẬC, LẤY MỨC CAO NHẤT CHO TỪNG Ô.
	//
	// Ba danh mục công khai không hề sai nhau: chúng là các mức giá khác nhau
	// của cùng một nhà cung cấp. Đo trên deepseek-v4.1-flash, đối chiếu trang
	// giá DeepSeek công bố: litellm và openrouter khai 0,15 vào và 0,6 ra, tức
	// mức off-peak; models.dev khai 0,3 và 1,2, tức mức peak. Cả ba đều đúng.
	//
	// Lấy mức cao là chiều an toàn về doanh thu và không cần hệ phải biết khung
	// giờ của từng nhà cung cấp. Cái giá của lựa chọn này: lượt chạy giờ thấp
	// điểm bị thu theo giá giờ cao điểm.
	// NGOẠI LAI CHỈ LOẠI Ở BẬC ROUTER BÁN LẠI, và loại theo HÀNG, không theo ô.
	//
	// Luật này sinh ra để chặn router khai bằng đơn vị của chính họ
	// (api.relay-m.example lệch đúng 7,16 lần trên mọi model). Áp nó cho cả danh
	// mục công khai là sai: ngày 2026-09-27 litellm và openrouter khai
	// deepseek-v4.1-flash 0,035 vào và 0,001 đọc cache, models.dev khai 0,15 và
	// 0,015; models.dev bị loại như một nguồn sai đơn vị, giá đọc cache rơi 15
	// lần, và nguồn thắng đổi theo từng lượt đồng bộ. Người vận hành chốt: giữa các danh
	// mục công khai mỗi ô lấy mức cao nhất, không loại nguồn nào.
	//
	// Loại theo ô cho ra một bộ giá trộn nhiều nguồn: một nguồn khai gấp mười
	// lần bị loại ở ô giá vào nhưng vẫn thắng ở ô giá ra, nên hàng giá cuối
	// cùng là thứ không nhà cung cấp nào từng công bố. Giá vào là ô mọi nguồn
	// đều phải có, nên nó là thước để nhận cả hàng.
	keep := same
	if tier > 0 {
		in := func(c candidate) float64 {
			if c.InputPerMtok == nil {
				return 0
			}
			return *c.InputPerMtok
		}
		floorIn := in(same[0])
		for _, c := range same[1:] {
			if v := in(c); v > 0 && (floorIn <= 0 || v < floorIn) {
				floorIn = v
			}
		}
		keep = make([]candidate, 0, len(same))
		for _, c := range same {
			if floorIn > 0 && in(c) > floorIn*outlierFactor {
				continue
			}
			keep = append(keep, c)
		}
		if len(keep) == 0 {
			keep = same
		}
	}

	priced := make([]BaseRow, len(keep))
	for i, c := range keep {
		priced[i] = c.BaseRow
	}
	readTiers(db, name, priced)
	out := highestCells(name, priced)
	out.Revision = fmt.Sprintf("%d", keep[0].synced)
	out.HoldMultiplier = holdDefault(db)
	if !Valid(out.Rate) {
		return Resolved{}, false
	}
	if out.PerCallCredit > 0 {
		return out, true
	}
	// Bậc của request dài đi qua ĐÚNG phép chọn trên, với giá mà mỗi hàng tính cho
	// một request dài như thế. Bậc không đổi ô nào so với bậc ngay dưới thì bỏ.
	below := out.Rate.pricesFor(tokens.Shape{})
	for _, above := range thresholds(priced) {
		long := make([]BaseRow, len(priced))
		for i, row := range priced {
			long[i] = row.at(above)
		}
		tier := highestCells(name, long).Rate.pricesFor(tokens.Shape{})
		if tier == below {
			continue
		}
		below = tier
		tier.Above = above
		out.Tiers = append(out.Tiers, tier)
	}
	return out, true
}

// readTiers gắn bậc giá đã đồng bộ vào các hàng của một tên. Không đọc được thì
// các hàng giữ giá thường: báo model chưa có giá ở đây là phục vụ nó miễn phí.
func readTiers(db reader, name string, rows []BaseRow) {
	found, err := db.Query(`
		SELECT source, model, above_tokens, input_per_mtok, output_per_mtok,
		       cached_per_mtok, cache_creation_per_mtok
		  FROM pricing_base_tiers WHERE model = ? OR model LIKE ?`, name, "%/"+name)
	if err != nil {
		return
	}
	defer func() { _ = found.Close() }()
	tiers := map[[2]string][]BaseTier{}
	for found.Next() {
		var (
			source, model string
			t             BaseTier
		)
		if found.Scan(&source, &model, &t.Above, &t.InputPerMtok, &t.OutputPerMtok,
			&t.CachedPerMtok, &t.CacheCreationPerMtok) != nil {
			continue
		}
		key := [2]string{source, model}
		tiers[key] = append(tiers[key], t)
	}
	for i, row := range rows {
		rows[i] = row.withTiers(tiers[[2]string{row.Source, row.Model}])
	}
}

// highestCells dựng giá từ các hàng của một tên, mỗi ô lấy mức CAO NHẤT. Số 0 do
// nguồn nêu rõ là một giá trị thật, nghĩa là nhà cung cấp không thu khoản đó, nên
// nó tham gia phép chọn chứ không bị coi là ô trống.
func highestCells(name string, rows []BaseRow) Resolved {
	pick := func(get func(BaseRow) *float64) (float64, string, bool) {
		var (
			bestVal float64
			bestSrc string
			found   bool
		)
		for _, row := range rows {
			v := get(row)
			if v == nil {
				continue
			}
			if !found || *v > bestVal {
				bestVal, bestSrc, found = *v, row.Source, true
			}
		}
		return bestVal, bestSrc, found
	}

	inVal, inSrc, haveIn := pick(func(r BaseRow) *float64 { return r.InputPerMtok })
	outVal, _, _ := pick(func(r BaseRow) *float64 { return r.OutputPerMtok })
	callVal, callSrc, haveCall := pick(func(r BaseRow) *float64 {
		if r.PerCallCredit == nil || *r.PerCallCredit <= 0 {
			return nil
		}
		return r.PerCallCredit
	})
	originSrc := inSrc
	if !haveIn && haveCall {
		originSrc = callSrc
	}

	out := Resolved{Model: name, Matched: name, Origin: "base:" + originSrc, source: originSrc}
	r := &out.Rate
	r.InputPerMtok = usdToMicro(inVal)
	r.OutputPerMtok, r.ReasoningPerMtok = usdToMicro(outVal), usdToMicro(outVal)
	if haveCall {
		r.PerCallCredit = usdToMicro(callVal)
	}

	readVal, readSrc, haveRead := pick(func(r BaseRow) *float64 { return r.CachedPerMtok })
	if haveRead {
		r.CacheReadPerMtok = usdToMicro(readVal)
		if readSrc != inSrc {
			out.CacheReadFrom = "nguồn " + readSrc
		}
	} else {
		r.CacheReadPerMtok, out.CacheReadFrom = math.Round(r.InputPerMtok*cacheReadRatio), cacheFromRatio
	}
	writeVal, writeSrc, haveWrite := pick(func(r BaseRow) *float64 { return r.CacheCreationPerMtok })
	switch {
	case haveWrite && writeVal > 0:
		r.CacheWritePerMtok = usdToMicro(writeVal)
		if writeSrc != inSrc {
			out.CacheWriteFrom = "nguồn " + writeSrc
		}
	case chargesCacheWrite(name):
		r.CacheWritePerMtok, out.CacheWriteFrom = math.Round(r.InputPerMtok*cacheWriteRatio), cacheFromRatio
	default:
		// Không có phí riêng, kể cả khi nguồn ghi hẳn số 0, KHÔNG phải là miễn phí: phần
		// ghi đệm vẫn là token vào. Để 0 là cả request gần như không tính tiền, vì lượt
		// đầu của một hội thoại ghi đệm hầu hết chiều vào.
		r.CacheWritePerMtok, out.CacheWriteFrom = r.InputPerMtok, cacheWriteFree
	}
	return out
}

// sourceTier là BẬC tin cậy của một nguồn giá. Bậc nhỏ thắng, và bậc dưới chỉ
// được dùng khi không nguồn nào ở bậc trên có giá cho model đó.
//
// VÌ SAO ĐẢO NGƯỢC SO VỚI BẢN TRƯỚC. Bản trước cho nguồn provider:* thắng mọi
// danh mục công khai, với lý lẽ "đó là giá thật sẽ bị thu". Lý lẽ ấy đúng khi
// endpoint là CHÍNH HÃNG, và sai hoàn toàn khi nó là một router bán lại:
//
//   - Họ khai giá của CHÍNH HỌ, không phải giá nhà phát hành công bố. Đo được
//     trên hệ đang chạy: api.relay-x.example khai claude-opus-5 là 4,5 đô vào trong
//     khi Anthropic công bố 5,0, và khai ghi cache 9,0 trong khi Anthropic
//     công bố 6,25. Với claude-fable-5-1 thì ghi cache 20,0 so với 12,5.
//   - Họ khai bằng ĐƠN VỊ CỦA HỌ. api.relay-m.example lệch đúng 7,16 lần trên
//     mọi model, tức đó là credit nội bộ chứ không phải đô.
//   - Danh mục /v1/models của họ không hoàn thiện, nên cùng một model có khi
//     có giá có khi không, và giá đổi theo chương trình khuyến mại của họ.
//
// Và phép đảo này không làm mất giá của model nào: đo trên 36 model máy chủ
// đang phục vụ, 25 model có giá trong danh mục công khai, 0 model chỉ có giá ở
// provider:*. Nguồn ấy hiện chỉ GHI ĐÈ giá chính hãng chứ không bổ sung gì.
//
// Cờ is_publisher KHÔNG còn tham gia xếp bậc. Nó từng được gán cứng bằng true
// cho mọi hàng đọc từ endpoint, nên nó không phân biệt được nhà phát hành thật
// với một router bất kỳ.
// cacheWriteFree là lý do ô ghi cache bằng giá token vào.
const cacheWriteFree = "không có phí ghi đệm riêng, tính như token vào"

// chargesCacheWrite cho biết một model có thuộc nhà cung cấp THU TIỀN ghi bộ
// nhớ đệm hay không.
//
// VÌ SAO KHÔNG SUY CHO MỌI MODEL. Bản trước thiếu giá ghi đệm thì suy 1,25 lần
// giá vào cho mọi model, với căn cứ là cách Anthropic công bố. Nhưng phần lớn
// nhà cung cấp KHÔNG thu khoản này:
//
//   - Anthropic thu, và đúng 1,25 lần giá vào.
//   - DeepSeek không thu. Trang giá của họ niêm yết đúng ba dòng: input cache
//     hit, input cache miss, và output. Không có dòng nào cho việc ghi đệm.
//   - OpenAI không thu: đệm được tạo tự động và không tính phí.
//
// Suy 1,25 lần cho một model DeepSeek là thu một khoản nhà cung cấp không thu.
// Mặc định vì thế là KHÔNG THU, và chỉ họ nào biết chắc là có thu mới suy.
//
// Nhận họ bằng tên model đã giải nguỵ trang. Tên có thể mang tiền tố đường dẫn
// của nhà bán lại, nên chỉ cần chứa là đủ: "anthropic/claude-opus-5" cũng như
// "claude-opus-5". Model nào có giá ghi đệm thật ở một nguồn thì không đi qua
// hàm này, nên nó chỉ quyết những model KHÔNG nguồn nào nêu.
func chargesCacheWrite(model string) bool {
	m := strings.ToLower(model)
	return strings.Contains(m, "claude") || strings.Contains(m, "anthropic")
}

// outlierFactor là trần chênh lệch được coi là HỢP LỆ giữa hai endpoint router
// bán lại. Router nào cao hơn giá thấp nhất quá bấy nhiêu lần thì bị loại khỏi
// phép chọn. Danh mục công khai không đi qua luật này (xem baseRow).
//
// VÌ SAO CẦN. Luật "lấy mức cao nhất" là chiều an toàn về doanh thu, nhưng nó
// giao toàn bộ quyền định giá cho nguồn nào khai cao nhất, kể cả khi nguồn ấy
// khai sai đơn vị. Đã gặp thật: api.relay-m.example khai bằng credit nội bộ, lệch
// đúng 7,16 lần trên mọi model.
//
// VÌ SAO LÀ GIÁ THẤP NHẤT, KHÔNG PHẢI TRUNG VỊ. Với đúng hai nguồn thì trung vị
// là trung bình của chúng, nên một nguồn khai gấp mười lần chỉ lệch 1,8 lần so
// với trung vị và lọt qua mọi ngưỡng hợp lý. Giá thấp nhất thì bắt được.
//
// VÌ SAO LÀ 4. Bốn lần để chừa chỗ cho chênh lệch hợp lệ giữa hai router mà
// vẫn bắt được một router khai sai đơn vị (7,16 lần). Con số này KHÔNG dùng
// được cho danh mục công khai: ngày 2026-09-27 ba danh mục khai
// deepseek-v4.1-flash chênh nhau 4,3 lần ở giá vào và 15 lần ở giá đọc cache,
// và cả ba đều là số công bố chứ không phải lỗi đơn vị.
//
// Loại bỏ ở đây luôn nghiêng về thu ÍT hơn, nên nó không thể sinh ra thu vượt.
const outlierFactor = 4.0

func sourceTier(source string) int {
	if isProviderSource(source) {
		// Endpoint của một nhà cung cấp, và trên hệ này tất cả đều là router
		// bán lại. Chỉ dùng khi không có gì khác.
		return 1
	}
	return 0
}

// sourceRank là thứ tự tin cậy TRONG CÙNG một bậc. Nó KHÔNG quyết định giá nữa
// (giá lấy theo mức cao nhất), nó chỉ chọn tên nguồn nào được ghi vào Origin
// khi nhiều nguồn cùng cho một con số, để hai lần chạy ghi cùng một tên.
func sourceRank(source string) int {
	switch strings.ToLower(source) {
	case "models.dev":
		return 0
	case "litellm":
		return 1
	case "openrouter":
		return 2
	}
	return 9
}

// Valid canh những con số không dùng được: âm, vô cực, không phải số, hoặc cả
// hai chiều đều bằng 0.
func Valid(r Rate) bool {
	for _, v := range []float64{
		r.InputPerMtok, r.OutputPerMtok, r.ReasoningPerMtok,
		r.CacheReadPerMtok, r.CacheWritePerMtok, r.PerCallCredit, r.HoldMultiplier,
	} {
		if math.IsNaN(v) || math.IsInf(v, 0) || v < 0 {
			return false
		}
	}
	if r.InputPerMtok == 0 && r.OutputPerMtok == 0 && r.PerCallCredit == 0 {
		return false
	}
	// Chặn dưới là 0, không phải 1: hệ số 0 nghĩa là KHÔNG HOLD, và từ khi hệ
	// số mặc định của cả hệ rót vào mọi hàng giá nền thì một mặc định bằng 0 sẽ
	// loại sạch mọi bảng giá nếu vế này còn đòi ≥ 1. Bản trước tắt hold bằng
	// một khoá cài đặt riêng nên chưa gặp.
	return r.HoldMultiplier >= 0 && r.HoldMultiplier <= 1000
}

// HoldDefault đọc hệ số hold mặc định của cả hệ.
//
// Chuỗi rỗng là chưa ai đặt, trả mặc định gán cứng; một số 0 ghi rõ ràng là
// người vận hành tắt hold, và đó là một giá trị hợp lệ chứ không phải ô trống.
// Số vô nghĩa cũng lùi về mặc định: một ô cấu hình gõ sai không được làm hỏng
// đường tính tiền.
func HoldDefault(db *store.DB) float64 {
	if db == nil {
		return DefaultHoldMultiplier
	}
	return holdDefault(db.SQL())
}

func holdDefault(db reader) float64 {
	var raw string
	if err := db.QueryRow(
		`SELECT value FROM settings WHERE key = ?`, SettingHoldDefault).Scan(&raw); err != nil {
		return DefaultHoldMultiplier
	}
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return DefaultHoldMultiplier
	}
	v, err := strconv.ParseFloat(raw, 64)
	if err != nil || v < 0 || v > 1000 || math.IsNaN(v) {
		return DefaultHoldMultiplier
	}
	return v
}

// usdToMicro đổi đơn giá đô cho mỗi triệu token sang micro-credit cho mỗi
// triệu token. Một credit bằng một đô, nên con số trùng nhau.
func usdToMicro(v float64) float64 { return v * 1_000_000 }
