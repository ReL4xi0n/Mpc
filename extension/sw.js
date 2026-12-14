// Service worker: the only part that talks to the user's Mpc relay. The API key stays here
// and in chrome.storage.local; the chat page only ever sees tool names, arguments and results.
importScripts('lib/mpc.js');
const L = globalThis.MpcLib;

const TIMEOUT_MS = 120_000; // run_command may take up to its own 60 s timeout plus the relay hop

async function target() {
  const { mcpAddress } = await chrome.storage.local.get('mcpAddress');
  if (!mcpAddress) throw new Error('Mpc ayarlanmadı: eklenti simgesine tıklayıp MCP adresinizi girin.');
  return L.parseMcpAddress(mcpAddress);
}

// relay calls <relay>/d/<device>/<path> with the key in the Authorization header (not in the URL).
async function relay(path, init = {}) {
  const t = await target();
  let res;
  try {
    res = await fetch(`${t.base}/d/${t.deviceId}${path}`, {
      ...init,
      headers: { Authorization: `Bearer ${t.key}`, 'Content-Type': 'application/json', ...(init.headers || {}) },
      signal: AbortSignal.timeout(TIMEOUT_MS),
    });
  } catch (e) {
    throw new Error(`Mpc relay'ine ulaşılamadı (${e.name === 'TimeoutError' ? 'zaman aşımı' : e.message}).`);
  }
  let body = null;
  try {
    body = await res.json();
  } catch {
    // non-JSON body: handled by status below
  }
  return { status: res.status, body };
}

async function listTools() {
  const { status, body } = await relay('/api/tools');
  if (status !== 200 || !Array.isArray(body)) throw new Error(L.errorText(status, body));
  return body;
}

async function callTool(tool, args) {
  try {
    const { status, body } = await relay(`/api/tools/${encodeURIComponent(tool)}`, {
      method: 'POST',
      body: JSON.stringify(args || {}),
    });
    if (status === 200 && body && 'result' in body) return { ok: true, result: body.result };
    return { ok: false, error: L.errorText(status, body) };
  } catch (e) {
    return { ok: false, error: e.message };
  }
}

chrome.runtime.onMessage.addListener((msg, sender, sendResponse) => {
  if (sender.id !== chrome.runtime.id) return false;
  (async () => {
    try {
      switch (msg && msg.type) {
        case 'tools':
          sendResponse({ ok: true, tools: await listTools() });
          break;
        case 'call':
          sendResponse(await callTool(String(msg.tool), msg.args));
          break;
        case 'test': {
          const r = await callTool('system_info', {});
          sendResponse(r.ok ? { ok: true, info: r.result } : { ok: false, error: r.error });
          break;
        }
        default:
          sendResponse({ ok: false, error: 'unknown message' });
      }
    } catch (e) {
      sendResponse({ ok: false, error: e.message });
    }
  })();
  return true; // async response
});
