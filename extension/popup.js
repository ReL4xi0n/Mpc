(async () => {
  const L = globalThis.MpcLib;
  const $ = (id) => document.getElementById(id);
  const addr = $('addr'), msg = $('msg'), save = $('save'), auto = $('auto');

  const show = (text, kind) => {
    msg.textContent = text;
    msg.className = kind;
    addr.setAttribute('aria-invalid', kind === 'err' ? 'true' : 'false');
    addr.setAttribute('aria-describedby', kind === 'err' ? 'msg addrhelp' : 'addrhelp');
  };

  const { mcpAddress = '', auto: autoOn = true } = await chrome.storage.local.get(['mcpAddress', 'auto']);
  addr.value = mcpAddress;
  auto.checked = autoOn;
  if (mcpAddress) show('Kayıtlı.', 'hint');

  auto.addEventListener('change', () => chrome.storage.local.set({ auto: auto.checked }));
  addr.addEventListener('input', () => { if (addr.getAttribute('aria-invalid') === 'true') show('', 'hint'); });

  $('form').addEventListener('submit', async (ev) => {
    ev.preventDefault();
    let value;
    try {
      value = addr.value.trim();
      L.parseMcpAddress(value);
    } catch (e) {
      show(e.message, 'err');
      addr.focus();
      return;
    }
    save.disabled = true;
    show('Bağlantı deneniyor…', 'hint');
    await chrome.storage.local.set({ mcpAddress: value });
    try {
      const r = await chrome.runtime.sendMessage({ type: 'test' });
      if (r && r.ok) {
        const host = (r.info && r.info.hostname) || 'PC';
        show(`Bağlandı: ${host}. Venice'i açın; sağ alttaki Mpc panelini kullanın.`, 'ok');
      } else {
        show('Kaydedildi ama bağlanılamadı: ' + ((r && r.error) || 'bilinmeyen hata'), 'err');
      }
    } catch (e) {
      show('Kaydedildi ama bağlanılamadı: ' + e.message, 'err');
    } finally {
      save.disabled = false;
    }
  });
})();
