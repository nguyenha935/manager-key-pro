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
	"sort"
	"strconv"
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
	// Khác 0 nghĩa là tính theo lượt gọi thay vì theo token, đơn vị micro-credit
	// cho mỗi lượt (cùng hệ đơn vị micro-credit với các trường trên).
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
	// CacheReadFrom và CacheWriteFrom chỉ khác rỗng khi ô giá cache ấy KHÔNG
	// đến từ nguồn thắng: mượn của một nguồn khác, hoặc suy từ tỷ lệ.
	//
	// Không có hai trường này thì ba lỗi của bản trước không nhìn thấy được
	// bằng mắt, và chúng đã sống lặng lẽ đúng vì vậy.
	CacheReadFrom  string `json:"cache_read_from,omitempty"`
	CacheWriteFrom string `json:"cache_write_from,omitempty"`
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

// priceRow là một hàng giá đã giải, kèm xuất xứ của từng ô cache.
type priceRow struct {
	rate      Rate
	origin    string
	revision  string
	readFrom  string
	writeFrom string
	// hasPrice nói hàng này có đơn giá hay chỉ có hệ số. Một hàng admin chỉ
	// mang hệ số hold KHÔNG phải một bảng giá: nó là lời sửa một ô của bảng giá
	// nền, nên phần giá vẫn phải lấy từ đó.
	hasPrice bool
	// hasCacheRead và hasCacheWrite nói hai ô cache do hàng này đặt, để phép
	// gộp biết ô nào là lời người vận hành và ô nào để trống.
	hasCacheRead  bool
	hasCacheWrite bool
	// hasHold nói model này có hệ số hold RIÊNG hay đi theo mặc định. Cột trong
	// cơ sở dữ liệu cho phép NULL đúng để phân biệt được hai điều ấy: trước
	// đây cột NOT NULL DEFAULT 1.5 nên "chưa đặt" và "đặt đúng 1,5" là một, và
	// một model từng lưu giá qua form là bị ghim vào con số form mang theo,
	// không bao giờ đi theo mặc định nữa.
	hasHold bool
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
	for _, name := range names {
		if depth < 4 {
			target, errAlias := aliasTarget(db, name)
			if errAlias == nil && target != "" {
				out, errTiep := resolve(db, target, depth+1)
				if errTiep != nil {
					return out, errTiep
				}
				out.Model = model
				out.Origin = "alias:" + target
				return out, nil
			}
		}
		admin, hasAdmin := adminRow(db, name)
		if hasAdmin && admin.hasPrice {
			return Resolved{Rate: admin.rate, Model: model, Matched: name, Origin: admin.origin,
				Revision:      admin.revision,
				CacheReadFrom: admin.readFrom, CacheWriteFrom: admin.writeFrom}, nil
		}
		base, hasBase := baseRow(db, name)
		if hasAdmin && hasBase {
			// Hàng admin CHỈ mang hệ số, hoặc chỉ mang một ô cache. Đó không
			// phải một bảng giá, nó là lời sửa một ô của bảng giá nền, nên phần
			// giá vẫn lấy từ nền và chỉ những ô người vận hành thật sự đặt mới
			// ghi đè lên.
			merged := base
			// Hệ số hold chỉ đè khi model ĐẶT RIÊNG. Đè vô điều kiện như bản
			// trước nghĩa là một model để trống ô hệ số vẫn ghim con số cũ, và
			// đổi mặc định của cả hệ không chạm được tới nó.
			if admin.hasHold {
				merged.rate.HoldMultiplier = admin.rate.HoldMultiplier
			}
			if admin.rate.PerCallCredit > 0 {
				merged.rate.PerCallCredit = admin.rate.PerCallCredit
			}
			if admin.hasCacheRead {
				merged.rate.CacheReadPerMtok, merged.readFrom = admin.rate.CacheReadPerMtok, ""
			}
			if admin.hasCacheWrite {
				merged.rate.CacheWritePerMtok, merged.writeFrom = admin.rate.CacheWritePerMtok, ""
			}
			if !Valid(merged.rate) {
				return Resolved{Model: model, Origin: "unpriced"}, ErrUnpriced
			}
			return Resolved{Rate: merged.rate, Model: model, Matched: name,
				Origin: admin.origin + "+base:" + base.origin, Revision: merged.revision,
				CacheReadFrom: merged.readFrom, CacheWriteFrom: merged.writeFrom}, nil
		}
		if hasBase {
			return Resolved{Rate: base.rate, Model: model, Matched: name, Origin: "base:" + base.origin,
				Revision:      base.revision,
				CacheReadFrom: base.readFrom, CacheWriteFrom: base.writeFrom}, nil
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

// adminRow đọc giá người vận hành đặt.
//
// Hai ô cache là NULL-được: NULL nghĩa "chưa đặt", số 0 nghĩa "cố ý miễn phí".
// Bản trước khai chúng NOT NULL DEFAULT 0, nên hai nghĩa ấy gộp làm một và
// người vận hành quên điền là toàn bộ token cache được phục vụ không công, không
// một lời cảnh báo. Ô để trống nay rơi xuống bảng giá nền, rồi mới tới tỷ lệ.
func adminRow(db *store.DB, name string) (priceRow, bool) {
	var (
		r                      Rate
		in, out2, reason       sql.NullFloat64
		perCall, cRead, cWrite sql.NullFloat64
		hold                   sql.NullFloat64
		origin                 string
		updated                int64
	)
	err := db.SQL().QueryRow(`
		SELECT input_per_mtok, output_per_mtok, reasoning_per_mtok,
		       cache_read_per_mtok, cache_write_per_mtok, per_call_credit,
		       hold_multiplier, origin, updated_at
		  FROM pricing WHERE model = ? AND origin = 'admin'`, name).
		Scan(&in, &out2, &reason, &cRead, &cWrite, &perCall,
			&hold, &origin, &updated)
	if err != nil {
		return priceRow{}, false
	}
	// NULL là "theo mặc định". Điền hệ số mặc định vào ngay đây, để mọi đường
	// đi sau chỉ còn đọc MỘT con số đã là hệ số hiệu lực.
	if hold.Valid {
		r.HoldMultiplier = hold.Float64
	} else {
		r.HoldMultiplier = HoldDefault(db)
	}
	if perCall.Valid {
		r.PerCallCredit = perCall.Float64
	}
	if in.Valid {
		r.InputPerMtok = in.Float64
	}
	if out2.Valid {
		r.OutputPerMtok = out2.Float64
	}
	if reason.Valid {
		r.ReasoningPerMtok = reason.Float64
	}

	oneSided := FormatOf(name) == FormatEmbedding || FormatOf(name) == FormatRerank
	hasPerCall := perCall.Valid && perCall.Float64 > 0
	hasPrice := (in.Valid && out2.Valid) || hasPerCall || (oneSided && in.Valid)
	out := priceRow{
		origin: origin, revision: fmt.Sprintf("%d", updated),
		// Đủ giá là có cả vào lẫn ra, HOẶC có giá cố định mỗi lượt, HOẶC là
		// model một chiều (embedding / rerank) đã đặt giá vào.
		hasPrice:      hasPrice,
		hasCacheRead:  cRead.Valid,
		hasCacheWrite: cWrite.Valid,
		hasHold:       hold.Valid,
	}
	if cRead.Valid {
		r.CacheReadPerMtok = cRead.Float64
	}
	if cWrite.Valid {
		r.CacheWritePerMtok = cWrite.Float64
	}
	if !cRead.Valid || !cWrite.Valid {
		// Chỉ hỏi bảng giá nền khi thật sự thiếu, để đường tra giá đầy đủ vẫn
		// đúng một câu truy vấn như cũ.
		base, hasBase := baseRow(db, name)
		if !cRead.Valid {
			r.CacheReadPerMtok, out.readFrom = borrowCache(
				hasBase, base.rate.CacheReadPerMtok, base.origin, base.readFrom,
				r.InputPerMtok, cacheReadRatio)
		}
		if !cWrite.Valid {
			r.CacheWritePerMtok, out.writeFrom = borrowCache(
				hasBase, base.rate.CacheWritePerMtok, base.origin, base.writeFrom,
				r.InputPerMtok, cacheWriteRatio)
		}
	}

	// Phép canh đơn giá CHỈ áp cho hàng có đơn giá. Một hàng chỉ mang hệ số
	// hold không phải một bảng giá, nên đòi nó hợp lệ như một bảng giá sẽ loại
	// nó đi và người vận hành mất đúng cái họ vừa đặt.
	if out.hasPrice && !Valid(r) {
		return priceRow{}, false
	}
	out.rate = r
	return out, true
}

// borrowCache điền một ô cache admin bỏ trống.
//
// Chỉ mượn con số của bảng giá nền khi đó là giá THẬT SỰ được niêm yết. Nếu
// chính bảng nền cũng phải suy ra, thì suy lại từ giá token vào của admin: giá
// vào của admin có thể khác hẳn giá nguồn, nên bê nguyên con số tuyệt đối kia
// sang là gán một tỷ lệ chưa ai chọn.
func borrowCache(hasBase bool, baseValue float64, baseSource, baseFrom string,
	adminInput, ratio float64) (float64, string) {
	if hasBase && baseFrom != cacheFromRatio {
		from := "nguồn " + baseSource
		if baseFrom != "" {
			from = "nguồn " + baseFrom
		}
		return baseValue, from
	}
	return math.Round(adminInput * ratio), cacheFromRatio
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
func baseRow(db *store.DB, name string) (priceRow, bool) {
	// Nguồn đã đồng bộ niêm yết cùng một model dưới nhiều tên có tiền tố đường
	// dẫn — "deepinfra/nvidia/nvidia-nemotron-3.5-lightning" — và không phải tên
	// nào cũng có bản trần. Khớp cả phần sau gạch chéo cuối, để một model chỉ được
	// niêm yết qua nhà bán lại vẫn tra ra.
	rows, err := db.SQL().Query(`
		SELECT source, model, input_per_mtok, output_per_mtok,
		       cached_per_mtok, cache_creation_per_mtok, per_call_credit, is_publisher, synced_at
		  FROM pricing_base WHERE model = ? OR model LIKE ?`, name, "%/"+name)
	if err != nil {
		return priceRow{}, false
	}
	defer func() { _ = rows.Close() }()

	type candidate struct {
		source        string
		exact         bool
		synced        int64
		pub           bool
		haveTok       bool
		in, out       float64
		perCall       sql.NullFloat64
		cRead, cWrite sql.NullFloat64
	}
	list := make([]candidate, 0, 4)
	for rows.Next() {
		var (
			c           candidate
			model       string
			in, out     sql.NullFloat64
			isPublisher int
		)
		if errScan := rows.Scan(&c.source, &model, &in, &out, &c.cRead, &c.cWrite,
			&c.perCall, &isPublisher, &c.synced); errScan != nil {
			continue
		}
		c.exact = model == name
		hasTok := in.Valid && out.Valid
		hasCall := c.perCall.Valid && c.perCall.Float64 > 0
		if !hasTok && !hasCall {
			continue
		}
		c.haveTok = hasTok
		if hasTok {
			c.in, c.out = in.Float64, out.Float64
		}
		c.pub = isPublisher != 0
		list = append(list, c)
	}
	if len(list) == 0 {
		return priceRow{}, false
	}

	// CHỈ dùng bậc cao nhất có mặt. Một model có giá ở danh mục công khai thì
	// giá của router bán lại không được góp một ô nào, kể cả ô mà danh mục công
	// khai để trống: trộn hai bậc trong một hàng giá cho ra một bộ số không
	// nhà cung cấp nào từng công bố.
	tier := sourceTier(list[0].source)
	for _, c := range list[1:] {
		if t := sourceTier(c.source); t < tier {
			tier = t
		}
	}
	same := make([]candidate, 0, len(list))
	for _, c := range list {
		if sourceTier(c.source) == tier {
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
		if ra, rb := sourceRank(a.source), sourceRank(b.source); ra != rb {
			return ra < rb
		}
		return a.source < b.source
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
	// lần, và nguồn thắng đổi theo từng lượt đồng bộ. Cậu chốt: giữa các danh
	// mục công khai mỗi ô lấy mức cao nhất, không loại nguồn nào.
	//
	// Loại theo ô cho ra một bộ giá trộn nhiều nguồn: một nguồn khai gấp mười
	// lần bị loại ở ô giá vào nhưng vẫn thắng ở ô giá ra, nên hàng giá cuối
	// cùng là thứ không nhà cung cấp nào từng công bố. Giá vào là ô mọi nguồn
	// đều phải có, nên nó là thước để nhận cả hàng.
	keep := same
	if tier > 0 {
		floorIn := same[0].in
		for _, c := range same[1:] {
			if c.in > 0 && (floorIn <= 0 || c.in < floorIn) {
				floorIn = c.in
			}
		}
		keep = make([]candidate, 0, len(same))
		for _, c := range same {
			if floorIn > 0 && c.in > floorIn*outlierFactor {
				continue
			}
			keep = append(keep, c)
		}
		if len(keep) == 0 {
			keep = same
		}
	}

	// Mỗi ô lấy mức CAO NHẤT trong các hàng còn lại. Số 0 do nguồn nêu rõ là
	// một giá trị thật, nghĩa là nhà cung cấp không thu khoản đó, nên nó tham
	// gia phép chọn chứ không bị coi là ô trống.
	pick := func(get func(candidate) (float64, bool)) (float64, string, bool) {
		var (
			bestVal float64
			bestSrc string
			found   bool
		)
		for _, c := range keep {
			v, ok := get(c)
			if !ok {
				continue
			}
			if !found || v > bestVal {
				bestVal, bestSrc, found = v, c.source, true
			}
		}
		return bestVal, bestSrc, found
	}

	inVal, inSrc, haveIn := pick(func(c candidate) (float64, bool) { return c.in, c.haveTok })
	outVal, _, _ := pick(func(c candidate) (float64, bool) { return c.out, c.haveTok })
	callVal, callSrc, haveCall := pick(func(c candidate) (float64, bool) {
		return c.perCall.Float64, c.perCall.Valid && c.perCall.Float64 > 0
	})
	originSrc := inSrc
	if !haveIn && haveCall {
		originSrc = callSrc
	}

	r := Rate{
		InputPerMtok:     usdToMicro(inVal),
		OutputPerMtok:    usdToMicro(outVal),
		ReasoningPerMtok: usdToMicro(outVal),
		HoldMultiplier:   HoldDefault(db),
	}
	if haveCall {
		r.PerCallCredit = usdToMicro(callVal)
	}
	out := priceRow{origin: originSrc, revision: fmt.Sprintf("%d", keep[0].synced)}

	readVal, readSrc, haveRead := pick(func(c candidate) (float64, bool) {
		return c.cRead.Float64, c.cRead.Valid
	})
	if haveRead {
		r.CacheReadPerMtok = usdToMicro(readVal)
		if readSrc != inSrc {
			out.readFrom = readSrc
		}
	}
	writeVal, writeSrc, haveWrite := pick(func(c candidate) (float64, bool) {
		return c.cWrite.Float64, c.cWrite.Valid
	})
	if haveWrite {
		r.CacheWritePerMtok = usdToMicro(writeVal)
		if writeSrc != inSrc {
			out.writeFrom = writeSrc
		}
	}
	if !haveRead {
		r.CacheReadPerMtok, out.readFrom = math.Round(r.InputPerMtok*cacheReadRatio), cacheFromRatio
	}
	if !haveWrite {
		if chargesCacheWrite(name) {
			r.CacheWritePerMtok, out.writeFrom =
				math.Round(r.InputPerMtok*cacheWriteRatio), cacheFromRatio
		} else {
			r.CacheWritePerMtok, out.writeFrom = 0, cacheWriteFree
		}
	}

	if !Valid(r) {
		return priceRow{}, false
	}
	out.rate = r
	return out, true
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
// cacheWriteFree là lý do ghi vào Origin khi ô ghi cache để bằng 0 vì nhà cung
// cấp không thu khoản đó.
const cacheWriteFree = "nhà cung cấp không thu phí ghi đệm"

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
	var raw string
	if err := db.SQL().QueryRow(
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
