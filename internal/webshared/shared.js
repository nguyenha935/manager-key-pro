// Lớp hàm dùng chung cho trang quản trị và trang người dùng.
//
// Nó được nhúng vào CẢ HAI trang lúc phục vụ, không sao chép. Bản trước có hai
// bộ hàm định dạng và hai bảng dịch mã lỗi viết tay, và chúng lệch nhau: cùng
// một request hiện hai con số tiền khác nhau ở hai màn hình, và ba mã lỗi chỉ
// có ở một bảng nên trang kia in ra nguyên chuỗi tiếng Anh.
(function (global) {
  'use strict';

  // Bảng dịch mã lỗi, thay vào lúc phục vụ từ outcome.LabelsJSON.
  //
  // Cả chỗ dành sẵn LẪN cặp ngoặc rỗng ngay sau nó cùng bị thay, chứ không chỉ
  // riêng khối chú thích. Thay mỗi khối chú thích sẽ để lại cặp ngoặc rỗng đứng
  // ngay sau khối JSON vừa chèn, và cả tệp hỏng cú pháp ngay dòng đầu. Lỗi đó
  // đã lọt tới lúc mở trang trên trình duyệt mới lộ.
  var CODES = /*__ERRCODES__*/{};

  // ----- Hàm nền dùng chung -------------------------------------------------
  //
  // Chín hàm này từng là bản chép NGUYÊN VĂN ở cả hai trang. Chúng ở đây vì
  // khối gói hạn mức bên dưới cần chúng, và vì hai bản chép của cùng một phép
  // định dạng là đường ngắn nhất tới hai màn hình nói hai con số.
  function pad2(x) { return x < 10 ? '0' + x : '' + x; }
  function fmtInt(n) { return Number(n || 0).toLocaleString('vi-VN'); }

  // cap viết hoa chữ cái đầu, bỏ qua thẻ và dấu đứng trước. Luật của dự án:
  // mọi câu hiển thị viết hoa chữ đầu.
  function cap(t) {
    return String(t == null ? '' : t)
      .replace(/^([^A-Za-zÀ-ỹ<]*)([a-zà-ỹ])/, function (m, p, c) { return p + c.toUpperCase(); });
  }

  function fmtShortDate(ts) {
    if (!ts) return '-';
    var d = new Date(Number(ts));
    return pad2(d.getDate()) + '/' + pad2(d.getMonth() + 1) + ' '
      + pad2(d.getHours()) + ':' + pad2(d.getMinutes());
  }

  function fmtDay(ts) {
    if (Number(ts) > 0) return new Date(Number(ts)).toLocaleDateString('vi-VN');
    return Number(ts) === -1 ? 'Không hết hạn' : '-';
  }

  // fmtQuota: dòng đo bằng credit là TIỀN, dòng khác là số đếm.
  function fmtQuota(n, unit) { return unit === 'credit' ? '$' + fmtMicro(n) : fmtInt(n); }

  function meterClass(pct) { return pct >= 100 ? 'bad' : pct >= 80 ? 'warn' : ''; }

  function toneClass(tone) {
    return tone === 'success' ? 'ok' : tone === 'warn' ? 'warn'
      : tone === 'danger' ? 'bad' : '';
  }

  function pill(label, tone, dot) {
    return '<span class="pill' + (tone ? ' ' + tone : '') + '">'
      + (dot ? '<i></i>' : '') + cap(label) + '</span>';
  }

  // ----- Chuỗi model --------------------------------------------------------
  //
  // Một request đi qua tối đa ba tên: tên khách gọi, tên hệ này tính giá (đích
  // thật của combo, hoặc tên gọi khác), và tên gửi lên nhà cung cấp. Tên đầu ở
  // dòng trên, mỗi tên sau một dòng dưới với dấu chuyển tiếp. Tên trùng liền
  // kề gộp làm một, nên request gọi đúng tên thật chỉ còn một dòng.
  //
  // Bản trước ghép chữ "Yêu cầu", "Gửi nhà cung cấp" trước từng tên, và mỗi
  // trang tự viết một bản.
  var ICON_CHUYEN = '<svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.75"'
    + ' stroke-linecap="round" stroke-linejoin="round" aria-hidden="true">'
    + '<path d="m15 10 5 5-5 5"/><path d="M4 4v7a4 4 0 0 0 4 4h12"/></svg>'; // lucide corner-down-right

  // o.link(tên) trả HTML của một tên, mặc định là tên đã thoát. o.title là chữ
  // hiện khi rê chuột, chưa thoát.
  function modelChain(names, o) {
    o = o || {};
    var buoc = [];
    (names || []).forEach(function (n) {
      n = String(n == null ? '' : n).trim();
      if (n && n !== buoc[buoc.length - 1]) buoc.push(n);
    });
    if (!buoc.length) return '';
    var ten = function (n) { return o.link ? o.link(n) : esc(n); };
    return '<div class="mchain"' + (o.title ? ' title="' + esc(o.title) + '"' : '') + '>'
      + '<span class="mc-top mono">' + ten(buoc[0]) + '</span>'
      + buoc.slice(1).map(function (n) {
        return '<span class="mc-sub mono">' + ICON_CHUYEN + ten(n) + '</span>';
      }).join('') + '</div>';
  }

  // ----- Khối gói hạn mức ---------------------------------------------------
  //
  // MỘT khuôn cho cả ba chỗ: chi tiết key của quản trị, trang key của người
  // dùng, và trang kiểm tra key. Nút thao tác truyền vào từ ngoài, nên trang
  // kiểm tra key gọi đúng khuôn này với chuỗi rỗng: giao diện y hệt, chỉ
  // không có nút. Bản trước để trang kiểm tra key dùng một khuôn riêng, nên
  // nó là màn hình duy nhất trông khác hai màn hình kia.

  // dongHanMuc vẽ MỘT dòng hạn mức: tên đơn vị, chu kỳ, thanh đo, số đã dùng.
  function dongHanMuc(l, thaoTac) {
    var pct = l.unlimited ? 0 : Number(l.used_percent || 0);
    var khi = l.period_hours > 0
      ? (l.reopens_at ? 'Đặt lại ' + fmtShortDate(l.reopens_at)
        : (l.cycle_end ? 'Hết chu kỳ ' + fmtShortDate(l.cycle_end) : ''))
      : (l.valid_until > 0 ? 'Hết hạn ' + fmtDay(l.valid_until) : 'Không thời hạn');
    return '<div class="qline"><div class="nm"><b>' + esc(l.unit_label)
      + (l.status_label ? ' ' + pill(l.status_label, toneClass(l.status_tone)) : '')
      + '</b><small>' + esc(l.period_label) + (l.blocking ? ' · Đang chặn' : '') + '</small></div>'
      + '<div class="meter"><i class="' + meterClass(pct) + '" style="width:'
      + Math.min(pct, 100) + '%"></i></div>'
      + '<div class="val">' + fmtQuota(l.used_amount, l.unit) + ' / '
      + (l.unlimited ? '∞' : fmtQuota(l.total_amount, l.unit))
      + (l.unlimited ? '' : ' (' + pct + '%)')
      + '<small>' + khi + '</small></div>'
      + (thaoTac ? '<div class="row-actions">' + thaoTac + '</div>' : '')
      + '</div>';
  }

  // theGoi vẽ MỘT thẻ gói: cột số thứ tự, tên gói, nút của trang, và các dòng.
  //
  // o.dangPhucVu: gói đang phục vụ, tô cột bên trái.
  // o.nutGoi    : chuỗi nút của trang, đặt ở góc phải đầu thẻ.
  // o.dongThaoTac: hàm nhận một dòng, trả chuỗi nút của dòng ấy.
  function theGoi(p, o) {
    o = o || {};
    var dong = (p.lines || []).map(function (l) {
      return dongHanMuc(l, o.dongThaoTac ? o.dongThaoTac(l) : '');
    }).join('');
    // Nhãn vòng đời dựng Ở ĐÂY, không ở từng trang: cả trang quản trị và cổng
    // người dùng vẽ thẻ gói bằng chính hàm này, và bản trước mỗi chỗ tự viết
    // là cách hai trang nói hai điều khác nhau về cùng một gói.
    var nhanVongDoi = '';
    if (p.purge_on_exhaust) nhanVongDoi = pill('Dùng hết là mất', 'warn');
    else if (p.retired) nhanVongDoi = pill('Đã ngừng bán', '');
    return '<article class="rail-card' + (p.retired || p.purge_on_exhaust ? ' dungban' : '')
      + '"><aside class="rail' + (o.dangPhucVu ? ' active' : '')
      + '"><span class="ord">' + esc(p.position) + '</span><span class="lbl">gói</span></aside>'
      + '<div class="rail-body"><div class="rail-top"><h4>' + esc(p.label || 'Gói không tên')
      + '<span class="count">' + esc(p.mode_label || '')
      + (p.created_at ? ' · Gắn ' + fmtDay(p.created_at) : '') + '</span></h4>'
      + (nhanVongDoi || o.nutGoi ? '<div class="tools">' + nhanVongDoi + (o.nutGoi || '') + '</div>' : '') + '</div>'
      + (p.blocked_by ? '<p class="note warn" style="margin-bottom:8px">Bị chặn ở '
        + esc(p.blocked_by) + (p.reopens_at ? ' · Đặt lại ' + fmtShortDate(p.reopens_at) : '')
        + '</p>' : '')
      + dong + '</div></article>';
  }

  // BẢNG NHÃN CỦA CÁC KHOÁ MÁY.
  //
  // Ba bảng này ở đây chứ không ở từng trang vì cả hai trang đều hiện chúng,
  // và bản trước để mỗi trang tự viết: trang quản trị in thẳng khoá máy
  // ("normal", "error_only", "user", "credit") ra màn hình, ba danh sách vai
  // trò bị chép ba bản và hai danh sách chế độ log bị chép hai bản, nên sửa
  // một chỗ là hai chỗ kia vẫn sai. Nhãn đơn vị PHẢI khớp plans.UnitLabel
  // bên Go, vì cùng một dòng hạn mức được hai đường vẽ ra.
  var NHAN_DON_VI = { token: 'Token', request: 'Request', credit: 'Credit' };
  var NHAN_VAI_TRO = { user: 'Người dùng', admin: 'Quản trị' };
  var NHAN_CHE_DO_LOG = [
    ['normal', 'Bình thường'],
    ['full', 'Đầy đủ (ghi nội dung)'],
    ['error_only', 'Chỉ khi lỗi'],
  ];

  function nhanDonVi(d) { return NHAN_DON_VI[d] || d || ''; }
  function nhanVaiTro(r) { return NHAN_VAI_TRO[r] || r || ''; }

  // Một credit bằng một triệu micro. Mọi con số tiền trên đường truyền là
  // micro, và phép chia chỉ xảy ra ở đúng đây, lúc hiển thị.
  var MICRO = 1000000;

  function esc(s) {
    if (s === null || s === undefined) return '';
    return String(s).replace(/[&<>"']/g, function (c) {
      return { '&': '&amp;', '<': '&lt;', '>': '&gt;', '"': '&quot;', "'": '&#39;' }[c];
    });
  }

  // fmtMicro hiển thị tiền, theo cách viết số của tiếng Việt: dấu chấm ngăn
  // hàng nghìn, dấu phẩy ngăn phần lẻ. Viết kiểu Anh ở đây không phải chuyện
  // thẩm mỹ — "101.3372" đọc trên một trang tiếng Việt ra một trăm linh một
  // nghìn, tức là sai một trăm lần so với con số thật.
  //
  // Giữ tới sáu chữ số thập phân khi số nhỏ hơn một credit, vì một lượt gọi rẻ
  // có thể chỉ vài trăm micro và làm tròn về 0 thì bảng toàn số không.
  function fmtMicro(v) {
    var n = Number(v || 0);
    if (n === 0) return '0';
    var credits = n / MICRO;
    return credits.toLocaleString('vi-VN',
      { maximumFractionDigits: Math.abs(credits) >= 1 ? 4 : 6 });
  }

  function fmtTokens(v) {
    var n = Number(v || 0);
    if (n === 0) return '0';
    return n.toLocaleString('vi-VN');
  }

  function fmtVND(micro, rate) {
    if (!rate) return '';
    return Math.round((Number(micro || 0) / MICRO) * rate).toLocaleString('vi-VN') + ' đ';
  }

  function fmtWhen(ms) {
    var n = Number(ms || 0);
    if (!n) return '';
    var d = new Date(n);
    var pad = function (x) { return x < 10 ? '0' + x : '' + x; };
    return pad(d.getDate()) + '/' + pad(d.getMonth() + 1) + ' ' +
      pad(d.getHours()) + ':' + pad(d.getMinutes()) + ':' + pad(d.getSeconds());
  }

  // fmtClock viết mốc thời gian của trục biểu đồ. Độ dài một cột quyết định
  // cách viết: cột năm phút cần giờ và phút, cột một ngày chỉ cần ngày, và in
  // cả hai ở mọi cỡ thì trục dài tới mức phải cắt bớt.
  function fmtClock(ms, bucketMs) {
    var n = Number(ms || 0);
    if (!n) return '';
    var d = new Date(n);
    var pad = function (x) { return x < 10 ? '0' + x : '' + x; };
    if (Number(bucketMs || 0) >= 86400000) return pad(d.getDate()) + '/' + pad(d.getMonth() + 1);
    return pad(d.getHours()) + ':' + pad(d.getMinutes());
  }

  function fmtAgo(ms) {
    var n = Number(ms || 0);
    if (!n) return '';
    var diff = Date.now() - n;
    if (diff < 60000) return Math.max(1, Math.round(diff / 1000)) + ' giây trước';
    if (diff < 3600000) return Math.round(diff / 60000) + ' phút trước';
    if (diff < 86400000) return Math.round(diff / 3600000) + ' giờ trước';
    return Math.round(diff / 86400000) + ' ngày trước';
  }

  function fmtMs(v) {
    var n = Number(v || 0);
    if (!n || n < 0) return '';
    if (n < 1000) return n + ' ms';
    return (n / 1000).toFixed(1) + ' s';
  }

  // codeLabel tra bảng dịch. Mã lạ vẫn hiện ra nguyên văn thay vì biến mất:
  // một mã chưa dịch là việc phải sửa, và giấu nó đi thì không ai biết.
  function codeLabel(code) {
    if (!code) return null;
    return CODES[code] || { short: code, long: code, why: '', tone: 'warn', billed: false };
  }

  // outcomeBadge dựng huy hiệu kết quả từ ĐÚNG HAI CỘT đã lưu.
  //
  // Nó không suy diễn gì thêm. Kết quả chỉ có ok hoặc failed; mã lỗi chỉ đi kèm
  // khi failed. Bản trước để giao diện tự ghép nhãn từ bốn cột ở ba bảng, nên
  // một hàng thành công vẫn hiện chữ "gọi lại xong" hoặc "lượt cuối bị bỏ".
  function outcomeBadge(row) {
    var outcome = row && row.outcome;
    if (outcome === 'ok') {
      return '<span class="badge ok">Thành công</span>';
    }
    if (outcome !== 'failed') {
      return '<span class="badge muted">Đang chạy</span>';
    }
    var label = codeLabel(row.error_code);
    if (!label) return '<span class="badge error">Thất bại</span>';
    var cls = label.tone === 'error' ? 'error' : (label.tone === 'muted' ? 'muted' : 'warn');
    var billed = label.billed ? ' <span class="dot" title="Lượt này có trừ tiền">●</span>' : '';
    return '<span class="badge ' + cls + '" title="' + esc(label.long) +
      (label.why ? ' — ' + esc(label.why) : '') + '">' + esc(label.short) + '</span>' + billed;
  }

  // tokenSourceLabel nói con số token đến từ đâu. Hiện ra chứ không giấu: một
  // con số ước lượng và một con số nhà cung cấp khai là hai thứ khác nhau, và
  // người vận hành có quyền biết mình đang nhìn cái nào.
  function tokenSourceLabel(src) {
    if (src === 'upstream') return '';
    if (src === 'estimated') return '<span class="tag">ước lượng</span>';
    if (src === 'none') return '<span class="tag">không có số</span>';
    return '';
  }

  // fmtK rút gọn một con số lớn cho chỗ chật.
  //
  // Tham số soLe chọn số chữ số thập phân. Bỏ trống là giữ hành vi mặc định —
  // một chữ số cho nghìn, hai cho triệu — vì đó là thứ nhãn trục biểu đồ và ô
  // tóm tắt token đang dùng. Truyền 0 cho những chỗ chật hơn nữa: nhãn đệm
  // cạnh số tổng token, nơi "243,3k" vẫn dài hơn cần.
  //
  // Dưới 10.000 trả về số thật, không rút gọn: ở khoảng ấy phép rút gọn không
  // làm nhãn ngắn thêm bao nhiêu mà sai số thì lớn.
  function fmtK(n, soLe) {
    n = Number(n || 0);
    var le = function (mac) { return soLe === undefined ? mac : soLe; };
    if (Math.abs(n) >= 1e9) return (n / 1e9).toLocaleString('vi-VN', { maximumFractionDigits: le(2) }) + 'B';
    if (Math.abs(n) >= 1e6) return (n / 1e6).toLocaleString('vi-VN', { maximumFractionDigits: le(2) }) + 'M';
    if (Math.abs(n) >= 1e4) return (n / 1e3).toLocaleString('vi-VN', { maximumFractionDigits: le(1) }) + 'k';
    return fmtTokens(n);
  }

  // BỘ BA VẼ Ô TỔNG TOKEN. Cả hai trang gọi chung đúng bộ này.
  //
  // Bản trước mỗi trang giữ một bản riêng, và bản của cổng người dùng đi sau:
  // nó chưa tách phần đệm ra khỏi hàng dưới, nên cùng một lượt gọi hiện hai
  // kiểu ở hai màn hình.

  // tokenBreakdown là HÀNG DƯỚI: chỉ vào và ra. Phần đệm đã rời khỏi đây vì đo
  // được hàng dưới dài 29 ký tự khi có đệm, trong một ô rộng 214px.
  function tokenBreakdown(l) {
    var vao = Number(l.uncached_input || 0), ra = Number(l.output_tokens || 0);
    var suy = Number(l.reasoning_tokens || 0);
    // NHÀ CUNG CẤP KHAI TỔNG MÀ KHÔNG TÁCH KHOẢN: mọi khoản bằng 0 trong khi
    // tổng thì không. Vẽ "↓0 / ↑0" ở đây là nói dối — nó đọc ra "không vào
    // không ra", còn sự thật là "không biết tách". Suy ra từ chính các khoản
    // chứ không đọc một cột riêng, để cả hai trang đều đúng.
    var doc = Number(l.cache_read || 0), ghi = Number(l.cache_write || 0);
    if (vao + ra + suy + doc + ghi === 0 && Number(l.total_tokens || 0) > 0) {
      return '<span class="tok-br" title="Nhà cung cấp khai tổng mà không tách khoản">'
        + 'chưa tách khoản</span>';
    }
    var than = '↓' + fmtTokens(vao) + ' / ↑' + fmtTokens(ra + suy);
    var chu = 'Vào ' + fmtTokens(vao) + ' · Ra ' + fmtTokens(ra + suy);
    return '<span class="tok-br" title="' + esc(chu) + '">' + than + '</span>';
  }

  // tokenDem là phần đệm, vẽ ở DÒNG TRÊN ngay sau số Tổng token.
  //
  // Trả về chuỗi rỗng khi lượt ấy không có đệm, nên dòng trên không mọc thêm
  // dấu ngoặc rỗng. Thẻ là <small> chứ không phải <span>: màu và độ dày phải
  // giữ nguyên như khi nó còn ở hàng dưới, và thứ quyết định màu ấy là lớp
  // `.two small`, không phải `.tok-br`.
  //
  // Nhãn rút gọn không lấy số lẻ, title giữ số đầy đủ: "(↻226.816)" dài 11 ký
  // tự ngay cạnh số tổng, "(↻227k)" dài 7.
  function tokenDem(l) {
    var doc = Number(l.cache_read || 0), ghi = Number(l.cache_write || 0);
    if (doc <= 0 && ghi <= 0) return '';
    var trongNgoac = [], chu = [];
    if (doc > 0) { trongNgoac.push('↻' + fmtK(doc, 0)); chu.push('Đệm dùng lại ' + fmtTokens(doc)); }
    if (ghi > 0) { trongNgoac.push('+' + fmtK(ghi, 0)); chu.push('Đệm ghi mới ' + fmtTokens(ghi)); }
    return '<small class="tok-br" title="' + esc(chu.join(' · ')) + '">('
      + trongNgoac.join(' ') + ')</small>';
  }

  // MODEL_COLORS là bảng màu của khối Hạn mức đã dùng: donut, chú giải và
  // thanh tỷ trọng phải cùng một màu cho cùng một hàng, ở CẢ HAI trang.
  var MODEL_COLORS = ['#2d6cdf', '#24836b', '#a96708', '#8657c8', '#b83b43', '#6d6760'];

  // Ba hàm đại lượng: lấy số, viết số, và gọi tên. Chúng quyết định NHÃN trên
  // màn hình nên chúng ở đây, không ở từng trang - để mỗi trang một bản là mở
  // đường cho "Credit" bên này thành "Tiền" bên kia.
  function metricValue(r, m) {
    return Number(m === 'request' ? r.requests : m === 'credit' ? r.credit : r.tokens) || 0;
  }
  function metricText(r, m) {
    if (m === 'request') return fmtTokens(r.requests);
    if (m === 'credit') return '$' + fmtMicro(r.credit);
    return fmtK(r.tokens);
  }
  function metricLabel(m) {
    return m === 'request' ? 'Lượt gọi' : m === 'credit' ? 'Credit' : 'Token';
  }

  // donut vẽ vòng tỷ trọng. Nhận màu từ nơi gọi để chú giải bên cạnh dùng đúng
  // bảng màu ấy.
  function donut(parts, colors, h, center) {
    var r = 78, cx = 150, cy = h / 2, C = 2 * Math.PI * r;
    var total = parts.reduce(function (a, b) { return a + b; }, 0) || 1;
    var acc = 0;
    var out = '<svg class="chart-canvas" viewBox="0 0 300 ' + h + '" style="height:' + h + 'px">';
    parts.forEach(function (p, i) {
      var len = C * p / total;
      out += '<circle cx="' + cx + '" cy="' + cy + '" r="' + r + '" fill="none" stroke="'
        + colors[i] + '" stroke-width="26" stroke-dasharray="' + Math.max(len - 2, 0) + ' '
        + (C - len + 2) + '" stroke-dashoffset="' + (-acc) + '" transform="rotate(-90 '
        + cx + ' ' + cy + ')"/>';
      acc += len;
    });
    if (center) {
      out += '<text x="' + cx + '" y="' + (cy - 4) + '" text-anchor="middle" font-size="22"'
        + ' font-weight="750" font-family="var(--font-mono)" fill="var(--ink)">'
        + esc(center[0]) + '</text><text x="' + cx + '" y="' + (cy + 14) + '"'
        + ' text-anchor="middle" font-size="10" fill="var(--text-tertiary)">'
        + esc(center[1]) + '</text>';
    }
    return out + '</svg>';
  }

  // oVaoToken dựng ô cột Vào: tổng token vào của nhà cung cấp, và phần đệm
  // nằm trong đó viết CÙNG một kiểu với cột Tổng token.
  //
  // Bản trước hai trang tự vẽ ô này bằng chữ ("gồm 6.528 đệm") trong khi cột
  // Tổng token đã chuyển sang "(↻6,5k)", nên cùng một khoản đọc ra hai kiểu
  // trên cùng một hàng. Hai tệp giữ hai bản chép giống hệt nhau, nên sửa một
  // bên là để bên kia lệch lại - đó là lý do hàm này nằm ở đây chứ không nằm
  // trong trang.
  //
  // Không in đậm: cột này đứng cạnh Ra và Suy luận, và ba cột ấy cùng một
  // hạng. Chỉ cột Tổng token mới đậm.
  function oVaoToken(l) {
    var dem = tokenDem(l);
    if (!dem) return fmtTokens(l.input_tokens);
    return '<div class="tok-head">' + fmtTokens(l.input_tokens) + dem + '</div>';
  }

  // oTongToken dựng cả ô: dòng trên là số tổng cộng phần đệm, dòng dưới là vào
  // và ra. Không bọc dòng trên vào một <b> duy nhất được, vì phần đệm nằm
  // trong <b> thì nó đậm lên.
  function oTongToken(l) {
    return '<div class="two"><div class="tok-head"><b>' + fmtTokens(l.total_tokens) + '</b>'
      + tokenDem(l) + '</div><small>' + tokenBreakdown(l) + '</small></div>';
  }

  global.Shared = {
    CODES: CODES,
    MICRO: MICRO,
    esc: esc,
    fmtMicro: fmtMicro,
    fmtTokens: fmtTokens,
    fmtVND: fmtVND,
    fmtWhen: fmtWhen,
    fmtClock: fmtClock,
    fmtAgo: fmtAgo,
    fmtMs: fmtMs,
    codeLabel: codeLabel,
    outcomeBadge: outcomeBadge,
    tokenSourceLabel: tokenSourceLabel,
    fmtK: fmtK,
    tokenBreakdown: tokenBreakdown,
    tokenDem: tokenDem,
    pad2: pad2,
    fmtInt: fmtInt,
    cap: cap,
    fmtShortDate: fmtShortDate,
    fmtDay: fmtDay,
    fmtQuota: fmtQuota,
    meterClass: meterClass,
    toneClass: toneClass,
    pill: pill,
    modelChain: modelChain,
    dongHanMuc: dongHanMuc,
    theGoi: theGoi,
    NHAN_DON_VI: NHAN_DON_VI,
    nhanDonVi: nhanDonVi,
    NHAN_VAI_TRO: NHAN_VAI_TRO,
    nhanVaiTro: nhanVaiTro,
    NHAN_CHE_DO_LOG: NHAN_CHE_DO_LOG,
    MODEL_COLORS: MODEL_COLORS,
    metricValue: metricValue,
    metricText: metricText,
    metricLabel: metricLabel,
    donut: donut,
    oVaoToken: oVaoToken,
    oTongToken: oTongToken
  };
})(window);
