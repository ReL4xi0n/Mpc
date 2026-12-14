// Pure helpers shared by the service worker, the content script and the Node tests.
// Classic script: sets globalThis.MpcLib (extension) and module.exports (Node).
(() => {
  const KEY_RE = /^mpc_([0-9a-f]{24})_[0-9a-f]{64}$/;
  const EXAMPLE_ID = 'ornek'; // the id used in the instructions' example; never executed
  const DEFAULT_LIMIT = 8000; // characters of one result sent back to the chat

  function isLoopback(host) {
    return host === '127.0.0.1' || host === 'localhost' || host === '[::1]';
  }

  // parseMcpAddress turns the control page's MCP address (https://<relay>/k/<api_key>/mcp)
  // into the relay base URL, the device id and the API key. Errors are Turkish (shown to the user).
  function parseMcpAddress(raw) {
    let u;
    try {
      u = new URL(String(raw || '').trim());
    } catch {
      throw new Error('MCP adresi geçersiz. Mpc penceresindeki "MCP adresi" satırını kopyalayın.');
    }
    const m = /^(.*)\/k\/([^/]+)\/mcp\/?$/.exec(u.pathname);
    const key = m ? decodeURIComponent(m[2]) : '';
    const km = KEY_RE.exec(key);
    if (!m || !km) {
      throw new Error('MCP adresi geçersiz. Mpc penceresindeki "MCP adresi" satırını kopyalayın.');
    }
    if (u.protocol !== 'https:' && !(u.protocol === 'http:' && isLoopback(u.hostname))) {
      throw new Error('MCP adresi https olmalı.');
    }
    return { base: u.origin + m[1], deviceId: km[1], key };
  }

  // parseCall reads one call block: {"id": "...", "tool": "...", "args": {...}}, optionally
  // after an "mpc" language line. It returns null for anything else: text still streaming
  // (invalid JSON), unknown tools, the instructions' example, malformed fields.
  function parseCall(text, toolNames) {
    let s = String(text || '').trim();
    if (/^mpc\s*\n/i.test(s)) s = s.replace(/^mpc\s*\n/i, '');
    if (!s.startsWith('{') || !s.endsWith('}')) return null;
    let o;
    try {
      o = JSON.parse(s);
    } catch {
      return null;
    }
    if (!o || typeof o !== 'object' || Array.isArray(o)) return null;
    const id = typeof o.id === 'number' ? String(o.id) : o.id;
    if (typeof id !== 'string' || id === '' || id.length > 64 || id === EXAMPLE_ID) return null;
    if (typeof o.tool !== 'string' || !toolNames.includes(o.tool)) return null;
    const args = o.args === undefined ? {} : o.args;
    if (!args || typeof args !== 'object' || Array.isArray(args)) return null;
    return { id, tool: o.tool, args };
  }

  // formatResult is the text sent back to the chat for one call. Triple backticks are
  // replaced so a file's content can never open a code block (which could look like a call).
  function formatResult(call, res, limit = DEFAULT_LIMIT) {
    const head = `[Mpc result ${call.id} · ${call.tool} · ${res.ok ? 'ok' : 'error'}]\n`;
    let body = res.ok ? JSON.stringify(res.result, null, 1) : String(res.error || 'error');
    body = body.replace(/```/g, "'''");
    if (body.length > limit) {
      body = body.slice(0, limit) + `\n… (truncated: ${body.length - limit} more characters; ask for a smaller part)`;
    }
    return head + body;
  }

  // errorText maps a relay/app HTTP error to a message for the AI.
  function errorText(status, body) {
    const e = (body && body.error) || '';
    const msg = (body && body.message) || '';
    if (status === 423 || e === 'paused') return 'Mpc is paused on the PC; ask the user to resume it.';
    if (status === 503 || e === 'device_offline') return 'The PC is offline (the Mpc app is not running or not connected).';
    if (status === 401) return 'The Mpc API key was rejected; the user must update it in the extension.';
    if (status === 404 && e === 'unknown_tool') return 'Unknown tool. ' + msg;
    if (msg) return msg;
    return `HTTP ${status}${e ? ' ' + e : ''}`;
  }

  function firstSentence(s) {
    const t = String(s || '').replace(/\s+/g, ' ').trim();
    const m = /^(.+?[.!?])(\s|$)/.exec(t);
    return (m ? m[1] : t).slice(0, 200);
  }

  function signature(tool) {
    const sc = tool.input_schema || {};
    const req = new Set(sc.required || []);
    const params = Object.keys(sc.properties || {}).map((p) => (req.has(p) ? p + '*' : p));
    return `${tool.name}(${params.join(', ')})`;
  }

  // buildInstructions is the message that teaches the AI the tools and the call format.
  // The fence is described in words: written out, it would render as a code block.
  function buildInstructions(tools) {
    const lines = tools.map((t) => `- ${signature(t)}: ${firstSentence(t.description)}`);
    return [
      'You can use tools on my Windows PC through the Mpc browser extension.',
      '',
      'To call a tool, reply with a fenced code block whose language is mpc (three backticks, the word mpc, a new line, the JSON, a new line, three backticks). The block holds exactly one JSON object:',
      `{"id": "c1", "tool": "<tool name>", "args": {<arguments>}}  (example only; the id "${EXAMPLE_ID}" is reserved and ignored)`,
      '',
      'Rules:',
      '- Give every call a new id: c1, c2, c3 and so on.',
      '- After your call block(s), stop and wait. The extension runs them and sends the results in the next message, each starting with [Mpc result <id> · <tool> · ok|error].',
      '- Never invent tool results, and never write a call block as an illustration.',
      '- Paths may use ~ for my home folder (for example ~/Desktop).',
      '- Answer me in the language I write in.',
      '',
      'Tools (* = required argument):',
      ...lines,
      '',
      'Reply "Mpc ready" if you understand.',
    ].join('\n');
  }

  const api = { parseMcpAddress, parseCall, formatResult, errorText, buildInstructions, EXAMPLE_ID };
  globalThis.MpcLib = api;
  if (typeof module !== 'undefined' && module.exports) module.exports = api;
})();
