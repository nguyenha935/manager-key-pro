package extraprov

import (
	"context"
	"testing"
	"time"
)

func TestXepLoaiCauTraLoi(t *testing.T) {
	for _, ca := range []struct {
		mã      int
		ok, tệp bool
		muốn    Verdict
	}{
		{200, true, true, VerdictOK}, {200, false, false, VerdictTransient}, {0, false, true, VerdictTransient},
		{302, false, false, VerdictTransient}, {408, false, false, VerdictTransient}, {429, false, true, VerdictTransient},
		{503, false, false, VerdictTransient}, {401, false, true, VerdictCredential}, {402, false, false, VerdictCredential},
		{403, false, false, VerdictCredential}, {403, false, true, VerdictUnclear}, {404, false, false, VerdictModel},
		{404, false, true, VerdictUnclear}, {405, false, false, VerdictModel}, {400, false, true, VerdictClient},
		{422, false, false, VerdictClient},
	} {
		if got := VerdictOf(ca.mã, ca.ok, ca.tệp); got != ca.muốn {
			t.Errorf("%+v: %d", ca, got)
		}
	}
}

func TestGopKetQuaCacGiaoThuc(t *testing.T) {
	for _, ca := range []struct {
		tên   string
		mã    []int
		probe bool
		vị    int
		muốn  Verdict
	}{
		{"có đường chạy được", []int{400, -200}, false, 1, VerdictOK},
		{"chê request, đường đoán không có", []int{400, 404, 401}, false, 0, VerdictClient},
		{"chê request, đường đoán trả khuôn khác", []int{400, 200, 404}, false, 0, VerdictClient},
		{"chê request, đường đoán đang bận", []int{400, 404, 429}, false, 2, VerdictUnclear},
		{"đường sai rồi mới chê request", []int{404, 400}, false, 1, VerdictUnclear},
		{"gọi thử: không model, không đường", []int{404, 400}, true, 1, VerdictModel},
		{"gọi thử: model không hợp", []int{400, 404}, true, 0, VerdictClient},
		{"đường sai rồi khoá sai", []int{404, 404, 401}, true, 2, VerdictCredential},
		{"mọi đường đều không có", []int{404, 405}, false, 0, VerdictModel},
		{"bận", []int{404, 503}, false, 1, VerdictTransient},
	} {
		var ds []Answer
		for _, mã := range ca.mã {
			ok := mã < 0
			ds = append(ds, Answer{max(mã, -mã), VerdictOf(max(mã, -mã), ok, false)})
		}
		if i, v := Overall(ds, ca.probe); i != ca.vị || v != ca.muốn {
			t.Errorf("%s: vị trí %d loại %d, muốn %d và %d", ca.tên, i, v, ca.vị, ca.muốn)
		}
	}
}

// TestGoiThuCacKhoa: khoá chết và khoá không có model không tính vào trần; khoá đang bận thì có.
func TestGoiThuCacKhoa(t *testing.T) {
	for _, ca := range []struct {
		tên  string
		mã   []int
		gọi  int
		cuối int
		muốn Verdict
	}{
		{"khoá sống đứng sau bốn khoá hỏng", []int{401, 402, 403, 404, 200, 200}, 5, 200, VerdictOK},
		{"mọi khoá chết", []int{401, 401, 401, 402}, 4, 402, VerdictCredential},
		{"khoá sống đều không có model", []int{404, 403, 404}, 3, 403, VerdictModel},
		{"mọi khoá đều không có model", []int{404, 404}, 2, 404, VerdictModel},
		{"ba khoá bận thì thôi", []int{429, 401, 503, 0, 200}, 4, 0, VerdictTransient},
		{"một khoá còn chưa biết", []int{404, 503, 404}, 3, 503, VerdictTransient},
		{"request bị chê thì khoá nào cũng vậy", []int{401, 400, 200}, 2, 400, VerdictClient},
	} {
		gọi := 0
		cuối, v := ProbeKeys(context.Background(), ca.mã, func(mã int) (int, Verdict) {
			gọi++
			return mã, VerdictOf(mã, mã == 200, false)
		})
		if gọi != ca.gọi || cuối != ca.cuối || v != ca.muốn {
			t.Errorf("%s: gọi %d khoá, ra %d loại %d; muốn %d, %d, %d", ca.tên, gọi, cuối, v, ca.gọi, ca.cuối, ca.muốn)
		}
	}
	// Hết giờ khi còn khoá chưa hỏi: chưa biết, không phải hỏng.
	ctx, huỷ := context.WithCancel(context.Background())
	if _, v := ProbeKeys(ctx, []int{401, 200}, func(mã int) (int, Verdict) { huỷ(); return mã, VerdictOf(mã, false, false) }); v != VerdictTransient {
		t.Errorf("hết giờ: loại %d", v)
	}
	// Các khoá đã hỏi đều chết thì kết quả chưa biết ấy vẫn nói lại câu từ chối.
	ctx, huỷ = context.WithCancel(context.Background())
	if r, v := ProbeKeys(ctx, []int{401, 0, 200}, func(mã int) (int, Verdict) {
		if mã == 0 {
			huỷ()
		}
		return mã, VerdictOf(mã, false, false)
	}); v != VerdictTransient || r != 401 {
		t.Errorf("hết giờ sau một khoá chết: %d loại %d, muốn 401 và chưa biết", r, v)
	}
}

func TestThoiGianNghiCuaKhoa(t *testing.T) {
	for _, ca := range []struct {
		mã    int
		chờ   time.Duration
		mộtTa bool
		muốn  time.Duration
	}{
		{429, time.Hour, false, 10 * time.Minute}, {429, 20 * time.Second, false, 20 * time.Second}, {429, 0, true, time.Minute},
		{503, 0, false, 30 * time.Second}, {401, 0, true, 10 * time.Minute}, {402, 0, false, 10 * time.Minute},
		{403, 0, false, 10 * time.Minute}, {403, 0, true, 30 * time.Second}, {404, 0, true, 0}, {400, 0, false, 0},
	} {
		if got := RestFor(VerdictOf(ca.mã, false, false), ca.mã, ca.chờ, ca.mộtTa); got != ca.muốn {
			t.Errorf("%+v: %s", ca, got)
		}
	}
}
