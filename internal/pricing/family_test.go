package pricing

import (
	"database/sql"
	"os"
	"sort"
	"testing"
)

// TestFormatOf canh phép nhận định dạng, và mỗi hàng dưới đây có mặt vì một lý
// do cụ thể chứ không phải để đủ số.
func TestFormatOf(t *testing.T) {
	for _, tc := range []struct {
		model string
		want  Format
		vi    string
	}{
		{"qwen-image-3.0-pro", FormatImage, "ca thật đang chờ được map"},
		{"qwen-coder-plus", FormatCode, "cùng họ với hàng trên nhưng khác định dạng"},
		{"codex-auto-review", FormatText, "bẫy: codex chứa code"},
		{"codex-mini-latest", FormatText, "phải cùng định dạng với hàng trên, nếu không thì mất ứng viên"},
		{"gemini-2.5-flash-native-audio", FormatAudio, "đa phương thức: nhà cung cấp có dòng giá audio riêng"},
		{"gemini-2.5-pro-preview-tts", FormatSpeech, "speech thắng text"},
		{"gemini-2.5-pro", FormatText, ""},
		{"text-embedding-3-large", FormatEmbedding, ""},
		{"text-embeddings-inference", FormatEmbedding, "embed là tiền tố token"},
		{"rerank-2.5", FormatRerank, ""},
		{"whisper-1", FormatTranscription, ""},
		{"deepseek-v4-flash-vision-exp", FormatText, "vision nhận ảnh vào nhưng trả chữ ra, giá là giá chữ"},
		{"llama-guard-3-8b", FormatModeration, ""},
		{"gpt-image-1.5", FormatImage, ""},
		{"deepinfra/black-forest-labs/flux-1-schnell", FormatImage, "tiền tố nhà bán lại phải bị cắt"},
		{"gemini-2.5-pro:batch", FormatText, "dấu hai chấm phải cắt"},
		{"gemini-3.8-flash-high", FormatText, "hậu tố tầng phải cắt"},
		{"bao-an", FormatText, ""},
		{"", FormatText, ""},
	} {
		if got := FormatOf(tc.model); got != tc.want {
			t.Errorf("FormatOf(%q) = %q, muốn %q %s", tc.model, got, tc.want, tc.vi)
		}
	}
}

// TestFamilyOf canh phép nhận họ. Yêu cầu trung tâm nằm ở ba hàng qwen đầu:
// cùng một họ, và định dạng mới là thứ tách chúng ra.
func TestFamilyOf(t *testing.T) {
	for _, tc := range []struct {
		model string
		want  string
		vi    string
	}{
		{"qwen-image-3.0-pro", "qwen", ""},
		{"qwen-coder-plus", "qwen", "cùng họ với hàng trên"},
		{"qwen3.8-max", "qwen", "cắt đuôi số mới gom được hai cách viết về một hồ"},
		{"qwen3-max", "qwen", ""},
		{"codex-auto-review", "codex", "familyProvider trả rỗng cho tên này"},
		{"codex-mini", "codex", ""},
		{"gemini-pro-agent", "gemini", ""},
		{"gemini-3.1-pro", "gemini", ""},
		{"gemma-3-27b", "gemma", "gemma có bảng giá riêng, không gộp về gemini"},
		{"o3-mini", "o3", "cắt đuôi số sẽ rút về o, nên phép cắt phải tự dừng"},
		{"kimi-k3", "moonshot", ""},
		{"moonshot-v1-8k", "moonshot", ""},
		{"@cf/deepseek-ai/deepseek-v4-pro-0813", "deepseek", "tiền tố nhà bán lại phải bị cắt"},
		{"bao-an", "bao", ""},
		{"", "", ""},
	} {
		if got := FamilyOf(tc.model); got != tc.want {
			t.Errorf("FamilyOf(%q) = %q, muốn %q %s", tc.model, got, tc.want, tc.vi)
		}
	}
}

// TestFamilyProviderKhongDoi ghim rằng đường gắn cờ nhà phát hành không bị phép
// nhận họ mới đụng tới.
//
// Hai hàm trả lời hai câu khác nhau, và câu của familyProvider gộp gpt với o3
// vào một tên. Một ngày nào đó có người thấy chúng giống nhau và gộp lại, thì
// hàng này là thứ nói không.
func TestFamilyProviderKhongDoi(t *testing.T) {
	for _, tc := range []struct{ model, wantProvider, wantFamily string }{
		{"o3-mini", "openai", "o3"},
		{"gpt-5.5", "openai", "gpt"},
		{"gemma-3-27b", "google", "gemma"},
	} {
		if got := familyProvider(tc.model); got != tc.wantProvider {
			t.Errorf("familyProvider(%q) = %q, muốn %q", tc.model, got, tc.wantProvider)
		}
		if got := FamilyOf(tc.model); got != tc.wantFamily {
			t.Errorf("FamilyOf(%q) = %q, muốn %q", tc.model, got, tc.wantFamily)
		}
	}
}

// TestNameTokensCatDungChoDaCat canh phần cắt tên, vì cả hai hàm trên đứng trên
// nó.
func TestNameTokensCatDungChoDaCat(t *testing.T) {
	for _, tc := range []struct {
		model string
		want  []string
	}{
		{"gemini-2.5-pro:batch", []string{"gemini", "2.5", "pro", "batch"}},
		{"deepinfra/google/gemini-3.5", []string{"gemini", "3.5"}},
		{"gemini-3.8-flash-high", []string{"gemini", "3.8", "flash"}},
		{"gpt_oss_120b", []string{"gpt", "oss", "120b"}},
		{"MiMo V2.5 (Free)", []string{"mimo", "v2.5"}},
		{"", nil},
	} {
		got := nameTokens(tc.model)
		if len(got) != len(tc.want) {
			t.Errorf("nameTokens(%q) = %v, muốn %v", tc.model, got, tc.want)
			continue
		}
		for i := range got {
			if got[i] != tc.want[i] {
				t.Errorf("nameTokens(%q) = %v, muốn %v", tc.model, got, tc.want)
				break
			}
		}
	}
}

// TestPhanBoDinhDangTrenDuLieuThat phân loại TOÀN BỘ bảng giá đã đồng bộ của
// một tệp dữ liệu thật và in phân bố ra.
//
// Nó không khẳng định một con số cố định, vì bảng giá đổi mỗi lần đồng bộ. Nó
// khẳng định hai điều không được phép đổi: mọi tên đều phân loại được, và nhóm
// chữ vẫn là nhóm áp đảo. Một thay đổi làm nhóm chữ tụt xuống dưới hai phần ba
// nghĩa là một luật định dạng vừa quét nhầm cả bảng.
//
// Đặt MKP_PRICING_DB trỏ tới một BẢN SAO tệp dữ liệu để chạy.
func TestPhanBoDinhDangTrenDuLieuThat(t *testing.T) {
	path := os.Getenv("MKP_PRICING_DB")
	if path == "" {
		t.Skip("đặt MKP_PRICING_DB=<bản sao mkp.db> để chạy")
	}
	db, err := sql.Open("sqlite", "file:"+path+"?mode=ro")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = db.Close() }()

	rows, err := db.Query(`SELECT DISTINCT model FROM pricing_base`)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = rows.Close() }()

	bare := map[string]bool{}
	for rows.Next() {
		var model string
		if err := rows.Scan(&model); err != nil {
			t.Fatal(err)
		}
		bare[bareName(model)] = true
	}
	if err := rows.Err(); err != nil {
		t.Fatal(err)
	}

	byFormat := map[Format]int{}
	families := map[string]int{}
	for name := range bare {
		if name == "" {
			continue
		}
		byFormat[FormatOf(name)]++
		if family := FamilyOf(name); family == "" {
			t.Errorf("tên %q không nhận ra họ nào", name)
		} else {
			families[family]++
		}
	}

	total := 0
	for _, n := range byFormat {
		total += n
	}
	if total == 0 {
		t.Fatal("bảng giá rỗng, phép kiểm này không nói được gì")
	}
	names := make([]string, 0, len(byFormat))
	for f := range byFormat {
		names = append(names, string(f))
	}
	sort.Strings(names)
	for _, f := range names {
		t.Logf("%-14s %5d", f, byFormat[Format(f)])
	}
	t.Logf("tổng %d tên trần, %d họ", total, len(families))

	if got := byFormat[FormatText]; got*3 < total*2 {
		t.Errorf("nhóm chữ chỉ còn %d trên %d tên, một luật định dạng đang quét quá rộng", got, total)
	}
}
