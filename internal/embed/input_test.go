package embed

import (
	"encoding/json"
	"reflect"
	"strings"
	"testing"
)

// pngNho là chữ ký đầu của một tệp PNG, dạng base64 trần.
const pngNho = "iVBORw0KGgoAAAANSUhEUgAAAAgAAAAI"

func TestDocInputKhuonChung(t *testing.T) {
	cases := []struct {
		ten   string
		input string
		items []item
		docs  [][]string
		count int
	}{
		{"mảng phần kiểu chat", `[[{"type":"text","text":"mèo"},{"type":"image_url","image_url":{"url":"data:image/png;base64,` + pngNho + `"}}]]`,
			[]item{{{text: "mèo"}, {kind: kindImage, data: pngNho, mime: "image/png"}}}, nil, 1},
		{"content của Voyage", `[{"content":[{"type":"image_url","image_url":"https://x.test/a/cat.JPG"},{"type":"video_base64","video_base64":"data:video/mp4;base64,AAAA"}]}]`,
			[]item{{{kind: kindImage, url: "https://x.test/a/cat.JPG", mime: "image/jpeg"}, {kind: kindVideo, data: "AAAA", mime: "video/mp4"}}}, nil, 1},
		{"một phần đứng riêng là một mục", `[{"type":"text","text":"a"},"b"]`,
			[]item{{{text: "a"}}, {{text: "b"}}}, nil, 2},
		{"khuôn Jina", `[{"text":"a"},{"image":"` + pngNho + `"}]`,
			[]item{{{text: "a"}}, {{kind: kindImage, data: pngNho, mime: "image/png"}}}, nil, 2},
		{"âm thanh và tệp", `[[{"type":"input_audio","input_audio":{"data":"SUQz","format":"mp3"}},{"type":"file","file":{"file_data":"data:application/pdf;base64,JVBE"}}]]`,
			[]item{{{kind: kindAudio, data: "SUQz", mime: "audio/mpeg"}, {kind: kindFile, data: "JVBE", mime: "application/pdf"}}}, nil, 1},
		{"tài liệu chia đoạn", `[["đoạn 1","đoạn 2"],["đoạn 3"]]`,
			nil, [][]string{{"đoạn 1", "đoạn 2"}, {"đoạn 3"}}, 3},
	}
	for _, c := range cases {
		req, err := parseEmbedRequest([]byte(`{"model":"m","input":` + c.input + `}`))
		if err != nil {
			t.Errorf("%s: lỗi %v", c.ten, err)
			continue
		}
		if !reflect.DeepEqual(req.items, c.items) || !reflect.DeepEqual(req.docs, c.docs) || req.count != c.count {
			t.Errorf("%s:\n items=%+v\n docs=%v count=%d\nmuốn\n items=%+v\n docs=%v count=%d",
				c.ten, req.items, req.docs, req.count, c.items, c.docs, c.count)
		}
	}
}

func TestDocInputTuChoiDangHong(t *testing.T) {
	cases := []struct{ input, err string }{
		{`[["a"],[1,2]]`, "trộn"},
		{`[["a"],"b"]`, "trộn"},
		{`[[1,2],"b"]`, "trộn"},
		{`[[]]`, "rỗng"},
		{`[["a",1]]`, "chuỗi"},
		{`[[{"type":"text","text":"a"},"b"]]`, "đối tượng"},
		{`[{"type":"audio_url","audio_url":"x"}]`, "không hỗ trợ"},
		{`[{"type":"text"}]`, "text"},
		{`[{"type":"image_url","image_url":{"url":""}}]`, "thiếu nguồn"},
		{`[{"type":"image_url","image_url":"data:image/png,abc"}]`, "data URI"},
		{`[{"content":[]}]`, "content"},
		{`[{"foo":"bar"}]`, "type"},
		{`[true]`, "input"},
	}
	for _, c := range cases {
		_, err := parseEmbedRequest([]byte(`{"model":"m","input":` + c.input + `}`))
		if err == nil || !strings.Contains(err.Error(), c.err) {
			t.Errorf("%s: lỗi %v, muốn chứa %q", c.input, err, c.err)
		}
	}
	// Trần đếm theo VECTOR, nên một tài liệu nhiều đoạn cũng bị chặn.
	doc := `[["x"` + strings.Repeat(`,"x"`, maxInputs) + `]]`
	if _, err := parseEmbedRequest([]byte(`{"model":"m","input":` + doc + `}`)); err == nil {
		t.Errorf("%d đoạn lọt qua trần %d vector", maxInputs+1, maxInputs)
	}
}

func TestPhanGeminiTheoLoiGuiTep(t *testing.T) {
	cases := []struct {
		p    part
		want string
	}{
		{part{text: ""}, `{"text":""}`},
		{part{kind: kindImage, data: "QUJD", mime: "image/png"}, `{"inlineData":{"data":"QUJD","mimeType":"image/png"}}`},
		{part{kind: kindVideo, url: "https://x.test/v"}, `{"fileData":{"fileUri":"https://x.test/v","mimeType":"video/mp4"}}`},
		{part{kind: kindImage, data: "QUJD"}, `{"inlineData":{"data":"QUJD","mimeType":"image/jpeg"}}`},
	}
	for _, c := range cases {
		got, _ := json.Marshal(geminiPart(c.p))
		if string(got) != c.want {
			t.Errorf("%+v: %s, muốn %s", c.p, got, c.want)
		}
	}
}
