package quota

import "testing"

// Bộ tiêu đề ĐO ĐƯỢC nguyên văn trên phản hồi thật ngày 2026-09-14, tệp
// v1-messages-2026-09-14T235355-770795fd.log.
//
// Gói miễn phí: cửa sổ chính là 43200 phút, tức 30 ngày, KHÔNG phải 5 giờ, và
// cửa sổ phụ không tồn tại nên mọi trường của nó là 0 hoặc rỗng.
var tiêuĐềCodexThật = map[string][]string{
	"X-Codex-Active-Limit":                         {"premium"},
	"X-Codex-Credits-Balance":                      {""},
	"X-Codex-Credits-Has-Credits":                  {"False"},
	"X-Codex-Credits-Unlimited":                    {"False"},
	"X-Codex-Plan-Type":                            {"free"},
	"X-Codex-Primary-Over-Secondary-Limit-Percent": {"0"},
	"X-Codex-Primary-Reset-After-Seconds":          {"2071900"},
	"X-Codex-Primary-Reset-At":                     {"1791476669"},
	"X-Codex-Primary-Used-Percent":                 {"100"},
	"X-Codex-Primary-Window-Minutes":               {"43200"},
	"X-Codex-Secondary-Reset-After-Seconds":        {"0"},
	"X-Codex-Secondary-Reset-At":                   {""},
	"X-Codex-Secondary-Used-Percent":               {"0"},
	"X-Codex-Secondary-Window-Minutes":             {"0"},
}

func TestĐọcTiêuĐềCodexThật(t *testing.T) {
	now := int64(1_790_000_000_000)
	obs := FromHeaders(tiêuĐềCodexThật, now)
	if len(obs) != 1 {
		t.Fatalf("ra %d quan sát, muốn 1 — cửa sổ phụ không tồn tại nên không được khai", len(obs))
	}
	o := obs[0]
	if o.Scope != "primary" {
		t.Errorf("scope = %q, muốn primary", o.Scope)
	}
	if o.Dimension != DimPercent {
		t.Errorf("đại lượng = %q, muốn percent — codex không cho mẫu số", o.Dimension)
	}
	got, ok := o.PercentUsed()
	if !ok || got != 100 {
		t.Errorf("ra (%v, %v), muốn (100, true)", got, ok)
	}
	// Reset-At là mốc Unix tính bằng GIÂY, nên nó phải thắng Reset-After-Seconds.
	if want := int64(1_791_476_669_000); o.ResetAt != want {
		t.Errorf("mốc reset = %d, muốn %d từ Reset-At", o.ResetAt, want)
	}
	if o.Source != "header:codex" {
		t.Errorf("nguồn = %q, muốn header:codex", o.Source)
	}
}

// Cửa sổ không tồn tại KHÔNG được khai thành "đã dùng 0 phần trăm". Đo được
// 563 phản hồi như vậy trên máy này.
func TestCửaSổKhôngTồnTạiThìKhôngKhai(t *testing.T) {
	obs := FromHeaders(map[string][]string{
		"X-Codex-Secondary-Used-Percent":   {"0"},
		"X-Codex-Secondary-Window-Minutes": {"0"},
	}, 1000)
	if len(obs) != 0 {
		t.Errorf("ra %d quan sát, muốn 0 — cửa sổ không phút nào là cửa sổ không có", len(obs))
	}
}

// Gói trả tiền có cửa sổ 5 giờ, và nó PHẢI đọc được: đo trên máy này thấy cả
// 300 phút và 10080 phút bên cạnh 43200 của gói miễn phí.
func TestĐọcĐượcCảCửaSổNămGiờVàCửaSổTuần(t *testing.T) {
	obs := FromHeaders(map[string][]string{
		"X-Codex-Primary-Used-Percent":          {"42"},
		"X-Codex-Primary-Window-Minutes":        {"300"},
		"X-Codex-Primary-Reset-After-Seconds":   {"3600"},
		"X-Codex-Secondary-Used-Percent":        {"7"},
		"X-Codex-Secondary-Window-Minutes":      {"10080"},
		"X-Codex-Secondary-Reset-After-Seconds": {"86400"},
	}, 1_000_000)
	if len(obs) != 2 {
		t.Fatalf("ra %d quan sát, muốn 2 cửa sổ", len(obs))
	}
	theo := map[string]float64{}
	for _, o := range obs {
		pct, _ := o.PercentUsed()
		theo[o.Scope] = pct
	}
	if theo["primary"] != 42 || theo["secondary"] != 7 {
		t.Errorf("hai cửa sổ ra %v, muốn primary 42 và secondary 7", theo)
	}
	// Không có Reset-At thì tính từ số giây.
	for _, o := range obs {
		if o.ResetAt <= 1_000_000 {
			t.Errorf("cửa sổ %q không có mốc reset dựng từ số giây", o.Scope)
		}
	}
}

// Anthropic cho số TUYỆT ĐỐI theo lượt gọi.
func TestĐọcTiêuĐềAnthropicThật(t *testing.T) {
	now := int64(1_790_000_000_000)
	obs := FromHeaders(map[string][]string{
		"Anthropic-Ratelimit-Requests-Limit":     {"600"},
		"Anthropic-Ratelimit-Requests-Remaining": {"599"},
		"Anthropic-Ratelimit-Requests-Reset":     {"25"},
	}, now)
	if len(obs) != 1 {
		t.Fatalf("ra %d quan sát, muốn 1", len(obs))
	}
	o := obs[0]
	if o.Dimension != DimRequest {
		t.Errorf("đại lượng = %q, muốn request — đây là hạn mức LƯỢT GỌI", o.Dimension)
	}
	if o.Used != 1 || o.Total != 600 {
		t.Errorf("mức dùng = %v trên %v, muốn 1 trên 600", o.Used, o.Total)
	}
	// "25" là còn 25 giây nữa, không phải mốc từ năm 1970. Đọc sai thì bản
	// chụp hết hạn ngay giây nó được ghi.
	if want := now + 25_000; o.ResetAt != want {
		t.Errorf("mốc reset = %d, muốn %d — số nhỏ là SỐ GIÂY còn lại", o.ResetAt, want)
	}
}

// Cùng một trường cũng về dạng mốc RFC 3339, và cả hai đã gặp thật trên máy này.
func TestMốcResetAnthropicDạngMốcTuyệtĐối(t *testing.T) {
	obs := FromHeaders(map[string][]string{
		"Anthropic-Ratelimit-Requests-Limit":     {"5000"},
		"Anthropic-Ratelimit-Requests-Remaining": {"4000"},
		"Anthropic-Ratelimit-Requests-Reset":     {"2026-09-20T10:00:00Z"},
	}, 1000)
	if len(obs) != 1 {
		t.Fatalf("ra %d quan sát, muốn 1", len(obs))
	}
	if want := ParseResetTime("2026-09-20T10:00:00Z"); obs[0].ResetAt != want {
		t.Errorf("mốc reset = %d, muốn %d", obs[0].ResetAt, want)
	}
	if pct, _ := obs[0].PercentUsed(); pct != 20 {
		t.Errorf("1000 trên 5000 ra %v phần trăm, muốn 20", pct)
	}
}

// Ba họ tiêu đề Anthropic là ba bể khác nhau, và một phản hồi mang cả ba.
func TestBaBểAnthropicLàBaScopeRiêng(t *testing.T) {
	obs := FromHeaders(map[string][]string{
		"Anthropic-Ratelimit-Requests-Limit":          {"600"},
		"Anthropic-Ratelimit-Requests-Remaining":      {"599"},
		"Anthropic-Ratelimit-Input-Tokens-Limit":      {"100000"},
		"Anthropic-Ratelimit-Input-Tokens-Remaining":  {"90000"},
		"Anthropic-Ratelimit-Output-Tokens-Limit":     {"20000"},
		"Anthropic-Ratelimit-Output-Tokens-Remaining": {"19000"},
	}, 1000)
	if len(obs) != 3 {
		t.Fatalf("ra %d quan sát, muốn 3 bể", len(obs))
	}
	dim := map[string]Dimension{}
	for _, o := range obs {
		dim[o.Scope] = o.Dimension
	}
	if dim["requests"] != DimRequest {
		t.Errorf("bể requests có đại lượng %q, muốn request", dim["requests"])
	}
	if dim["input-tokens"] != DimToken || dim["output-tokens"] != DimToken {
		t.Errorf("hai bể token có đại lượng %v, muốn token", dim)
	}
}

// Phản hồi không mang tiêu đề hạn mức nào là nhánh THƯỜNG, và nó phải thoát
// ngay mà không sinh ra quan sát nào, vì nó chạy trên đường nóng.
func TestKhôngCóTiêuĐềHạnMứcThìKhôngSinhGì(t *testing.T) {
	if obs := FromHeaders(nil, 1000); obs != nil {
		t.Errorf("tiêu đề rỗng mà ra %d quan sát", len(obs))
	}
	obs := FromHeaders(map[string][]string{
		"Content-Type": {"application/json"},
		"Date":         {"Mon, 15 Sep 2026 00:00:00 GMT"},
	}, 1000)
	if obs != nil {
		t.Errorf("tiêu đề thường mà ra %d quan sát", len(obs))
	}
}

// Tên tiêu đề về đủ kiểu hoa thường tuỳ nhà cung cấp và tuỳ tầng trung gian.
func TestTênTiêuĐềKhôngPhânBiệtHoaThường(t *testing.T) {
	obs := FromHeaders(map[string][]string{
		"x-codex-primary-used-percent":   {"55"},
		"X-CODEX-PRIMARY-WINDOW-MINUTES": {"300"},
	}, 1000)
	if len(obs) != 1 {
		t.Fatalf("ra %d quan sát, muốn 1", len(obs))
	}
	if pct, _ := obs[0].PercentUsed(); pct != 55 {
		t.Errorf("ra %v phần trăm, muốn 55", pct)
	}
}

// Mốc làm mới đọc không ra thì con số "đã cạn" đứng nguyên một ngày và chặn oan credential,
// nên mọi cách viết "còn bao lâu nữa" đều phải đọc được. "Còn 0 giây" là làm mới ngay bây
// giờ, khác với không khai mốc nào.
func TestĐọcMọiCáchViếtThờiGianCònLại(t *testing.T) {
	now := int64(1_790_000_000_000)
	for raw, muốn := range map[string]int64{
		"0":                    now,
		"1.5":                  now + 1500,
		"25":                   now + 25_000,
		"6m0s":                 now + 360_000,
		"0s":                   now,
		"2026-10-01T10:00:00Z": ParseResetTime("2026-10-01T10:00:00Z"),
		"1790000100":           now + 100_000,
		"":                     0,
		"không đọc được":       0,
		"-3":                   0,
		"-3s":                  0,
		"NaN":                  0,
		"inf":                  0,
	} {
		obs := FromHeaders(map[string][]string{
			"Anthropic-Ratelimit-Requests-Limit":     {"600"},
			"Anthropic-Ratelimit-Requests-Remaining": {"0"},
			"Anthropic-Ratelimit-Requests-Reset":     {raw},
		}, now)
		if len(obs) != 1 {
			t.Fatalf("%q: ra %d quan sát, muốn 1", raw, len(obs))
		}
		if obs[0].ResetAt != muốn {
			t.Errorf("%q: mốc làm mới %d, muốn %d", raw, obs[0].ResetAt, muốn)
		}
		if raw == "0" && !obs[0].Stale(now) {
			t.Error("hạn mức làm mới ngay bây giờ mà con số cũ vẫn còn hiệu lực")
		}
	}

	codex := FromHeaders(map[string][]string{
		"X-Codex-Primary-Used-Percent":        {"100"},
		"X-Codex-Primary-Window-Minutes":      {"300"},
		"X-Codex-Primary-Reset-After-Seconds": {"0"},
	}, now)
	if len(codex) != 1 || codex[0].ResetAt != now {
		t.Errorf("tiêu đề codex còn 0 giây: %+v, muốn mốc %d", codex, now)
	}
	if got := codexReset(&codexWindow{ResetAfterSeconds: SốKhai{Có: true}}, now); got != now {
		t.Errorf("API codex còn 0 giây ra mốc %d, muốn %d", got, now)
	}
	if got := codexReset(&codexWindow{}, now); got != 0 {
		t.Errorf("API codex không khai mốc mà ra %d", got)
	}
}
