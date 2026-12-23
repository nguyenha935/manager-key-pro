package api

import (
	"bytes"
	"database/sql"
	"encoding/base64"
	"errors"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"sync"
	"time"

	_ "modernc.org/sqlite" // mở tệp sao lưu để đọc dấu phiên bản lược đồ

	"github.com/nguyenha935/manager-key-pro/internal/dia"
	"github.com/nguyenha935/manager-key-pro/internal/store"
)

// sqliteMagic là mười sáu byte đầu của mọi tệp SQLite. Nhận diện bằng chính nội
// dung tệp chứ không bằng tiêu đề: máy chủ không chuyển tiêu đề HTTP xuống đây.
var sqliteMagic = []byte("SQLite format 3\x00")

// dbFilePath hỏi chính SQLite đường dẫn tệp mà kết nối này đang ghi.
//
// Gói store không giữ lại đường dẫn, và chép một đường dẫn thứ hai vào cấu hình
// là mời hai con số lệch nhau — sao lưu sẽ chụp một tệp, còn khôi phục lại ghi
// cạnh một tệp khác.
func dbFilePath(a *App) (string, error) {
	var path string
	errRow := a.DB.SQL().QueryRow(
		`SELECT file FROM pragma_database_list WHERE name = 'main'`).Scan(&path)
	if errRow != nil {
		return "", fmt.Errorf("hỏi đường dẫn tệp dữ liệu: %w", errRow)
	}
	if path == "" {
		return "", fmt.Errorf("%w: cơ sở dữ liệu nằm trong bộ nhớ, không có tệp để sao lưu",
			errUnavailable)
	}
	return path, nil
}

// maxTảiVề là cỡ lớn nhất của bản chụp còn trả qua trình duyệt.
//
// Tuyến quản trị trả lời bằng JSON base64 qua cổng plugin, nên mỗi byte của bản
// chụp nằm trong bộ nhớ của CPA năm, sáu lần: đo trên tệp 147 MB, đỉnh 757 MB
// chỉ ở phía plugin. Tệp 2 GB thì hệ điều hành giết CPA, và mọi khách đứt theo.
// Biến chứ không phải hằng để phép kiểm hạ được nó.
var maxTảiVề int64 = 100 << 20

// đangSaoLưu cho đúng một bản chụp chạy mỗi lúc. Chụp 2 GB mất hơn hai mươi giây:
// bấm hai lần thì hai lượt chiếm hết chỗ của màn hình, khách mở trang nào cũng nhận
// "hệ đang bận", và mỗi lượt hỏi ổ đĩa mà không biết lượt kia đang ghi.
var đangSaoLưu sync.Mutex

// backupExport xuất một bản chụp NHẤT QUÁN của cơ sở dữ liệu. Bản nhỏ trả thẳng
// cho trình duyệt; bản lớn nằm lại trên máy chủ, cạnh tệp dữ liệu, và câu trả
// lời nói nó ở đâu.
//
// VACUUM INTO là cách duy nhất lấy được bản chụp đó khi tệp đang được ghi: nó
// chạy trong một giao dịch đọc, nên bản ra không bao giờ chứa nửa giao dịch của
// người khác. Chép tệp bằng tay trong lúc WAL đang mở thì chép về một tệp cụt,
// vì phần mới nhất còn nằm ở tệp -wal chưa nhập vào.
func backupExport(a *App, c *Ctx) (any, error) {
	if !đangSaoLưu.TryLock() {
		return nil, fmt.Errorf("%w: một bản sao lưu khác đang chạy, chờ nó xong", errUnavailable)
	}
	defer đangSaoLưu.Unlock()
	dbPath, errPath := dbFilePath(a)
	if errPath != nil {
		return nil, errPath
	}
	// Tệp tạm nằm CẠNH tệp dữ liệu chứ không ở thư mục tạm của hệ: nó lớn xấp
	// xỉ cả cơ sở dữ liệu, còn thư mục tạm thường là một phân vùng nhỏ hơn nhiều.
	//
	// Một tên cố định, vì mỗi lúc chỉ một lượt chụp: CPA bị dừng giữa lúc chụp thì để
	// lại một mảnh cỡ cả cơ sở dữ liệu, và lượt sau phải nhận ra nó mà dọn. Dọn trước
	// khi hỏi chỗ trống, kẻo chính mảnh ấy làm ổ thiếu chỗ. VACUUM INTO cũng từ chối
	// ghi đè tệp có nội dung.
	tmp := dbPath + ".backup.tmp"
	if errClean := os.Remove(tmp); errClean != nil && !errors.Is(errClean, os.ErrNotExist) {
		return nil, fmt.Errorf("dọn tệp chụp cũ: %w", errClean)
	}
	defer func() { _ = os.Remove(tmp) }()
	var cỡ int64
	if errCỡ := a.DB.SQL().QueryRow(
		`SELECT page_count * page_size FROM pragma_page_count, pragma_page_size`).Scan(&cỡ); errCỡ != nil {
		return nil, fmt.Errorf("hỏi cỡ cơ sở dữ liệu: %w", errCỡ)
	}
	if errĐĩa := dia.ĐủChỗ(dbPath, cỡ); errĐĩa != nil {
		return nil, fmt.Errorf("%w: %v", errUnavailable, errĐĩa)
	}
	// Tạo sẵn tệp rỗng 0600: VACUUM INTO nhận một tệp rỗng, còn để nó tự tạo thì
	// bản chụp nằm đó với quyền theo umask trong suốt lúc ghi và đọc.
	if errTao := os.WriteFile(tmp, nil, 0o600); errTao != nil {
		return nil, fmt.Errorf("tạo tệp chụp: %w", errTao)
	}
	if _, errVacuum := a.DB.SQL().Exec(`VACUUM INTO ?`, tmp); errVacuum != nil {
		return nil, fmt.Errorf("chụp cơ sở dữ liệu: %w", errVacuum)
	}
	bảnChụp, errStat := os.Stat(tmp)
	if errStat != nil {
		return nil, fmt.Errorf("đọc bản chụp: %w", errStat)
	}
	if bảnChụp.Size() > maxTảiVề {
		đích := fmt.Sprintf("%s.backup-%s", dbPath, time.Now().UTC().Format("20060102-150405"))
		if errĐổi := os.Rename(tmp, đích); errĐổi != nil {
			return nil, fmt.Errorf("đặt bản sao lưu: %w", errĐổi)
		}
		return map[string]any{
			"path":  đích,
			"bytes": bảnChụp.Size(),
			"message": "Bản sao lưu quá lớn để tải qua trình duyệt nên nằm lại trên máy chủ, cạnh tệp dữ liệu. " +
				"Chép nó sang máy khác rồi xoá ở đây: mỗi lần bấm tạo thêm một tệp cỡ này.",
		}, nil
	}
	data, errRead := os.ReadFile(tmp)
	if errRead != nil {
		return nil, fmt.Errorf("đọc bản chụp: %w", errRead)
	}
	// NoStore và tên tệp gợi ý: đây là nguyên bản sao cơ sở dữ liệu, mang băm
	// key và mọi số dư. Để nó lọt vào một lớp đệm trên đường là rò rỉ, và một
	// tệp tải về không tên thì người vận hành không biết nó là bản của lúc nào.
	return Response{
		Status:      http.StatusOK,
		ContentType: "application/octet-stream",
		NoStore:     true,
		Headers: map[string]string{
			"Content-Disposition": fmt.Sprintf(
				`attachment; filename="mkp-%s.db"`, time.Now().UTC().Format("20060102-150405")),
		},
		Body: data,
	}, nil
}

// restoreBody bóc tệp sao lưu ra khỏi thân yêu cầu.
//
// Hai hình dạng vì hai người gọi: trình duyệt gửi thẳng tệp, còn một script gửi
// JSON thì phải bọc base64. Phân biệt bằng mười sáu byte đầu của định dạng
// SQLite, thứ không thể là chữ đầu của một thân JSON.
func restoreBody(c *Ctx) ([]byte, error) {
	if len(c.Body) == 0 {
		return nil, fmt.Errorf("%w: thân yêu cầu rỗng", errBadRequest)
	}
	if bytes.HasPrefix(c.Body, sqliteMagic) {
		return c.Body, nil
	}
	var in struct {
		Data string `json:"data"`
	}
	if errBind := c.Bind(&in); errBind != nil {
		return nil, errBind
	}
	if in.Data == "" {
		return nil, fmt.Errorf("%w: thiếu data (tệp sao lưu dạng base64)", errBadRequest)
	}
	raw, errDecode := base64.StdEncoding.DecodeString(in.Data)
	if errDecode != nil {
		return nil, fmt.Errorf("%w: data không phải base64: %v", errBadRequest, errDecode)
	}
	if !bytes.HasPrefix(raw, sqliteMagic) {
		return nil, fmt.Errorf("%w: tệp gửi lên không phải cơ sở dữ liệu SQLite", errBadRequest)
	}
	return raw, nil
}

// schemaVersionOf đọc dấu phiên bản lược đồ của một tệp sao lưu.
//
// Mở ở chế độ CHỈ ĐỌC: một lần mở ghi được sẽ tạo tệp WAL và đóng dấu lên chính
// thứ đang định kiểm, tức là sửa tang vật trước khi xem nó.
func schemaVersionOf(path string) (int, error) {
	handle, errOpen := sql.Open("sqlite", "file:"+path+"?mode=ro")
	if errOpen != nil {
		return 0, fmt.Errorf("%w: không mở được tệp sao lưu: %v", errBadRequest, errOpen)
	}
	defer func() { _ = handle.Close() }()

	var version int
	errRow := handle.QueryRow(`SELECT version FROM schema_meta WHERE id = 1`).Scan(&version)
	if errors.Is(errRow, sql.ErrNoRows) {
		return 0, fmt.Errorf("%w: tệp sao lưu không có dấu phiên bản lược đồ", errBadRequest)
	}
	if errRow != nil {
		return 0, fmt.Errorf("%w: không đọc được phiên bản lược đồ: %v", errBadRequest, errRow)
	}
	return version, nil
}

// restoreUpload nhận một tệp sao lưu, kiểm phiên bản lược đồ, rồi đặt nó CẠNH
// tệp đang dùng.
//
// Tệp đang mở KHÔNG bao giờ bị ghi đè: tiến trình đang ánh xạ nó và đang giữ
// một tệp WAL đi kèm, nên ghi đè tại chỗ là hỏng dữ liệu ngay lập tức chứ không
// phải một rủi ro xa. Việc đổi tệp là việc của người vận hành, lúc máy chủ đã
// dừng — nên câu trả lời nói đúng các bước đó.
func restoreUpload(a *App, c *Ctx) (any, error) {
	data, errData := restoreBody(c)
	if errData != nil {
		return nil, errData
	}
	dbPath, errPath := dbFilePath(a)
	if errPath != nil {
		return nil, errPath
	}
	now := store.Now()
	staging := fmt.Sprintf("%s.restore-%d.tmp", dbPath, now)
	if errWrite := os.WriteFile(staging, data, 0o600); errWrite != nil {
		return nil, fmt.Errorf("ghi tệp sao lưu: %w", errWrite)
	}
	version, errVersion := schemaVersionOf(staging)
	if errVersion != nil {
		_ = os.Remove(staging)
		return nil, errVersion
	}
	if version < 1 || version > store.SchemaVersion {
		// Tệp bậc thấp hơn thì nhận: lần mở kế tiếp tự nâng nó lên. Bậc CAO hơn
		// là tệp của một bản mới hơn, mã này đọc sai mọi bảng của nó. Từ chối
		// trước khi để lại tệp nào là chỗ duy nhất chặn được.
		_ = os.Remove(staging)
		return nil, fmt.Errorf("%w: tệp sao lưu mang lược đồ phiên bản %d, bản đang chạy đọc tới phiên bản %d",
			errBadRequest, version, store.SchemaVersion)
	}
	target := fmt.Sprintf("%s.restored-%d", dbPath, now)
	if errRename := os.Rename(staging, target); errRename != nil {
		_ = os.Remove(staging)
		return nil, fmt.Errorf("đặt tệp khôi phục: %w", errRename)
	}
	name := filepath.Base(dbPath)
	return map[string]any{
		"path":             target,
		"schema_version":   version,
		"bytes":            len(data),
		"restart_required": true,
		"message": "Đã ghi bản khôi phục cạnh tệp đang dùng. Dừng máy chủ, xoá " +
			name + "-wal và " + name + "-shm, đổi tên tệp trên thành " + name +
			", rồi khởi động lại.",
	}, nil
}
