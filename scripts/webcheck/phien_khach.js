// Cổng hành vi: hai người dùng thay nhau trong một tab của trang khách.
//
// Biến của trang sống lâu hơn phiên: người vào sau từng nhận key đang lọc của
// người trước, và cả Bảng điều khiển chỉ hiện "không tìm thấy". Nên mọi lối đăng
// nhập phải kết thúc bằng một lần nạp lại trang. Còn đăng xuất hỏng thì phải báo:
// trang từng nói đã thoát trong khi phiên vẫn mở được sau khi tải lại.
'use strict';
const moTab = require('./trang_khach.js');

const KEY = { an: 'k_an', binh: 'k_binh' };
function mayChu() {
  const m = { phien: 'an', dangXuatHong: false, ban: false };
  m.tra = (cach, u, than) => {
    const d = u.pathname, vao = ten => { m.phien = ten; return [200, { user: { username: ten } }]; };
    if (d === '/config') return [200, { registration_open: true, telegram_enabled: true }];
    if (d === '/auth/login' || d === '/auth/register') return vao(than.username);
    if (d === '/auth/telegram/confirm') return vao('binh');
    if (d === '/auth/logout') {
      if (m.dangXuatHong) return [500, { error: 'cơ sở dữ liệu đang bận' }];
      m.phien = '';
      return [200, {}];
    }
    if (d === '/me' && m.ban) return [503, { error: 'máy chủ đang bận' }];
    if (d === '/me/stats' && m.hongTrang) return [503, { error: 'hệ đang bận' }];
    if (!m.phien) return [401, { error: 'chưa đăng nhập' }];
    if (d === '/me') return [200, { user: { username: m.phien } }];
    if (d === '/me/keys') return [200, { keys: [{ id: KEY[m.phien], name: 'key của ' + m.phien }] }];
    const key = u.searchParams.get('key_id');
    return key && key !== KEY[m.phien] ? [404, { error: 'không tìm thấy' }] : [200, {}];
  };
  return m;
}
const bang = (ten, co, muon) => { if (co !== muon) throw new Error(`${ten}: ${co}\n  muốn: ${muon}`); };

(async () => {
  const LOI_VAO = {
    'mật khẩu': ["go('auth')", "$('#login-user').value = 'binh'; $('#login-pass').value = 'mk'; doLogin()"],
    'đăng ký': ["go('register')", "$('#reg-user').value = 'binh'; $('#reg-pass').value = 'mk'; doRegister()"],
    'Telegram': ["go('auth')", "_tgVe = {nonce: 'v', mode: 'login'}; $('#tg-ma').value = '123456'; tgGuiMa()"],
  };
  const LOI_RA = {
    'bấm Thoát': (tab) => tab.chay('logout()'),
    'phiên hết hạn': (tab, m) => { m.phien = ''; return tab.chay('route()'); },
  };
  for (const [vao, [mo, gui]] of Object.entries(LOI_VAO)) {
    for (const [ra, thoat] of Object.entries(LOI_RA)) {
      const ten = `${ra} rồi vào bằng ${vao}`, m = mayChu(), tab = moTab(m.tra);
      await tab.nghi();
      // Người trước lọc log theo key của mình và mở trang key ấy.
      await tab.chay("homeKey = 'k_an'; homeOutcome = 'failed'; go('key', 'k_an')");
      await tab.nghi();
      await thoat(tab, m);
      await tab.nghi();
      await tab.chay(mo);
      await tab.nghi();
      const nap = tab.soLanNap;
      await tab.chay(gui);
      await tab.nghi();
      const trang = tab.o('page').innerHTML;
      bang(ten + ', trang hiện', [/Xin chào, binh/.test(trang), /key của binh/.test(trang), /không tìm thấy|key của an/.test(trang)].join(), 'true,true,false');
      bang(ten + ', trạng thái', tab.chay('JSON.stringify([location.hash, homeKey, homeOutcome, currentKey])'), '["#home","","",""]');
      bang(ten + ', số lần nạp lại trang', tab.soLanNap - nap, 1);
      bang(ten + ', báo lỗi', tab.baoLoi.join(), '');
    }
  }

  const m = mayChu(), tab = moTab(m.tra);
  await tab.nghi();
  m.dangXuatHong = true;
  await tab.chay('logout()');
  await tab.nghi();
  bang('đăng xuất hỏng, báo lỗi', /cơ sở dữ liệu đang bận/.test(tab.baoLoi.join()), true);
  bang('đăng xuất hỏng, vẫn đang đăng nhập', tab.chay("(me || {}).username + ' ' + /Xin chào, an/.test($('#page').innerHTML)"), 'an true');
  m.dangXuatHong = false;
  await tab.chay('logout()');
  await tab.nghi();
  bang('đăng xuất được', tab.chay("me + ' ' + location.hash"), 'null #check');

  // Máy chủ bận đúng lúc nạp trang thì chưa biết ai đang dùng: không được mời đăng nhập.
  const m2 = mayChu();
  m2.ban = true;
  const tab2 = moTab(m2.tra);
  await tab2.nghi();
  bang('máy chủ bận lúc nạp trang', tab2.chay("/máy chủ đang bận/.test($('#root').innerHTML) + ' ' + /boot\\(\\)/.test($('#root').innerHTML)"), 'true true');
  m2.ban = false;
  await tab2.chay('boot()');
  await tab2.nghi();
  bang('thử lại thì vào được', /Xin chào, an/.test(tab2.o('page').innerHTML), true);

  // Một trang hỏng thì bấm lại đúng tab ấy không gọi lại gì, nên phải có nút thử lại.
  m2.hongTrang = true;
  await tab2.chay('route()');
  await tab2.nghi();
  bang('trang hỏng có nút thử lại', /hệ đang bận/.test(tab2.o('page').innerHTML) && /route\(\)/.test(tab2.o('page').innerHTML), true);
  m2.hongTrang = false;
  await tab2.chay('route()');
  await tab2.nghi();
  bang('thử lại trang hỏng', /Xin chào, an/.test(tab2.o('page').innerHTML), true);
  console.log('   ba lối đăng nhập đều vào trang sạch, đăng xuất hỏng thì báo lỗi');
})().catch(e => { console.error('   ' + e.message); process.exit(1); });
