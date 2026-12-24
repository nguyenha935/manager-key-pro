// Lớp hàm dùng chung cho trang quản trị và trang người dùng.
//
// Nó được nhúng vào CẢ HAI trang lúc phục vụ, không sao chép. Bản trước có hai
// bộ hàm định dạng và hai bảng dịch mã lỗi viết tay, và chúng lệch nhau: cùng
// một request hiện hai con số tiền khác nhau ở hai màn hình, và ba mã lỗi chỉ
// có ở một bảng nên trang kia in ra nguyên chuỗi tiếng Anh.
(function (global) {
  'use strict';

  // NGU là thứ tiếng của chính bản trang này; internal/ngonngu đổi nó ở các bản kia.
  var NGU = 'vi';
  function laHan() { return NGU.slice(0, 2) === 'zh'; }

  // CAC_NGU là mọi thứ tiếng, mỗi tên viết bằng chính tiếng ấy: người cần đổi là người không
  // đọc được trang đang mở.
  var CAC_NGU = [['vi', 'Ti\u1ebfng Vi\u1ec7t'], ['en', 'English'], ['zh-CN', '简体中文'], ['zh-TW', '繁體中文']];

  // ----- Hàm nền dùng chung -------------------------------------------------
  //
  // Chín hàm này từng là bản chép NGUYÊN VĂN ở cả hai trang. Chúng ở đây vì
  // khối gói hạn mức bên dưới cần chúng, và vì hai bản chép của cùng một phép
  // định dạng là đường ngắn nhất tới hai màn hình nói hai con số.
  function pad2(x) { return x < 10 ? '0' + x : '' + x; }
  function fmtInt(n) { return Number(n || 0).toLocaleString('vi-VN'); }

  // so là số đếm kèm danh từ. Tiếng Việt không đổi danh từ theo số nên trang gốc viết
  // thẳng; bản tiếng Anh gọi hàm này ở các đoạn khai trong ngonngu/en.json.
  function so(n, mot, nhieu) { return fmtInt(n) + ' ' + (Number(n) === 1 ? mot : nhieu); }

  // khoangGio viết một chu kỳ: 168 giờ đọc là 7 ngày.
  function khoangGio(h) {
    h = Number(h || 0);
    return h >= 24 && h % 24 === 0 ? fmtInt(h / 24) + ' ngày' : fmtInt(h) + ' giờ';
  }

  // cap viết hoa chữ cái đầu, bỏ qua thẻ và dấu đứng trước. Luật của dự án:
  // mọi câu hiển thị viết hoa chữ đầu.
  function cap(t) {
    t = String(t == null ? '' : t);
    // Chữ Latin nằm giữa câu chữ Hán là tên model hay mã, không phải đầu câu.
    if (laHan() && !/^[a-z]/.test(t)) return t;
    // Tiếng Anh không viết hoa danh từ sau một con số: "18 credentials".
    if (NGU !== 'vi' && /^\d/.test(t)) return t;
    return t.replace(/^([^A-Za-zÀ-ỹ<]*)([a-zà-ỹ])/, function (m, p, c) { return p + c.toUpperCase(); });
  }

  // ngayThang viết ngày và tháng. Bản tiếng Anh ghi tên tháng: 05/04 với người đọc tiếng
  // Anh là hai ngày khác nhau tuỳ nước.
  function ngayThang(d) {
    if (laHan()) return (d.getMonth() + 1) + '月' + d.getDate() + '日';
    return NGU === 'vi' ? pad2(d.getDate()) + '/' + pad2(d.getMonth() + 1)
      : d.getDate() + ' ' + d.toLocaleDateString('en-US', { month: 'short' });
  }
  function ngayDu(d) {
    if (laHan()) return d.getFullYear() + '年' + ngayThang(d);
    return ngayThang(d) + (NGU === 'vi' ? '/' : ' ') + d.getFullYear();
  }

  function fmtShortDate(ts) {
    if (!ts) return '-';
    var d = new Date(Number(ts));
    return ngayThang(d) + ' '
      + pad2(d.getHours()) + ':' + pad2(d.getMinutes());
  }

  function fmtDay(ts) {
    if (Number(ts) > 0) return ngayDu(new Date(Number(ts)));
    return Number(ts) === -1 ? 'Không hết hạn' : '-';
  }

  // fmtQuota: dòng đo bằng credit là TIỀN, dòng khác là số đếm.
  function fmtQuota(n, unit) { return unit === 'credit' ? '$' + fmtMicro(n) : fmtInt(n); }

  function meterClass(pct) { return pct >= 100 ? 'bad' : pct >= 80 ? 'warn' : ''; }

  function toneClass(tone) {
    return tone === 'success' ? 'ok' : tone === 'warn' ? 'warn'
      : tone === 'danger' ? 'bad' : '';
  }

  // Nhãn là chữ thật và pill tự thoát: nhiều nhãn lấy từ dữ liệu (tên nguồn giá, trạng
  // thái máy chủ khai), nên để từng chỗ gọi nhớ thoát là chờ một chỗ quên.
  function pill(label, tone, dot) {
    return '<span class="pill' + (tone ? ' ' + tone : '') + '">'
      + (dot ? '<i></i>' : '') + esc(cap(label)) + '</span>';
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
    // Dòng chỉ nói lúc ĐẶT LẠI. Hạn dùng là của cả gói nên nó nằm ở đầu thẻ
    // (hanDung), không lặp ở từng dòng. Máy chủ bỏ reopens_at khi cửa sổ kế mở
    // từ hạn dùng trở đi, vì lúc đó không còn lần đặt lại nào.
    var khi = l.period_hours > 0 && l.reopens_at ? 'Đặt lại ' + fmtShortDate(l.reopens_at) : '';
    return '<div class="qline"><div class="nm"><b>' + esc(l.unit_label)
      + (l.status_label ? ' ' + pill(l.status_label, toneClass(l.status_tone)) : '')
      + '</b><small>' + esc(l.period_label)
      + ((l.scope_models || []).length ? ' · chỉ ' + esc(l.scope_models.join(', ')) : '')
      + ((l.scope_refs || []).length ? ' · nguồn ' + esc(l.scope_refs.join(', ')) : '')
      + (l.blocking ? ' · Đang chặn' : '') + '</small></div>'
      + '<div class="meter"><i class="' + meterClass(pct) + '" style="width:'
      + Math.min(pct, 100) + '%"></i></div>'
      + '<div class="val">' + fmtQuota(l.used_amount, l.unit) + ' / '
      + (l.unlimited ? '∞' : fmtQuota(l.total_amount, l.unit))
      + (l.unlimited ? '' : ' (' + pct + '%)')
      + (Number(l.over || 0) > 0 ? '<small class="qover">Vượt ' + fmtQuota(l.over, l.unit) + '</small>' : '')
      + '<small>' + khi + '</small></div>'
      + (thaoTac ? '<div class="row-actions">' + thaoTac + '</div>' : '')
      + '</div>';
  }

  // hanDung là dòng HẠN DÙNG của một gói, ở đầu thẻ. Bản trước không có dòng
  // này: thẻ chỉ ghi chu kỳ đặt lại ("Hạn mức 1 ngày"), nên không chỗ nào nói
  // gói dùng tới bao giờ (người vận hành báo 2026-10-05). Có giờ phút vì gói vài ngày hết
  // hạn đúng giờ đã mua, không phải cuối ngày.
  function hanDung(p) {
    var vu = Number(p.valid_until || 0);
    if (!(vu > 0)) return '<p class="goi-han">Không thời hạn</p>';
    var d = new Date(vu);
    var moc = fmtDay(vu) + ' ' + pad2(d.getHours()) + ':' + pad2(d.getMinutes());
    var con = vu - Date.now();
    if (con <= 0) return '<p class="goi-han bad">Hết hạn ' + moc + '</p>';
    var gio = Math.ceil(con / 3600000);
    return '<p class="goi-han">Hạn dùng đến ' + moc + ' · còn '
      + (gio >= 24 ? fmtInt(Math.floor(gio / 24)) + ' ngày' : fmtInt(gio) + ' giờ') + '</p>';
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
      + hanDung(p)
      + (p.blocked_by ? '<p class="note warn" style="margin-bottom:8px">Bị chặn ở '
        + esc(p.blocked_by) + (p.reopens_at ? ' · Đặt lại ' + fmtShortDate(p.reopens_at) : '')
        + '</p>' : '')
      // Gate model của gói: request do gói này trả tiền phải khớp danh sách ấy,
      // ngoài danh sách của key. Rỗng là gói không giới hạn model.
      + (p.models && p.models.length ? '<p class="goi-model"><span class="muted">Model của gói</span>'
        + chipList(p.models) + '</p>' : '')
      + dong + '</div></article>';
  }

  // ===== Thẻ thông tin key =====
  //
  // MỘT hàm vẽ cho mọi chỗ hiện điều khoản của key: trang kiểm tra key và tab
  // Tổng quan của trang Key. Số liệu tới từ MỘT hàm dựng bên Go
  // (dựngThôngTinKey), nên hai màn hình không thể nói hai điều khác nhau.
  //
  // Danh sách IP chỉ có khi người hỏi là chủ key (máy chủ quyết, không phải
  // trang): người cầm một chuỗi key bị lộ chỉ thấy con số.
  function chipList(list) {
    return '<span class="kchips">' + (list || []).map(function (x) {
      return '<code class="kchip">' + esc(x) + '</code>';
    }).join('') + '</span>';
  }

  // v là khung nhìn hạn mức của key: key không đặt tốc độ riêng thì gói đang phục vụ quyết định.
  function thongTinKey(i, v) {
    i = i || {};
    var goi = ((v && v.plans) || []).filter(function (g) { return g.group_id === v.serving_plan; })[0] || {};
    var models = i.models || [], ips = i.ips || [], nha = i.providers || [];
    var o = function (nhan, giaTri, rong) {
      return '<div' + (rong ? ' class="rong"' : '') + '><dt>' + nhan + '</dt><dd>' + giaTri + '</dd></div>';
    };
    var hetHan = Number(i.expires_at) > 0 && Date.now() >= Number(i.expires_at);
    var nhaText = nha.length ? nha.map(function (n) {
      return '<div><b>' + esc(n.provider) + '</b> <span class="muted">· '
        + (n.whole_provider ? 'Cả nhà cung cấp' : fmtInt(n.count) + ' credential') + '</span></div>';
    }).join('') : 'Mọi nhà cung cấp';
    var ipText = !Number(i.ip_count) ? 'Mọi IP'
      : ips.length ? chipList(ips) : fmtInt(i.ip_count) + ' mục, chỉ chủ key xem được';
    return '<section class="card kinfo"><div class="card-head"><div><h3>Thông tin key</h3>'
      + '<p>Điều khoản người vận hành đặt cho key này.</p></div></div><dl class="kinfo-grid">'
      // "Hạn KEY", không phải "Hạn dùng": hạn dùng là của từng gói, ở thẻ gói.
      // Hai thứ cùng tên là cách key mua qua cổng ghi "không hết hạn" ngay trên
      // một gói 3 ngày.
      + o('Hạn key', fmtDay(i.expires_at) + (hetHan ? ' ' + pill('Đã hết hạn', 'bad') : ''))
      + o('Tạo lúc', fmtDay(i.created_at))
      + o('Dùng cuối', i.last_used_at ? fmtAgo(i.last_used_at) : 'Chưa dùng')
      + o('Giới hạn tốc độ', Number(i.rpm) > 0 ? fmtInt(i.rpm) + ' request/phút'
        : Number(goi.rpm) > 0 ? fmtInt(goi.rpm) + ' request/phút theo gói' : 'Không giới hạn')
      + o('Hết gói thì trừ ví', i.overflow_to_wallet ? 'Bật' : 'Tắt')
      + (Number(i.bound_credentials) > 0
        ? o('Credential gán cố định', fmtInt(i.bound_credentials) + ' credential') : '')
      + o('Model được phép', models.length ? chipList(models) : 'Mọi model', models.length > 3)
      + o('Nhà cung cấp', nhaText)
      + o('IP được phép', ipText, ips.length > 3)
      + '</dl></section>';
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
    ['error_only', 'Chỉ khi lỗi (ghi nội dung lượt lỗi)'],
  ];

  function nhanDonVi(d) { return NHAN_DON_VI[d] || d || ''; }
  function nhanVaiTro(r) { return NHAN_VAI_TRO[r] || r || ''; }

  // Một credit bằng một triệu micro. Mọi con số tiền trên đường truyền là
  // micro, và phép chia chỉ xảy ra ở đúng đây, lúc hiển thị.
  var MICRO = 1000000;

  /* jsArg viết một giá trị thành MỘT ĐỐI SỐ JavaScript đặt được trong thuộc tính
   * onclick="...". Mọi dữ liệu đi vào onclick phải qua đây, không ghép chuỗi:
   * trình duyệt gỡ mã HTML của thuộc tính TRƯỚC khi chạy, nên esc() một mình
   * không chặn được dấu nháy, và tên model do khách gõ thì đóng được chuỗi rồi
   * chạy mã của họ trong trang quản trị. */
  function jsArg(v) {
    return esc(JSON.stringify(v === undefined ? null : v)
      .replace(/\u2028/g, '\\u2028').replace(/\u2029/g, '\\u2029'));
  }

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

  // money là số tiền kèm ký hiệu. Dấu âm đứng TRƯỚC ký hiệu: "$-5" đọc như một mã.
  function money(v) {
    var n = Number(v || 0);
    return (n < 0 ? '\u2212$' : '$') + fmtMicro(Math.abs(n));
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
    return ngayThang(d) + ' ' +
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
    if (Number(bucketMs || 0) >= 86400000) return ngayThang(d);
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

  // MODEL_COLORS là bảng màu của vòng tỷ trọng, lấy y hệt Model Router: bảy
  // hàng đầu mỗi hàng một màu, các hàng còn lại gộp thành "Khác" mang màu thứ
  // tám. Vòng, chú giải và bảng xếp hạng đều tô bằng shareColor nên cùng một
  // hàng cùng một màu ở cả ba chỗ, trên CẢ HAI trang.
  var MODEL_COLORS = ['#2d6cdf', '#24836b', '#a96708', '#8657c8', '#b83b43', '#47a7dc', '#70a84f', '#b88755'];
  var SHARE_TOP = 7;
  function shareColor(i) { return MODEL_COLORS[Math.min(i, SHARE_TOP)]; }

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

  // ===== Vòng tỷ trọng =====
  //
  // Học từ vòng "Provider model share" của Model Router. Bản ấy vẽ bằng canvas;
  // ở đây là SVG vì hai trang dựng HTML bằng chuỗi rồi gán innerHTML, và SVG để
  // CSS lo chuyển động. Số đo lấy nguyên từ bản gốc: khe mỗi đầu cung là
  // min(0,07, 2π/n × 0,24) nhưng không quá 30% cung; vòng nền dày hơn vòng màu
  // 4; cung được trỏ dày thêm 8, nhô ra 5 theo hướng giữa cung và phát sáng
  // đúng màu của nó; các cung khác mờ còn 0,2. Độ dày và hiệu ứng ở shared.css.
  //
  // Trạng thái đang trỏ giữ theo KHOÁ của hàng, không theo số thứ tự: trang
  // quản trị vẽ lại khối này mỗi 30 giây và khi đổi đại lượng, thứ tự có thể
  // đổi, và thẻ nổi giữ theo số thứ tự sẽ nhảy sang hàng khác trong khi người
  // xem không hề di chuột.
  var DONUT = {w: 300, h: 240, r: 80, lift: 5};
  var donuts = {};
  var donutOn = {id: '', key: null, anchor: null};
  var donutArmed = false;
  var donutTip = null;

  function shareItems(rows, m) {
    var items = rows.slice(0, SHARE_TOP).map(function (r, i) {
      return {key: 'row:' + r.key, row: r, label: r.label, sub: r.sub || '', color: MODEL_COLORS[i],
        value: metricValue(r, m), requests: Number(r.requests) || 0, tokens: Number(r.tokens) || 0,
        credit: Number(r.credit) || 0};
    });
    var rest = rows.slice(SHARE_TOP);
    if (rest.length) {
      var sum = function (f) { return rest.reduce(function (s, r) { return s + (Number(f(r)) || 0); }, 0); };
      items.push({key: 'other', row: null, label: 'Khác', sub: 'Gộp ' + fmtInt(rest.length) + ' hàng còn lại',
        color: MODEL_COLORS[SHARE_TOP], value: sum(function (r) { return metricValue(r, m); }),
        requests: sum(function (r) { return r.requests; }), tokens: sum(function (r) { return r.tokens; }),
        credit: sum(function (r) { return r.credit; })});
    }
    // Hàng bằng 0 theo đại lượng đang xem (model miễn phí khi xem Credit) không
    // có cung để trỏ. Lọc SAU khi gán màu để màu vẫn theo vị trí trong bảng.
    return items.filter(function (it) { return it.value > 0; });
  }

  function arcPath(a, b) {
    var cx = DONUT.w / 2, cy = DONUT.h / 2, r = DONUT.r;
    var p = function (t) { return (cx + Math.cos(t) * r).toFixed(2) + ' ' + (cy + Math.sin(t) * r).toFixed(2); };
    var arc = 'A' + r + ' ' + r + ' 0 ';
    // Cung trọn vòng có điểm đầu trùng điểm cuối và SVG không vẽ gì, nên tách
    // làm hai nửa.
    if (b - a >= Math.PI * 2 - 1e-6) return 'M' + p(a) + arc + '1 1 ' + p(a + Math.PI) + arc + '1 1 ' + p(a);
    return 'M' + p(a) + arc + (b - a > Math.PI ? 1 : 0) + ' 1 ' + p(b);
  }

  function keyIndex(items, key) {
    for (var i = 0; i < items.length; i++) if (items[i].key === key) return i;
    return -1;
  }

  // shareRows xếp hàng theo đúng đại lượng đang xem. Máy chủ xếp theo số lượt
  // gọi, nên khi xem Token các cung không đi từ lớn tới bé và "Khác" có thể
  // nuốt một hàng ít lượt mà nhiều token. Phép xếp ổn định: hàng bằng nhau giữ
  // thứ tự lượt gọi của máy chủ. Bảng xếp hạng dùng cùng thứ tự này để màu ở
  // bảng trùng màu ở vòng.
  function shareRows(rows, m) {
    return (rows || []).slice().sort(function (a, b) { return metricValue(b, m) - metricValue(a, m); });
  }

  // Phần trăm viết kiểu Việt như mọi con số khác trên hai trang: "31,8%".
  function sharePct(it, total, digits) {
    return (it.value * 100 / total).toLocaleString('vi-VN', {minimumFractionDigits: digits, maximumFractionDigits: digits}) + '%';
  }

  // shareDonut vẽ vòng tỷ trọng kèm chú giải. Bấm một cung hay một mục chú giải
  // thì gọi open(hàng); bỏ trống open thì các mục chỉ để xem. Mục "Khác" không
  // bấm được vì nó không phải một hàng.
  function shareDonut(id, rows, m, totals, open) {
    var items = shareItems(rows || [], m);
    if (!items.length) return '<div class="empty">Chưa có dữ liệu</div>';
    var total = items.reduce(function (s, it) { return s + it.value; }, 0);
    donuts[id] = {items: items, total: total, m: m, open: open || null};
    var on = donutOn.id === id ? keyIndex(items, donutOn.key) : -1;
    if (donutOn.id === id) setTimeout(donutRefresh, 0);
    var cx = DONUT.w / 2, cy = DONUT.h / 2;
    var gap = Math.min(0.07, Math.PI * 2 / items.length * 0.24);
    var a = -Math.PI / 2, segs = '', hits = '', keys = '';
    items.forEach(function (it, i) {
      var b = a + it.value / total * Math.PI * 2, g = Math.min(gap, (b - a) * 0.3), mid = (a + b) / 2;
      var act = i === on ? ' is-active' : '';
      segs += '<path class="donut-seg' + act + '" style="--c:' + it.color + ';--dx:'
        + (Math.cos(mid) * DONUT.lift).toFixed(2) + 'px;--dy:' + (Math.sin(mid) * DONUT.lift).toFixed(2)
        + 'px" d="' + arcPath(a + g, b - g) + '"/>';
      // Vùng trỏ phủ trọn cung, cả phần khe: rê chuột dọc vòng không rơi vào
      // khoảng trống giữa hai cung mà làm thẻ nổi tắt rồi bật.
      hits += '<path class="donut-hit" data-donut-i="' + i + '" d="' + arcPath(a, b) + '"/>';
      var chu = it.label + ' ' + sharePct(it, total, 1), tag = open && it.row ? 'button' : 'span';
      keys += '<' + tag + (tag === 'button' ? ' type="button"' : ' tabindex="0"') + ' class="donut-key' + act
        + '" data-donut-i="' + i + '" style="--c:' + it.color + '" title="' + esc(chu) + '"><i></i><span>'
        + esc(chu) + '</span></' + tag + '>';
      a = b;
    });
    var ten = metricLabel(m).toLowerCase();
    return '<div class="donut' + (on >= 0 ? ' has-active' : '') + '" data-donut="' + esc(id) + '">'
      + '<svg class="donut-ring" viewBox="0 0 ' + DONUT.w + ' ' + DONUT.h + '" role="img" aria-label="'
      + esc('Tỷ trọng theo ' + ten) + '"><circle class="donut-track" cx="' + cx + '" cy="' + cy + '" r="'
      + DONUT.r + '"/>' + segs
      + '<text class="donut-num" x="' + cx + '" y="' + (cy - 5) + '">' + esc(metricText(totals || {}, m)) + '</text>'
      + '<text class="donut-sub" x="' + cx + '" y="' + (cy + 17) + '">' + esc(ten) + '</text>'
      + hits + '</svg><div class="donut-legend">' + keys + '</div></div>';
  }

  function donutFind(el) {
    var node = el && el.closest ? el.closest('[data-donut-i]') : null;
    var root = node && node.closest('[data-donut]');
    var d = root && donuts[root.getAttribute('data-donut')];
    var item = d && d.items[Number(node.getAttribute('data-donut-i'))];
    return item ? {id: root.getAttribute('data-donut'), d: d, item: item} : null;
  }

  // donutPaint bật tắt lớp trên chỗ đã vẽ chứ không dựng lại chuỗi: dựng lại
  // thì phần tử dưới con trỏ bị thay và chuyển động CSS không bao giờ chạy.
  function donutPaint(id) {
    var root = document.querySelector('[data-donut="' + id + '"]'), d = donuts[id];
    if (!root || !d) return;
    var on = donutOn.id === id ? keyIndex(d.items, donutOn.key) : -1;
    root.classList.toggle('has-active', on >= 0);
    root.querySelectorAll('.donut-seg').forEach(function (el, i) { el.classList.toggle('is-active', i === on); });
    root.querySelectorAll('.donut-key').forEach(function (el) {
      el.classList.toggle('is-active', Number(el.getAttribute('data-donut-i')) === on);
    });
  }

  function donutSet(id, key, anchor) {
    var prev = donutOn.id, changed = prev !== id || donutOn.key !== key;
    donutOn = {id: id, key: key, anchor: anchor};
    if (changed) {
      if (prev && prev !== id) donutPaint(prev);
      donutPaint(id);
    }
    donutTipShow();
  }

  function donutClear() {
    var prev = donutOn.id;
    donutOn = {id: '', key: null, anchor: null};
    if (prev) donutPaint(prev);
    if (donutTip) donutTip.hidden = true;
  }

  // donutRefresh chạy sau mỗi lần vẽ lại khi đang trỏ: số trong thẻ nổi đổi
  // theo dữ liệu mới, và hàng đã biến mất thì thẻ tắt.
  function donutRefresh() {
    var a = donutOn.anchor;
    if (a && a.el && !a.el.isConnected) donutClear();
    else donutTipShow();
  }

  function donutTipShow() {
    var d = donuts[donutOn.id], i = d ? keyIndex(d.items, donutOn.key) : -1;
    var root = donutOn.id ? document.querySelector('[data-donut="' + donutOn.id + '"]') : null;
    if (!root || i < 0) { donutClear(); return; }
    var it = d.items[i];
    if (!donutTip) {
      donutTip = document.createElement('div');
      donutTip.className = 'chart-tip';
      donutTip.setAttribute('role', 'tooltip');
      document.body.appendChild(donutTip);
    }
    var dong = [['Lượt gọi', fmtInt(it.requests), it.color], ['Tỷ trọng ' + metricLabel(d.m).toLowerCase(), sharePct(it, d.total, 2)],
      ['Tổng token', fmtInt(it.tokens)], ['Credit', '$' + fmtMicro(it.credit)]];
    donutTip.innerHTML = '<div class="chart-tip-title">' + esc(it.label) + '</div>'
      + (it.sub ? '<div class="chart-tip-sub">' + esc(it.sub) + '</div>' : '')
      + '<div class="chart-tip-rows">' + dong.map(function (r) {
        return '<div class="chart-tip-row"><i' + (r[2] ? ' style="background:' + r[2] + '"' : '') + '></i><span>'
          + esc(r[0]) + '</span><b>' + esc(r[1]) + '</b></div>';
      }).join('') + '</div>';
    donutTip.hidden = false;
    var a = donutOn.anchor || {}, x = a.x, y = a.y;
    if (x === undefined) {
      var el = a.el && a.el.isConnected ? a.el : root.querySelector('.donut-key[data-donut-i="' + i + '"]');
      var rc = el.getBoundingClientRect();
      x = rc.right;
      y = rc.top + rc.height / 2;
    }
    var w = donutTip.offsetWidth, h = donutTip.offsetHeight;
    donutTip.style.left = Math.max(8, Math.min(global.innerWidth - w - 8, x + 14)) + 'px';
    donutTip.style.top = Math.max(8, Math.min(global.innerHeight - h - 8, y + 14)) + 'px';
  }

  // Một bộ nghe cho mọi vòng, gắn trên document: vòng được dựng lại bằng
  // innerHTML nên không có chỗ nào để gắn bộ nghe riêng cho từng lần vẽ.
  var trongTaiLieu = function (e) {
    // Chạm có bắt giữ ngầm: e.target luôn là chỗ ngón tay đặt xuống, nên khi rê
    // ngón qua các cung phải hỏi lại phần tử dưới điểm chạm.
    return e.pointerType === 'touch' ? document.elementFromPoint(e.clientX, e.clientY) : e.target;
  };
  var theoConTro = function () { return donutOn.anchor && donutOn.anchor.x !== undefined; };
  document.addEventListener('pointermove', function (e) {
    var hit = donutFind(trongTaiLieu(e));
    if (hit) donutSet(hit.id, hit.item.key, {x: e.clientX, y: e.clientY});
    else if (theoConTro()) donutClear();
  }, {passive: true});
  document.addEventListener('pointerdown', function (e) {
    var hit = donutFind(e.target);
    // Chuột bấm là mở ngay như bản gốc. Chạm thì lần đầu chỉ hiện thẻ nổi, chạm
    // lại đúng mục ấy mới mở: điện thoại không có bước "di chuột qua".
    donutArmed = !!hit && (e.pointerType === 'mouse' || (donutOn.id === hit.id && donutOn.key === hit.item.key));
    if (hit) donutSet(hit.id, hit.item.key, {x: e.clientX, y: e.clientY});
    else if (donutOn.id) donutClear();
  });
  document.addEventListener('click', function (e) {
    var hit = donutFind(e.target);
    if (!hit) return;
    // detail 0 là Enter hay Space trên nút chú giải.
    var mo = e.detail === 0 || donutArmed;
    donutArmed = false;
    if (mo && hit.d.open && hit.item.row) hit.d.open(hit.item.row);
  });
  document.addEventListener('focusin', function (e) {
    var hit = donutFind(e.target);
    if (hit && e.target.matches('.donut-key:focus-visible')) donutSet(hit.id, hit.item.key, {el: e.target});
  });
  document.addEventListener('focusout', function (e) {
    if (donutOn.anchor && donutOn.anchor.el === e.target) donutClear();
  });
  document.addEventListener('keydown', function (e) { if (e.key === 'Escape' && donutOn.id) donutClear(); });
  // Cuộn trang làm vòng trôi khỏi con trỏ mà không có pointermove nào, nên hỏi
  // lại phần tử đang nằm dưới điểm con trỏ cuối cùng. Không xoá mù: sự kiện
  // cuộn tới trễ một khung vẽ, và lượt cuộn vừa XONG ngay trước khi trỏ từng tắt
  // luôn cung vừa được trỏ.
  global.addEventListener('scroll', function () {
    if (!theoConTro()) return;
    var hit = donutFind(document.elementFromPoint(donutOn.anchor.x, donutOn.anchor.y));
    if (!hit) donutClear();
    else if (hit.id !== donutOn.id || hit.item.key !== donutOn.key) donutSet(hit.id, hit.item.key, donutOn.anchor);
  }, {passive: true, capture: true});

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

  // ----- Ô Kết quả của lượt đếm token -------------------------------------
  //
  // Lượt đếm không gọi model và không tính tiền, nên nó không mang nhãn Thành
  // công hay Thất bại của lượt gọi model. Ô nói thẳng kết quả của phép đếm: số
  // token, hoặc lỗi kèm mã HTTP. Lượt đếm ghi trước khi plugin lưu kết quả thì
  // không có số, và giữ nhãn trần như cũ. Hai trang dùng chung hàm này vì mỗi
  // trang có một bản resultCell riêng.
  function oKetQuaDem(l, tip) {
    if (l.finalized_at === null || l.finalized_at === undefined) return pill('Đang đếm', 'warn', true);
    if (l.outcome === 'ok') {
      return pill(l.count_tokens === null || l.count_tokens === undefined ? 'Đếm token'
        : 'Đếm token · ' + fmtInt(l.count_tokens) + ' token', '');
    }
    var huy = l.error_code === 'client_canceled';
    var nhan = huy ? 'Đếm token · đã huỷ' : 'Đếm token · lỗi' + (l.http_status ? ' ' + l.http_status : '');
    return '<span title="' + esc(tip || '') + '">' + pill(nhan, huy ? 'warn' : 'bad') + '</span>';
  }

  // ----- Mã request rút gọn -----------------------------------------------
  //
  // Hiện 8 ký tự CUỐI, cùng quy ước với log của CPA (logging.ShortRequestID).
  // Mã request của plugin là UUIDv4 ngẫu nhiên nên đầu hay cuối đều phân biệt
  // được; cái giữ quy ước này là mã KHÁC: từ CPA 8.0.29, mã HTTP mà log CPA in
  // (trace_id) là UUIDv7, mà 8 ký tự đầu của UUIDv7 là dấu thời gian. Đo ngày
  // 2026-10-15: 57 trace_id chỉ có 20 tiền tố 8 ký tự khác nhau, còn request_id
  // vẫn 57/57 UUIDv4. Hiện đầu mã là trùng ngay khi có trang hiện trace_id.
  function maRequestNgan(id) {
    var s = String(id || '');
    return s.length > 8 ? '…' + s.slice(-8) : s;
  }

  // oGoiCuaDon vẽ ô Gói của một đơn hàng. Tên là tên CHỤP LÚC MUA, nên gói có
  // đổi tên hay bị xoá thì ô vẫn nói khách đã mua gói nào; gói đã xoá (đơn mất
  // liên kết) thì ghi kèm "đã xoá". Đơn ghi trước khi có tên chụp mà gói đã
  // xoá thì không còn tên nào để hiện.
  function oGoiCuaDon(o) {
    var ten = (o && o.package_name) || '';
    if (o && o.package_id) return esc(ten || o.package_id);
    return ten ? esc(ten) + ' <span class="muted">· đã xoá</span>' : '<span class="muted">Gói đã xoá</span>';
  }

  // moiNhat dựng bộ đếm lượt cho MỘT chỗ vẽ. Bộ nạp chờ API rồi mới ghi ra màn
  // hình, nên lượt cũ có thể về sau lượt mới và đè dữ liệu cũ lên: đổi khoảng
  // thời gian, đổi tab, lật trang. Gọi bộ đếm là mở một lượt mới; gọi .theo()
  // là đi theo lượt đang có mà không mở lượt mới - dành cho nhịp live, để một
  // lượt nhịp không giành quyền của nút lật trang. Cả hai trả về hàm hỏi "lượt
  // này còn là lượt mới nhất không", hỏi ngay trước khi ghi.
  function moiNhat() {
    var n = 0;
    var mo = function () { var m = ++n; return function () { return m === n; }; };
    mo.theo = function () { var m = n; return function () { return m === n; }; };
    return mo;
  }

  // ----- Bảng phiên đăng nhập ---------------------------------------------
  //
  // Dùng chung cho bảng phiên ở trang Tài khoản và tab Phiên của trang quản lý.
  // Bản trước in 70 ký tự đầu của chuỗi User-Agent ("Mozilla/5.0 (Windows NT
  // 10.0; Win64; x64) AppleWebKit…") - không phân biệt được máy nào với máy
  // nào - và địa chỉ IP trên một dòng không ngắt. Hai cột ấy rộng 438 và 308px
  // nên bảng tràn khung và cột cuối bị khuất (đo 2026-10-05).

  // thietBi đọc tên trình duyệt và hệ điều hành từ User-Agent. Thứ tự dò là
  // thứ tự cần thiết: Edge, Opera, Samsung và Chrome trên iPhone đều mang chữ
  // Chrome hay Safari của trình duyệt khác; iPhone mang "Mac OS X", Android
  // mang "Linux". Không đọc ra gì (CLI, bot) thì trả đầu chuỗi gốc.
  var TRINH_DUYET = [[/Edg(e|A|iOS)?\//, 'Edge'], [/OPR\/|Opera/, 'Opera'],
    [/SamsungBrowser/, 'Samsung Internet'], [/CriOS|Chrome\//, 'Chrome'],
    [/FxiOS|Firefox\//, 'Firefox'], [/Safari\//, 'Safari']];
  var HE_DIEU_HANH = [[/iPhone/, 'iPhone'], [/iPad/, 'iPad'], [/Android/, 'Android'],
    [/Windows/, 'Windows'], [/Mac OS X|Macintosh/, 'macOS'], [/CrOS/, 'ChromeOS'], [/Linux/, 'Linux']];
  function thietBi(ua) {
    var s = String(ua || '');
    if (!s) return 'Không rõ';
    var tim = function (ds) { for (var i = 0; i < ds.length; i++) if (ds[i][0].test(s)) return ds[i][1]; return ''; };
    var trinh = tim(TRINH_DUYET), he = tim(HE_DIEU_HANH);
    if (!trinh && !he) return s.slice(0, 40);
    return [trinh, he].filter(Boolean).join(' · ');
  }
  // oPhienThietBi: tên thiết bị (chuỗi gốc ở tooltip) kèm nhãn nếu có, dòng
  // dưới là IP được ngắt ở bất kỳ đâu. KHÔNG dùng khối .two: nó chặn mỗi dòng ở
  // 200px và cắt "…", tức cắt mất đuôi một địa chỉ IPv6.
  function oPhienThietBi(ua, ip, nhan) {
    return '<div class="phien"><b title="' + esc(ua || '') + '">' + esc(thietBi(ua)) + (nhan ? ' ' + nhan : '') + '</b>'
      + '<span class="phu">' + esc(ip || '-') + '</span></div>';
  }
  // oPhienThoiDiem: lúc đăng nhập (ô "trước đây bao lâu" của trang) và lúc hết hạn.
  function oPhienThoiDiem(luc, hetHan) {
    return '<div class="phien">' + luc + '<span class="phu">Hết hạn ' + fmtShortDate(hetHan) + '</span></div>';
  }

  // chiaTruc chọn bước chia trục dọc là 1, 2 hay 5 nhân lũy thừa của 10, cho
  // nhiều nhất bốn khoảng, và đỉnh trục là bội của bước. Bản trước lấy số lớn
  // nhất nhân 1,08 chia bốn rồi làm tròn từng nhãn, nên trục sáu lượt gọi ghi
  // 6 · 5 · 3 · 2 · 0. Biểu đồ chỉ vẽ số đếm nên bước nhỏ nhất là 1.
  function chiaTruc(lonNhat) {
    var m = Math.max(lonNhat, 1), tho = m / 4;
    var mu = Math.pow(10, Math.floor(Math.log10(tho))), buoc = mu;
    [1, 2, 5, 10].some(function (k) { buoc = k * mu; return buoc >= tho; });
    buoc = Math.max(1, Math.round(buoc));
    return { buoc: buoc, dinh: buoc * Math.ceil(m / buoc) };
  }

  // stackedBars vẽ cột chồng theo thời gian. series là các dãy cùng độ dài,
  // colors là màu từng dãy, labels là nhãn từng cột cho tooltip, trong là câu
  // hiện khi không có cột nào. Dùng chung cho trang quản trị và cổng người dùng.
  // Màn hẹp vẽ trên khung hẹp hơn: hình co theo bề ngang, nên giữ khung rộng thì chữ
  // trên trục còn 4px.
  function stackedBars(series, colors, h, w, labels, trong) {
    if (global.innerWidth <= 760) { h = 200; w = 360; }
    var n = series[0] ? series[0].length : 0;
    if (!n) return '<div class="empty">' + esc(trong || 'Chưa có dữ liệu trong khoảng này') + '</div>';
    var pad = 34, gw = w - pad - 8, bw = gw / n, cao = h - 34;
    var lonNhat = 0;
    for (var i = 0; i < n; i++) {
      var tong = 0;
      for (var k = 0; k < series.length; k++) tong += Number(series[k][i] || 0);
      if (tong > lonNhat) lonNhat = tong;
    }
    var truc = chiaTruc(lonNhat), soKhoang = truc.dinh / truc.buoc;
    var out = '<svg class="chart-canvas" viewBox="0 0 ' + w + ' ' + h + '" style="height:auto">';
    for (var g = 0; g <= soKhoang; g++) {
      var y = 10 + cao * g / soKhoang;
      out += '<line x1="' + pad + '" x2="' + w + '" y1="' + y + '" y2="' + y + '" stroke="var(--line)" stroke-dasharray="2 4"/>'
        + '<text x="' + (pad - 5) + '" y="' + (y + 3) + '" font-size="9" text-anchor="end" fill="var(--text-tertiary)" font-family="var(--font-mono)">'
        + fmtK(truc.dinh - truc.buoc * g) + '</text>';
    }
    for (var c = 0; c < n; c++) {
      var day = h - 24;
      for (var s = 0; s < series.length; s++) {
        var bh = cao * Number(series[s][c] || 0) / truc.dinh;
        day -= bh;
        if (bh > 0) out += '<rect x="' + (pad + c * bw + 1).toFixed(1) + '" y="' + day.toFixed(1) + '" width="' + Math.max(bw - 2, 1).toFixed(1)
          + '" height="' + bh.toFixed(1) + '" fill="' + colors[s] + '" rx="1"><title>' + esc(labels && labels[c] ? labels[c] : '')
          + ' · ' + fmtInt(series[s][c]) + '</title></rect>';
      }
    }
    return out + '</svg>';
  }

  global.Shared = {
    NGU: NGU,
    so: so,
    ngayThang: ngayThang,
    ngayDu: ngayDu,
    CAC_NGU: CAC_NGU,
    khoangGio: khoangGio,
    stackedBars: stackedBars,
    MICRO: MICRO,
    thietBi: thietBi,
    oPhienThietBi: oPhienThietBi,
    oPhienThoiDiem: oPhienThoiDiem,
    esc: esc,
    fmtMicro: fmtMicro,
    money: money,
    fmtTokens: fmtTokens,
    fmtVND: fmtVND,
    fmtWhen: fmtWhen,
    fmtClock: fmtClock,
    fmtAgo: fmtAgo,
    fmtMs: fmtMs,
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
    thongTinKey: thongTinKey,
    NHAN_DON_VI: NHAN_DON_VI,
    nhanDonVi: nhanDonVi,
    NHAN_VAI_TRO: NHAN_VAI_TRO,
    nhanVaiTro: nhanVaiTro,
    NHAN_CHE_DO_LOG: NHAN_CHE_DO_LOG,
    MODEL_COLORS: MODEL_COLORS,
    SHARE_TOP: SHARE_TOP,
    shareColor: shareColor,
    shareRows: shareRows,
    metricValue: metricValue,
    metricText: metricText,
    metricLabel: metricLabel,
    shareDonut: shareDonut,
    oVaoToken: oVaoToken,
    oTongToken: oTongToken,
    oKetQuaDem: oKetQuaDem,
    maRequestNgan: maRequestNgan,
    jsArg: jsArg,
    oGoiCuaDon: oGoiCuaDon,
    moiNhat: moiNhat
  };
})(window);
