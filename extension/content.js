// Content script for venice.ai: finds tool-call blocks in the AI's replies, runs them through
// the service worker (which talks to the user's Mpc relay) and sends the results back to the
// chat. UI: a small panel in a shadow root, bottom right.
(() => {
  if (window.top !== window || document.getElementById('mpc-ext-root')) return;
  const L = globalThis.MpcLib;

  const STABLE_MS = 1200; // a call block must stop changing this long (streaming is over)
  const QUIET_MS = 1500; // the page must be this quiet before results are sent (reply is over)
  const SETTLE_MS = 2000; // after load or a chat switch: blocks already there are history
  const MAX_AUTO = 20; // auto-sent results in a row without the user typing
  const RECENT = 6; // only the last code blocks on the page can be new calls (older ones may
  // be history that the site renders late, for example while scrolling up)
  const INPUT = 'textarea[name="prompt-textarea"]';

  const st = {
    tools: [],
    names: [],
    seen: new Set(), // keys of calls already handled (or history)
    watch: new Map(), // key -> {text, since}: candidate blocks waiting to be stable
    queue: [], // calls ready to run
    results: [], // formatted results waiting to be sent
    running: false,
    auto: true,
    compact: true, // fold tool calls and results in the chat into small labels
    autoCount: 0,
    lastMutation: Date.now(),
    baselineAt: Date.now() + SETTLE_MS,
    href: location.href,
    log: [], // {key, call, status, note}
    status: 'Bağlanıyor…',
    statusKind: 'wait',
  };

  // ---------- panel ----------
  const host = document.createElement('div');
  host.id = 'mpc-ext-root';
  const root = host.attachShadow({ mode: 'open' });
  const sheet = new CSSStyleSheet();
  sheet.replaceSync(`
    :host{all:initial}
    *{box-sizing:border-box;font:13px/1.4 system-ui,"Segoe UI",sans-serif}
    .wrap{position:fixed;right:16px;bottom:84px;z-index:2147483647;color:#e8eaed}
    .pill{display:flex;align-items:center;gap:.4rem;padding:.4rem .75rem;border-radius:999px;border:1px solid #363c45;background:#1d2127;color:#e8eaed;cursor:pointer;box-shadow:0 2px 10px rgba(0,0,0,.4)}
    .dot{width:.6rem;height:.6rem;border-radius:50%;background:#e0a100}
    .dot[data-k=ok]{background:#5fd17f}.dot[data-k=bad]{background:#ff8a80}
    .card{width:21rem;margin-bottom:.5rem;padding:.75rem;border-radius:.6rem;border:1px solid #363c45;background:#1d2127;box-shadow:0 4px 18px rgba(0,0,0,.5)}
    h2{margin:0 0 .4rem;font-size:14px;font-weight:600}
    .status{color:#a0a8b3;margin:0 0 .6rem}
    .status[data-k=bad]{color:#ff8a80}
    button{padding:.35rem .65rem;border-radius:.4rem;border:1px solid #363c45;background:#262b33;color:#e8eaed;cursor:pointer}
    button.primary{background:#6aa5ff;border-color:#6aa5ff;color:#0b1220}
    button:focus-visible,input:focus-visible{outline:3px solid #6aa5ff;outline-offset:2px}
    .row{display:flex;gap:.5rem;align-items:center;flex-wrap:wrap;margin-bottom:.5rem}
    label{display:flex;gap:.4rem;align-items:center}
    ul{list-style:none;margin:0;padding:0;max-height:13rem;overflow:auto}
    li{display:flex;gap:.4rem;align-items:center;justify-content:space-between;padding:.3rem 0;border-top:1px solid #363c45;overflow-wrap:anywhere}
    .s-hata{color:#ff8a80}.s-tamam{color:#5fd17f}.s-bekliyor{color:#e0a100}
    .hint{color:#a0a8b3;margin:.4rem 0 0}
    [hidden]{display:none!important}
  `);
  root.adoptedStyleSheets = [sheet];
  root.innerHTML = `
    <div class="wrap">
      <section class="card" id="card" hidden aria-labelledby="mpc-h">
        <h2 id="mpc-h">Mpc</h2>
        <p class="status" id="status" role="status"></p>
        <div class="row">
          <button type="button" class="primary" id="teach">Araçları tanıt</button>
          <label><input type="checkbox" id="auto"> Otomatik çalıştır</label>
        </div>
        <div class="row">
          <label><input type="checkbox" id="compact"> Araç mesajlarını küçült</label>
        </div>
        <div class="row" id="pendingrow" hidden>
          <button type="button" id="sendnow">Sonuçları gönder</button>
          <span class="hint" id="pendingnote"></span>
        </div>
        <ul id="log" aria-label="Araç çağrıları"></ul>
        <p class="hint" id="empty">"Araçları tanıt" mesaj kutusuna AI'a araçları anlatan bir metin yazar; gönderin, sonra isteğinizi yazın.</p>
      </section>
      <button type="button" class="pill" id="pill" aria-expanded="false" aria-controls="card"><span class="dot" id="dot"></span>Mpc</button>
    </div>`;
  const $ = (id) => root.getElementById(id);
  document.documentElement.append(host);

  $('pill').addEventListener('click', () => {
    const open = $('card').hidden;
    $('card').hidden = !open;
    $('pill').setAttribute('aria-expanded', String(open));
  });
  $('auto').addEventListener('change', () => chrome.storage.local.set({ auto: $('auto').checked }));
  $('compact').addEventListener('change', () => chrome.storage.local.set({ compact: $('compact').checked }));
  $('teach').addEventListener('click', teach);
  $('sendnow').addEventListener('click', () => flushResults(true));

  function setStatus(text, kind) {
    st.status = text;
    st.statusKind = kind;
    render();
  }

  function summary(call) {
    const a = call.args || {};
    const t = a.path || a.command || a.source || a.query || a.pattern || '';
    return `${call.tool}${t ? ' · ' + String(t).slice(0, 60) : ''}`;
  }

  function render() {
    $('status').textContent = st.status;
    $('status').dataset.k = st.statusKind;
    $('dot').dataset.k = st.statusKind;
    $('auto').checked = st.auto;
    $('compact').checked = st.compact;
    const ul = $('log');
    ul.replaceChildren(...st.log.slice(-12).reverse().map((e) => {
      const li = document.createElement('li');
      const text = document.createElement('span');
      text.textContent = `${e.call.id} · ${summary(e.call)}`;
      const s = document.createElement('span');
      s.className = 's-' + e.status;
      s.textContent = e.note || e.status;
      li.append(text);
      if (e.status === 'bekliyor') {
        const b = document.createElement('button');
        b.type = 'button';
        b.textContent = 'Çalıştır';
        b.addEventListener('click', () => {
          e.status = 'sırada';
          e.note = '';
          st.queue.push(e);
          st.autoCount = 0;
          render();
        });
        li.append(b);
      } else {
        li.append(s);
      }
      return li;
    }));
    $('empty').hidden = st.log.length > 0;
    const pending = st.results.length > 0 && !st.running;
    $('pendingrow').hidden = !pending;
    $('pendingnote').textContent = pending ? `${st.results.length} sonuç hazır` : '';
  }

  // ---------- tools ----------
  async function loadTools() {
    try {
      const r = await chrome.runtime.sendMessage({ type: 'tools' });
      if (!r || !r.ok) throw new Error((r && r.error) || 'bilinmeyen hata');
      st.tools = r.tools;
      st.names = r.tools.map((t) => t.name);
      setStatus(`Bağlı · ${st.names.length} araç`, 'ok');
      return true;
    } catch (e) {
      setStatus(e.message, 'bad');
      return false;
    }
  }

  async function teach() {
    if (!(await loadTools())) return;
    const ta = document.querySelector(INPUT);
    if (!ta) {
      setStatus('Venice mesaj kutusu bulunamadı.', 'bad');
      return;
    }
    if (ta.value.trim() && !ta.value.startsWith('You can use tools on my Windows PC')) {
      setStatus('Mesaj kutusu dolu; önce boşaltın.', 'bad');
      return;
    }
    setInput(ta, L.buildInstructions(st.tools));
    ta.focus();
    setStatus(`Bağlı · ${st.names.length} araç · metni gönderin`, 'ok');
  }

  // ---------- chat input ----------
  function setInput(ta, text) {
    // React keeps its own copy of the value: set it through the native setter, then tell it.
    const setter = Object.getOwnPropertyDescriptor(HTMLTextAreaElement.prototype, 'value').set;
    setter.call(ta, text);
    ta.dispatchEvent(new Event('input', { bubbles: true }));
  }

  function sendButton(ta) {
    const inForm = ta.form && ta.form.querySelector('button[type="submit"]');
    if (inForm) return inForm;
    return [...document.querySelectorAll('button')].find((b) => /send|submit|gönder/i.test(b.getAttribute('aria-label') || ''));
  }

  const sleep = (ms) => new Promise((r) => setTimeout(r, ms));

  async function sendToChat(text) {
    const ta = document.querySelector(INPUT);
    if (!ta) return 'Venice mesaj kutusu bulunamadı.';
    if (ta.value.trim()) return 'Mesaj kutusu dolu; boşaltıp "Sonuçları gönder"e basın.';
    setInput(ta, text);
    await sleep(300);
    const b = sendButton(ta);
    if (b && !b.disabled) {
      b.click();
    } else {
      ta.dispatchEvent(new KeyboardEvent('keydown', { key: 'Enter', code: 'Enter', keyCode: 13, bubbles: true }));
    }
    await sleep(1200);
    if (ta.isConnected && ta.value === text) return 'Gönderilemedi; mesaj kutusunda Enter\'a basın.';
    return '';
  }

  // ---------- finding calls ----------
  // calls returns the parsed calls on the page in document order. Each key counts how many
  // identical calls came before it, so asking for the same thing again later is a new call.
  function calls() {
    const out = [];
    const count = new Map();
    const pres = [...document.querySelectorAll('pre')].filter((p) => !host.contains(p));
    pres.forEach((pre, i) => {
      const code = pre.querySelector('code');
      const text = (code || pre).textContent || '';
      const call = L.parseCall(text, st.names);
      if (!call) return;
      const base = `${location.pathname}|${call.id}|${call.tool}|${JSON.stringify(call.args)}`;
      const n = count.get(base) || 0;
      count.set(base, n + 1);
      out.push({ call, text, pre, key: `${base}|${n}`, recent: i >= pres.length - RECENT });
    });
    return out;
  }

  function scan() {
    if (location.href !== st.href) { // switched chat: what is shown there is history
      st.href = location.href;
      st.baselineAt = Date.now() + SETTLE_MS;
      st.watch.clear();
    }
    if (!st.names.length) return;
    const now = Date.now();
    const baseline = now < st.baselineAt;
    for (const { call, text, key, recent } of calls()) {
      if (st.seen.has(key)) continue;
      if (baseline || !recent) {
        st.seen.add(key);
        continue;
      }
      const w = st.watch.get(key);
      if (!w || w.text !== text) {
        st.watch.set(key, { text, since: now });
        continue;
      }
      if (now - w.since < STABLE_MS) continue;
      st.watch.delete(key);
      st.seen.add(key);
      const entry = { key, call, status: 'bekliyor', note: '' };
      st.log.push(entry);
      if (st.auto && st.autoCount < MAX_AUTO) {
        entry.status = 'sırada';
        st.queue.push(entry);
      } else if (st.auto) {
        entry.note = 'bekliyor';
        setStatus(`Üst üste ${MAX_AUTO} otomatik adım oldu; devam etmek için "Çalıştır"a basın.`, 'wait');
      }
    }
    render();
  }

  async function runQueue() {
    if (st.running || !st.queue.length) return;
    st.running = true;
    render();
    try {
      while (st.queue.length) {
        const e = st.queue.shift();
        e.status = 'çalışıyor';
        render();
        const res = await chrome.runtime.sendMessage({ type: 'call', tool: e.call.tool, args: e.call.args });
        e.status = res && res.ok ? 'tamam' : 'hata';
        e.note = res && !res.ok ? 'hata' : '';
        st.results.push(L.formatResult(e.call, res || { ok: false, error: 'no response from the extension' }));
        render();
      }
      // wait until the reply is over (the page is quiet and no new call is forming)
      while (Date.now() - st.lastMutation < QUIET_MS || st.watch.size) {
        await sleep(300);
        scan();
        if (st.queue.length) return; // more calls became ready: run them first (finally re-enters)
      }
      await flushResults(false);
    } finally {
      st.running = false;
      render();
      if (st.queue.length) runQueue();
    }
  }

  async function flushResults(manual) {
    if (!st.results.length) return;
    const text = st.results.join('\n\n');
    const err = await sendToChat(text);
    if (err) {
      setStatus(err, 'bad');
      return;
    }
    st.results = [];
    if (manual) st.autoCount = 0; else st.autoCount++;
    setStatus(`Bağlı · ${st.names.length} araç`, 'ok');
  }

  // ---------- folding tool traffic in the chat ----------
  // Venice has no tool channel, so calls and results have to be chat messages: the AI must
  // see them. Folding is only cosmetic: the page's own nodes get data attributes, and our
  // style sheet hides their children behind a label. Nothing is inserted into the site's
  // DOM, so the site's renderer does not fight it; the text (and what the AI sees) is unchanged.
  const RESULT_RE = /\[Mpc result (\S+) · (\S+) · (ok|error)\]/g;
  const pageStyle = document.createElement('style');
  pageStyle.id = 'mpc-ext-style';
  pageStyle.textContent = `
    [data-mpc][data-mpc-open=false]>*{display:none!important}
    [data-mpc]::before{content:attr(data-mpc-label);display:inline-block;max-width:100%;padding:.2em .75em;border-radius:999px;border:1px solid rgba(127,127,127,.4);font:500 12px/1.5 system-ui,"Segoe UI",sans-serif;opacity:.85;cursor:pointer;overflow:hidden;text-overflow:ellipsis;white-space:nowrap;vertical-align:middle}
    [data-mpc][data-mpc-open=true]::before{margin-bottom:.5em}
    [data-mpc][data-mpc-open=false]{cursor:pointer}
    [data-mpc=call][data-mpc-open=false]{border:0!important;background:none!important;padding:0!important;box-shadow:none!important}
    [data-mpc]:focus-visible{outline:2px solid #6aa5ff;outline-offset:2px;border-radius:.5em}
  `;
  (document.head || document.documentElement).append(pageStyle);

  function setOpen(el, open) {
    el.dataset.mpcOpen = String(open);
    el.dataset.mpcLabel = (open ? '▾ ' : '▸ ') + el.dataset.mpcText;
    el.setAttribute('aria-expanded', String(open));
    if (open) el.removeAttribute('role'); else el.setAttribute('role', 'button');
  }

  function fold(el, kind, text) {
    if (el.dataset.mpc === kind && el.dataset.mpcText === text) return;
    const first = el.dataset.mpc !== kind;
    el.dataset.mpc = kind;
    el.dataset.mpcText = text;
    if (first) {
      el.tabIndex = 0;
      setOpen(el, false);
    } else {
      setOpen(el, el.dataset.mpcOpen === 'true');
    }
  }

  function unfoldAll() {
    document.querySelectorAll('[data-mpc]').forEach((el) => {
      for (const a of ['data-mpc', 'data-mpc-open', 'data-mpc-label', 'data-mpc-text', 'aria-expanded', 'role', 'tabindex']) el.removeAttribute(a);
    });
  }

  function resultLabel(text) {
    const heads = [...text.matchAll(RESULT_RE)];
    const bad = heads.filter((m) => m[3] === 'error').length;
    if (heads.length === 1) return `Mpc sonucu · ${heads[0][2]} · ${bad ? 'hata' : 'tamam'}`;
    return `Mpc sonuçları · ${heads.length} araç${bad ? ` · ${bad} hata` : ''}`;
  }

  function tidy() {
    if (!st.compact) return;
    // results: messages the extension sent; they start with the result header
    document.querySelectorAll('.assistant-content').forEach((el) => {
      if (host.contains(el) || el.closest('.assistant')) return; // user messages only
      const text = (el.textContent || '').trimStart();
      if (text.startsWith('[Mpc result ')) fold(el, 'result', resultLabel(text));
    });
    // calls: code blocks in the AI's replies that parse as a call
    if (!st.names.length) return;
    const byKey = new Map(st.log.map((e) => [e.key, e]));
    for (const { call, pre, key } of calls()) {
      const e = byKey.get(key);
      const state = e ? ` · ${e.status}` : '';
      fold(pre.closest('.codeblock') || pre, 'call', `Mpc aracı · ${summary(call)}${state}`);
    }
  }

  function toggleFrom(ev) {
    const el = ev.target instanceof Element && ev.target.closest('[data-mpc]');
    if (!el || host.contains(el)) return false;
    // open: only the label (the element itself, not its content) folds it again
    if (el.dataset.mpcOpen === 'true' && ev.target !== el) return false;
    setOpen(el, el.dataset.mpcOpen !== 'true');
    return true;
  }
  document.addEventListener('click', (ev) => { if (toggleFrom(ev)) ev.preventDefault(); }, true);
  document.addEventListener('keydown', (ev) => {
    if ((ev.key === 'Enter' || ev.key === ' ') && ev.target instanceof Element && ev.target.matches('[data-mpc]') && toggleFrom(ev)) ev.preventDefault();
  }, true);

  // ---------- wiring ----------
  const mo = new MutationObserver((records) => {
    if (records.some((r) => !host.contains(r.target))) st.lastMutation = Date.now();
  });
  mo.observe(document.body, { subtree: true, childList: true, characterData: true });

  document.addEventListener('keydown', (ev) => {
    if (ev.isTrusted && ev.target instanceof Element && ev.target.matches(INPUT)) st.autoCount = 0;
  }, true);

  chrome.storage.onChanged.addListener((changes, area) => {
    if (area !== 'local') return;
    if (changes.auto) { st.auto = changes.auto.newValue !== false; render(); }
    if (changes.compact) {
      st.compact = changes.compact.newValue !== false;
      if (st.compact) tidy(); else unfoldAll();
      render();
    }
    if (changes.mcpAddress) loadTools();
  });

  (async () => {
    const { auto = true, compact = true } = await chrome.storage.local.get(['auto', 'compact']);
    st.auto = auto;
    st.compact = compact;
    render();
    await loadTools();
    st.baselineAt = Date.now() + SETTLE_MS; // the page's calls so far are history, not requests
    setInterval(() => {
      scan();
      tidy();
      runQueue();
    }, 500);
  })();
})();
