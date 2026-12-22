package portal

import (
	"net/http"
	"testing"
	"time"

	"github.com/nguyenha935/manager-key-pro/internal/keys"
)

// Bộ kiểm này canh TRỤC THỜI GIAN của biểu đồ: cột một ngày là một ngày lịch của
// người xem, và ngày không có lượt nào vẫn có cột.

// giờVN là múi giờ của người xem trong bộ kiểm; trình duyệt của họ gửi tz=-420.
var giờVN = time.FixedZone("VN", 7*3600)

// haiGiờSáng là 02:00 giờ Việt Nam của n ngày trước, và đầu ngày ấy. Theo giờ
// UTC thì lúc đó còn là ngày hôm trước.
func haiGiờSáng(n int) (at, đầuNgày int64) {
	nay := time.Now().In(giờVN)
	ngày := time.Date(nay.Year(), nay.Month(), nay.Day()-n, 0, 0, 0, 0, giờVN)
	return ngày.Add(2 * time.Hour).UnixMilli(), ngày.UnixMilli()
}

func (h *harness) gieoLượt(id, userID, keyID string, at int64) {
	h.t.Helper()
	if _, err := h.db.SQL().Exec(`
		INSERT INTO requests (request_id, key_id, user_id, model_requested, model_resolved,
			started_at, finalized_at, outcome)
		VALUES (?, ?, ?, 'm', 'm', ?, ?, 'ok')`, id, keyID, userID, at, at); err != nil {
		h.t.Fatalf("gieo lượt %s: %v", id, err)
	}
}

// cộtCóLượt trả mốc đầu của mọi cột có lượt gọi, và canh các cột đều bước.
func cộtCóLượt(t *testing.T, tên string, cột []any, trường string, bước int64) []int64 {
	t.Helper()
	có := []int64{}
	trước := int64(0)
	for _, c := range cột {
		m, _ := c.(map[string]any)
		at := int64(m[trường].(float64))
		if trước != 0 && at-trước != bước {
			t.Errorf("%s: hai cột kề nhau cách %d ms, muốn %d", tên, at-trước, bước)
		}
		trước = at
		if m["requests"].(float64) > 0 {
			có = append(có, at)
		}
	}
	return có
}

func TestBieuDoTrangChuDungNgayCuaNguoiXem(t *testing.T) {
	h := newHarness(t)
	h.set(settingRegistrationOpen, "1")
	c := h.register("nguoixem", "matkhaurat-dai")
	ngày := int64(24 * 3600 * 1000)

	// Cả khoảng không có lượt nào: danh sách rỗng, để trang nói ra bằng chữ.
	if _, body := h.call(c, "GET", "/me/stats?range=7d&tz=-420", nil, nil); body["points"] == nil ||
		len(body["points"].([]any)) != 0 {
		t.Errorf("chưa có lượt nào mà points = %v, muốn []", body["points"])
	}

	at, đầuNgày := haiGiờSáng(2)
	h.gieoLượt("sang", h.userID(c), "k_1", at)
	vừaRồi := time.Now().Add(-time.Hour).UnixMilli()
	h.gieoLượt("vua", h.userID(c), "k_1", vừaRồi)

	for _, ca := range []struct {
		khoảng string
		số     int
		bước   int64
		muốn   int64
	}{
		{"24h", 25, 3600 * 1000, vừaRồi / 3600_000 * 3600_000},
		{"7d", 8, ngày, đầuNgày},
		{"30d", 31, ngày, đầuNgày},
	} {
		status, body := h.call(c, "GET", "/me/stats?tz=-420&range="+ca.khoảng, nil, nil)
		if status != http.StatusOK {
			t.Fatalf("%s trả %d: %v", ca.khoảng, status, body)
		}
		points, _ := body["points"].([]any)
		if len(points) != ca.số {
			t.Errorf("%s có %d cột, muốn %d (đủ mọi cột của khoảng)", ca.khoảng, len(points), ca.số)
		}
		if có := cộtCóLượt(t, ca.khoảng, points, "at", ca.bước); len(có) == 0 || có[0] != ca.muốn {
			t.Errorf("%s: lượt gọi nằm ở cột %v, muốn cột đầu tiên là %d", ca.khoảng, có, ca.muốn)
		}
	}

	// tz sai hay vắng không làm hỏng câu trả lời, và không đổi tổng.
	for _, tz := range []string{"", "abc", "99999999999999999999", "-99999", "99999"} {
		status, body := h.call(c, "GET", "/me/stats?range=7d&tz="+tz, nil, nil)
		if status != http.StatusOK {
			t.Fatalf("tz=%q trả %d: %v", tz, status, body)
		}
		points, _ := body["points"].([]any)
		tổng := 0.0
		for _, p := range points {
			tổng += p.(map[string]any)["requests"].(float64)
		}
		if len(points) != 8 || tổng != 2 {
			t.Errorf("tz=%q: %d cột, tổng %v lượt; muốn 8 cột và 2 lượt", tz, len(points), tổng)
		}
	}
}

// Khối Hạn mức đã dùng có ba lối vào trên cổng, và cả ba phải theo múi giờ người
// xem. Lượt kiểm key đầu tiên tự chọn mốc, nên nó cũng ra được cột một ngày.
func TestHanMucDaDungDungNgayCuaNguoiXem(t *testing.T) {
	h := newHarness(t)
	h.set(settingRegistrationOpen, "1")
	c := h.register("nguoixem", "matkhaurat-dai")
	userID := h.userID(c)
	k := h.makeKey(userID, "key")
	chuỗi, err := keys.Reveal(h.db, testSecret, k.ID)
	if err != nil {
		t.Fatal(err)
	}
	bearer := map[string]string{"Authorization": "Bearer " + chuỗi}
	at, đầuNgày := haiGiờSáng(20)
	h.gieoLượt("sang", userID, k.ID, at)

	for _, tuyến := range []string{
		"/me/usage?range=30d&tz=-420&key_id=" + k.ID,
		"/v1/key/usage?range=30d&tz=-420",
		"/v1/key/check?tz=-420",
	} {
		status, body := h.call(c, "GET", tuyến, nil, bearer)
		if status != http.StatusOK {
			t.Fatalf("%s trả %d: %v", tuyến, status, body)
		}
		if khối, có := body["usage"].(map[string]any); có {
			body = khối
		}
		cột, _ := body["buckets"].([]any)
		if có := cộtCóLượt(t, tuyến, cột, "start", dayMs); len(có) != 1 || có[0] != đầuNgày {
			t.Errorf("%s: lượt gọi nằm ở cột %v, muốn %d", tuyến, có, đầuNgày)
		}
	}
}
