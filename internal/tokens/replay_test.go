package tokens

import (
	"bufio"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// Bộ kiểm thử này chạy trên khung THẬT lấy từ hệ đang chạy, không phải khung tự
// bịa. Nội dung đã được thay bằng ký tự giả cùng độ dài, nên phép đếm ký tự vẫn
// kiểm được còn nội dung của người dùng thì không nằm trong kho mã.
//
// Nó canh ba điều, và cả ba đều là điều kiện để chốt tiền ngay tại khung cuối:
// đọc được số liệu, đếm được lượng chữ đã phục vụ, và nhận ra đúng một khung
// cuối cho mỗi luồng.

// replayFile phát lại một tệp mẫu theo đúng cách luồng thật đi qua: từng khung
// một, gom dần.
type replayResult struct {
	usage       Usage
	servedChars int64
	finalFrames int
	frames      int
	// Vị trí khung được nhận là kết thúc, đếm từ 1. Bằng 0 khi không nhận ra.
	finalAt int
}

func replayFile(t *testing.T, path, sourceFormat string) replayResult {
	t.Helper()
	f, errOpen := os.Open(path)
	if errOpen != nil {
		t.Fatalf("mở %s: %v", path, errOpen)
	}
	defer func() { _ = f.Close() }()

	out := replayResult{}
	scanner := bufio.NewScanner(f)
	scanner.Buffer(make([]byte, 0, 1<<20), 8<<20)
	for scanner.Scan() {
		line := strings.TrimSpace(scanner.Text())
		if line == "" {
			continue
		}
		out.frames++
		out.usage.Merge(line)
		out.servedChars += ContentChars(line)
		if IsFinalChunk(sourceFormat, line) {
			out.finalFrames++
			out.finalAt = out.frames
		}
	}
	if errScan := scanner.Err(); errScan != nil {
		t.Fatalf("đọc %s: %v", path, errScan)
	}
	return out
}

func eachFixture(t *testing.T, fn func(t *testing.T, path, sourceFormat, mode string)) {
	t.Helper()
	root := filepath.Join("testdata", "frames")
	entries, errRead := os.ReadDir(root)
	if errRead != nil {
		t.Skipf("không có mẫu: %v", errRead)
	}
	for _, fmtDir := range entries {
		if !fmtDir.IsDir() {
			continue
		}
		for _, mode := range []string{"stream", "once"} {
			dir := filepath.Join(root, fmtDir.Name(), mode)
			files, errFiles := os.ReadDir(dir)
			if errFiles != nil {
				continue
			}
			for _, file := range files {
				if !strings.HasSuffix(file.Name(), ".jsonl") {
					continue
				}
				name := fmtDir.Name() + "/" + mode + "/" + file.Name()
				t.Run(name, func(t *testing.T) {
					fn(t, filepath.Join(dir, file.Name()), fmtDir.Name(), mode)
				})
			}
		}
	}
}

// Mỗi mẫu phải đọc ra được số liệu. Mẫu được chọn từ hàng đã phục vụ thành
// công, nên hàng nào không đọc ra gì là parser trượt một hình dạng.
func TestReplayĐọcĐượcSốLiệu(t *testing.T) {
	eachFixture(t, func(t *testing.T, path, sourceFormat, mode string) {
		got := replayFile(t, path, sourceFormat)
		if !got.usage.Any() {
			t.Fatalf("không đọc ra số liệu nào từ %d khung", got.frames)
		}
		if !got.usage.HaveInput {
			t.Errorf("không đọc ra token vào")
		}
		if got.usage.Input <= 0 {
			t.Errorf("token vào = %d, phải lớn hơn 0", got.usage.Input)
		}
	})
}

// Mỗi mẫu phải đếm ra lượng chữ đã phục vụ. Đây là số đo độc lập với lời khai,
// và là thứ duy nhất bắt được lời khai hụt.
func TestReplayĐếmĐượcChữĐãPhụcVụ(t *testing.T) {
	eachFixture(t, func(t *testing.T, path, sourceFormat, mode string) {
		got := replayFile(t, path, sourceFormat)
		if got.servedChars <= 0 {
			t.Errorf("đếm được 0 ký tự nội dung trên %d khung — lượt đã phục vụ mà"+
				" đọc thành không có chữ nào thì phần trả lời của nó thành miễn phí",
				got.frames)
		}
	})
}

// Khung kết thúc, nếu nhận ra, phải là khung CHÓT của luồng và chỉ được nhận
// đúng một lần.
//
// Đây là phép kiểm quan trọng nhất của gói: nhận sớm một khung nghĩa là chốt
// tiền khi luồng còn đang chạy, và con số đã chốt thì không sửa lại.
//
// Không phải mẫu nào cũng có khung kết thúc, và đó là thật chứ không phải
// thiếu sót: một luồng bị ngắt giữa chừng thì không bao giờ có nó. Những luồng
// ấy sẽ được chốt ở lượt báo xong của máy chủ.
func TestKhungKếtThúcPhảiLàKhungChót(t *testing.T) {
	withFinal, total := 0, 0
	eachFixture(t, func(t *testing.T, path, sourceFormat, mode string) {
		if mode != "stream" || !KnownFormat(sourceFormat) {
			return
		}
		total++
		got := replayFile(t, path, sourceFormat)
		if got.finalFrames > 1 {
			t.Errorf("nhận ra %d khung kết thúc trên %d khung, nhiều nhất được 1",
				got.finalFrames, got.frames)
		}
		if got.finalFrames == 1 {
			withFinal++
			if got.finalAt != got.frames {
				t.Errorf("nhận khung kết thúc ở vị trí %d nhưng luồng còn %d khung"+
					" phía sau — chốt tiền khi luồng chưa xong là sai vĩnh viễn",
					got.finalAt, got.frames-got.finalAt)
			}
		}
	})
	if total == 0 {
		t.Skip("không có mẫu luồng nào")
	}
	// Phần lớn mẫu được chọn từ hàng đã phục vụ xong, nên tỷ lệ nhận ra phải
	// cao. Tỷ lệ tụt nghĩa là một hình dạng khung đã đổi mà luật chưa theo kịp.
	t.Logf("nhận ra khung kết thúc ở %d/%d mẫu luồng", withFinal, total)
	if withFinal*10 < total*9 {
		t.Errorf("chỉ nhận ra khung kết thúc ở %d/%d mẫu, dưới chín phần mười",
			withFinal, total)
	}
}

// Số liệu đọc được phải hợp nhất ra một hình dạng tính tiền được, và hình dạng
// đó phải cộng đủ: năm khoản cộng lại bằng tổng.
func TestReplayHợpNhấtRaHìnhDạngCộngĐủ(t *testing.T) {
	eachFixture(t, func(t *testing.T, path, sourceFormat, mode string) {
		got := replayFile(t, path, sourceFormat)
		res := Reconcile(ReconcileInput{
			Usage:        got.usage,
			ServedChars:  got.servedChars,
			SourceFormat: sourceFormat,
		})
		if res.Source == SourceNone {
			t.Fatalf("không ra được nguồn số liệu nào")
		}
		s := res.Shape
		if sum := s.Billable() + s.Unclassified; sum != s.Total {
			t.Errorf("năm khoản cộng %d nhưng tổng ghi %d — các khoản phải không"+
				" chồng nhau, nếu không tầng giá nhân sai", sum, s.Total)
		}
		if s.UncachedInput < 0 || s.CacheRead < 0 || s.CacheWrite < 0 ||
			s.Output < 0 || s.Reasoning < 0 || s.Unclassified < 0 {
			t.Errorf("có khoản âm: %+v", s)
		}
	})
}

// Với mẫu của Anthropic, số liệu bị chia làm hai khung: khung mở đầu mang token
// vào thật với token ra giả bằng 1, khung gần cuối mang token ra thật mà không
// nhắc lại token vào. Phép gộp phải giữ được cả hai.
func TestGộpGiữĐượcCảHaiKhungCủaAnthropic(t *testing.T) {
	var u Usage
	u.Merge(`{"type":"message_start","message":{"usage":{"input_tokens":69243,` +
		`"cache_read_input_tokens":1024,"cache_creation_input_tokens":512,"output_tokens":1}}}`)
	if !u.HaveInput || u.Input != 69243 {
		t.Fatalf("token vào = %d, muốn 69243", u.Input)
	}
	if u.RealOutput() {
		t.Errorf("token ra đang là %d (giá trị giả của khung mở đầu) mà đã coi là"+
			" đã phục vụ — một luồng đứt ngay từ đầu sẽ bị trừ tiền oan", u.Output)
	}

	u.Merge(`{"type":"message_delta","delta":{"stop_reason":"end_turn"},` +
		`"usage":{"output_tokens":802}}`)
	if u.Input != 69243 {
		t.Errorf("khung sau làm mất token vào: còn %d", u.Input)
	}
	if u.Output != 802 {
		t.Errorf("token ra = %d, muốn 802", u.Output)
	}
	if !u.RealOutput() {
		t.Errorf("đã có 802 token ra mà vẫn coi là chưa phục vụ")
	}
	if !u.SawSeparate {
		t.Errorf("khung khai cache_read_input_tokens nên quy ước phải là tách rời")
	}
}

// Quy ước phải đọc từ TÊN TRƯỜNG của khung, không đoán bằng phép so số.
//
// Phép so số sai theo cả hai chiều, và bản trước đã trả giá: trên 2.307 hàng có
// phần đệm, 2.281 hàng có token vào lớn hơn phần đệm chỉ vì lời nhắc dài hơn
// phần đã đệm, nên phép so kết luận "đã gồm" và bỏ mất 254 triệu token.
func TestQuyƯớcĐọcTừTênTrườngChứKhôngSoSố(t *testing.T) {
	// Lối Anthropic: đệm nằm ngoài, và token vào lớn hơn đệm rất nhiều.
	var sep Usage
	sep.Merge(`{"usage":{"input_tokens":200000,"cache_read_input_tokens":1024}}`)
	if got := ConventionOf(sep, "claude", ""); got != ConventionIndependent {
		t.Errorf("quy ước = %q, muốn independent", got)
	}

	// Lối OpenAI: đệm nằm trong, cũng với token vào lớn hơn đệm.
	var sub Usage
	sub.Merge(`{"usage":{"prompt_tokens":200000,"prompt_tokens_details":{"cached_tokens":1024},` +
		`"completion_tokens":10}}`)
	if got := ConventionOf(sub, "openai", ""); got != ConventionSubset {
		t.Errorf("quy ước = %q, muốn subset", got)
	}

	// Không khai đệm: không phải bằng chứng cho bên nào, rơi về định dạng.
	var silent Usage
	silent.Merge(`{"usage":{"input_tokens":100,"output_tokens":5}}`)
	if silent.SawSeparate || silent.SawSubset {
		t.Errorf("khung không khai đệm mà vẫn coi là bằng chứng quy ước")
	}
}

// Đệm lớn hơn token vào là bằng chứng số học rằng đệm nằm NGOÀI, không phải lý
// do để vứt phần đệm. Bản trước vứt, và đó là thất thu.
func TestĐệmLớnHơnTokenVàoThìLậtQuyƯớcChứKhôngVứt(t *testing.T) {
	raw := Raw{Input: 47, Output: 0, CacheRead: 9979, CacheWrite: 37692}
	got := Classify(raw, ConventionSubset)
	if got.Convention != ConventionIndependent {
		t.Fatalf("quy ước = %q, muốn lật sang independent", got.Convention)
	}
	if got.CacheRead != 9979 || got.CacheWrite != 37692 {
		t.Errorf("phần đệm bị bỏ: đọc %d/%d, muốn 9979/37692", got.CacheRead, got.CacheWrite)
	}
	if got.UncachedInput != 47 {
		t.Errorf("token vào = %d, muốn 47 (quy ước độc lập không trừ đệm)", got.UncachedInput)
	}
	if got.Billable() != 47718 {
		t.Errorf("phần tính tiền = %d, muốn 47718", got.Billable())
	}
}

// Không biết quy ước thì vẫn phải tính token vào và ra trần. Tính 0 là lỗi tiền
// lớn hơn lỗi nó định chữa: 624 request đo được rơi vào nhánh này và chúng đang
// thu 67,6 triệu micro.
func TestKhôngBiếtQuyƯớcVẫnTínhVàoVàRa(t *testing.T) {
	got := Classify(Raw{Input: 1000, Output: 200}, ConventionUnknown)
	if got.Billable() != 1200 {
		t.Errorf("phần tính tiền = %d, muốn 1200", got.Billable())
	}
	if got.CacheRead != 0 || got.CacheWrite != 0 {
		t.Errorf("không biết quy ước mà vẫn tính phần đệm — nguy cơ thu hai lần")
	}
}

// Lời khai token vào không tương xứng độ dài yêu cầu phải bị thay bằng ước
// lượng. Nhóm khai gian đặt hẳn một khung số liệu giả vào thân.
func TestKhaiTokenVàoQuáThấpSoVớiĐộDàiThìƯớcLượngLại(t *testing.T) {
	var u Usage
	u.Merge(`{"usage":{"prompt_tokens":20,"completion_tokens":5}}`)
	got := Reconcile(ReconcileInput{
		Usage:        u,
		RequestBytes: 500312,
		RequestChars: 500312,
		ServedChars:  40,
		SourceFormat: "openai",
	})
	if got.Source != SourceEstimated {
		t.Errorf("nguồn = %q, muốn estimated", got.Source)
	}
	if got.Shape.UncachedInput <= 20 {
		t.Errorf("token vào = %d, phải lớn hơn hẳn con số 20 đã khai",
			got.Shape.UncachedInput)
	}
}

// Lượt có đệm KHÔNG còn được tha phép kiểm chéo độ dài thân. Tiền đề tha cũ là
// "thân mang cả phần đã đệm mà nhà cung cấp không tính vào token vào", và nó
// sai: tổng token vào đem so ở đây đã gồm cả phần đệm, với cả hai quy ước.
//
// Đây đúng là chỗ nhà cung cấp khai láo thấp sẽ lọt qua nếu còn tha: 89 phần
// trăm lượt thật có cờ đệm, và lượt có đệm là lượt có token vào lớn nhất.
// 140.289 byte cho 795 token là 176 byte một token, gấp hơn bốn lần ngưỡng.
func TestLượtCóĐệmVẫnBịKiểmĐộDàiThân(t *testing.T) {
	var u Usage
	u.Merge(`{"usage":{"input_tokens":795,"output_tokens":8}}`)
	got := Reconcile(ReconcileInput{
		Usage:           u,
		RequestBytes:    140289,
		RequestChars:    140289,
		ServedChars:     30,
		HasCacheControl: true,
		SourceFormat:    "claude",
		Ratio:           Ratios{Input: 3.3, Output: 1.4},
	})
	if got.Source != SourceEstimated {
		t.Errorf("nguồn = %q, muốn estimated — lời khai 795 token cho 140KB thân"+
			" là khai láo thấp, cờ đệm không được làm cớ tha", got.Source)
	}
	if got.Shape.UncachedInput <= 795 {
		t.Errorf("token vào = %d, phải lớn hơn hẳn lời khai 795", got.Shape.UncachedInput)
	}
}

// Nhưng lời khai hợp lệ của lượt có đệm thì giữ nguyên, không được bắt nhầm.
// Số đo trên 2.019 lượt thật có cờ đệm: tỷ lệ byte một token cao nhất là 16,2
// so với ngưỡng 40, tức bỏ phép tha không làm dòng nào bị coi là khai láo oan.
func TestLượtCóĐệmKhaiHợpLệThìGiữNguyên(t *testing.T) {
	var u Usage
	u.Merge(`{"usage":{"input_tokens":8768,"cache_read_input_tokens":324736,` +
		`"output_tokens":600}}`)
	got := Reconcile(ReconcileInput{
		Usage:           u,
		RequestBytes:    140289,
		RequestChars:    140289,
		ServedChars:     2400,
		HasCacheControl: true,
		SourceFormat:    "claude",
		Provider:        "claude",
		Ratio:           Ratios{Input: 3.3, Output: 1.4},
	})
	if got.Source != SourceUpstream {
		t.Errorf("nguồn = %q, muốn upstream", got.Source)
	}
	if got.Shape.UncachedInput != 8768 || got.Shape.CacheRead != 324736 {
		t.Errorf("token vào = %d, đọc đệm = %d, muốn 8768 và 324736 y như lời khai",
			got.Shape.UncachedInput, got.Shape.CacheRead)
	}
}

// Nhà cung cấp im lặng hoàn toàn TRÊN lượt có đệm: trước đây ước lượng token
// vào trả về 0, tức thu thiếu trọn chiều vào. Nay phải ra được con số.
func TestNhàCungCấpImLặngTrênLượtCóĐệmVẫnRaSốVào(t *testing.T) {
	ratio := Ratios{Input: 3.3, Output: 1.4}
	const chars = int64(140289)
	got := Reconcile(ReconcileInput{
		RequestBytes:    chars,
		RequestChars:    chars,
		ServedChars:     2400,
		HasCacheControl: true,
		SourceFormat:    "claude",
		Ratio:           ratio,
	})
	if got.Source != SourceEstimated {
		t.Fatalf("nguồn = %q, muốn estimated", got.Source)
	}
	if want := int64(float64(chars) / ratio.Input); got.Shape.UncachedInput != want {
		t.Errorf("token vào = %d, muốn %d — cờ đệm không được làm nó thành 0",
			got.Shape.UncachedInput, want)
	}
}

// Nhà cung cấp im lặng hoàn toàn: vẫn phải ra được con số, từ lượng chữ đã đếm.
//
// Canh QUAN HỆ chứ không canh một con số đã chia sẵn. Bản trước khẳng định 4000
// ký tự ra đúng 1000 token, tức kiểm hằng 4,0 đối chiếu với chính nó: đổi hằng
// sang gần sự thật hơn là phép kiểm đỏ, dù con số đã đúng hơn. Độ chính xác
// thật được canh ở ratio_test.go, trên khung mẫu thật.
func TestNhàCungCấpImLặngThìƯớcLượngTừChữĐãPhụcVụ(t *testing.T) {
	ratio := Ratios{Input: 5, Output: 2.5}
	got := Reconcile(ReconcileInput{
		ServedChars:  4000,
		RequestChars: 8000,
		SourceFormat: "openai",
		Ratio:        ratio,
	})
	if got.Source != SourceEstimated {
		t.Fatalf("nguồn = %q, muốn estimated", got.Source)
	}
	if want := int64(4000 / ratio.Output); got.Shape.Output != want {
		t.Errorf("token ra = %d, muốn %d theo đúng tỷ lệ đã truyền vào", got.Shape.Output, want)
	}
	if want := int64(8000 / ratio.Input); got.Shape.UncachedInput != want {
		t.Errorf("token vào = %d, muốn %d — hai chiều phải dùng hai tỷ lệ KHÁC nhau",
			got.Shape.UncachedInput, want)
	}
	if !got.RealOutput {
		t.Errorf("đã phục vụ 4000 ký tự mà vẫn coi là chưa có kết quả")
	}
}

// Không có gì cả: không khai, không chữ nào. Phải nói rõ là không có, để tầng
// trên biết đây là lượt không được tính tiền.
func TestKhôngCóGìThìNóiRõLàKhôngCó(t *testing.T) {
	got := Reconcile(ReconcileInput{SourceFormat: "claude"})
	if got.Source != SourceNone {
		t.Errorf("nguồn = %q, muốn none", got.Source)
	}
	if got.RealOutput {
		t.Errorf("không có chữ nào mà vẫn coi là đã phục vụ")
	}
}

// Từng định dạng nhận khung cuối theo dấu hiệu riêng của nó. Đây là bảng luật,
// nên kiểm thẳng từng dòng.
func TestNhậnKhungCuốiTheoTừngĐịnhDạng(t *testing.T) {
	cases := []struct {
		format string
		frame  string
		want   bool
		why    string
	}{
		{"openai", "data: [DONE]", true, "dấu chấm hết của openai"},
		{"openai", `{"choices":[{"finish_reason":"stop"}]}`, false,
			"khung mang lý do dừng chưa phải khung cuối: còn một khung số liệu đi sau"},
		{"openai-response", `{"type":"response.completed"}`, true, ""},
		{"openai-response", `{"type":"response.output_text.delta"}`, false, ""},
		{"codex", `{"type":"response.done"}`, true, ""},
		{"claude", `{"type":"message_stop"}`, true, ""},
		{"claude", `{"type":"message_delta","usage":{"output_tokens":9}}`, false,
			"khung mang số liệu chưa phải khung cuối"},
		{"anthropic", `{"type":"message_stop"}`, true, ""},
		{"gemini", `{"candidates":[{"finishReason":"STOP"}],"usageMetadata":{"promptTokenCount":7,"totalTokenCount":9}}`, true, ""},
		{"gemini", `{"candidates":[{"content":{"parts":[{"text":"xin chao"}]}}]}`, false, ""},
		{"gemini", `{"candidates":[{"finishReason":"STOP"}]}`, false,
			"khung dịch từ nguồn khác khai STOP trước cả chữ lẫn số liệu"},
		{"gemini", `{"candidates":[{"finishReason":"STOP"}],"usageMetadata":{"promptTokenCount":0,"totalTokenCount":100}}`, true,
			"nguồn claude dịch sang: chiều vào bằng 0 nhưng khung này đã mang số liệu"},
		{"gemini", `{"candidates":[],"usageMetadata":{"promptTokenCount":100000,"totalTokenCount":100100}}`, false,
			"khung số liệu không có finishReason: máy chủ báo xong ngay sau nó"},
		{"antigravity", `{"candidates":[{"finishReason":"MAX_TOKENS"}],"usageMetadata":{"promptTokenCount":7}}`, true, ""},
		{"ollama", `{"done":true,"prompt_eval_count":10,"eval_count":5}`, true, ""},
		{"ollama", `{"done":false}`, false, ""},
		{"định-dạng-lạ", `{"type":"message_stop"}`, false,
			"định dạng chưa biết thì để lượt xong của máy chủ chốt, không đoán"},
	}
	for _, c := range cases {
		if got := IsFinalChunk(c.format, c.frame); got != c.want {
			t.Errorf("IsFinalChunk(%q, %q) = %v, muốn %v. %s",
				c.format, c.frame, got, c.want, c.why)
		}
	}
}
