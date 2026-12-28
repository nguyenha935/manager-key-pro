-- Lược đồ Manager Key Pro v1.
--
-- Lược đồ khởi tạo tại phiên bản SchemaVersion trong internal/store/db.go; các bậc nâng cấp nằm ở upgrade.go. Bản trước tích 44 tệp nâng cấp
-- vì bảng request_logs gánh ba vai cùng lúc: hàng trạng thái, bản chụp nội
-- dung, và sổ cộng dồn tiền/token. Mỗi lần một vai đổi là cả ba phải đổi theo.
-- Ở đây bốn vai của một request nằm ở bốn bảng riêng, và chỉ bảng chốt tiền
-- được cộng để ra con số tiền.
--
-- Ba quy ước xuyên suốt:
--
--   1. KHÔNG ràng buộc CHECK trên các trường chữ có thể đổi giá trị (trạng
--      thái, lý do, mã lỗi). SQLite không sửa được CHECK bằng ALTER, nên mỗi
--      lần thêm một giá trị là phải dựng lại cả bảng — bản trước phải chạy
--      việc đó ở MỌI lần khởi động. Các giá trị hợp lệ được canh ở tầng kho
--      dữ liệu. CHECK chỉ dùng cho bất biến số học, thứ không bao giờ đổi.
--
--   2. Thời gian là mili giây kể từ mốc Unix, kiểu INTEGER. Không có cột nào
--      lưu chuỗi thời gian.
--
--   3. Tiền là micro-credit, kiểu INTEGER. 1 credit = 1.000.000 micro. Không
--      có số thực nào trên đường tiền; số thực chỉ xuất hiện ở bảng giá, nơi
--      nó là đơn giá chứ không phải số tiền đã thu.

PRAGMA foreign_keys = ON;

-- ---------------------------------------------------------------- tài khoản

CREATE TABLE IF NOT EXISTS users (
    id              TEXT PRIMARY KEY,
    username        TEXT NOT NULL UNIQUE,
    -- Rỗng khi tài khoản chỉ đăng nhập bằng Telegram.
    password_hash   TEXT NOT NULL DEFAULT '',
    telegram_id     INTEGER UNIQUE,
    role            TEXT NOT NULL DEFAULT 'user',
    status          TEXT NOT NULL DEFAULT 'active',
    -- Số dư ví, micro-credit. Âm được khi wallet_mode = 'postpaid', và chỉ âm
    -- tới -credit_limit; phép canh nằm trong chính câu cập nhật số dư.
    balance         INTEGER NOT NULL DEFAULT 0,
    wallet_mode     TEXT NOT NULL DEFAULT 'prepaid',
    credit_limit    INTEGER NOT NULL DEFAULT 0 CHECK (credit_limit >= 0),
    referral_code   TEXT NOT NULL UNIQUE,
    -- Người giới thiệu. Xoá người giới thiệu thì tuyến dưới vẫn còn, chỉ mất
    -- liên kết. CHECK chặn tự giới thiệu chính mình.
    referred_by     TEXT REFERENCES users(id) ON DELETE SET NULL,
    failed_logins   INTEGER NOT NULL DEFAULT 0,
    locked_until    INTEGER NOT NULL DEFAULT 0,
    created_at      INTEGER NOT NULL,
    last_login_at   INTEGER NOT NULL DEFAULT 0,
    CHECK (referred_by IS NULL OR referred_by <> id)
);

-- Danh tính Telegram của tài khoản đã gắn: tên hiện và @username, để trang quản
-- lý và trang người dùng nói được "đây là ai" thay cho một con số. Không lưu ảnh
-- đại diện (người vận hành chốt 2026-10-05). Username Telegram đổi được bất kỳ lúc nào, nên
-- hàng được ghi đè ở mỗi lần gắn hay đăng nhập, mỗi tin người ấy gửi bot, và
-- lượt soát định kỳ hỏi lại Telegram. Một BẢNG riêng chứ không phải cột của
-- users: thêm bảng không cần bậc lược đồ, nên bản cũ vẫn lùi về được.
CREATE TABLE IF NOT EXISTS telegram_profiles (
    telegram_id INTEGER PRIMARY KEY,
    username    TEXT NOT NULL DEFAULT '',
    first_name  TEXT NOT NULL DEFAULT '',
    last_name   TEXT NOT NULL DEFAULT '',
    checked_at  INTEGER NOT NULL DEFAULT 0,
    updated_at  INTEGER NOT NULL DEFAULT 0
);
CREATE INDEX IF NOT EXISTS idx_users_referred_by ON users(referred_by);

CREATE TABLE IF NOT EXISTS sessions (
    -- Chỉ lưu băm của cookie. Rò rỉ bảng này không cho ai đăng nhập được.
    token_hash  TEXT PRIMARY KEY,
    user_id     TEXT NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    ip          TEXT NOT NULL DEFAULT '',
    user_agent  TEXT NOT NULL DEFAULT '',
    created_at  INTEGER NOT NULL,
    expires_at  INTEGER NOT NULL
);
CREATE INDEX IF NOT EXISTS idx_sessions_user ON sessions(user_id);
CREATE INDEX IF NOT EXISTS idx_sessions_expires ON sessions(expires_at);

-- SỔ CÁI VÍ, chỉ thêm dòng, không bao giờ sửa hay xoá.
--
-- Số dư của người dùng phải luôn bằng tổng cột delta của họ. Bất biến đó được
-- một phép kiểm tự động canh sau mỗi kịch bản thử. Vì vậy mọi chuyển động ví
-- đi qua đúng một hàm, và hàm đó ghi hai nơi trong cùng một giao dịch.
CREATE TABLE IF NOT EXISTS credit_ledger (
    id            INTEGER PRIMARY KEY AUTOINCREMENT,
    -- Sổ cái là bằng chứng: KHÔNG tham chiếu người dùng hay key bằng khoá
    -- ngoại, để một dòng sổ sống tiếp sau khi chủ của nó bị xoá.
    user_id       TEXT NOT NULL,
    key_id        TEXT NOT NULL DEFAULT '',
    delta         INTEGER NOT NULL,
    reason        TEXT NOT NULL,
    ref_id        TEXT NOT NULL DEFAULT '',
    channel       TEXT NOT NULL DEFAULT '',
    balance_after INTEGER NOT NULL,
    created_at    INTEGER NOT NULL
);
CREATE INDEX IF NOT EXISTS idx_ledger_user_time ON credit_ledger(user_id, created_at DESC);
-- Nạp tiền qua Telegram gửi lại cùng một mã giao dịch là chuyện thường; chỉ số
-- này biến việc đó thành vô hại.
CREATE UNIQUE INDEX IF NOT EXISTS idx_ledger_telegram_txn
    ON credit_ledger(ref_id) WHERE channel = 'telegram';

CREATE TABLE IF NOT EXISTS referral_earnings (
    id           INTEGER PRIMARY KEY AUTOINCREMENT,
    user_id      TEXT NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    from_user_id TEXT NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    tier         INTEGER NOT NULL CHECK (tier >= 1),
    mode         TEXT NOT NULL,
    base_amount  INTEGER NOT NULL,
    reward       INTEGER NOT NULL,
    ref_id       TEXT NOT NULL DEFAULT '',
    created_at   INTEGER NOT NULL
);
-- Thưởng cố định trả đúng một lần cho mỗi cặp người giới thiệu và tuyến dưới.
CREATE UNIQUE INDEX IF NOT EXISTS idx_referral_fixed_once
    ON referral_earnings(user_id, from_user_id) WHERE mode = 'fixed';
CREATE INDEX IF NOT EXISTS idx_referral_user ON referral_earnings(user_id);

-- -------------------------------------------------------------------- gói

-- Gói rao bán. Hạn mức KHÔNG nằm ở đây mà nằm trọn ở package_windows: một gói
-- có thể vừa giới hạn token theo giờ vừa giới hạn lượt gọi theo ngày, nên nó
-- là quan hệ một-nhiều chứ không phải vài cột.
CREATE TABLE IF NOT EXISTS packages (
    id             TEXT PRIMARY KEY,
    name           TEXT NOT NULL,
    description    TEXT NOT NULL DEFAULT '',
    price_credit   INTEGER NOT NULL DEFAULT 0 CHECK (price_credit >= 0),
    duration_days  INTEGER NOT NULL DEFAULT 0,
    allowed_models TEXT NOT NULL DEFAULT '[]',
    rpm            INTEGER NOT NULL DEFAULT 0 CHECK (rpm >= 0),
    visible        INTEGER NOT NULL DEFAULT 1,
    -- PRESET: những gì admin vốn cài tay cho từng key, nay gói mang sẵn.
    -- Gieo vào hàng keys lúc bán key mới; lượt mua thêm KHÔNG đụng hàng keys,
    -- vì gói thứ hai gieo tiếp là ghi đè gói thứ nhất.
    log_mode           TEXT    NOT NULL DEFAULT '',
    binding_mode       TEXT    NOT NULL DEFAULT '',
    binding_strategy   TEXT    NOT NULL DEFAULT '',
    overflow_to_wallet INTEGER NOT NULL DEFAULT 0,
    -- Giá trị KHỞI TẠO, không phải luật: hai trường overflow và ip_allowlist
    -- người dùng tự sửa được trên key của họ, nên gói chỉ đặt điểm bắt đầu.
    ip_allowlist       TEXT    NOT NULL DEFAULT '[]',
    -- ĐIỀU KIỆN BÁN. NULL là vô hạn, 0 là ngừng bán. Hai chuyện khác nhau, nên
    -- không dùng một con số nào làm dấu hiệu thay.
    max_per_user INTEGER,
    stock_total  INTEGER,
    -- Mốc hết hạn bán, 0 là không hạn.
    sell_until   INTEGER NOT NULL DEFAULT 0,
    -- VÒNG ĐỜI. Cột NỘI DUNG (giá, thời hạn, model, rpm, preset, dòng hạn mức,
    -- credential) là bất biến: đổi chúng là tạo gói mới. Nhờ vậy hàng đã bán
    -- không bao giờ đổi nghĩa, và không cần bảng ảnh chụp nào. Phần TRƯNG BÀY
    -- (tên, mô tả, visible, ba điều kiện bán) sửa tại chỗ, cùng hai cột dưới.
    --   retired_at khác 0: nghỉ bán. Grant còn dùng được vẫn chạy tới khi cạn.
    --   purge_at   khác 0: admin đã xoá. Grant đã xám xoá ngay, grant còn dùng
    --                      được thì cạn mới tự xoá, và hàng này mất sau cùng.
    retired_at INTEGER NOT NULL DEFAULT 0,
    purge_at   INTEGER NOT NULL DEFAULT 0,
    -- Gói mới sinh ra khi sửa trỏ về gói cũ, để đọc được lịch sử một dòng
    -- sản phẩm mà không phải đoán theo tên.
    replaces_id TEXT REFERENCES packages(id) ON DELETE SET NULL,
    -- Nguồn được dùng của gói (khuôn mục như trên), chép vào grant lúc gắn.
    allowed_refs TEXT NOT NULL DEFAULT '',
    created_at     INTEGER NOT NULL
);

CREATE TABLE IF NOT EXISTS package_windows (
    id           TEXT PRIMARY KEY,
    package_id   TEXT NOT NULL REFERENCES packages(id) ON DELETE CASCADE,
    -- Số giờ của cửa sổ đo. 0 nghĩa là không có chu kỳ: hạn mức tính trọn đời
    -- gói. Đây là con số giờ bất kỳ, không phải một danh sách chọn sẵn.
    window_hours INTEGER NOT NULL CHECK (window_hours >= 0),
    -- credit | token | request: đơn vị đo của chính dòng này.
    dimension    TEXT NOT NULL,
    -- NULL là không giới hạn; 0 là chặn hẳn. Hai chuyện khác nhau, nên không
    -- dùng một con số nào làm dấu hiệu thay.
    total_amount INTEGER,
    priority     INTEGER NOT NULL DEFAULT 0,
    created_at   INTEGER NOT NULL,
    -- PHẠM VI MODEL của dòng: JSON danh sách model (cùng cú pháp danh sách
    -- model của gói). Rỗng là mọi model. Dòng có phạm vi chỉ tính cho lượt gọi
    -- model trong danh sách, nên một gói khai được "100M token tổng, trong đó
    -- 20M cho opus".
    scope_models TEXT NOT NULL DEFAULT '',
    -- PHẠM VI NGUỒN của dòng: JSON danh sách mục "<nhà cung cấp>" (cả nguồn)
    -- hoặc "<nhà cung cấp>:<mã credential>" (một credential), cùng khuôn danh
    -- sách nhà cung cấp của key. Rỗng là mọi nguồn. Dòng có phạm vi nguồn chỉ
    -- tính khi lượt chạy trên nguồn đó; nó không cấm key chạy nguồn khác.
    scope_refs   TEXT NOT NULL DEFAULT ''
);
-- Hai dòng cùng đơn vị, cùng chu kỳ chỉ trùng khi cùng cả phạm vi model.
CREATE UNIQUE INDEX IF NOT EXISTS idx_pkgwin_unique
    ON package_windows(package_id, window_hours, dimension, scope_models, scope_refs);

-- TẬP CREDENTIAL CỦA MỘT GÓI, kèm trần tay BẮT BUỘC.
--
-- Bảng con chứ không phải một cột JSON: phải join được để xác thực với
-- upstream_accounts, phải đếm được cho màn hình, và phải mang trần riêng cho
-- từng credential.
--
-- VÌ SAO TRẦN LÀ BẮT BUỘC, không có mặc định "không giới hạn": hạn mức thật
-- còn lại của một credential là số DÒ ĐƯỢC, có thể NULL, và NULL khác 0 (xem
-- credential_quota bên dưới). Bán quyền dùng một credential mà không có trần
-- của chính mình là bán thứ không đếm được. Credential dò được quota thì vẫn
-- đặt tay, và số dò được chỉ hiện ra cho biết.
CREATE TABLE IF NOT EXISTS package_credentials (
    package_id       TEXT NOT NULL REFERENCES packages(id) ON DELETE CASCADE,
    -- Hai hình dạng, ĐÚNG khuôn keys.allowed_providers đang dùng:
    --   "codex"            cả một nhà cung cấp
    --   "codex:<auth_id>"  đúng một credential
    account_ref      TEXT NOT NULL,
    -- credit | token | request: đơn vị của trần này.
    cap_dimension    TEXT NOT NULL,
    cap_amount       INTEGER NOT NULL CHECK (cap_amount > 0),
    -- 0 là trọn đời gói, khác 0 là số giờ của cửa sổ đo.
    cap_window_hours INTEGER NOT NULL DEFAULT 0 CHECK (cap_window_hours >= 0),
    -- per_buyer | shared: trần này đếm riêng từng người mua, hay đếm chung cho
    -- cả đợt bán.
    --
    -- Đây là chỗ diễn đạt "một tài khoản bên thứ ba mua dùng không hết, bán cho
    -- nhiều người": shared cộng phần đã rút của MỌI người mua gói này lại rồi
    -- so với một trần, nên tổng mức dùng không vượt quota thật của tài khoản.
    -- per_buyer là hành vi của bậc 13 và là mặc định, vì nó là điều một trần
    -- không khai gì có nghĩa.
    cap_scope        TEXT NOT NULL DEFAULT 'per_buyer',
    created_at       INTEGER NOT NULL,
    PRIMARY KEY (package_id, account_ref)
);

-- ------------------------------------------------------------------- key

CREATE TABLE IF NOT EXISTS keys (
    id                 TEXT PRIMARY KEY,
    -- Xoá người dùng kéo theo key của họ. Log của key không đi theo, vì log
    -- đã chụp sẵn mọi thứ nó cần và không tham chiếu bảng này.
    user_id            TEXT NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    -- Băm để tra khi request tới; bản mã để lộ lại cho chủ key khi cần.
    key_hash           TEXT NOT NULL UNIQUE,
    key_cipher         BLOB NOT NULL,
    key_nonce          BLOB NOT NULL,
    prefix             TEXT NOT NULL DEFAULT '',
    last4              TEXT NOT NULL DEFAULT '',
    name               TEXT NOT NULL DEFAULT '',
    status             TEXT NOT NULL DEFAULT 'active',
    -- -1 là không hết hạn.
    expires_at         INTEGER NOT NULL DEFAULT -1,
    -- Khi mọi gói đã cạn: tính tiếp vào ví, hay dừng lại.
    overflow_to_wallet INTEGER NOT NULL DEFAULT 0,
    allowed_models     TEXT NOT NULL DEFAULT '[]',
    allowed_providers  TEXT NOT NULL DEFAULT '[]',
    ip_allowlist       TEXT NOT NULL DEFAULT '[]',
    rpm                INTEGER NOT NULL DEFAULT 0 CHECK (rpm >= 0),
    -- Rỗng nghĩa là theo cài đặt chung.
    log_mode           TEXT NOT NULL DEFAULT '',
    -- Cách chọn credential khi key gán nhiều credential:
    --   cpa    : plugin chỉ giới hạn trong các credential đã gán, chọn theo thứ
    --            tự máy chủ đưa ra (tức lựa chọn mặc định của CPA);
    --   plugin : plugin tự chọn theo binding_strategy (round-robin | priority).
    binding_mode       TEXT NOT NULL DEFAULT 'cpa',
    binding_strategy   TEXT NOT NULL DEFAULT 'priority',
    created_at         INTEGER NOT NULL,
    updated_at         INTEGER NOT NULL,
    last_used_at       INTEGER NOT NULL DEFAULT 0
);
CREATE INDEX IF NOT EXISTS idx_keys_user ON keys(user_id, status);

-- Hạn mức THẬT đang gắn vào một key. Đây là nguồn sự thật của cổng chặn.
--
-- Các dòng cùng group_id hợp thành một gói: request chỉ đi qua khi MỌI dòng
-- trong nhóm còn chỗ, và mỗi dòng bị trừ theo đơn vị riêng của nó. Giữa các
-- nhóm là dự phòng có thứ tự: nhóm cạn thì rơi xuống nhóm kế theo
-- group_priority, và key chỉ bị chặn khi mọi nhóm đều cạn.
CREATE TABLE IF NOT EXISTS key_packages (
    id             TEXT PRIMARY KEY,
    key_id         TEXT NOT NULL REFERENCES keys(id) ON DELETE CASCADE,
    user_id        TEXT NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    package_id     TEXT REFERENCES packages(id) ON DELETE SET NULL,
    group_id       TEXT NOT NULL,
    group_priority INTEGER NOT NULL DEFAULT 0,
    -- lifetime: cạn là thôi, không tự làm mới.
    -- rolling: làm mới theo chu kỳ window_hours.
    quota_mode     TEXT NOT NULL DEFAULT 'lifetime',
    dimension      TEXT NOT NULL,
    total_amount   INTEGER,
    used_amount    INTEGER NOT NULL DEFAULT 0 CHECK (used_amount >= 0),
    -- NHÃN CHU KỲ của used_amount: mốc mở cửa sổ mà con số trên thuộc về.
    --
    -- Cửa sổ đang chạy được TÍNH từ cycle_start, window_hours và bây giờ, nên
    -- nó không bao giờ cũ. Con số đã dùng thì vẫn lưu cho rẻ, và nhãn này là
    -- thứ cho biết nó còn nói về cửa sổ nào. Nhãn cũ hơn cửa sổ đang chạy thì
    -- phần đã dùng hiệu lực là 0, bất kể con số lưu là bao nhiêu.
    --
    -- Nhờ vậy không còn trạng thái nào PHẢI được gia hạn mới đúng. Bản trước
    -- phụ thuộc vào việc nhớ gọi một hàm làm mới trước khi đọc, và 57 lượt từ
    -- chối oan đã đo được sinh ra từ đúng chỗ đó.
    used_cycle     INTEGER NOT NULL DEFAULT 0,
    window_hours   INTEGER NOT NULL DEFAULT 0 CHECK (window_hours >= 0),
    cycle_start    INTEGER NOT NULL DEFAULT 0,
    cycle_end      INTEGER NOT NULL DEFAULT 0,
    valid_until    INTEGER NOT NULL DEFAULT -1,
    status         TEXT NOT NULL DEFAULT 'active',
    created_at     INTEGER NOT NULL,
    updated_at     INTEGER NOT NULL,
    created_by     TEXT NOT NULL DEFAULT '',
    -- GATE CỦA GÓI, sống trong grant chứ không trên hàng keys: một key mang
    -- nhiều gói, nên đặt trên keys là gói sau ghi đè gói trước. Rỗng hoặc 0
    -- nghĩa gói không có ý kiến, và lớp key xử một mình.
    pkg_models TEXT    NOT NULL DEFAULT '',
    pkg_rpm    INTEGER NOT NULL DEFAULT 0,
    -- Đặt khi admin xoá gói mà grant còn dùng được: cạn thì tự xoá.
    purge_on_exhaust INTEGER NOT NULL DEFAULT 0,
    -- Phạm vi model của dòng, chép từ dòng của gói lúc gắn. Rỗng là mọi model.
    scope_models TEXT NOT NULL DEFAULT '',
    -- Phạm vi nguồn của dòng, chép từ dòng của gói. Rỗng là mọi nguồn.
    scope_refs   TEXT NOT NULL DEFAULT '',
    -- NGUỒN ĐƯỢC DÙNG của cả grant (chép từ packages.allowed_refs, hoặc admin
    -- tự đặt): cùng khuôn mục. Rỗng là mọi nguồn. Đây là phép CẤM; dòng theo
    -- nguồn là phép ĐẾM.
    pkg_refs     TEXT NOT NULL DEFAULT ''
);
-- Trần chung cho cả đợt bán đo bằng cách gom mọi nhóm gói của MỘT gói, nên
-- đường đọc là key_packages theo package_id. Không có chỉ mục này thì mỗi lượt
-- qua cổng gói là một lần quét trọn bảng grant.
--
-- Đứng ở ĐÂY, cạnh các chỉ mục khác của chính bảng này, chứ không cạnh bảng
-- package_credentials nơi cột phạm vi được khai: tệp lược đồ chạy tuần tự, và
-- một chỉ mục đặt trước bảng nó trỏ tới làm mọi lần mở tệp dữ liệu MỚI chết
-- ngay ở bước áp lược đồ.
CREATE INDEX IF NOT EXISTS idx_kp_package ON key_packages(package_id);
CREATE INDEX IF NOT EXISTS idx_keypkg_key ON key_packages(key_id, group_priority, group_id);
CREATE INDEX IF NOT EXISTS idx_keypkg_user ON key_packages(user_id);

-- SỔ CÁI HẠN MỨC, chỉ thêm dòng. Đối xứng với sổ cái ví: mọi thay đổi của
-- used_amount hay total_amount đều để lại một dòng ở đây, kèm request đã gây
-- ra nó. Nhờ vậy câu hỏi "hạn mức này đi đâu mất" luôn có câu trả lời mà
-- không phải suy từ log.
--
-- key_package_id cố ý KHÔNG phải khoá ngoại: lịch sử phải sống tiếp sau khi
-- gói bị gỡ khỏi key.
CREATE TABLE IF NOT EXISTS quota_ledger (
    id              INTEGER PRIMARY KEY AUTOINCREMENT,
    key_package_id  TEXT NOT NULL,
    key_id          TEXT NOT NULL DEFAULT '',
    request_id      TEXT NOT NULL DEFAULT '',
    action          TEXT NOT NULL,
    delta           INTEGER NOT NULL,
    used_after      INTEGER NOT NULL,
    actor           TEXT NOT NULL DEFAULT '',
    created_at      INTEGER NOT NULL
);
CREATE INDEX IF NOT EXISTS idx_quotaledger_pkg ON quota_ledger(key_package_id, created_at DESC);
CREATE INDEX IF NOT EXISTS idx_quotaledger_request ON quota_ledger(request_id);

CREATE TABLE IF NOT EXISTS orders (
    id           TEXT PRIMARY KEY,
    user_id      TEXT NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    -- Xoá gói khỏi danh mục hay xoá key thì đơn hàng vẫn còn, chỉ mất liên
    -- kết: đơn là bằng chứng đã thu tiền, không phải thứ chặn một thao tác.
    package_id   TEXT REFERENCES packages(id) ON DELETE SET NULL,
    key_id       TEXT REFERENCES keys(id) ON DELETE SET NULL,
    -- Tên gói CHỤP LÚC MUA. package_id mất khi gói bị xoá, và tên hiện tại của
    -- gói có thể đã đổi, nên chỉ cột này nói khách đã mua gói nào. Đơn ghi
    -- trước bậc 18 mà gói đã xoá thì không còn nguồn nào cho tên: rỗng.
    package_name TEXT NOT NULL DEFAULT '',
    kind         TEXT NOT NULL,
    price_credit INTEGER NOT NULL,
    status       TEXT NOT NULL,
    -- Mã chống gửi lại của MỘT lần bấm Mua, do trang sinh.
    --
    -- CHƯA có chỉ mục duy nhất trên (user_id, ref_id) ở bậc này: cột mặc định
    -- rỗng và đường mua còn chưa điền nó, nên một chỉ mục duy nhất bây giờ sẽ
    -- làm đơn thứ hai của cùng một người vỡ ngay ở tầng dữ liệu. Chỉ mục đi
    -- cùng đợt điền nó, và chỉ mục không cần bậc lược đồ mới.
    ref_id       TEXT NOT NULL DEFAULT '',
    created_at   INTEGER NOT NULL
);
CREATE INDEX IF NOT EXISTS idx_orders_user ON orders(user_id, created_at DESC);
CREATE INDEX IF NOT EXISTS idx_orders_pkg ON orders(package_id, status);
CREATE INDEX IF NOT EXISTS idx_orders_user_pkg ON orders(user_id, package_id, status);

CREATE TABLE IF NOT EXISTS key_account_bindings (
    id            INTEGER PRIMARY KEY AUTOINCREMENT,
    key_id        TEXT NOT NULL REFERENCES keys(id) ON DELETE CASCADE,
    account_ref   TEXT NOT NULL,
    share_percent INTEGER NOT NULL DEFAULT 100 CHECK (share_percent BETWEEN 0 AND 100),
    priority      INTEGER NOT NULL DEFAULT 0,
    enabled       INTEGER NOT NULL DEFAULT 1,
    -- Phần của credential mà key này được dùng:
    --   none          : không trần;
    --   manual        : trần tay cap_amount theo cap_dimension trong cap_window_hours;
    --   quota_percent : cap_amount là % quota của tài khoản OAuth. Máy chủ chưa
    --                   cấp số quota qua host API nên plugin chỉ lưu ý định này.
    cap_kind         TEXT NOT NULL DEFAULT 'none',
    cap_dimension    TEXT NOT NULL DEFAULT 'token',
    cap_amount       INTEGER NOT NULL DEFAULT 0 CHECK (cap_amount >= 0),
    cap_window_hours INTEGER NOT NULL DEFAULT 24 CHECK (cap_window_hours >= 0),
    created_at    INTEGER NOT NULL
);
CREATE UNIQUE INDEX IF NOT EXISTS idx_binding_unique ON key_account_bindings(key_id, account_ref);

-- --------------------------------------------------------------- request
--
-- Bốn vai, bốn bảng:
--   requests      trạng thái vòng đời, một hàng một request
--   request_bodies bản chụp nội dung, có hạn xoá
--   settlements   chốt tiền, chỉ thêm dòng
--   attempts      bằng chứng từng lượt gọi nhà cung cấp

CREATE TABLE IF NOT EXISTS requests (
    request_id       TEXT PRIMARY KEY,
    trace_id         TEXT NOT NULL DEFAULT '',
    -- Một dòng log TỰ ĐỦ: không tham chiếu bảng sống nào bằng khoá ngoại, và
    -- mang bản chụp tên key, đuôi key, tên người dùng, nhãn và địa chỉ của
    -- credential, nhà cung cấp — ghi ngay lúc request được ghi. Xoá credential
    -- ở máy chủ, xoá key, xoá người dùng: dòng log vẫn nói đúng những gì đã
    -- xảy ra. Bản trước nối bảng sống lúc đọc, và mất credential là mất nhãn.
    key_id           TEXT NOT NULL,
    user_id          TEXT NOT NULL,
    key_name         TEXT NOT NULL DEFAULT '',
    key_last4        TEXT NOT NULL DEFAULT '',
    user_name        TEXT NOT NULL DEFAULT '',
    -- chat | count. Lượt đếm token không gọi model, không giữ hạn mức, không
    -- tính tiền, và không ghi lượt gọi nào.
    kind             TEXT NOT NULL DEFAULT 'chat',
    source_format    TEXT NOT NULL DEFAULT '',
    stream           INTEGER NOT NULL DEFAULT 0,
    model_requested  TEXT NOT NULL DEFAULT '',
    model_resolved   TEXT NOT NULL DEFAULT '',
    -- Tên máy chủ nguỵ trang, giữ lại để truy được khi cần. Khác rỗng nghĩa là
    -- lượt này tới bằng một tên đã mã hoá và plugin đã giải nó ra.
    model_cloaked    TEXT NOT NULL DEFAULT '',
    client_ip        TEXT NOT NULL DEFAULT '',
    request_path     TEXT NOT NULL DEFAULT '',
    -- Ba con số đo được ở cửa vào, ghi ở MỌI chế độ log vì chúng là số đo chứ
    -- không phải nội dung: độ dài thân, số ký tự thân, và cờ thân có dùng bộ
    -- nhớ đệm nhắc hay không. Thiếu chúng thì không còn gì để kiểm chéo số mà
    -- nhà cung cấp khai.
    request_bytes    INTEGER NOT NULL DEFAULT 0,
    request_chars    INTEGER NOT NULL DEFAULT 0,
    has_cache_control INTEGER NOT NULL DEFAULT 0,
    log_mode         TEXT NOT NULL DEFAULT '',
    selected_auth_id TEXT NOT NULL DEFAULT '',
    -- Chụp lúc máy chủ chọn credential.
    auth_label       TEXT NOT NULL DEFAULT '',
    auth_base_url    TEXT NOT NULL DEFAULT '',
    auth_provider    TEXT NOT NULL DEFAULT '',
    started_at       INTEGER NOT NULL,
    first_chunk_at   INTEGER NOT NULL DEFAULT 0,
    -- NULL nghĩa là đang chạy. Không có giá trị nào khác mang nghĩa đó.
    finalized_at     INTEGER,
    -- Chỗ đã chốt: final_frame | body | complete | policy | boot. Cột này để
    -- đo, không để quyết: nếu tỷ lệ 'complete' cao lên thì nghĩa là có một
    -- định dạng khung mới chưa nhận diện được khung cuối.
    finalized_by     TEXT NOT NULL DEFAULT '',
    -- Đúng ba giá trị: ok | failed | canceled (stream canceled: đã có đầu ra
    -- rồi đứt trước khung usage cuối, vẫn thu). Mã lỗi có ở mọi kết quả khác ok.
    outcome          TEXT NOT NULL DEFAULT '',
    error_code       TEXT NOT NULL DEFAULT '',
    error_detail     TEXT NOT NULL DEFAULT '',
    http_status      INTEGER NOT NULL DEFAULT 0
);
CREATE INDEX IF NOT EXISTS idx_requests_key_time ON requests(key_id, started_at DESC);
CREATE INDEX IF NOT EXISTS idx_requests_user_time ON requests(user_id, started_at DESC);
CREATE INDEX IF NOT EXISTS idx_requests_trace ON requests(trace_id);
CREATE INDEX IF NOT EXISTS idx_requests_time ON requests(started_at DESC);
-- Chỉ số riêng cho hàng đang chạy: nó nhỏ, và câu hỏi "đang chạy cái gì" hỏi
-- rất thường xuyên trên màn hình tổng quan.
CREATE INDEX IF NOT EXISTS idx_requests_inflight ON requests(started_at) WHERE finalized_at IS NULL;

CREATE TABLE IF NOT EXISTS request_bodies (
    request_id       TEXT PRIMARY KEY REFERENCES requests(request_id) ON DELETE CASCADE,
    request_excerpt  TEXT NOT NULL DEFAULT '',
    response_excerpt TEXT NOT NULL DEFAULT '',
    -- Mốc hết hạn. Hàng nào cũng có, kể cả chế độ log thường: bản trước chỉ
    -- đặt mốc này cho chế độ đầy đủ, nên hàng của chế độ thường giữ nội dung
    -- khách hàng vĩnh viễn — đúng ngược với điều chế độ đó hứa.
    purge_after      INTEGER NOT NULL
);
CREATE INDEX IF NOT EXISTS idx_bodies_purge ON request_bodies(purge_after);

-- CHỐT TIỀN. Chỉ thêm dòng, không bao giờ sửa.
--
-- Khoá chính gồm cả attempt_key, và đó là toàn bộ cơ chế chống ghi hai lần:
-- ba đường có thể cùng muốn chốt một request (khung cuối, lượt kết thúc của
-- host, bản ghi mức dùng về muộn), nhưng chỉ đường nào chèn được dòng mới
-- được đụng vào tiền. Hai đường kia thấy xung đột và lui.
--
--   attempt_key = 'served'                      lượt đã phục vụ người dùng
--   attempt_key = 'consumed'                    chiều vào của lượt không ra chữ nào
--   attempt_key = '<auth_id>@<requested_at>'    một lượt khác bị ngắt giữa chừng
--   attempt_key = '<auth_id>@<requested_at>#<model>'  công cụ chạy trong lượt gọi ấy
--
-- kind = served | interrupted | released | consumed_no_output | tool.
CREATE TABLE IF NOT EXISTS settlements (
    request_id  TEXT NOT NULL REFERENCES requests(request_id) ON DELETE CASCADE,
    attempt_key TEXT NOT NULL,
    kind        TEXT NOT NULL,
    key_id      TEXT NOT NULL,
    user_id     TEXT NOT NULL,
    model       TEXT NOT NULL DEFAULT '',
    auth_id     TEXT NOT NULL DEFAULT '',
    provider    TEXT NOT NULL DEFAULT '',
    -- Bốn khoản có đơn giá riêng, cộng phần suy luận và phần không phân loại
    -- được. Chúng KHÔNG chồng lấn nhau, nên cộng lại là ra tổng.
    uncached_input INTEGER NOT NULL DEFAULT 0,
    cache_read     INTEGER NOT NULL DEFAULT 0,
    cache_write    INTEGER NOT NULL DEFAULT 0,
    output         INTEGER NOT NULL DEFAULT 0,
    reasoning      INTEGER NOT NULL DEFAULT 0,
    -- Phần không chia được về bốn khoản trên. Không bao giờ tính tiền.
    unclassified   INTEGER NOT NULL DEFAULT 0,
    total_tokens   INTEGER NOT NULL DEFAULT 0,
    -- upstream | estimated | none: số này đọc được từ nhà cung cấp, hay tự
    -- ước lượng từ số ký tự đã phục vụ.
    token_source   TEXT NOT NULL DEFAULT '',
    token_quality  TEXT NOT NULL DEFAULT '',
    -- Vì sao số token của dòng này là số ước lượng, hoặc vì sao lời khai của
    -- nhà cung cấp bị thay. Chuỗi rỗng nghĩa không có gì phải giải thích.
    token_note     TEXT NOT NULL DEFAULT '',
    convention     TEXT NOT NULL DEFAULT '',
    served_chars   INTEGER NOT NULL DEFAULT 0,
    -- Ảnh chụp đơn giá và hệ số đã dùng. Sửa bảng giá sau này không làm đổi
    -- con số đã chốt, và luôn dựng lại được phép tính.
    rate_json      TEXT NOT NULL DEFAULT '',
    multiplier     REAL NOT NULL DEFAULT 1,
    -- Số tiền của lượt này.
    cost_micro     INTEGER NOT NULL DEFAULT 0,
    -- Phần gói token và gói lượt của CÙNG lần tính ra cost_micro: token nhân
    -- hệ số, và một lượt cho dòng tính tiền đầu tiên của request. Trần
    -- credential và trần gán trên key đọc hai cột này, không tự cộng lại.
    billed_tokens   INTEGER NOT NULL DEFAULT 0,
    billed_requests INTEGER NOT NULL DEFAULT 0,
    -- Đã thu thật ở đâu. Tổng hai cột này là con số trả lời "đã thu bao nhiêu".
    charged_wallet_micro       INTEGER NOT NULL DEFAULT 0,
    charged_quota_micro_equiv  INTEGER NOT NULL DEFAULT 0,
    -- Phần không thu được, kèm lý do nói thẳng ra.
    uncovered_micro  INTEGER NOT NULL DEFAULT 0,
    uncovered_reason TEXT NOT NULL DEFAULT '',
    settled_at   INTEGER NOT NULL,
    settled_by   TEXT NOT NULL DEFAULT '',
    -- Nhóm gói đã trả tiền cho lượt này, chép từ hàng giữ chỗ lúc chốt.
    --
    -- Không có cột này thì câu "gói P đã rút bao nhiêu từ credential X" phải
    -- join qua holds theo mã request, và đó là câu phải hỏi ở MỖI lượt chọn
    -- credential để canh trần của gói. Rỗng nghĩa nguồn không phải hạn mức gói.
    group_id     TEXT NOT NULL DEFAULT '',
    PRIMARY KEY (request_id, attempt_key)
);
CREATE INDEX IF NOT EXISTS idx_settle_group ON settlements(group_id, auth_id, settled_at);
CREATE INDEX IF NOT EXISTS idx_settle_time ON settlements(settled_at DESC);
CREATE INDEX IF NOT EXISTS idx_settle_key ON settlements(key_id, settled_at DESC);
CREATE INDEX IF NOT EXISTS idx_settle_user ON settlements(user_id, settled_at DESC);
-- Phép đo trần trên nguồn cộng sổ chốt theo credential hoặc theo nhà cung cấp
-- trong cửa sổ trượt.
CREATE INDEX IF NOT EXISTS idx_settle_auth ON settlements(auth_id, settled_at);
CREATE INDEX IF NOT EXISTS idx_settle_provider ON settlements(provider, settled_at);

-- PHẦN CỘNG DỒN CỦA LỊCH SỬ ĐÃ XOÁ. Chi tiết quá hạn giữ (cài đặt history_retention_days)
-- bị xoá khỏi requests, settlements, holds và attempts; trong cùng giao dịch, tổng của nó
-- cộng vào ba bảng này. Màn hình nói "từ trước tới nay" và trần trọn đời đọc bảng gốc cộng
-- bảng ở đây. Chỉ gói history ghi.
CREATE TABLE IF NOT EXISTS purged_request_totals (
    key_id        TEXT NOT NULL,
    user_id       TEXT NOT NULL,
    requests      INTEGER NOT NULL,
    ok            INTEGER NOT NULL,
    failed        INTEGER NOT NULL,
    canceled      INTEGER NOT NULL,
    -- Request có token, có thu tiền, và có dùng bộ nhớ đệm nhắc.
    served        INTEGER NOT NULL,
    charged       INTEGER NOT NULL,
    cache_asked   INTEGER NOT NULL,
    -- Token của dòng đã phục vụ, như cột cùng tên của request_view.
    tokens        INTEGER NOT NULL,
    cached_tokens INTEGER NOT NULL,
    cost_micro    INTEGER NOT NULL,
    first_at      INTEGER NOT NULL,
    last_at       INTEGER NOT NULL,
    PRIMARY KEY (key_id, user_id)
);

-- Cột trùng tên với settlements mang tổng của đúng cột ấy, để một điều kiện lọc dùng được
-- cho cả hai bảng (plans.BilledUsed).
CREATE TABLE IF NOT EXISTS purged_settlement_totals (
    key_id           TEXT NOT NULL,
    user_id          TEXT NOT NULL,
    group_id         TEXT NOT NULL,
    auth_id          TEXT NOT NULL,
    provider         TEXT NOT NULL,
    model            TEXT NOT NULL,
    uncovered_reason TEXT NOT NULL,
    lines            INTEGER NOT NULL,
    -- Dòng không có token nào.
    unmeasured_lines INTEGER NOT NULL,
    uncached_input   INTEGER NOT NULL,
    output           INTEGER NOT NULL,
    cache_read       INTEGER NOT NULL,
    cache_write      INTEGER NOT NULL,
    reasoning        INTEGER NOT NULL,
    unclassified     INTEGER NOT NULL,
    total_tokens     INTEGER NOT NULL,
    cost_micro       INTEGER NOT NULL,
    billed_tokens    INTEGER NOT NULL,
    billed_requests  INTEGER NOT NULL,
    charged_wallet_micro      INTEGER NOT NULL,
    charged_quota_micro_equiv INTEGER NOT NULL,
    uncovered_micro   INTEGER NOT NULL,
    uncovered_lines   INTEGER NOT NULL,
    uncovered_last_at INTEGER NOT NULL,
    -- Dòng phục vụ không công vì model chưa có giá.
    free_lines        INTEGER NOT NULL,
    free_tokens       INTEGER NOT NULL,
    PRIMARY KEY (key_id, user_id, group_id, auth_id, provider, model, uncovered_reason)
);
CREATE INDEX IF NOT EXISTS idx_purged_settle_group ON purged_settlement_totals(group_id, auth_id);

CREATE TABLE IF NOT EXISTS purged_attempt_totals (
    auth_id TEXT PRIMARY KEY,
    ok      INTEGER NOT NULL,
    failed  INTEGER NOT NULL
);

-- TRẦN TRÊN NGUỒN: sức chứa của chính một credential (ref "<ncc>:<mã>") hoặc cả
-- một nhà cung cấp (ref "<ncc>"), tính chung cho MỌI lượt qua MKP, không phân
-- biệt key hay gói. Phần đã dùng không lưu: mỗi lần xét cộng lại từ sổ chốt
-- trong cửa sổ trượt window_hours, nên không có trạng thái nào phải gia hạn.
-- Chạm trần thì nguồn bị loại khỏi danh sách chọn.
CREATE TABLE IF NOT EXISTS source_caps (
    ref          TEXT PRIMARY KEY,
    dimension    TEXT NOT NULL,
    amount       INTEGER NOT NULL CHECK (amount > 0),
    window_hours INTEGER NOT NULL CHECK (window_hours > 0),
    created_at   INTEGER NOT NULL,
    updated_at   INTEGER NOT NULL
);

-- BẰNG CHỨNG TỪNG LƯỢT GỌI. Host gửi một bản ghi cho mỗi lượt nó gọi nhà
-- cung cấp, và bản ghi đó KHÔNG mang mã request, nên phải ghép lại bằng key,
-- credential và mốc thời gian. Cột match_method ghi lại đã ghép bằng cách
-- nào, để chỗ nào ghép nhầm thì soi ra được.
--
-- Hàng ở đây không quyết định tiền. Nó đối chiếu với dòng đã chốt và ghi độ
-- lệch; chỉ khi nó là một lượt KHÁC có kết quả thật thì mới sinh thêm một
-- dòng chốt riêng.
CREATE TABLE IF NOT EXISTS attempts (
    id              INTEGER PRIMARY KEY AUTOINCREMENT,
    -- NULL khi không ghép được về request nào.
    request_id      TEXT REFERENCES requests(request_id) ON DELETE SET NULL,
    attempt_key     TEXT NOT NULL DEFAULT '',
    key_id          TEXT NOT NULL DEFAULT '',
    auth_id         TEXT NOT NULL DEFAULT '',
    provider        TEXT NOT NULL DEFAULT '',
    executor_type   TEXT NOT NULL DEFAULT '',
    model           TEXT NOT NULL DEFAULT '',
    alias           TEXT NOT NULL DEFAULT '',
    failed          INTEGER NOT NULL DEFAULT 0,
    failure_status  INTEGER NOT NULL DEFAULT 0,
    failure_body    TEXT NOT NULL DEFAULT '',
    input           INTEGER NOT NULL DEFAULT 0,
    output          INTEGER NOT NULL DEFAULT 0,
    reasoning       INTEGER NOT NULL DEFAULT 0,
    cached          INTEGER NOT NULL DEFAULT 0,
    cache_read      INTEGER NOT NULL DEFAULT 0,
    cache_creation  INTEGER NOT NULL DEFAULT 0,
    total           INTEGER NOT NULL DEFAULT 0,
    requested_at    INTEGER NOT NULL DEFAULT 0,
    latency_ms      INTEGER NOT NULL DEFAULT 0,
    ttft_ms         INTEGER NOT NULL DEFAULT 0,
    match_method    TEXT NOT NULL DEFAULT '',
    -- NULL khi chưa đối chiếu được; số khi đã đối chiếu và thấy lệch.
    divergence_micro INTEGER,
    received_at     INTEGER NOT NULL
);
-- Host phát lại cùng một bản ghi là chuyện thường; chỉ số này làm việc đó vô hại.
CREATE UNIQUE INDEX IF NOT EXISTS idx_attempt_unique ON attempts(key_id, auth_id, requested_at);
CREATE INDEX IF NOT EXISTS idx_attempt_request ON attempts(request_id);
CREATE INDEX IF NOT EXISTS idx_attempt_time ON attempts(received_at DESC);
-- Mỗi lần chốt tìm lượt chưa ghép của một cặp key và credential. Lượt ấy rất ít,
-- còn cặp ấy có hàng chục nghìn lượt đã ghép, nên chỉ mục chỉ chứa phần chưa ghép.
CREATE INDEX IF NOT EXISTS idx_attempt_orphan ON attempts(key_id, auth_id) WHERE request_id IS NULL;

-- Bằng chứng ghép của từng lượt gọi. Bảng RIÊNG chứ không phải cột mới của
-- attempts: thêm bảng không cần nâng bậc lược đồ, nên bản đang chạy vẫn lùi về
-- bản trước được mà không phải phục hồi tệp dữ liệu.
--   session_id, parent_session_id: định danh PHIÊN máy chủ gửi kèm bản ghi. Là
--     của phiên chứ không của request, nên chỉ để làm bằng chứng.
--   candidates: số ứng viên phép ghép đã thấy khi quyết định trạng thái hiện tại.
--   orphan_reason: rỗng khi đã ghép; no_candidate, ambiguous, hoặc
--     trace_unknown (bản ghi mang mã request gốc mà không hàng request nào có).
--   late: 1 khi bản ghi tới lúc request của nó ĐÃ chốt.
CREATE TABLE IF NOT EXISTS attempt_links (
    attempt_id        INTEGER PRIMARY KEY REFERENCES attempts(id) ON DELETE CASCADE,
    session_id        TEXT NOT NULL DEFAULT '',
    parent_session_id TEXT NOT NULL DEFAULT '',
    candidates        INTEGER NOT NULL DEFAULT 0,
    orphan_reason     TEXT NOT NULL DEFAULT '',
    late              INTEGER NOT NULL DEFAULT 0,
    updated_at        INTEGER NOT NULL
);
CREATE INDEX IF NOT EXISTS idx_attempt_links_reason ON attempt_links(orphan_reason);

-- Hai trường máy chủ gửi kèm bản ghi từ v7.3.17. Bảng riêng cùng lý do với
-- attempt_links.
--   trace_id: mã request HTTP gốc. Trùng requests.trace_id là ghép chắc chắn,
--     và match_method của lượt ấy là 'trace_id'.
--   response_model: tên model nhà cung cấp khai trong phản hồi, rỗng khi không
--     khai. Chỉ để đối chiếu, không đem tra giá.
CREATE TABLE IF NOT EXISTS attempt_traces (
    attempt_id     INTEGER PRIMARY KEY REFERENCES attempts(id) ON DELETE CASCADE,
    trace_id       TEXT NOT NULL DEFAULT '',
    response_model TEXT NOT NULL DEFAULT ''
);

-- Mức dùng của CÔNG CỤ nhà cung cấp chạy trong một lượt gọi bằng một model khác,
-- như công cụ tạo ảnh của Codex. Máy chủ gửi nó thành bản ghi thứ hai trùng key,
-- credential và mốc gọi với lượt ấy. Bảng riêng cùng lý do với attempt_links, và
-- vì nó không phải một lượt gọi thứ hai: hàng ở attempts là thứ mọi phép đếm lượt
-- và phép chọn lượt đã phục vụ đọc. Mỗi hàng ở đây có một dòng chốt kind 'tool'.
CREATE TABLE IF NOT EXISTS attempt_tools (
    attempt_id     INTEGER NOT NULL REFERENCES attempts(id) ON DELETE CASCADE,
    model          TEXT NOT NULL,
    input          INTEGER NOT NULL DEFAULT 0,
    output         INTEGER NOT NULL DEFAULT 0,
    reasoning      INTEGER NOT NULL DEFAULT 0,
    cached         INTEGER NOT NULL DEFAULT 0,
    cache_read     INTEGER NOT NULL DEFAULT 0,
    cache_creation INTEGER NOT NULL DEFAULT 0,
    total          INTEGER NOT NULL DEFAULT 0,
    received_at    INTEGER NOT NULL,
    PRIMARY KEY (attempt_id, model)
);

-- Số đo phần ĐÍNH KÈM của thân request (khối base64 đã trừ khỏi số ký tự), chỉ
-- ghi khi thân có đính kèm. Bảng riêng cùng lý do với attempt_links.
--   images, image_tokens: số ảnh đọc được kích thước và token ước lượng của
--     chúng. Chỉ dùng cho phép ƯỚC LƯỢNG chiều vào.
--   Phép đo tỷ lệ chiều vào bỏ mọi thân có hàng ở đây: token ảnh không nói gì
--   về tỷ lệ ký tự trên token của chữ.
CREATE TABLE IF NOT EXISTS request_attachments (
    request_id       TEXT PRIMARY KEY REFERENCES requests(request_id) ON DELETE CASCADE,
    attachment_chars INTEGER NOT NULL DEFAULT 0,
    images           INTEGER NOT NULL DEFAULT 0,
    image_tokens     INTEGER NOT NULL DEFAULT 0
);

-- Số token vào máy chủ TỰ ĐẾM ở khung message_start (tiktoken o200k, bỏ qua
-- ảnh), chỉ ghi cho luồng máy chủ dịch sang định dạng Claude từ nhà cung cấp
-- không phải Claude. Bảng riêng cùng lý do với attempt_links.
--   Luồng chạy trọn cho cặp số máy chủ đếm và lời khai cuối; phép đo lấy trung
--   vị của lời khai chia số đếm theo từng model làm hệ số hiệu chỉnh cho luồng
--   bị cắt trước khung usage cuối. Xem tokens.OpeningFactor.
CREATE TABLE IF NOT EXISTS request_opening_counts (
    request_id    TEXT PRIMARY KEY REFERENCES requests(request_id) ON DELETE CASCADE,
    opening_input INTEGER NOT NULL
);

-- Kết quả của lượt đếm token (kind = 'count'): số token máy chủ trả lời. Chỉ
-- có hàng khi lượt đếm thành công và thân câu trả lời mang một con số. Lượt
-- đếm không bao giờ tính tiền, nên con số này không đi vào sổ nào khác. Bảng
-- riêng chứ không phải cột của requests, cùng lý do với attempt_links: thêm
-- bảng không phải nâng bậc lược đồ.
CREATE TABLE IF NOT EXISTS request_count_results (
    request_id   TEXT PRIMARY KEY REFERENCES requests(request_id) ON DELETE CASCADE,
    input_tokens INTEGER NOT NULL
);

-- Request mà chính plugin chạy dưới dạng combo, ghi lúc chốt. served là đích đã trả lời khách, chữ
-- thường và không có hậu tố mức suy luận; rỗng khi không đích nào trả lời.
CREATE TABLE IF NOT EXISTS request_combos (
    request_id TEXT PRIMARY KEY REFERENCES requests(request_id) ON DELETE CASCADE,
    served     TEXT NOT NULL
);

-- Phần giữ chỗ lúc nhận request. Đóng lại trong chính giao dịch chốt tiền,
-- nên không có vòng quét nào đi dọn nó. Bản trước có hai vòng như vậy, và một
-- trong hai chạy trên đường đọc màn hình tổng quan, ba giây một lần, nên nó
-- thường xuyên hoàn tiền ngay trước khi cửa chốt kịp trừ.
CREATE TABLE IF NOT EXISTS holds (
    request_id     TEXT PRIMARY KEY REFERENCES requests(request_id) ON DELETE CASCADE,
    key_id         TEXT NOT NULL,
    user_id        TEXT NOT NULL,
    model          TEXT NOT NULL DEFAULT '',
    -- key_quota | wallet
    source         TEXT NOT NULL,
    -- open | settled | released
    status         TEXT NOT NULL DEFAULT 'open',
    group_id       TEXT NOT NULL DEFAULT '',
    wallet_micro   INTEGER NOT NULL DEFAULT 0,
    rate_json      TEXT NOT NULL DEFAULT '',
    key_multiplier REAL NOT NULL DEFAULT 1,
    created_at     INTEGER NOT NULL,
    closed_at      INTEGER NOT NULL DEFAULT 0
);
CREATE INDEX IF NOT EXISTS idx_holds_open ON holds(created_at) WHERE status = 'open';

CREATE TABLE IF NOT EXISTS hold_lines (
    request_id     TEXT NOT NULL REFERENCES holds(request_id) ON DELETE CASCADE,
    key_package_id TEXT NOT NULL REFERENCES key_packages(id) ON DELETE CASCADE,
    dimension      TEXT NOT NULL,
    amount         INTEGER NOT NULL,
    PRIMARY KEY (request_id, key_package_id)
);

-- ------------------------------------------------------------------- giá

CREATE TABLE IF NOT EXISTS pricing (
    model                TEXT PRIMARY KEY,
    -- Ba cột giá NULL-được, cùng lý do như hai cột cache ở lược đồ v8: NULL
    -- nghĩa "chưa đặt", số 0 nghĩa "cố ý miễn phí". Nhờ vậy người vận hành đổi
    -- được riêng hệ số hold của một model mà không phải điền lại cả đơn giá; để
    -- trống trước đây thành 0, tức lặng lẽ biến model thành miễn phí.
    input_per_mtok       REAL,
    output_per_mtok      REAL,
    reasoning_per_mtok   REAL,
    -- NULL nghĩa "chưa đặt", số 0 nghĩa "cố ý miễn phí". Hai nghĩa này PHẢI
    -- tách được: khai NOT NULL DEFAULT 0 như bản trước thì người vận hành quên
    -- điền là toàn bộ token cache được phục vụ không công, không một lời cảnh
    -- báo, vì phép nhân bỏ qua mọi đơn giá bằng 0.
    cache_read_per_mtok  REAL,
    cache_write_per_mtok REAL,
    -- Khác NULL nghĩa là tính theo lượt gọi thay vì theo token.
    per_call_credit      REAL,
    -- NULL nghĩa "theo hệ số mặc định của cả hệ", một con số là "model này đặt
    -- riêng, thay hẳn mặc định". Khai NOT NULL DEFAULT 1.5 như bản trước thì hai
    -- nghĩa ấy là một: mọi model từng lưu giá qua form đều mang 1.5 mà không ai
    -- gõ, nên đổi mặc định của cả hệ không chạm được tới chúng.
    hold_multiplier      REAL,
    -- Luôn là admin: bảng này chỉ giữ giá người vận hành đặt. Mọi giá khác
    -- đến từ pricing_base, tức từ nguồn đã đồng bộ, không có giá nhúng sẵn.
    origin               TEXT NOT NULL DEFAULT 'admin',
    updated_at           INTEGER NOT NULL
);

-- Tên gọi khác của cùng một model. Đây là chỗ người vận hành dạy hệ thống
-- rằng một tên lạ thật ra là model nào — thay cho việc đoán theo họ tên, thứ
-- khiến một model mới đắt gấp đôi vẫn lặng lẽ được tính theo giá cũ.
CREATE TABLE IF NOT EXISTS pricing_alias (
    alias      TEXT PRIMARY KEY,
    -- Rỗng là BIA MỘ: người vận hành đã bỏ một hàng tự map, và lượt quét sau
    -- không được dựng lại đúng hàng vừa bị bỏ. Phép tra giá đã bỏ qua đích
    -- rỗng nên bia mộ không cần một nhánh nào riêng.
    target     TEXT NOT NULL,
    note       TEXT NOT NULL DEFAULT '',
    -- admin | auto | blocked. Cờ này ở cột riêng chứ không nằm trong note, vì
    -- note là chữ tự do người vận hành gõ: một cờ đặt ở đó có thể bị xoá hoặc
    -- bị giả mà không ai biết, và một cờ không tin được còn tệ hơn không có.
    origin     TEXT NOT NULL DEFAULT 'admin',
    -- Lý do của một hàng tự map, dạng JSON, để màn hình giải thích được mà
    -- không phải chạy lại thuật toán.
    auto_reason TEXT NOT NULL DEFAULT '',
    updated_at INTEGER NOT NULL
);

CREATE TABLE IF NOT EXISTS pricing_base (
    source                  TEXT NOT NULL,
    model                   TEXT NOT NULL,
    input_per_mtok          REAL,
    output_per_mtok         REAL,
    cached_per_mtok         REAL,
    cache_creation_per_mtok REAL,
    per_call_credit         REAL,
    is_publisher            INTEGER NOT NULL DEFAULT 0,
    synced_at               INTEGER NOT NULL,
    PRIMARY KEY (source, model)
);
CREATE INDEX IF NOT EXISTS idx_pricebase_model ON pricing_base(model);

-- Bậc giá của request dài: request có tổng token vào (gồm cả phần đọc và ghi
-- cache) LỚN HƠN above_tokens thì tính cả request theo hàng này. Đơn vị như
-- pricing_base. Bảng riêng cùng lý do với attempt_links.
--   Bậc là một phần của hàng giá đã khai nó, nên mất theo hàng ấy. Nhờ vậy bản
--   plugin trước, không biết bảng này, thay bảng giá xong cũng không để lại bậc cũ.
CREATE TABLE IF NOT EXISTS pricing_base_tiers (
    source                  TEXT NOT NULL,
    model                   TEXT NOT NULL,
    above_tokens            INTEGER NOT NULL,
    input_per_mtok          REAL NOT NULL,
    output_per_mtok         REAL NOT NULL,
    cached_per_mtok         REAL,
    cache_creation_per_mtok REAL,
    PRIMARY KEY (source, model, above_tokens),
    FOREIGN KEY (source, model) REFERENCES pricing_base(source, model) ON DELETE CASCADE
);

CREATE TABLE IF NOT EXISTS price_multipliers (
    -- provider | upstream | key. Ba phạm vi nhân chồng lên nhau.
    scope      TEXT NOT NULL,
    scope_id   TEXT NOT NULL,
    multiplier REAL NOT NULL,
    note       TEXT NOT NULL DEFAULT '',
    updated_at INTEGER NOT NULL,
    PRIMARY KEY (scope, scope_id)
);

-- Model đã bị từ chối vì chưa có giá. Ghi ngay lúc từ chối, nên màn hình
-- "chưa có giá" nói đúng cái đang xảy ra chứ không phải một con số đếm được
-- cập nhật ở đâu đó khác.
CREATE TABLE IF NOT EXISTS unpriced_models (
    model        TEXT PRIMARY KEY,
    lookup_names TEXT NOT NULL DEFAULT '',
    first_seen   INTEGER NOT NULL,
    last_seen    INTEGER NOT NULL,
    hits         INTEGER NOT NULL DEFAULT 0
);

-- --------------------------------------------------------------- danh mục

CREATE TABLE IF NOT EXISTS upstream_accounts (
    id              TEXT PRIMARY KEY,
        -- auth_index là định danh máy chủ dùng cho host.auth.get, và nó KHÁC id.
    -- Máy chủ khớp CHỈ theo auth.Index, nên hỏi bằng id trả về "auth not found".
    -- Máy chủ đã gửi trường này trong host.auth.list từ đầu; bản trước đọc được
    -- rồi bỏ đi, nên không lời gọi ngược nào lấy được tệp xác thực.
    auth_index      TEXT NOT NULL DEFAULT '',
    provider        TEXT NOT NULL,
    kind            TEXT NOT NULL DEFAULT '',
    label           TEXT NOT NULL DEFAULT '',
    base_url        TEXT NOT NULL DEFAULT '',
    status          TEXT NOT NULL DEFAULT '',
    disabled        INTEGER NOT NULL DEFAULT 0,
    -- Ba cột trạng thái sống do chính máy chủ khai: câu trạng thái, cờ tạm
    -- không dùng được (cooldown, hết quota), mốc thử lại. Chỉ nguồn máy chủ
    -- được đè ba cột này; tệp trên đĩa không biết credential đang sống thế nào.
    status_message  TEXT NOT NULL DEFAULT '',
    unavailable     INTEGER NOT NULL DEFAULT 0,
    retry_after     INTEGER NOT NULL DEFAULT 0,
    -- Cờ bit ghi credential này thấy được từ đâu: 1 host, 2 tệp cấu hình,
    -- 4 thư mục xác thực, 8 quan sát lúc chọn credential. Bằng 0 nghĩa là
    -- không nguồn nào còn thấy nó.
    sources         INTEGER NOT NULL DEFAULT 0,
    first_seen      INTEGER NOT NULL,
    last_seen       INTEGER NOT NULL,
    -- Mốc một nguồn SỐNG nói về credential này: máy chủ tự khai, hoặc quan
    -- sát được lúc máy chủ chọn credential. Hai nguồn ấy biết credential đang
    -- phục vụ được hay không; tệp trên đĩa thì không, nên mốc của chúng ghi
    -- riêng và không được dùng để kết luận trạng thái.
    host_seen_at    INTEGER NOT NULL DEFAULT 0,
    config_seen_at  INTEGER NOT NULL DEFAULT 0
);
CREATE INDEX IF NOT EXISTS idx_upstream_provider ON upstream_accounts(provider);

-- NGUỒN CỦA TỪNG MODEL: credential nào phục vụ được model nào, gom từ tập ứng
-- viên máy chủ đưa lúc chọn credential và từ sổ request. Máy chủ không nói điều
-- này cho plugin ở chỗ nào khác. Danh sách model trả cho khách đọc bảng này để
-- chỉ hiện model mà key đó chạy được. Xem catalog/nguonmodel.go.
CREATE TABLE IF NOT EXISTS model_sources (
    model     TEXT NOT NULL,
    auth_id   TEXT NOT NULL,
    provider  TEXT NOT NULL DEFAULT '',
    last_seen INTEGER NOT NULL,
    PRIMARY KEY (model, auth_id)
);

CREATE TABLE IF NOT EXISTS host_models (
    model         TEXT PRIMARY KEY,
    owned_by      TEXT NOT NULL DEFAULT '',
    provider_hint TEXT NOT NULL DEFAULT '',
    seen_at       INTEGER NOT NULL
);

-- ---------------------------------------------------------------- chung

-- Ảnh người vận hành tải lên cho phần trang trí. Mỗi lúc chỉ có một hàng, khoá
-- là vai trò chứ không phải một mã sinh ra, nên bảng không phình và không có gì
-- để liệt kê.
--
-- Ảnh KHÔNG nằm trong bảng settings: bảng ấy được đọc trọn mỗi lần mở một màn
-- hình, nên vài trăm kilobyte ở đó là gánh nặng của mọi màn hình.
CREATE TABLE IF NOT EXISTS ui_assets (
    id           TEXT PRIMARY KEY,
    content_type TEXT NOT NULL,
    bytes        BLOB NOT NULL,
    size         INTEGER NOT NULL,
    uploaded_at  INTEGER NOT NULL
);

CREATE TABLE IF NOT EXISTS settings (
    key   TEXT PRIMARY KEY,
    value TEXT NOT NULL DEFAULT ''
);

CREATE TABLE IF NOT EXISTS audit_log (
    id         INTEGER PRIMARY KEY AUTOINCREMENT,
    user_id    TEXT NOT NULL DEFAULT '',
    key_id     TEXT NOT NULL DEFAULT '',
    actor      TEXT NOT NULL DEFAULT '',
    action     TEXT NOT NULL,
    detail     TEXT NOT NULL DEFAULT '',
    ip         TEXT NOT NULL DEFAULT '',
    created_at INTEGER NOT NULL
);
CREATE INDEX IF NOT EXISTS idx_audit_time ON audit_log(created_at DESC);

CREATE TABLE IF NOT EXISTS schema_meta (
    id      INTEGER PRIMARY KEY CHECK (id = 1),
    version INTEGER NOT NULL
);

-- Bề mặt đọc DUY NHẤT của mọi màn hình hiển thị số liệu request: bảng log của
-- người vận hành, bảng log của người dùng, trang thống kê, biểu đồ.
--
-- Bản trước để bốn cột tiền ở bốn bảng khác nhau và mỗi màn hình đọc một cột,
-- nên hai màn hình cạnh nhau nói hai con số. Ở đây tiền chỉ có một nguồn, và
-- khung nhìn này là chỗ duy nhất cộng nó.
-- Khung nhìn là DẪN XUẤT, không phải dữ liệu: bỏ rồi dựng lại ở mỗi lần khởi
-- động là thao tác O(1) và không chạm một hàng nào. Nhờ vậy đổi định nghĩa
-- khung nhìn không cần bậc nâng cấp lược đồ, còn "IF NOT EXISTS" thì giữ mãi
-- định nghĩa của lần cài đầu tiên và mọi cột thêm về sau lặng lẽ không tồn tại.
DROP VIEW IF EXISTS request_view;

-- credential_quota: hạn mức mà NHÀ CUNG CẤP công bố cho từng credential.
--
-- Khác hẳn key_account_bindings.cap_amount, là trần người vận hành tự đặt và
-- MKP tự đếm. Ở đây con số là của nhà cung cấp, nên nó biết cả phần đã tiêu
-- qua đường khác: một credential dùng chung với máy khác, hay một lượt gọi tay,
-- đều nằm trong con số ấy.
--
-- remaining_percent CHO PHÉP NULL, và đó là cột quan trọng nhất của bảng này.
-- NULL nghĩa là nhà cung cấp KHÔNG khai trường đó; số 0 nghĩa là họ khai đã
-- cạn. Lẫn hai thứ là chặn sạch mọi credential mà API im lặng. OmniRoute đã trả
-- giá cho bài học này và đặt hẳn một cờ fractionReported với bình luận "0 value
-- here is a sentinel, NOT a confirmed-exhausted state".
--
-- attempted_at ghi MỌI lần thử, kể cả lần thất bại. Đó là cách 9router chặn một
-- lần dò lỗi khuếch đại thành một loạt lời gọi vào nhà cung cấp đang trả 429.
-- Nó nằm trong bảng chứ không trong bộ nhớ vì nó phải sống qua khởi động lại.
CREATE TABLE IF NOT EXISTS credential_quota (
    auth_id           TEXT NOT NULL,
    -- Scope rỗng là bể của cả credential; khác rỗng là tên tài nguyên hoặc tên
    -- model, cho nhà cung cấp chia hạn mức theo từng thứ như antigravity.
    scope             TEXT NOT NULL DEFAULT '',
    used              REAL NOT NULL DEFAULT 0,
    total             REAL NOT NULL DEFAULT 0,
    remaining_percent REAL,
    unlimited         INTEGER NOT NULL DEFAULT 0,
    -- request, token, percent, currency. PHẢI đi kèm con số: codex cho phần
    -- trăm của gói, tiêu đề Anthropic cho phần trăm số LƯỢT GỌI trong cửa sổ.
    dimension         TEXT NOT NULL DEFAULT '',
    -- probe:kiro, header:codex, probe:kiro+local. Giao diện phải hiện nó, để
    -- người vận hành phân biệt lời khai của nhà cung cấp với số MKP tự suy.
    source            TEXT NOT NULL DEFAULT '',
    -- Mốc hạn mức về đầy, milli giây. Nó là HẠN DÙNG của bản chụp, không phải
    -- một TTL tự đặt: nhà cung cấp biết chu kỳ của họ, ta không.
    reset_at          INTEGER NOT NULL DEFAULT 0,
    observed_at       INTEGER NOT NULL DEFAULT 0,
    attempted_at      INTEGER NOT NULL DEFAULT 0,
    fail_count        INTEGER NOT NULL DEFAULT 0,
    fail_note         TEXT NOT NULL DEFAULT '',
    PRIMARY KEY (auth_id, scope)
);

-- Các cột cộng dồn đọc bằng câu hỏi con TƯƠNG QUAN theo request_id, không bằng
-- một bảng gộp nối vào. Bản trước nối "(SELECT ... FROM settlements GROUP BY
-- request_id)": SQLite không đẩy được điều kiện của câu hỏi ngoài vào bảng gộp
-- ấy, nên MỌI câu hỏi qua khung nhìn phải gộp lại toàn bộ bảng settlements
-- (MATERIALIZE), kể cả câu chỉ lấy hai mươi hàng mới nhất. Đo trên bản sao dữ
-- liệu khoảng một trăm nghìn request: hai mươi hàng mới
-- nhất 425 ms, nhóm theo model trong một giờ 422 ms, năm mươi hàng của một key
-- 466 ms; bản này cả ba dưới 1 ms, và quét toàn bảng 872 ms xuống 763 ms. Kết
-- quả giống hệt bản trước trên cả 51 cột của mọi hàng.
--
-- Câu hỏi con chỉ chạy khi cột được đọc: khung nhìn không còn bảng gộp nên
-- SQLite gộp nó thẳng vào câu hỏi ngoài, và cột không ai gọi tên thì không ai
-- tính.
CREATE VIEW request_view AS
SELECT
    r.*,
    COALESCE((SELECT SUM(x.cost_micro) FROM settlements x
               WHERE x.request_id = r.request_id), 0) AS cost_micro,
    COALESCE((SELECT SUM(x.charged_wallet_micro + x.charged_quota_micro_equiv) FROM settlements x
               WHERE x.request_id = r.request_id), 0) AS charged_micro,
    COALESCE((SELECT SUM(x.charged_wallet_micro) FROM settlements x
               WHERE x.request_id = r.request_id), 0) AS charged_wallet_micro,
    COALESCE((SELECT SUM(x.charged_quota_micro_equiv) FROM settlements x
               WHERE x.request_id = r.request_id), 0) AS charged_quota_micro,
    COALESCE((SELECT SUM(x.uncovered_micro) FROM settlements x
               WHERE x.request_id = r.request_id), 0) AS uncovered_micro,
    (SELECT COUNT(*) FROM settlements x
      WHERE x.request_id = r.request_id) AS settlement_lines,
    -- Token của MỌI dòng chốt, kể cả dòng của một lượt bị ngắt giữa chừng. Đây
    -- là con số cho biểu đồ và cho mọi phép cộng: nó là lượng token đã tiêu
    -- tiền. Cột total_tokens ngay dưới chỉ lấy dòng đã phục vụ, vì cột token
    -- trên MỘT DÒNG LOG nói về cái người dùng nhận được — hai câu hỏi khác
    -- nhau, hai cột khác nhau, không cột nào suy ra được cột kia.
    COALESCE((SELECT SUM(x.total_tokens) FROM settlements x
               WHERE x.request_id = r.request_id), 0) AS settled_tokens,
    COALESCE((SELECT SUM(x.uncached_input + x.cache_read + x.cache_write) FROM settlements x
               WHERE x.request_id = r.request_id), 0) AS settled_input,
    COALESCE((SELECT SUM(x.output) FROM settlements x
               WHERE x.request_id = r.request_id), 0) AS settled_output,
    COALESCE(v.uncached_input, 0)  AS uncached_input,
    COALESCE(v.cache_read, 0)      AS cache_read,
    COALESCE(v.cache_write, 0)     AS cache_write,
    COALESCE(v.output, 0)          AS output_tokens,
    COALESCE(v.reasoning, 0)       AS reasoning_tokens,
    COALESCE(v.unclassified, 0)    AS unclassified_tokens,
    COALESCE(v.total_tokens, 0)    AS total_tokens,
    COALESCE(v.token_source, '')   AS token_source,
    COALESCE(v.token_quality, '')  AS token_quality,
    COALESCE(v.served_chars, 0)    AS served_chars,
    -- Nhà cung cấp: dòng chốt biết chắc; chưa chốt thì lấy bản chụp lúc chọn.
    -- Phương án 6B (O(1), không JOIN mới, không UPDATE lịch sử): gộp dòng lịch sử
    -- mang họ cũ mkp-<kind> cùng với dòng mới mang mkp-<kind>-<hex12> dựa trên
    -- selected_auth_id = 'mkp-<kind>:<hex12>[:sub]'.
    CASE
        WHEN COALESCE(NULLIF(v.provider, ''), r.auth_provider) IN ('mkp-embed', 'mkp-rerank', 'mkp-live', 'mkp-systemone')
         AND r.selected_auth_id LIKE (COALESCE(NULLIF(v.provider, ''), r.auth_provider) || ':%')
         AND length(substr(r.selected_auth_id, length(COALESCE(NULLIF(v.provider, ''), r.auth_provider)) + 2)) > 0
        THEN COALESCE(NULLIF(v.provider, ''), r.auth_provider) || '-' ||
             CASE
                 WHEN instr(substr(r.selected_auth_id, length(COALESCE(NULLIF(v.provider, ''), r.auth_provider)) + 2), ':') > 1
                 THEN substr(
                     substr(r.selected_auth_id, length(COALESCE(NULLIF(v.provider, ''), r.auth_provider)) + 2),
                     1,
                     instr(substr(r.selected_auth_id, length(COALESCE(NULLIF(v.provider, ''), r.auth_provider)) + 2), ':') - 1
                 )
                 ELSE substr(r.selected_auth_id, length(COALESCE(NULLIF(v.provider, ''), r.auth_provider)) + 2)
             END
        ELSE COALESCE(NULLIF(v.provider, ''), r.auth_provider)
    END AS provider
FROM requests r
-- Số token hiển thị lấy từ dòng đã phục vụ. Các dòng của lượt bị ngắt có tiền
-- riêng (đã cộng ở trên) nhưng không gộp token vào đây, vì cột token trên một
-- dòng log nói về cái người dùng nhận được.
LEFT JOIN settlements v
       ON v.request_id = r.request_id AND v.attempt_key = 'served';

-- Loại model mà nguồn giá khai, hiện chỉ litellm có ("embedding", "chat"...).
-- Thay cùng giao dịch với bảng giá của nguồn ấy. Đường embeddings đọc nó để
-- nhận ra model mà tên không nói gì; không gì khác đọc nó.
CREATE TABLE IF NOT EXISTS model_modes (
    source TEXT NOT NULL,
    model  TEXT NOT NULL,
    mode   TEXT NOT NULL,
    PRIMARY KEY (source, model)
);
CREATE INDEX IF NOT EXISTS idx_model_modes_model ON model_modes(model);

-- Model embedding tìm thấy trên từng credential khai trong config.yaml của máy
-- chủ, và kết quả lần gọi cuối. Máy chủ không có đường embeddings nào, nên
-- plugin tự gọi nhà cung cấp; bảng này là danh sách những gì nó được phép gọi.
--
-- Hàng là SỐ LIỆU SUY RA từ config.yaml: lượt quét thêm hàng mới, cập nhật hàng
-- cũ, và xoá hàng mà config không còn khai. Thứ duy nhất người vận hành đặt là
-- cột enabled.
CREATE TABLE IF NOT EXISTS embed_targets (
    credential_id  TEXT NOT NULL,
    -- Tên khách gọi: alias nếu khối khai alias, không thì tên gốc.
    model          TEXT NOT NULL,
    -- Tên gửi nhà cung cấp.
    upstream       TEXT NOT NULL,
    provider       TEXT NOT NULL,
    -- Giao thức gọi: 'openai', 'gemini', hoặc '' khi loại credential này không
    -- có đường embeddings nào plugin biết gọi.
    dialect        TEXT NOT NULL,
    -- Vì sao model này được coi là embedding: 'name', 'litellm', 'operator'.
    detected_by    TEXT NOT NULL,
    -- 'pending' chưa gọi lần nào, 'ok' lần gọi cuối trả vector, 'failed' nhà
    -- cung cấp từ chối hẳn, 'unsupported' không có giao thức để gọi.
    state          TEXT NOT NULL DEFAULT 'pending',
    state_at       INTEGER NOT NULL DEFAULT 0,
    http_status    INTEGER NOT NULL DEFAULT 0,
    detail         TEXT NOT NULL DEFAULT '',
    dims           INTEGER NOT NULL DEFAULT 0,
    -- 1 khi lần gọi thành công cuối có khai số token; 0 thì phải ước lượng.
    usage_reported INTEGER NOT NULL DEFAULT 0,
    enabled        INTEGER NOT NULL DEFAULT 1,
    seen_at        INTEGER NOT NULL,
    PRIMARY KEY (credential_id, model)
);
CREATE INDEX IF NOT EXISTS idx_embed_targets_model ON embed_targets(model);

-- Kết quả gọi thử từng GIAO THỨC trên một cặp credential và model. Một model
-- có thể chỉ trả lời ở một đường riêng: Voyage đặt model đa phương thức ở
-- /multimodalembeddings và model theo ngữ cảnh ở /contextualizedembeddings, còn
-- /embeddings của họ trả 400 cho các model ấy. Nên lượt gọi thử thử mọi giao
-- thức của loại credential và ghi từng kết quả; đường phục vụ chỉ chọn giao
-- thức có state 'ok'.
--
-- Hàng là SỐ LIỆU SUY RA, đi theo hàng embed_targets cùng khoá: lượt quét xoá
-- hàng của cặp đã mất hoặc đổi tên gửi nhà cung cấp, lượt gọi thử viết lại cả
-- bộ hàng của cặp. Cặp chưa có hàng nào (gọi thử trước khi bảng này có, hoặc
-- chưa gọi thử) được phục vụ bằng giao thức hợp với dạng input.
CREATE TABLE IF NOT EXISTS embed_protocols (
    credential_id TEXT NOT NULL,
    model         TEXT NOT NULL,
    -- 'openai', 'gemini', 'multimodal', 'contextual'.
    protocol      TEXT NOT NULL,
    -- 'ok' trả vector, 'failed' nhà cung cấp từ chối, 'pending' lỗi tạm thời.
    state         TEXT NOT NULL,
    http_status   INTEGER NOT NULL DEFAULT 0,
    detail        TEXT NOT NULL DEFAULT '',
    dims          INTEGER NOT NULL DEFAULT 0,
    state_at      INTEGER NOT NULL,
    PRIMARY KEY (credential_id, model, protocol)
);

-- Model người vận hành đánh dấu là embedding dù tên và nguồn giá không nói vậy.
-- Khoá là tên khách gọi đã chuẩn hoá (pricing.Canonical).
CREATE TABLE IF NOT EXISTS embed_marks (
    model     TEXT PRIMARY KEY,
    marked_at INTEGER NOT NULL
);

-- Nhà cung cấp embedding người vận hành thêm THẲNG vào MKP, không qua CPA.
-- Khoá mã hoá bằng encryption_key của plugin như chuỗi key khách (AES-256-GCM),
-- và mkpctl rotate-secret mã lại cả bảng này. key_last4 là bốn ký tự cuối, để
-- nhận ra khoá mà không giải mã.
CREATE TABLE IF NOT EXISTS embed_providers (
    id         TEXT PRIMARY KEY,
    name       TEXT NOT NULL,
    dialect    TEXT NOT NULL,
    base_url   TEXT NOT NULL DEFAULT '',
    key_cipher BLOB,
    key_nonce  BLOB,
    key_last4  TEXT NOT NULL DEFAULT '',
    proxy_url  TEXT NOT NULL DEFAULT '',
    -- JSON [{"name": tên gửi nhà cung cấp, "alias": tên khách gọi}].
    models     TEXT NOT NULL DEFAULT '[]',
    priority   INTEGER NOT NULL DEFAULT 0,
    disabled   INTEGER NOT NULL DEFAULT 0,
    created_at INTEGER NOT NULL,
    updated_at INTEGER NOT NULL
);

-- Nguồn System One (POST /v1/systemone: Jev và các model quyết định), xem gói
-- systemone. Mỗi nguồn là một địa chỉ gốc, một danh sách model và MỘT trong hai
-- cách lấy khoá: key_from là định danh một credential trong config.yaml của
-- CPA (khoá đọc từ tệp ấy lúc gọi, không lưu ở đây), hoặc khoá riêng mã hoá
-- bằng encryption_key như embed_providers, và mkpctl rotate-secret mã lại cả
-- bảng này. probe_* là kết quả lần gọi thử gần nhất của người vận hành.
CREATE TABLE IF NOT EXISTS systemone_sources (
    id           TEXT PRIMARY KEY,
    name         TEXT NOT NULL,
    base_url     TEXT NOT NULL,
    key_from     TEXT NOT NULL DEFAULT '',
    key_cipher   BLOB,
    key_nonce    BLOB,
    key_last4    TEXT NOT NULL DEFAULT '',
    proxy_url    TEXT NOT NULL DEFAULT '',
    -- JSON [{"name": tên gửi nhà cung cấp, "alias": tên khách gọi}].
    models       TEXT NOT NULL DEFAULT '[]',
    priority     INTEGER NOT NULL DEFAULT 0,
    disabled     INTEGER NOT NULL DEFAULT 0,
    probe_state  TEXT NOT NULL DEFAULT '',
    probe_at     INTEGER NOT NULL DEFAULT 0,
    probe_model  TEXT NOT NULL DEFAULT '',
    probe_status INTEGER NOT NULL DEFAULT 0,
    probe_detail TEXT NOT NULL DEFAULT '',
    created_at   INTEGER NOT NULL,
    updated_at   INTEGER NOT NULL
);

-- Đường đã dò của từng nguồn System One (systemone/routes.go): đường gọi trả
-- answers (call_state 'ok') hoặc đường có thật mà chưa trả answers vì khoá hay
-- credit ('tentative'), và địa chỉ danh sách model cùng khuôn của nó. Chỉ đúng
-- với base_url lúc dò: đổi địa chỉ gốc của nguồn là dò lại. Bảng riêng chứ
-- không thêm cột vào systemone_sources để không phải nâng bậc lược đồ.
CREATE TABLE IF NOT EXISTS systemone_routes (
    source_id   TEXT PRIMARY KEY,
    base_url    TEXT NOT NULL,
    call_url    TEXT NOT NULL DEFAULT '',
    call_state  TEXT NOT NULL DEFAULT '',
    list_url    TEXT NOT NULL DEFAULT '',
    list_kind   TEXT NOT NULL DEFAULT '',
    detected_at INTEGER NOT NULL DEFAULT 0
);

-- Bảng thay systemone_routes từ khi một đường gọi là ba thứ: địa chỉ, khuôn
-- thân (call_kind: systemone, cloudflare, google, openai) và kiểu gửi khoá
-- (call_auth, list_auth: bearer, api-key, x-api-key, x-goog-api-key). Bảng
-- mới chứ không thêm cột để không nâng bậc lược đồ: bản cũ lùi về vẫn đọc bảng
-- cũ của nó, và bản mới đọc bảng cũ khi nguồn chưa có hàng ở đây.
CREATE TABLE IF NOT EXISTS systemone_paths (
    source_id   TEXT PRIMARY KEY,
    base_url    TEXT NOT NULL,
    call_url    TEXT NOT NULL DEFAULT '',
    call_kind   TEXT NOT NULL DEFAULT '',
    call_auth   TEXT NOT NULL DEFAULT '',
    call_state  TEXT NOT NULL DEFAULT '',
    list_url    TEXT NOT NULL DEFAULT '',
    list_kind   TEXT NOT NULL DEFAULT '',
    list_auth   TEXT NOT NULL DEFAULT '',
    detected_at INTEGER NOT NULL DEFAULT 0
);

-- Model rerank phát hiện từ config.yaml của CPA hoặc nguồn riêng của MKP, xem
-- gói rerank. Mỗi hàng là một cặp credential và tên model khách gọi.
CREATE TABLE IF NOT EXISTS rerank_targets (
    credential_id  TEXT NOT NULL,
    model          TEXT NOT NULL,
    upstream       TEXT NOT NULL,
    provider       TEXT NOT NULL,
    -- Giao thức gọi: 'cohere', 'voyage', 'tei', 'openai', hoặc ''.
    dialect        TEXT NOT NULL,
    -- Vì sao model này được coi là rerank: 'name', 'litellm', 'operator', 'own'.
    detected_by    TEXT NOT NULL,
    state          TEXT NOT NULL DEFAULT 'pending',
    state_at       INTEGER NOT NULL DEFAULT 0,
    http_status    INTEGER NOT NULL DEFAULT 0,
    detail         TEXT NOT NULL DEFAULT '',
    usage_reported INTEGER NOT NULL DEFAULT 0,
    enabled        INTEGER NOT NULL DEFAULT 1,
    seen_at        INTEGER NOT NULL,
    PRIMARY KEY (credential_id, model)
);
CREATE INDEX IF NOT EXISTS idx_rerank_targets_model ON rerank_targets(model);

-- Kết quả gọi thử từng giao thức rerank ('cohere', 'voyage', 'tei') trên một
-- cặp credential và model.
CREATE TABLE IF NOT EXISTS rerank_protocols (
    credential_id TEXT NOT NULL,
    model         TEXT NOT NULL,
    protocol      TEXT NOT NULL,
    state         TEXT NOT NULL,
    http_status   INTEGER NOT NULL DEFAULT 0,
    detail        TEXT NOT NULL DEFAULT '',
    state_at      INTEGER NOT NULL,
    PRIMARY KEY (credential_id, model, protocol)
);

-- Model người vận hành đánh dấu tay là rerank. Khoá đã chuẩn hoá bằng pricing.Canonical.
CREATE TABLE IF NOT EXISTS rerank_marks (
    model     TEXT PRIMARY KEY,
    marked_at INTEGER NOT NULL
);

-- Nguồn rerank người vận hành thêm thẳng vào MKP (mkp-rerank:*). Có thể dùng
-- khoá riêng (mã hoá AES-256-GCM bằng encryption_key) hoặc mượn khoá qua
-- key_from ('mkp-embed:<id>' hoặc mã credential trong config.yaml của CPA).
CREATE TABLE IF NOT EXISTS rerank_providers (
    id         TEXT PRIMARY KEY,
    name       TEXT NOT NULL,
    dialect    TEXT NOT NULL,
    base_url   TEXT NOT NULL DEFAULT '',
    key_from   TEXT NOT NULL DEFAULT '',
    key_cipher BLOB,
    key_nonce  BLOB,
    key_last4  TEXT NOT NULL DEFAULT '',
    proxy_url  TEXT NOT NULL DEFAULT '',
    models     TEXT NOT NULL DEFAULT '[]',
    priority   INTEGER NOT NULL DEFAULT 0,
    disabled   INTEGER NOT NULL DEFAULT 0,
    created_at INTEGER NOT NULL,
    updated_at INTEGER NOT NULL
);

-- ============================================================================
-- BẢNG HỢP NHẤT CHO 4 ĐƯỜNG API BỔ SUNG (embed, rerank, live, systemone)
-- Giữ nguyên SchemaVersion = 22 và giữ nguyên 9 bảng cũ (Phương án 4C) để
-- rollback tức thì sang bản trước không bao giờ vỡ DB. Dữ liệu từ 9 bảng cũ
-- được chép một lần nguyên tử bởi migrateExtraV1 (cờ settings.extra_v1_migrated).
-- ============================================================================

CREATE TABLE IF NOT EXISTS extra_sources (
    id           TEXT PRIMARY KEY,
    kind         TEXT NOT NULL,
    provider     TEXT NOT NULL,
    name         TEXT NOT NULL,
    dialect      TEXT NOT NULL DEFAULT '',
    base_url     TEXT NOT NULL DEFAULT '',
    proxy_url    TEXT NOT NULL DEFAULT '',
    prefix       TEXT NOT NULL DEFAULT '',
    headers      TEXT NOT NULL DEFAULT '{}',
    models       TEXT NOT NULL DEFAULT '[]',
    excluded     TEXT NOT NULL DEFAULT '[]',
    borrow_refs  TEXT NOT NULL DEFAULT '[]',
    priority     INTEGER NOT NULL DEFAULT 0,
    disabled     INTEGER NOT NULL DEFAULT 0,
    probe_state  TEXT NOT NULL DEFAULT '',
    probe_at     INTEGER NOT NULL DEFAULT 0,
    probe_model  TEXT NOT NULL DEFAULT '',
    probe_status INTEGER NOT NULL DEFAULT 0,
    probe_detail TEXT NOT NULL DEFAULT '',
    created_at   INTEGER NOT NULL,
    updated_at   INTEGER NOT NULL
);
CREATE INDEX IF NOT EXISTS idx_extra_sources_kind ON extra_sources(kind);

CREATE TABLE IF NOT EXISTS extra_source_keys (
    id         TEXT PRIMARY KEY,
    source_id  TEXT NOT NULL,
    seq        INTEGER NOT NULL DEFAULT 0,
    label      TEXT NOT NULL DEFAULT '',
    key_cipher BLOB NOT NULL,
    key_nonce  BLOB NOT NULL,
    key_last4  TEXT NOT NULL DEFAULT '',
    proxy_url  TEXT NOT NULL DEFAULT '',
    disabled   INTEGER NOT NULL DEFAULT 0,
    created_at INTEGER NOT NULL,
    updated_at INTEGER NOT NULL
);
CREATE INDEX IF NOT EXISTS idx_extra_source_keys_source ON extra_source_keys(source_id, seq);

-- Địa chỉ riêng của một khoá nguồn, cho nhà mà khoá gắn với một thứ của riêng
-- nó: Cloudflare (Account ID của token), Microsoft Foundry (tài nguyên), máy chủ
-- tự host. Bảng riêng thay vì thêm cột: bản cũ của plugin vẫn mở được tệp dữ
-- liệu (schema.sql chạy mỗi lần mở), nên lùi bản không cần bậc lược đồ.
CREATE TABLE IF NOT EXISTS extra_source_key_bases (
    key_id   TEXT PRIMARY KEY,
    base_url TEXT NOT NULL
);

CREATE TABLE IF NOT EXISTS extra_targets (
    kind             TEXT NOT NULL,
    unit_id          TEXT NOT NULL,
    model            TEXT NOT NULL,
    upstream         TEXT NOT NULL,
    provider         TEXT NOT NULL,
    dialect          TEXT NOT NULL DEFAULT '',
    detected_by      TEXT NOT NULL DEFAULT '',
    state            TEXT NOT NULL DEFAULT 'pending',
    state_at         INTEGER NOT NULL DEFAULT 0,
    http_status      INTEGER NOT NULL DEFAULT 0,
    detail           TEXT NOT NULL DEFAULT '',
    dims             INTEGER NOT NULL DEFAULT 0,
    usage_reported   INTEGER NOT NULL DEFAULT 0,
    enabled          INTEGER NOT NULL DEFAULT 1,
    disabled_members TEXT NOT NULL DEFAULT '[]',
    seen_at          INTEGER NOT NULL,
    PRIMARY KEY (kind, unit_id, model)
);
CREATE INDEX IF NOT EXISTS idx_extra_targets_kind_model ON extra_targets(kind, model);

CREATE TABLE IF NOT EXISTS extra_protocols (
    kind        TEXT NOT NULL,
    unit_id     TEXT NOT NULL,
    model       TEXT NOT NULL,
    protocol    TEXT NOT NULL,
    state       TEXT NOT NULL,
    http_status INTEGER NOT NULL DEFAULT 0,
    detail      TEXT NOT NULL DEFAULT '',
    dims        INTEGER NOT NULL DEFAULT 0,
    state_at    INTEGER NOT NULL,
    PRIMARY KEY (kind, unit_id, model, protocol)
);

CREATE TABLE IF NOT EXISTS extra_marks (
    kind      TEXT NOT NULL,
    model     TEXT NOT NULL,
    marked_at INTEGER NOT NULL,
    PRIMARY KEY (kind, model)
);

-- Combo: một tên gọi trỏ tới nhiều model xếp thứ tự. ref là tên model phẳng, hoặc mã của
-- combo con; không có cột nào cho nhà cung cấp.
CREATE TABLE IF NOT EXISTS combos (
    id               TEXT PRIMARY KEY,
    alias            TEXT NOT NULL,
    alias_key        TEXT NOT NULL UNIQUE,
    strategy         TEXT NOT NULL CHECK (strategy IN ('priority', 'round-robin')),
    cooldown_seconds INTEGER NOT NULL CHECK (cooldown_seconds > 0),
    enabled          INTEGER NOT NULL DEFAULT 0,
    description      TEXT NOT NULL DEFAULT '',
    created_at       INTEGER NOT NULL,
    updated_at       INTEGER NOT NULL
);

CREATE TABLE IF NOT EXISTS combo_targets (
    combo_id TEXT NOT NULL REFERENCES combos(id) ON DELETE CASCADE,
    position INTEGER NOT NULL,
    kind     TEXT NOT NULL CHECK (kind IN ('model', 'combo')),
    ref      TEXT NOT NULL,
    weight   INTEGER NOT NULL DEFAULT 1 CHECK (weight > 0),
    PRIMARY KEY (combo_id, position),
    UNIQUE (combo_id, kind, ref)
);

CREATE TABLE IF NOT EXISTS combo_target_days (
    combo_id      TEXT NOT NULL REFERENCES combos(id) ON DELETE CASCADE,
    model         TEXT NOT NULL,
    day           TEXT NOT NULL,
    ok            INTEGER NOT NULL DEFAULT 0,
    failed        INTEGER NOT NULL DEFAULT 0,
    skipped       INTEGER NOT NULL DEFAULT 0,
    last_error_at INTEGER NOT NULL DEFAULT 0,
    last_status   INTEGER NOT NULL DEFAULT 0,
    last_error    TEXT NOT NULL DEFAULT '',
    PRIMARY KEY (combo_id, model, day)
);
