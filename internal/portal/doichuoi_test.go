package portal

import (
	"errors"
	"net/http"
	"testing"

	"github.com/nguyenha935/manager-key-pro/internal/crypto"
	"github.com/nguyenha935/manager-key-pro/internal/keys"
	"github.com/nguyenha935/manager-key-pro/internal/store"
)

// TestChuKeyTuDoiDuocChuoi canh chiều thuận của tuyến đổi chuỗi.
//
// Chủ key phải làm được việc này mà không chờ người vận hành: chuỗi lộ thì mỗi
// phút chờ là một phút người khác gọi được bằng key của họ.
func TestChuKeyTuDoiDuocChuoi(t *testing.T) {
	h := newHarness(t)
	h.set(settingRegistrationOpen, "1")
	client := h.register("chukey", "matkhaurat-dai")
	key := h.makeKey(h.userID(client), "key cua toi")
	cũ, errCũ := keys.Reveal(h.db, testSecret, key.ID)
	if errCũ != nil {
		t.Fatalf("đọc chuỗi cũ: %v", errCũ)
	}

	status, body := h.call(client, "POST", "/me/keys/regenerate",
		map[string]string{"id": key.ID}, nil)
	if status != http.StatusOK {
		t.Fatalf("đổi chuỗi trả %d: %v", status, body)
	}
	mới, _ := body["plaintext"].(string)
	if mới == "" {
		t.Fatal("thân trả lời không mang chuỗi mới")
	}
	if mới == cũ {
		t.Fatal("chuỗi mới trùng chuỗi cũ")
	}

	// Chuỗi CŨ chết, chuỗi MỚI sống, và vẫn là CHÍNH key đó.
	if _, err := keys.ByHash(h.db, crypto.HashKey(cũ)); !errors.Is(err, store.ErrNotFound) {
		t.Errorf("chuỗi cũ vẫn tra được, lỗi nhận được: %v", err)
	}
	theoMới, errMới := keys.ByHash(h.db, crypto.HashKey(mới))
	if errMới != nil {
		t.Fatalf("chuỗi mới không tra được: %v", errMới)
	}
	if theoMới.ID != key.ID || theoMới.Name != "key cua toi" {
		t.Errorf("chuỗi mới trỏ tới %q tên %q", theoMới.ID, theoMới.Name)
	}

	// Lộ lại key phải ra chuỗi mới: hai đường cùng đọc một hàng, lệch nhau là
	// giao diện nói dối.
	_, xem := h.call(client, "POST", "/me/keys/reveal",
		map[string]string{"id": key.ID}, nil)
	if plaintext, _ := xem["plaintext"].(string); plaintext != mới {
		t.Error("lộ lại key không ra chuỗi mới")
	}

	// Dòng sổ thao tác, kèm địa chỉ: "ai đã đổi chuỗi key này" là câu luôn
	// được hỏi sau một vụ rò rỉ.
	var số int
	var ip string
	if err := h.db.SQL().QueryRow(
		`SELECT COUNT(*), COALESCE(MAX(ip), '') FROM audit_log
		  WHERE action = ? AND key_id = ?`,
		"portal.key.regenerate", key.ID).Scan(&số, &ip); err != nil {
		t.Fatalf("đọc sổ thao tác: %v", err)
	}
	if số != 1 {
		t.Errorf("sổ thao tác có %d dòng đổi chuỗi, muốn 1", số)
	}
	if ip == "" {
		t.Error("dòng sổ thao tác không ghi địa chỉ")
	}
}
