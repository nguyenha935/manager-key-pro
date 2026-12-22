package main

import "testing"

// mkpdev phải trả đúng thứ CPA trả: mỗi giá trị chuỗi mang một lớp mã HTML, còn tên
// trường, số lớn và thân không phải JSON thì giữ nguyên.
func TestMaNhuCPA(t *testing.T) {
	for vào, muốn := range map[string]string{
		`{"name":"Tom & 'b' \"c\"","n":9007199254740993}`:  `{"n":9007199254740993,"name":"Tom &amp; &#39;b&#39; &#34;c&#34;"}`,
		`{"a&b":["<i>",{"x":"&amp;"}],"ok":true,"t":null}`: `{"a&b":["&lt;i&gt;",{"x":"&amp;amp;"}],"ok":true,"t":null}`,
		`<!doctype html><b>&`:                              `<!doctype html><b>&`,
		``:                                                 ``,
	} {
		if ra := string(mãNhưCPA([]byte(vào))); ra != muốn {
			t.Errorf("mãNhưCPA(%s)\n  = %s\nmuốn %s", vào, ra, muốn)
		}
	}
}
