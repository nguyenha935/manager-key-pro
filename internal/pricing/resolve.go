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
	"strings"

	"github.com/nguyenha935/manager-key-pro/internal/store"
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
	// Khác 0 nghĩa là tính theo lượt gọi thay vì theo token.
	PerCallCredit  float64 `json:"per_call_credit"`
	HoldMultiplier float64 `json:"hold_multiplier"`
	// Free đánh dấu một đơn giá miễn phí CÓ CHỦ ĐÍCH.
	//
	// Nó tồn tại để phân biệt "không thu vì đã quyết định như vậy" với "ra 0
	// đồng vì một cái giá bị thiếu". Valid vẫn từ chối một đơn giá toàn số 0 kể
	// cả khi cờ này bật, nên một hàng LƯU TRONG BẢNG không cách nào trở thành
	// miễn phí do tai nạn; chỉ đơn giá dựng trong mã mới đi qua được.
	Free bool `json:"free,omitempty"`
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
	// Origin: admin | alias:<đích> | base:<nguồn> | free | unpriced-free
	Origin   string `json:"origin"`
	Revision string `json:"revision,omitempty"`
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
// Thứ tự, và mỗi bậc đều thử tên chính xác trước rồi mới tới các tên đã nới:
//
//  1. pricing_alias  đổi tên rồi giải tiếp theo tên đích
//  2. pricing        bảng người vận hành đặt, kể cả hàng giá mồi
//  3. pricing_base   giá đã đồng bộ, nhà phát hành thắng nhà bán lại
//  4. ErrUnpriced
func Resolve(db *store.DB, model string) (Resolved, error) {
	return resolve(db, model, 0)
}

// resolve mang thêm bậc đệ quy để một chuỗi tên gọi vòng tròn không treo máy.
func resolve(db *store.DB, model string, depth int) (Resolved, error) {
	canonical := Canonical(model)
	if canonical == "" {
		return Resolved{Model: model, Origin: "unpriced"}, ErrUnpriced
	}
	names := Candidates(canonical)

	// Tên gọi khác được hỏi trước mọi bảng giá: nó là lời người vận hành nói
	// thẳng rằng tên này chính là model kia, và lời đó thắng mọi phép suy.
	if depth < 4 {
		for _, name := range names {
			target, err := aliasTarget(db, name)
			if err != nil || target == "" {
				continue
			}
			out, err := resolve(db, target, depth+1)
			if err != nil {
				return out, err
			}
			out.Model = model
			out.Origin = "alias:" + target
			return out, nil
		}
	}

	for _, name := range names {
		if r, origin, rev, ok := adminRow(db, name); ok {
			return Resolved{Rate: r, Model: model, Matched: name, Origin: origin, Revision: rev}, nil
		}
		if r, source, rev, ok := baseRow(db, name); ok {
			return Resolved{Rate: r, Model: model, Matched: name, Origin: "base:" + source, Revision: rev}, nil
		}
	}
	return Resolved{Model: model, Origin: "unpriced"}, ErrUnpriced
}

func aliasTarget(db *store.DB, name string) (string, error) {
	var target string
	err := db.SQL().QueryRow(`SELECT target FROM pricing_alias WHERE alias = ?`, name).Scan(&target)
	if errors.Is(err, sql.ErrNoRows) {
		return "", nil
	}
	if err != nil {
		return "", err
	}
	return Canonical(target), nil
}

func adminRow(db *store.DB, name string) (Rate, string, string, bool) {
	var r Rate
	var perCall sql.NullFloat64
	var origin string
	var updated int64
	err := db.SQL().QueryRow(`
		SELECT input_per_mtok, output_per_mtok, reasoning_per_mtok,
		       cache_read_per_mtok, cache_write_per_mtok, per_call_credit,
		       hold_multiplier, origin, updated_at
		  FROM pricing WHERE model = ? AND origin = 'admin'`, name).
		Scan(&r.InputPerMtok, &r.OutputPerMtok, &r.ReasoningPerMtok,
			&r.CacheReadPerMtok, &r.CacheWritePerMtok, &perCall,
			&r.HoldMultiplier, &origin, &updated)
	if err != nil {
		return r, "", "", false
	}
	if perCall.Valid {
		r.PerCallCredit = perCall.Float64
	}
	if !Valid(r) {
		return r, "", "", false
	}
	return r, origin, fmt.Sprintf("%d", updated), true
}

// baseRow chọn một hàng trong giá đã đồng bộ.
//
// Nhà phát hành thắng nhà bán lại, vì nhà bán lại có thể bán dưới giá gốc
// nhưng bảng này dùng để TÍNH TIỀN KHÁCH chứ không phải để tính giá vốn. Hoà
// thì theo thứ tự tin cậy của nguồn.
//
// Hàng thiếu một trong hai chiều bị bỏ qua: nửa cái giá không phải là giá.
func baseRow(db *store.DB, name string) (Rate, string, string, bool) {
	// Nguồn đã đồng bộ niêm yết cùng một model dưới nhiều tên có tiền tố đường
	// dẫn — "deepinfra/nvidia/nvidia-nemotron-3.5-lightning" — và không phải tên
	// nào cũng có bản trần. Khớp cả phần sau gạch chéo cuối, để một model chỉ được
	// niêm yết qua nhà bán lại vẫn tra ra. Luật nhà phát hành thắng nhà bán lại ở
	// dưới vẫn chọn hàng tốt nhất trong số khớp.
	rows, err := db.SQL().Query(`
		SELECT source, input_per_mtok, output_per_mtok,
		       cached_per_mtok, cache_creation_per_mtok, is_publisher, synced_at
		  FROM pricing_base WHERE model = ? OR model LIKE ?`, name, "%/"+name)
	if err != nil {
		return Rate{}, "", "", false
	}
	defer rows.Close()

	var (
		best       Rate
		bestSource string
		bestSynced int64
		bestPub    bool
		found      bool
	)
	for rows.Next() {
		var (
			source                 string
			in, out, cRead, cWrite sql.NullFloat64
			isPublisher            int
			syncedAt               int64
		)
		if err := rows.Scan(&source, &in, &out, &cRead, &cWrite, &isPublisher, &syncedAt); err != nil {
			continue
		}
		if !in.Valid || !out.Valid {
			continue
		}
		r := Rate{
			InputPerMtok:     usdToMicro(in.Float64),
			OutputPerMtok:    usdToMicro(out.Float64),
			ReasoningPerMtok: usdToMicro(out.Float64),
			HoldMultiplier:   1.5,
		}
		// Nguồn không nêu giá đệm thì tính như token vào thường. Đó là mức
		// trung tính: không giảm giá cho phần đệm mà cũng không bịa ra một tỷ
		// lệ, tức đúng bằng cách hệ thống sẽ tính nếu chưa biết gì về bộ nhớ
		// đệm.
		r.CacheReadPerMtok = r.InputPerMtok
		r.CacheWritePerMtok = r.InputPerMtok
		if cRead.Valid {
			r.CacheReadPerMtok = usdToMicro(cRead.Float64)
		}
		if cWrite.Valid {
			r.CacheWritePerMtok = usdToMicro(cWrite.Float64)
		}
		if !Valid(r) {
			continue
		}
		pub := isPublisher != 0
		if !found || better(pub, source, bestPub, bestSource) {
			best, bestSource, bestSynced, bestPub, found = r, source, syncedAt, pub, true
		}
	}
	if !found {
		return Rate{}, "", "", false
	}
	return best, bestSource, fmt.Sprintf("%d", bestSynced), true
}

func better(pub bool, source string, bestPub bool, bestSource string) bool {
	// Chính endpoint đang trả lời thắng mọi danh mục công khai: đó là giá thật
	// sẽ bị thu, không phải giá niêm yết ở nơi khác.
	if isProviderSource(source) != isProviderSource(bestSource) {
		return isProviderSource(source)
	}
	if pub != bestPub {
		return pub
	}
	return sourceRank(source) < sourceRank(bestSource)
}

// sourceRank là thứ tự tin cậy của các nguồn đồng bộ. Số nhỏ thắng.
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
	return r.HoldMultiplier >= 1 && r.HoldMultiplier <= 1000
}

// usdToMicro đổi đơn giá đô cho mỗi triệu token sang micro-credit cho mỗi
// triệu token. Một credit bằng một đô, nên con số trùng nhau.
func usdToMicro(v float64) float64 { return v * 1_000_000 }
