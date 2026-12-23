#!/usr/bin/env python3
"""Trích mẫu khung phản hồi thật từ cơ sở dữ liệu cũ làm dữ liệu kiểm thử.

VÌ SAO CÓ FILE NÀY. Bản viết lại chốt tiền ngay tại khung cuối của luồng, nên
phép nhận diện khung cuối và phép đọc số token phải đúng trên hình dạng khung
THẬT của từng định dạng, không phải trên khung tự bịa. Cơ sở dữ liệu cũ còn
giữ thân phản hồi của hàng chạy ở chế độ log đầy đủ; đây là dịp cuối để lấy
chúng, vì bước chuyển sang lược đồ mới sẽ đổi tên tệp đó.

ẨN DANH. Thân phản hồi mang nội dung của người dùng. Script giữ nguyên cấu
trúc khung, tên trường và mọi con số, nhưng thay từng chuỗi nội dung bằng ký
tự 'x' cùng độ dài. Phép đếm ký tự nội dung vì thế vẫn kiểm được, còn nội
dung thật thì không rời khỏi máy chủ.
"""
import json
import pathlib
import re
import sqlite3
import sys

DB = sys.argv[1] if len(sys.argv) > 1 else "/root/cliproxyapi/mkp.db"
OUT = pathlib.Path(sys.argv[2] if len(sys.argv) > 2 else "internal/tokens/testdata/frames")
PER_GROUP = 12

# Trường mang nội dung người dùng, và "id" vì nhà cung cấp tra được mã ấy ra tài khoản
# đã gọi. Mọi trường khác (kể cả tên tool, mã lỗi,
# tên model) giữ nguyên vì chúng là hình dạng giao thức, không phải nội dung.
CONTENT_KEYS = {"text", "thinking", "content", "reasoning_content", "partial_json",
                "arguments", "input", "message", "signature", "data", "id"}


# Trường mang một đối tượng do công cụ của người dùng đặt khuôn: không biết trước
# khoá nào là nội dung, nên che MỌI chuỗi bên trong. Bản trước chỉ che các khoá có
# tên ở trên, và để lọt nguyên một đoạn mã nguồn nằm dưới input.new_string.
FREE_KEYS = {"input", "arguments"}


def che_het(node):
    if isinstance(node, dict):
        return {k: che_het(v) for k, v in node.items()}
    if isinstance(node, list):
        return [che_het(v) for v in node]
    return "x" * len(node) if isinstance(node, str) else node


def scrub(node):
    if isinstance(node, dict):
        return {k: (che_het(v) if k in FREE_KEYS else mask(v) if k in CONTENT_KEYS else scrub(v))
                for k, v in node.items()}
    if isinstance(node, list):
        return [scrub(v) for v in node]
    return node


def mask(v):
    if isinstance(v, str):
        return "x" * len(v)
    return scrub(v)


def frames(body: str):
    """Tách thân đã lưu thành từng khung. Thân được nối từ nhiều khung SSE và
    có thể đã bị cắt ở giữa, nên bỏ qua mảnh nào không phải JSON hợp lệ."""
    for line in body.splitlines():
        line = line.strip()
        if not line:
            continue
        if line.startswith("data:"):
            line = line[5:].strip()
        if line == "[DONE]":
            yield "[DONE]"
            continue
        if not line.startswith("{"):
            continue
        try:
            yield json.dumps(scrub(json.loads(line)), ensure_ascii=False, separators=(",", ":"))
        except json.JSONDecodeError:
            continue


# KỊCH BẢN NÀY VIẾT CHO LƯỢC ĐỒ TRƯỚC ĐỢT VIẾT LẠI, và chưa chuyển sang lược đồ
# hiện tại. Câu truy vấn dưới đọc bảng `request_logs` với cột `response_body` và
# `outcome = 'succeeded'`; trên lược đồ v12 không có bảng nào tên như vậy, không
# cột nào tên `response_body`, và outcome nhận giá trị `ok` hoặc `failed`. Chạy
# nguyên bản này là lỗi ngay câu đầu.
#
# GIỮ LẠI vì đầu ra của nó đang sống: `internal/tokens/testdata/frames` là
# nguyên liệu của replay_test.go và ratio_test.go, và một bộ fixture không có
# kịch bản sinh thì không ai biết nó từ đâu ra. Cần sinh lại thì viết lại câu
# truy vấn theo `requests` cộng `request_bodies` trước đã.
#
# Một sửa đổi treo trong cây làm việc ngày 2026-09-20 đặt ngưỡng cắt 65000 để
# đánh dấu mẫu bị cắt. Đã bỏ, vì đo được trần cắt thật là maxExcerpt = 32*1024
# = 32768: thân dài nhất trong dữ liệu đúng 32768, có 32 hàng chạm trần, và 0
# hàng nào tới 65000. Ngưỡng ấy không bao giờ chạm được.
def main():
    con = sqlite3.connect(f"file:{DB}?mode=ro", uri=True)
    rows = con.execute("""
        SELECT COALESCE(source_format,'unknown'), stream, COALESCE(provider,'unknown'),
               response_body, COALESCE(model_served, model_requested, '')
          FROM request_logs
         WHERE COALESCE(response_body,'') <> ''
           AND outcome = 'succeeded'
         ORDER BY LENGTH(response_body) DESC
    """)
    seen, written = {}, 0
    for fmt, stream, provider, body, model in rows:
        key = (fmt, "stream" if stream else "once", provider)
        if seen.get(key, 0) >= PER_GROUP:
            continue
        got = list(frames(body))
        if not got:
            continue
        seen[key] = seen.get(key, 0) + 1
        d = OUT / fmt / ("stream" if stream else "once")
        d.mkdir(parents=True, exist_ok=True)
        safe = re.sub(r"[^a-z0-9.-]+", "-", provider.lower())
        f = d / f"{safe}-{seen[key]:02d}.jsonl"
        f.write_text("\n".join(got) + "\n", encoding="utf-8")
        written += 1

    con.close()
    for key in sorted(seen):
        print(f"  {key[0]:22s} {key[1]:6s} {key[2]:34s} {seen[key]:3d} mẫu")
    print(f"\n{written} tệp mẫu trong {OUT}")


if __name__ == "__main__":
    main()
