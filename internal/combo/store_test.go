package combo

import (
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/nguyenha935/manager-key-pro/internal/store"
)

// TestLuatLuuCombo: combo sai thì không lưu, và lưu hỏng thì không đổi gì.
func TestLuatLuuCombo(t *testing.T) {
	s := kho(t, đặt("co-san", "a", "b"))
	cũ, _ := s.Book().Find("co-san")
	với := func(f func(*Combo)) Combo { c := đặt("moi", "a", "b"); f(&c); return c }
	sai := map[string]Combo{
		"thiếu tên":           với(func(c *Combo) { c.Alias = " " }),
		"tên có ngoặc":        với(func(c *Combo) { c.Alias = "moi(high)" }),
		"tên có khoảng trắng": với(func(c *Combo) { c.Alias = "mo i" }),
		"tên quá dài":         với(func(c *Combo) { c.Alias = strings.Repeat("a", maxName+1) }),
		"trùng tên":           với(func(c *Combo) { c.Alias = "CO-SAN" }),
		"tên đang là model":   với(func(c *Combo) { c.Alias = "B" }),
		"không model nào":     với(func(c *Combo) { c.Models = nil }),
		"model rỗng":          với(func(c *Combo) { c.Models[1] = " " }),
		"model trùng":         với(func(c *Combo) { c.Models[1] = "A" }),
		"chứa combo khác":     với(func(c *Combo) { c.Models[1] = "Co-San(high)" }),
		"chứa chính nó":       {ID: cũ.ID, Models: []string{"co-san"}},
		"quá nhiều model":     với(func(c *Combo) { c.Models = make([]string, maxModels+1) }),
	}
	trước := s.Book()
	for tên, c := range sai {
		if _, err := s.Save(c); !errors.Is(err, ErrInvalid) {
			t.Errorf("%s: %v", tên, err)
		}
	}
	if s.Book() != trước {
		t.Error("lưu hỏng mà bảng trong bộ nhớ đã đổi")
	}
	for _, err := range []error{
		func() error { _, err := s.Delete("khong-co"); return err }(),
		func() error { _, err := s.SetEnabled("khong-co", true); return err }(),
		func() error { _, err := s.Save(Combo{ID: "khong-co"}); return err }(),
	} {
		if !errors.Is(err, store.ErrNotFound) {
			t.Errorf("mã lạ: %v", err)
		}
	}
}

// TestLuatDocLaiNhuDaLuu: mở lại từ DB ra đúng thứ đã lưu, đúng thứ tự model; xoá thì không để lại gì.
func TestLuatDocLaiNhuDaLuu(t *testing.T) {
	s := kho(t, đặt("Xep-Sau", "a"), đặt("cha", "z", "m(high)", "m(low)"))
	cha, _ := s.Book().Find("CHA")
	sửa := *cha
	sửa.Alias, sửa.Models = "tên khác bị bỏ qua", []string{"m(high)", " b ", "z"}
	if _, err := s.Save(sửa); err != nil {
		t.Fatal(err)
	}
	mới, err := Open(s.db)
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(mới.Book().All(), s.Book().All()) || len(mới.Book().All()) != 2 {
		t.Fatalf("đọc lại %+v khác bộ nhớ %+v", mới.Book().All(), s.Book().All())
	}
	if c, _ := mới.Book().Find("cha"); c.Alias != "cha" || c.CreatedAt != cha.CreatedAt {
		t.Fatalf("%+v", c)
	}
	if got := mới.Targets("cha(low)"); !reflect.DeepEqual(got, []string{"m(high)", "b", "z"}) {
		t.Fatalf("model %v", got)
	}
	for _, c := range s.Book().All() {
		if _, err := s.Delete(c.ID); err != nil {
			t.Fatal(err)
		}
	}
	var n int
	if err := s.db.SQL().QueryRow(`SELECT (SELECT COUNT(*) FROM combos) + (SELECT COUNT(*) FROM combo_models)`).Scan(&n); err != nil || n != 0 || s.Owns("cha") {
		t.Fatalf("combo đã xoá còn để lại %d hàng (%v)", n, err)
	}
}

const cấuHìnhNhập = `
plugins:
  configs:
    model-router:
      enabled: false
      fallback:
        no_fallback_on_status: [429]
      routes:
        - alias: cha
          strategy: priority
          cooldown_seconds: 30
          targets:
            - model: m1
              weight: 1
            - group: con
            - provider: codex
              model: m2
            - family: openai
              model: m2
        - alias: con
          strategy: round-robin
          targets:
            - model: m3
              weight: 4
            - model: m1
        - alias: da-co
          models: [m9]
`

// TestLuatDocPluginKhac: combo của plugin định tuyến chạy cạnh MKP được trải ra đủ model, đúng thứ tự,
// không lặp, kể cả nhóm lồng nhau và cách khai cũ.
func TestLuatDocPluginKhac(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.yaml")
	if err := os.WriteFile(path, []byte(strings.Replace(cấuHìnhNhập, "enabled: false", "enabled: true", 1)), 0o600); err != nil {
		t.Fatal(err)
	}
	r := NewRouter(func() string { return path })
	for tên, muốn := range map[string][]string{"cha": {"m1", "m3", "m2"}, "con": {"m3", "m1"}, "da-co": {"m9"}, "khong-co": nil} {
		if got := r.Targets(tên); !reflect.DeepEqual(got, muốn) {
			t.Errorf("%s: đọc ra %v, muốn %v", tên, got, muốn)
		}
	}
}
