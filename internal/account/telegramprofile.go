package account

import (
	"fmt"
	"strings"

	"github.com/nguyenha935/manager-key-pro/internal/store"
)

// TelegramProfile là danh tính Telegram của một tài khoản đã gắn: tên hiện và
// @username, để màn hình nói được "đây là ai" thay cho một con số.
//
// Không lưu ảnh đại diện: người vận hành chốt 2026-10-05 không tốn chỗ cho ảnh.
type TelegramProfile struct {
	TelegramID int64
	Username   string // không có @, rỗng khi người ấy chưa đặt username
	FirstName  string
	LastName   string
	// CheckedAt là lần cuối hỏi lại Telegram hay nhận một tin của người ấy.
	CheckedAt int64
}

// Name là tên hiện trên Telegram: tên rồi họ, như Telegram tự ghép.
func (p TelegramProfile) Name() string {
	return strings.TrimSpace(p.FirstName + " " + p.LastName)
}

// SaveTelegramProfile ghi danh tính MỚI NHẤT của một mã Telegram.
//
// Username Telegram đổi được bất kỳ lúc nào, nên mỗi lần ghi là ghi đè: nguồn
// nào tới sau là nguồn đúng hơn. Nơi gọi chỉ gọi với dữ liệu vừa nhận từ chính
// Telegram (tin gửi bot, hay getChat), không bao giờ với chữ người dùng gõ.
func SaveTelegramProfile(db *store.DB, p TelegramProfile) error {
	if p.TelegramID == 0 {
		return fmt.Errorf("%w: thiếu mã Telegram", ErrInvalidValue)
	}
	now := store.Now()
	if _, err := db.SQL().Exec(`
		INSERT INTO telegram_profiles (telegram_id, username, first_name, last_name, checked_at, updated_at)
		VALUES (?, ?, ?, ?, ?, ?)
		ON CONFLICT(telegram_id) DO UPDATE
		   SET username   = excluded.username,
		       first_name = excluded.first_name,
		       last_name  = excluded.last_name,
		       checked_at = excluded.checked_at,
		       updated_at = excluded.updated_at`,
		p.TelegramID, strings.TrimPrefix(strings.TrimSpace(p.Username), "@"),
		strings.TrimSpace(p.FirstName), strings.TrimSpace(p.LastName), now, now); err != nil {
		return fmt.Errorf("ghi danh tính Telegram %d: %w", p.TelegramID, err)
	}
	return nil
}

// TouchTelegramProfile đánh dấu đã hỏi Telegram mà không đổi danh tính: dùng
// khi Telegram không trả lời được về người ấy, để lượt soát sau không hỏi lại
// ngay đúng người đó.
func TouchTelegramProfile(db *store.DB, telegramID int64) error {
	now := store.Now()
	if _, err := db.SQL().Exec(`
		INSERT INTO telegram_profiles (telegram_id, checked_at, updated_at) VALUES (?, ?, ?)
		ON CONFLICT(telegram_id) DO UPDATE SET checked_at = excluded.checked_at`,
		telegramID, now, now); err != nil {
		return fmt.Errorf("đánh dấu đã soát Telegram %d: %w", telegramID, err)
	}
	return nil
}

// UnlinkTelegram gỡ Telegram khỏi một tài khoản và bỏ danh tính đã lưu của nó.
//
// Phiên thì KHÔNG đụng ở đây: chủ tài khoản tự gỡ thì giữ phiên đang ngồi, người
// vận hành gỡ thì thu hồi hết, nên nơi gọi quyết.
func UnlinkTelegram(db *store.DB, userID string, telegramID int64) error {
	if err := UpdateFields(db, userID, map[string]any{"telegram_id": nil}); err != nil {
		return err
	}
	return ForgetTelegramProfile(db, telegramID)
}

// ForgetTelegramProfile bỏ danh tính của một mã Telegram không còn gắn với ai:
// hệ không giữ tên của người không có tài khoản nào.
func ForgetTelegramProfile(db *store.DB, telegramID int64) error {
	if _, err := db.SQL().Exec(`
		DELETE FROM telegram_profiles WHERE telegram_id = ?1
		   AND NOT EXISTS (SELECT 1 FROM users WHERE telegram_id = ?1)`, telegramID); err != nil {
		return fmt.Errorf("bỏ danh tính Telegram %d: %w", telegramID, err)
	}
	return nil
}

// TelegramProfiles đọc danh tính của nhiều mã cùng lúc. Mã chưa có hàng thì
// không có trong kết quả.
func TelegramProfiles(db *store.DB, ids []int64) (map[int64]TelegramProfile, error) {
	out := make(map[int64]TelegramProfile, len(ids))
	if len(ids) == 0 {
		return out, nil
	}
	chỗ := strings.TrimSuffix(strings.Repeat("?,", len(ids)), ",")
	args := make([]any, len(ids))
	for i, id := range ids {
		args[i] = id
	}
	rows, errQuery := db.SQL().Query(`
		SELECT telegram_id, username, first_name, last_name, checked_at
		  FROM telegram_profiles WHERE telegram_id IN (`+chỗ+`)`, args...)
	if errQuery != nil {
		return nil, fmt.Errorf("đọc danh tính Telegram: %w", errQuery)
	}
	defer func() { _ = rows.Close() }()
	for rows.Next() {
		var p TelegramProfile
		if errScan := rows.Scan(&p.TelegramID, &p.Username, &p.FirstName, &p.LastName, &p.CheckedAt); errScan != nil {
			return nil, fmt.Errorf("đọc hàng danh tính Telegram: %w", errScan)
		}
		out[p.TelegramID] = p
	}
	if errRows := rows.Err(); errRows != nil {
		return nil, fmt.Errorf("duyệt danh tính Telegram: %w", errRows)
	}
	return out, nil
}

// StaleTelegramIDs liệt kê mã Telegram ĐANG GẮN với một tài khoản mà danh tính
// chưa có hoặc soát lần cuối trước mốc cutoff, cũ nhất trước, tối đa limit mã.
//
// Chỉ mã đang gắn: người chỉ bấm Start mà không vào tài khoản nào thì hệ không
// cần biết họ là ai.
func StaleTelegramIDs(db *store.DB, cutoff int64, limit int) ([]int64, error) {
	rows, errQuery := db.SQL().Query(`
		SELECT u.telegram_id
		  FROM users u LEFT JOIN telegram_profiles p ON p.telegram_id = u.telegram_id
		 WHERE u.telegram_id IS NOT NULL AND COALESCE(p.checked_at, 0) < ?
		 ORDER BY COALESCE(p.checked_at, 0)
		 LIMIT ?`, cutoff, limit)
	if errQuery != nil {
		return nil, fmt.Errorf("đọc danh tính Telegram cần soát: %w", errQuery)
	}
	defer func() { _ = rows.Close() }()
	out := make([]int64, 0, limit)
	for rows.Next() {
		var id int64
		if errScan := rows.Scan(&id); errScan != nil {
			return nil, fmt.Errorf("đọc mã Telegram cần soát: %w", errScan)
		}
		out = append(out, id)
	}
	if errRows := rows.Err(); errRows != nil {
		return nil, fmt.Errorf("duyệt mã Telegram cần soát: %w", errRows)
	}
	return out, nil
}
