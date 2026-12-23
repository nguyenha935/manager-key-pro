// Package store giữ cơ sở dữ liệu SQLite: lược đồ, kết nối, và các kho dữ
// liệu mỏng bọc quanh từng bảng.
//
// Lược đồ khởi tạo nằm trọn trong schema.sql ở bậc SchemaVersion; các bậc nâng
// cấp một chiều nằm trong upgrade.go và chỉ chạy các DDL tức thì lúc khởi động.
// Mở một tệp dữ liệu mang phiên bản mã nguồn không biết đọc là lỗi (ErrSchemaMismatch).
package store

import (
	"context"
	"database/sql"
	_ "embed"
	"errors"
	"fmt"
	"io/fs"
	"log"
	"os"
	"time"

	_ "modernc.org/sqlite" // trình điều khiển thuần Go, không cần bộ công cụ C

	"github.com/nguyenha935/manager-key-pro/internal/dia"
)

//go:embed schema.sql
var schemaSQL string

// SchemaVersion là phiên bản lược đồ mà mã nguồn này biết đọc.
const SchemaVersion = 22

// ErrSchemaMismatch báo tệp dữ liệu thuộc về một phiên bản khác.
var ErrSchemaMismatch = errors.New("phiên bản lược đồ không khớp")

// ErrNotFound dùng chung cho mọi kho dữ liệu khi không có hàng nào khớp.
var ErrNotFound = errors.New("không tìm thấy")

// DB bọc kết nối SQLite dùng chung cho mọi kho dữ liệu.
type DB struct {
	sql *sql.DB
	// screens là các chỗ dành cho màn hình, xem ScreenSlots.
	screens chan struct{}
}

// CỡHồ là số kết nối tối đa của hồ.
//
// SQLite chỉ cho một người ghi tại một thời điểm. Giữ hồ kết nối nhỏ để không
// có nhiều kết nối cùng xếp hàng chờ khoá ghi. Cái giá là một giao dịch ghi
// KHÔNG BAO GIỜ được xin thêm kết nối của hồ: nó giữ khoá trong lúc chờ những
// kết nối đang chờ chính khoá ấy. Mở ra ngoài gói vì phép kiểm chùm request
// đồng thời phải chạy trên đúng cỡ hồ của bản thật.
const CỡHồ = 4

// ScreenSlots là số lời gọi của màn hình (trang quản trị, cổng người dùng) được
// chạy cùng lúc, xem HoldScreen.
//
// Hai trên bốn kết nối: hai kết nối còn lại luôn để dành cho đường request của
// khách. Ngày 2026-11-13 trang Tổng quan hỏi khối thống kê ba giây một lần, mỗi
// lượt tốn ba tới năm giây, và các lượt chồng lên nhau. Từ 14:08 tới 14:19 mỗi
// lượt kéo dài một tới hai phút, hook của plugin phải chờ kết nối tới khi máy
// chủ huỷ, và khách nhận 401 sau đúng tám giây.
const ScreenSlots = CỡHồ - 2

// ScreenWait là thời gian tối đa một lời gọi của màn hình chờ chỗ.
//
// Hết chỗ là hệ đang bận. Trả lỗi bận sau vài giây tốt hơn để lời gọi xếp hàng
// tới khi máy chủ cắt nó sau hai phút, vì hàng đợi ấy chính là thứ đã nghẽn.
const ScreenWait = 10 * time.Second

// ErrScreenBusy báo mọi chỗ của màn hình đang bận quá ScreenWait.
var ErrScreenBusy = errors.New("hệ đang bận, thử lại sau ít giây")

// Open mở tệp dữ liệu và áp lược đồ. Gọi lại trên tệp đã có là an toàn: mọi
// câu lệnh trong schema.sql đều có IF NOT EXISTS, và khung nhìn được dựng lại
// trong cùng giao dịch.
func Open(path string) (*DB, error) {
	if errFile := createPrivate(path); errFile != nil {
		return nil, errFile
	}
	return mở(path, "&_pragma=journal_mode(WAL)", func(d *DB) error { return d.prepare(path) })
}

// OpenExisting mở một tệp dữ liệu đã có mà KHÔNG áp lược đồ và không nâng bậc:
// đường của công cụ dòng lệnh, thứ có thể dựng từ bản mã khác với plugin đang
// chạy trên chính tệp ấy.
//
// Nâng bậc là một chiều, nên một công cụ mới hơn mà tự nâng thì plugin đang chạy
// không mở lại được tệp của mình. Vì vậy chỉ nhận đúng bậc, lệch chiều nào cũng
// trả ErrSchemaMismatch.
func OpenExisting(path string) (*DB, error) {
	if _, errStat := os.Stat(path); errStat != nil {
		return nil, fmt.Errorf("mở tệp dữ liệu: %w", errStat)
	}
	return mở(path, "", func(d *DB) error {
		var version int
		if errRow := d.sql.QueryRow(`SELECT version FROM schema_meta WHERE id = 1`).Scan(&version); errRow != nil {
			return fmt.Errorf("%q không phải tệp dữ liệu của Manager Key Pro: %w", path, errRow)
		}
		if version != SchemaVersion {
			return lệchBậc(version)
		}
		return nil
	})
}

// lệchBậc nói cả hai con số: người đọc cần biết bên nào mới hơn.
func lệchBậc(version int) error {
	return fmt.Errorf("%w: tệp dữ liệu phiên bản %d, mã nguồn đọc phiên bản %d",
		ErrSchemaMismatch, version, SchemaVersion)
}

func mở(path, pragma string, sẵnSàng func(*DB) error) (*DB, error) {
	// _txlock=immediate cho giao dịch ghi giành khoá ngay từ đầu. Đây là điều
	// kiện của phép chống ghi hai lần ở cửa chốt tiền: hai luồng cùng muốn
	// chốt một request thì một luồng phải thấy xung đột NGAY, chứ không phải
	// sau khi đã đọc xong và tưởng mình là người duy nhất.
	dsn := fmt.Sprintf(
		"file:%s?_pragma=busy_timeout(5000)%s&_pragma=foreign_keys(ON)&_txlock=immediate",
		path, pragma)
	handle, errOpen := sql.Open("sqlite", dsn)
	if errOpen != nil {
		return nil, fmt.Errorf("mở sqlite %q: %w", path, errOpen)
	}
	handle.SetMaxOpenConns(CỡHồ)
	handle.SetMaxIdleConns(CỡHồ)
	handle.SetConnMaxLifetime(time.Hour)

	db := &DB{sql: handle, screens: make(chan struct{}, ScreenSlots)}
	if errPrepare := sẵnSàng(db); errPrepare != nil {
		if errClose := handle.Close(); errClose != nil {
			return nil, fmt.Errorf("%w (và đóng kết nối: %v)", errPrepare, errClose)
		}
		return nil, errPrepare
	}
	return db, nil
}

// createPrivate tạo tệp dữ liệu mới với quyền chỉ chủ tệp đọc được.
//
// Tệp mang băm mật khẩu, phiên đăng nhập và bản mã của mọi key. SQLite tự tạo
// thì quyền theo umask, thường là 0644: mọi user trên máy đọc được. Các tệp
// -wal và -shm được SQLite cho cùng quyền với tệp chính.
//
// Tệp đã có thì KHÔNG đụng tới quyền: người vận hành có thể đã mở nó cho một
// công cụ khác, và đó là quyết định của họ.
func createPrivate(path string) error {
	f, err := os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
	if errors.Is(err, fs.ErrExist) {
		return nil
	}
	if err != nil {
		return fmt.Errorf("tạo tệp dữ liệu %q: %w", path, err)
	}
	return f.Close()
}

// prepare áp lược đồ rồi kiểm phiên bản.
//
// Việc duy nhất chạy lúc mở là áp lược đồ. Không quét bảng, không sửa dữ liệu,
// không điền cột. Bài học đã trả giá: một bậc nâng cấp của bản trước quét 9.700
// hàng trên tệp dữ liệu 160MB, làm quá trình khởi động mất hơn bốn phút, và
// trong suốt bốn phút đó máy chủ chưa mở cổng nào nên toàn hệ thống trả lỗi.
func (d *DB) prepare(path string) error {
	// Đọc phiên bản TRƯỚC khi áp lược đồ: khung nhìn của lược đồ mới gọi tên
	// cột chưa có trên bảng cũ, nên bậc nâng cấp phải chạy trước.
	var version int
	errRow := d.sql.QueryRow(`SELECT version FROM schema_meta WHERE id = 1`).Scan(&version)
	// Tệp của bản mới hơn, hay của bản trước khi viết lại (bậc 37), thì dừng ngay ở
	// đây: chưa câu lệnh nào ghi. Plugin đang phục vụ có thể đang mở chính tệp ấy.
	if errRow == nil && (version < 1 || version > SchemaVersion) {
		return lệchBậc(version)
	}
	if errRow == nil && version >= 1 && version < SchemaVersion {
		d.chụpTrướcNâng(path, version)
	}
	if errRow == nil && version == 1 {
		if errUp := upgradeV1ToV2(context.Background(), d.sql); errUp != nil {
			return errUp
		}
		version = 2
	}
	if errRow == nil && version == 2 {
		if errUp := upgradeV2ToV3(context.Background(), d.sql); errUp != nil {
			return errUp
		}
		version = 3
	}
	if errRow == nil && version == 3 {
		if errUp := upgradeV3ToV4(context.Background(), d.sql); errUp != nil {
			return errUp
		}
		version = 4
	}
	if errRow == nil && version == 4 {
		if errUp := upgradeV4ToV5(context.Background(), d.sql); errUp != nil {
			return errUp
		}
		version = 5
	}
	if errRow == nil && version == 5 {
		if errUp := upgradeV5ToV6(context.Background(), d.sql); errUp != nil {
			return errUp
		}
		version = 6
	}
	if errRow == nil && version == 6 {
		if errUp := upgradeV6ToV7(context.Background(), d.sql); errUp != nil {
			return errUp
		}
		version = 7
	}
	if errRow == nil && version == 7 {
		if errUp := upgradeV7ToV8(context.Background(), d.sql); errUp != nil {
			return errUp
		}
		version = 8
	}
	if errRow == nil && version == 8 {
		if errUp := upgradeV8ToV9(context.Background(), d.sql); errUp != nil {
			return errUp
		}
		version = 9
	}
	if errRow == nil && version == 9 {
		if errUp := upgradeV9ToV10(context.Background(), d.sql); errUp != nil {
			return errUp
		}
		version = 10
	}
	if errRow == nil && version == 10 {
		if errUp := upgradeV10ToV11(context.Background(), d.sql); errUp != nil {
			return errUp
		}
		version = 11
	}
	if errRow == nil && version == 11 {
		if errUp := upgradeV11ToV12(context.Background(), d.sql); errUp != nil {
			return errUp
		}
		version = 12
	}
	if errRow == nil && version == 12 {
		if errUp := upgradeV12ToV13(context.Background(), d.sql); errUp != nil {
			return errUp
		}
		version = 13
	}
	if errRow == nil && version == 13 {
		if errUp := upgradeV13ToV14(context.Background(), d.sql); errUp != nil {
			return errUp
		}
		version = 14
	}
	if errRow == nil && version == 14 {
		if errUp := upgradeV14ToV15(context.Background(), d.sql); errUp != nil {
			return errUp
		}
		version = 15
	}
	if errRow == nil && version == 15 {
		if errUp := upgradeV15ToV16(context.Background(), d.sql); errUp != nil {
			return errUp
		}
		version = 16
	}
	if errRow == nil && version == 16 {
		if errUp := upgradeV16ToV17(context.Background(), d.sql); errUp != nil {
			return errUp
		}
		version = 17
	}
	if errRow == nil && version == 17 {
		if errUp := upgradeV17ToV18(context.Background(), d.sql); errUp != nil {
			return errUp
		}
		version = 18
	}
	if errRow == nil && version == 18 {
		if errUp := upgradeV18ToV19(context.Background(), d.sql); errUp != nil {
			return errUp
		}
		version = 19
	}
	if errRow == nil && version == 19 {
		if errUp := upgradeV19ToV20(context.Background(), d.sql); errUp != nil {
			return errUp
		}
		version = 20
	}
	if errRow == nil && version == 20 {
		if errUp := upgradeV20ToV21(context.Background(), d.sql); errUp != nil {
			return errUp
		}
		version = 21
	}
	if errRow == nil && version == 21 {
		if errUp := upgradeV21ToV22(context.Background(), d.sql); errUp != nil {
			return errUp
		}
		version = 22
	}
	// Một giao dịch, vì lược đồ XOÁ rồi dựng lại khung nhìn: chạy rời từng câu thì
	// một lượt đọc của tiến trình khác rơi vào giữa không thấy khung nhìn đâu cả.
	if errTx := d.Tx(func(tx *sql.Tx) error {
		_, errExec := tx.Exec(schemaSQL)
		return errExec
	}); errTx != nil {
		return fmt.Errorf("áp lược đồ: %w", errTx)
	}
	errRow = d.sql.QueryRow(`SELECT version FROM schema_meta WHERE id = 1`).Scan(&version)
	switch {
	case errors.Is(errRow, sql.ErrNoRows):
		// Tệp dữ liệu mới.
		if _, errStamp := d.sql.Exec(
			`INSERT INTO schema_meta (id, version) VALUES (1, ?)`, SchemaVersion); errStamp != nil {
			return fmt.Errorf("đóng dấu phiên bản lược đồ: %w", errStamp)
		}
	case errRow != nil:
		return fmt.Errorf("đọc phiên bản lược đồ: %w", errRow)
	case version != SchemaVersion:
		return lệchBậc(version)
	}
	return migrateExtraV1(context.Background(), d.sql)
}

// chụpTrướcNâng cất một bản nguyên vẹn của tệp dữ liệu trước khi nâng lược đồ,
// ở <tệp>.truoc-v<bậc cũ>.
//
// Nâng bậc là một chiều: bản plugin cũ từ chối mở tệp đã nâng, nên lùi bản mà
// không có bản chụp này thì mất mọi thứ từ lần sao lưu tay gần nhất.
//
// Đã có bản chụp cùng bậc thì bản ấy lui về <tên>.cu và bản mới nhận tên chính:
// người vận hành lùi bản, chạy một thời gian rồi nâng lại, và lần lùi sau cần dữ
// liệu MỚI. Giữ đúng hai bản, nên một lần nâng hỏng lặp lại mỗi lần khởi động
// không làm đầy ổ đĩa.
//
// Chụp không được thì ghi nhật ký rồi nâng tiếp. Dừng ở đây là plugin không lên
// và mọi key của khách bị từ chối, đắt hơn việc thiếu một đường lùi.
//
// Đo trên tệp 2 GB: 21 giây, một lần cho mỗi lần nâng bậc.
func (d *DB) chụpTrướcNâng(path string, bậc int) {
	đích := fmt.Sprintf("%s.truoc-v%d", path, bậc)
	if err := d.chụp(path, đích); err != nil {
		log.Printf("[mkp] KHÔNG chụp được dữ liệu trước khi nâng lược đồ từ bậc %d: %v; vẫn nâng tiếp", bậc, err)
		return
	}
	log.Printf("[mkp] đã chụp dữ liệu bậc %d trước khi nâng: %s; chạy ổn rồi thì xoá được", bậc, đích)
}

func (d *DB) chụp(path, đích string) error {
	gốc, err := os.Stat(path)
	if err != nil {
		return err
	}
	tạm := đích + ".tmp"
	// Mảnh của một lần chụp đứt: VACUUM INTO không ghi đè tệp có nội dung. Dọn trước
	// khi hỏi chỗ trống, kẻo chính mảnh ấy làm ổ thiếu chỗ.
	if err = os.Remove(tạm); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	if err = dia.ĐủChỗ(path, gốc.Size()); err != nil {
		return err
	}
	if err = os.WriteFile(tạm, nil, 0o600); err != nil {
		return err
	}
	if _, err = d.sql.Exec(`VACUUM INTO ?`, tạm); err != nil {
		_ = os.Remove(tạm)
		return err
	}
	if err = os.Rename(đích, đích+".cu"); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	return os.Rename(tạm, đích)
}

// SQL trả kết nối thô cho các kho dữ liệu.
func (d *DB) SQL() *sql.DB { return d.sql }

// Close đóng kết nối.
func (d *DB) Close() error {
	if d == nil || d.sql == nil {
		return nil
	}
	return d.sql.Close()
}

// Tx chạy fn trong một giao dịch, tự hoàn tác khi lỗi hoặc khi hoảng loạn.
//
// Mọi chuyển động tiền phải đi qua đây. Một lần chốt tiền đụng tới bốn bảng
// (dòng chốt, phần giữ chỗ, sổ cái hạn mức, sổ cái ví) và hàng trạng thái
// request; nửa vời là sai số vĩnh viễn.
func (d *DB) Tx(fn func(tx *sql.Tx) error) (err error) {
	tx, errBegin := d.sql.Begin()
	if errBegin != nil {
		return fmt.Errorf("mở giao dịch: %w", errBegin)
	}
	defer func() {
		if recovered := recover(); recovered != nil {
			if errRollback := tx.Rollback(); errRollback != nil {
				err = fmt.Errorf("hoảng loạn %v (hoàn tác: %v)", recovered, errRollback)
				return
			}
			err = fmt.Errorf("hoảng loạn trong giao dịch: %v", recovered)
		}
	}()
	if errFn := fn(tx); errFn != nil {
		if errRollback := tx.Rollback(); errRollback != nil {
			return fmt.Errorf("%w (hoàn tác: %v)", errFn, errRollback)
		}
		return errFn
	}
	if errCommit := tx.Commit(); errCommit != nil {
		return fmt.Errorf("kết giao dịch: %w", errCommit)
	}
	return nil
}

// Now là mốc thời gian mili giây dùng cho mọi bảng.
func Now() int64 { return time.Now().UnixMilli() }

// HoldScreen giữ một chỗ của màn hình trong lúc một lời gọi của trang quản trị
// hay cổng người dùng chạy. Gọi hàm trả về để nhả chỗ.
//
// Chờ quá wait thì trả ErrScreenBusy. Đường request của khách KHÔNG đi qua đây.
func (d *DB) HoldScreen(wait time.Duration) (func(), error) {
	if d.screens == nil {
		return func() {}, nil
	}
	select {
	case d.screens <- struct{}{}:
		return func() { <-d.screens }, nil
	default:
	}
	timer := time.NewTimer(wait)
	defer timer.Stop()
	select {
	case d.screens <- struct{}{}:
		return func() { <-d.screens }, nil
	case <-timer.C:
		return nil, ErrScreenBusy
	}
}
