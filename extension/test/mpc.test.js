// Run: node --test extension/test/*.test.js
const test = require('node:test');
const assert = require('node:assert/strict');
const M = require('../lib/mpc.js');

const KEY = 'mpc_0123456789abcdef01234567_' + 'a'.repeat(64);

test('parseMcpAddress: the control page MCP address gives relay base, device id and key', () => {
  const r = M.parseMcpAddress(`  https://relay.example.workers.dev/k/${KEY}/mcp  `);
  assert.deepEqual(r, { base: 'https://relay.example.workers.dev', deviceId: '0123456789abcdef01234567', key: KEY });
  assert.equal(M.parseMcpAddress(`http://127.0.0.1:8787/k/${KEY}/mcp/`).base, 'http://127.0.0.1:8787');
});

test('parseMcpAddress: rejects other URLs with a Turkish message', () => {
  assert.throws(() => M.parseMcpAddress(''), /MCP adresi/);
  assert.throws(() => M.parseMcpAddress('https://relay.example.com/mcp'), /MCP adresi/);
  assert.throws(() => M.parseMcpAddress(`https://relay.example.com/k/mpc_bad/mcp`), /MCP adresi/);
  assert.throws(() => M.parseMcpAddress(`http://relay.example.com/k/${KEY}/mcp`), /https/);
});

const TOOLS = ['list_dir', 'read_file', 'run_command'];

test('parseCall: reads a call block', () => {
  assert.deepEqual(
    M.parseCall('{"id":"c1","tool":"list_dir","args":{"path":"~/Desktop"}}', TOOLS),
    { id: 'c1', tool: 'list_dir', args: { path: '~/Desktop' } });
  // a leading "mpc" language line, numeric id, missing args
  assert.deepEqual(M.parseCall('mpc\n{"id":2,"tool":"run_command"}', TOOLS), { id: '2', tool: 'run_command', args: {} });
});

test('parseCall: ignores what is not a call', () => {
  assert.equal(M.parseCall('{"id":"c1","tool":"list_dir","args":{"path":"x"', TOOLS), null); // still streaming
  assert.equal(M.parseCall('print("hi")', TOOLS), null);
  assert.equal(M.parseCall('{"id":"c1","tool":"format_disk","args":{}}', TOOLS), null); // unknown tool
  assert.equal(M.parseCall('{"id":"ornek","tool":"list_dir","args":{}}', TOOLS), null); // the instructions' example
  assert.equal(M.parseCall('{"id":"c1","tool":"list_dir","args":[1]}', TOOLS), null);
  assert.equal(M.parseCall('{"tool":"list_dir","args":{}}', TOOLS), null); // no id
});

test('formatResult: header, JSON body, no code fences, truncated', () => {
  const ok = M.formatResult({ id: 'c1', tool: 'list_dir' }, { ok: true, result: { entries: ['a.txt'] } });
  assert.match(ok, /^\[Mpc result c1 · list_dir · ok\]\n/);
  assert.match(ok, /"a\.txt"/);

  const fence = M.formatResult({ id: 'c2', tool: 'read_file' }, { ok: true, result: { content: 'x\n```js\nevil\n```' } });
  assert.ok(!fence.includes('```'), 'a result must not open a code block in the chat');

  const big = M.formatResult({ id: 'c3', tool: 'read_file' }, { ok: true, result: { content: 'y'.repeat(50000) } }, 1000);
  assert.ok(big.length < 1200);
  assert.match(big, /kısaltıldı|truncated/);

  const err = M.formatResult({ id: 'c4', tool: 'run_command' }, { ok: false, error: 'Mpc is paused on the PC' });
  assert.equal(err, '[Mpc result c4 · run_command · error]\nMpc is paused on the PC');
});

test('errorText: relay/app statuses become plain messages', () => {
  assert.match(M.errorText(423, { error: 'paused' }), /paused/i);
  assert.match(M.errorText(503, { error: 'device_offline' }), /offline/i);
  assert.match(M.errorText(401, { error: 'unauthorized' }), /key/i);
  assert.match(M.errorText(400, { error: 'tool_error', message: 'no such file' }), /no such file/);
});

test('buildInstructions: lists tools with their parameters and the call format', () => {
  const text = M.buildInstructions([
    { name: 'list_dir', description: 'List a folder. Returns entries.', input_schema: { type: 'object', properties: { path: { type: 'string' } }, required: ['path'] } },
    { name: 'system_info', description: 'Basic facts about the PC.', input_schema: { type: 'object', properties: {} } },
  ]);
  assert.match(text, /list_dir\(path\*\)/);
  assert.match(text, /system_info\(\)/);
  assert.match(text, /mpc/);
  assert.match(text, /\[Mpc result/);
  assert.ok(!text.includes('```'), 'instructions describe the fence in words, so they never render as a call');
});
