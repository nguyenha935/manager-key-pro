"""Dựng cấu hình cho bản bóng từ cấu hình thật.

Mọi credential thật bị vứt. Xem đầu up.sh để biết vì sao từng luật tồn tại.
"""
import io
import os
import sqlite3

import yaml

root = os.environ["SHADOW_ROOT"]
cfg = yaml.safe_load(io.open(os.environ["LIVE_CFG"], encoding="utf-8").read())

# Vứt MỌI khoá khai thẳng trong cấu hình. Chúng là khoá thật.
for key in ("claude-api-key", "openai-compatibility", "codex-api-key",
            "xai-api-key", "vertex-api-key", "interactions-api-key",
            "gemini-api-key", "meta-api-key", "generative-language-api-key"):
    cfg.pop(key, None)

# CPA 8 viết tệp theo khuôn mới: khoá nhà cung cấp nằm dưới "api-keys.<họ>"
# (một ánh xạ), còn cổng, host, thư mục xác thực và debug nằm trong mục riêng,
# và giá trị ở mục riêng THẮNG khoá cũ cùng nghĩa. Không gỡ chúng thì bản bóng
# mang khoá thật, bind cổng thật và làm mới token trong thư mục xác thực thật,
# dù các khoá cũ dưới đây đã được đặt lại.
if isinstance(cfg.get("api-keys"), dict):
    del cfg["api-keys"]
for path in (("server", "port"), ("server", "host"), ("oauth", "auth-dir"),
             ("observability", "logs", "debug")):
    parent = cfg
    for name in path[:-1]:
        parent = parent.get(name) if isinstance(parent, dict) else None
    if isinstance(parent, dict):
        parent.pop(path[-1], None)

# Nhà cung cấp GIẢ: khai model tĩnh nên có ứng viên cho cổng chọn credential
# mà không cần một lượt gọi nào ra ngoài, và base-url trỏ về cổng 9 của chính
# máy này, nơi không ai nghe.
cfg["openai-compatibility"] = [{
    "name": "kiem-thu",
    "base-url": "http://127.0.0.1:9/v1",
    "api-key-entries": [{"api-key": "khoa-gia"}],
    # HAI model, không phải một. Với một model thì phép kiểm bộ lọc chỉ nói
    # được "1 vào, 1 ra", tức nó xanh kể cả khi bộ lọc không làm gì.
    "models": [
        {"name": "model-kiem-thu", "alias": "model-kiem-thu"},
        {"name": "model-kiem-thu-hai", "alias": "model-kiem-thu-hai"},
    ],
}]

cfg["port"] = int(os.environ["PORT"])
# CHỈ nghe loopback. Không có khoá này, máy chủ bind mọi interface và một bản
# bóng đã mở cổng ra mạng nội bộ suốt sáu tiếng ngày 2026-09-15. up.sh kiểm lại
# bằng ss sau khi chạy, vì tên khoá có thể đổi giữa các bản máy chủ.
cfg["host"] = "127.0.0.1"
cfg["auth-dir"] = root + "/auth"
cfg["debug"] = False
cfg["plugins"]["dir"] = root + "/plugins"

mkp = cfg["plugins"]["configs"]["manager-key-pro"]
mkp["db_path"] = root + "/mkp.db"
mkp["portal_listen"] = "127.0.0.1:" + os.environ["PORTAL"]
# MKP tự đọc tệp này để mượn khoá nhà cung cấp. Trỏ nó về cấu hình bóng, kẻo một
# đường dẫn khai tay đưa nó trở lại tệp thật.
mkp["cpa_config_path"] = root + "/config.yaml"
for name in list(cfg["plugins"]["configs"]):
    if name != "manager-key-pro":
        cfg["plugins"]["configs"][name]["enabled"] = False

io.open(root + "/config.yaml", "w", encoding="utf-8").write(
    yaml.safe_dump(cfg, allow_unicode=True, sort_keys=False))

# Bản sao dữ liệu cũng mang khoá thật, và chính plugin chạy trên nó sẽ gọi ra ngoài:
# gọi thử model bằng khoá của nguồn tự thêm, đặt lại webhook của bot Telegram thật,
# mở đường hầm, đọc config.yaml thật nếu trang quản trị đã đặt đường dẫn tay (nó
# thắng cpa_config_path ở trên).
#
# Khoá nhà cung cấp nằm ở mọi bảng có cột key_cipher. Bảng keys ở lại: đó là key của
# khách, và shadowcheck gọi máy chủ bóng bằng nó.
db = sqlite3.connect(root + "/mkp.db")
with db:
    bang = [hang[0] for hang in db.execute(
        "SELECT m.name FROM sqlite_master m JOIN pragma_table_info(m.name) c"
        " WHERE m.type = 'table' AND c.name = 'key_cipher' AND m.name <> 'keys'")]
    # Tiêu đề riêng của nguồn và địa chỉ riêng của khoá cũng có thể mang bí mật.
    for ten in bang + ["extra_sources", "extra_source_key_bases"]:
        db.execute("DELETE FROM " + ten)
    db.execute("DELETE FROM settings WHERE key IN ('telegram_bot_token',"
               " 'telegram_webhook_secret', 'tunnel_mode', 'cpa_config_path')")
db.close()
