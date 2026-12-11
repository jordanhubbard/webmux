import fs from 'node:fs';
import path from 'node:path';
import http from 'node:http';
import { spawnSync } from 'node:child_process';
import { setTimeout as sleep } from 'node:timers/promises';
import assert from 'node:assert/strict';
import { randomUUID, createHash } from 'node:crypto';
import { createRequire } from 'node:module';
import net from 'node:net';
const require = createRequire(new URL('../webmux/package.json', import.meta.url));
import type WebSocketType from '../webmux/node_modules/@types/ws/index.js';
const WebSocket = require('ws') as typeof WebSocketType;
type Tool = { type?: string; name: string; tools?: Tool[] };
type Goal = { threadId: string; createdAt: number; objective: string; status: string };
type Template = { command: string; args: string[]; enabled: boolean };
type Layer = { name: { type: string; file?: string; profile?: string | null }; disabledReason?: string | null; version: string; config: Record<string, unknown> & { mcp_servers: Record<string, Template> } };
type NativeResult = { thread: { id: string }; turn: { id: string }; goal: Goal; layers: Layer[]; isError?: boolean };
type NativeEvent = { id?: number; method?: string; error?: unknown; result: NativeResult; params?: { turn?: { id: string }; turnId?: string; item?: { type: string; status: string; error: unknown; result: { content: { text: string }[] } } } };
type TraceRow = { label: 'a' | 'b' | 'd'; pid: number; credential_sha256: string; method?: string; name?: string };
type Round = { marker: string; tool: string; turn_id: string };
type Control = { turn_id: string; refused: { server: string; error: string }[] };
type Receipt = { root: string; mode: string; native_version: string; binary_sha256: string; driver_node: string; real_model_requests: number; synthetic_turn_requests: number; scope: string;
 before?: Round[]; after?: Round[]; starts_before?: TraceRow[]; starts_after?: TraceRow[]; pending_call_before?: TraceRow; goal_before?: Goal; goal_after?: Goal; in_flight?: Round; goal_fixture_pause?: NativeResult; control_before?: Control; control_after?: Control; mcp_calls?: TraceRow[]; [key: string]: unknown };
// Opt-in native qualification. Never uses the operator's Codex home or provider.
// Usage: node scripts/qualify-scoped-mcp-refresh.mts <absolute-codex> <none|reload> <new-output-directory>
const [binaryArgument, action, outputArgument] = process.argv.slice(2);
assert(['darwin', 'linux'].includes(process.platform), 'Unix native daemon required');
assert(binaryArgument && path.isAbsolute(binaryArgument), 'Supply an absolute Codex executable');
assert(['none', 'reload'].includes(action) && outputArgument && path.isAbsolute(outputArgument), 'Supply none|reload and an absolute, new output directory');
const binary = fs.realpathSync(binaryArgument), version = spawnSync(binary, ['--version'], { encoding: 'utf8', timeout: 5000 });
assert.equal(version.status, 0);
assert(['codex-cli 0.174.0', 'codex-cli 0.177.0', 'codex-cli 0.177.1'].includes(version.stdout.trim()), 'Requalify the protocol for other versions');
fs.mkdirSync(outputArgument, { mode: 0o700 });
const output = fs.realpathSync(outputArgument), mode = 'shared-template-' + action, root = fs.realpathSync(fs.mkdtempSync('/tmp/wmmca-')), home = path.join(root, 'home'), codex = path.join(home, '.codex');
for (const dir of [home, codex, path.join(codex, 'app-server-daemon'), path.join(root, 'tmp')])
    fs.mkdirSync(dir, { recursive: true, mode: 0o700 });
const put = (p: string, v: unknown) => fs.writeFileSync(p, typeof v === 'string' ? v : JSON.stringify(v), { mode: 0o600 });
const events: NativeEvent[] = [], requests: { turn: string; names: string[]; body: unknown }[] = [], completed = new Set<string>();
let seq = 0;
let socket: WebSocketType | undefined, current: { label: string; marker: string; calls: number; control?: boolean; tool?: string } | undefined, provider: http.Server | undefined;
const receipt: Receipt = { root, mode, native_version: version.stdout.trim(), binary_sha256: createHash('sha256').update(fs.readFileSync(binary)).digest('hex'), driver_node: process.version, real_model_requests: 0, synthetic_turn_requests: 0, scope: 'Changed global MCP configuration; private loopback synthetic provider; actual native turns and MCP calls; no production home, keys, jobs or server config.' };
const trace = (name: string): TraceRow[] => fs.existsSync(path.join(root, name)) ? fs.readFileSync(path.join(root, name), 'utf8').trim().split('\n').filter(Boolean).map(x => JSON.parse(x)) : [];
const pending = new Map<number, { resolve: (value: NativeResult) => void; reject: (error: Error) => void }>();
const rpc = (method: string, params?: unknown): Promise<NativeResult> => new Promise((resolve, reject) => { const id = ++seq, timer = setTimeout(() => { pending.delete(id); reject(new Error('RPC timeout ' + method)); }, 20000); pending.set(id, { resolve: v => { clearTimeout(timer); resolve(v); }, reject: e => { clearTimeout(timer); reject(e); } }); assert(socket); socket.send(JSON.stringify({ id, method, ...(params === undefined ? {} : { params }) })); });
async function until(fn: () => boolean, label: string, seconds = 30) { const end = Date.now() + seconds * 1000; while (Date.now() < end) {
    if (fn())
        return;
    await sleep(40);
} throw new Error('Deadline ' + label); }
const fixture = path.join(root, 'mcp.mjs');
put(path.join(root, 'version'), '1');
put(fixture, `import fs from 'node:fs';import readline from 'node:readline';import {createHash} from 'node:crypto';const root=process.env.FIXTURE_ROOT,label=process.env.FIXTURE_LABEL,credential=createHash('sha256').update(process.env.FIXTURE_PRIVATE_GRANT??'MISSING').digest('hex');const log=(file,row)=>fs.appendFileSync(root+'/'+file,JSON.stringify({...row,label,credential_sha256:credential,pid:process.pid,at:Date.now()})+String.fromCharCode(10));log('starts.jsonl',{});let notified=false;setInterval(()=>{if(label==='a'&&!notified&&fs.existsSync(root+'/notify')){notified=true;log('notifications.jsonl',{});process.stdout.write(JSON.stringify({jsonrpc:'2.0',method:'notifications/tools/list_changed'})+String.fromCharCode(10));}},100);const io=readline.createInterface({input:process.stdin});for await(const line of io){const q=JSON.parse(line);if(!('id' in q))continue;log('mcp-requests.jsonl',{method:q.method,name:q.params?.name});let result;if(q.method==='initialize')result={protocolVersion:q.params.protocolVersion,capabilities:{tools:{listChanged:true}},serverInfo:{name:'isolated-'+label,version:'1'}};else if(q.method==='tools/list')result={tools:[{name:label+'_v'+fs.readFileSync(root+'/version','utf8'),description:'Read-only qualification metadata',inputSchema:{type:'object',properties:{}},annotations:{readOnlyHint:true,idempotentHint:true}}]};else if(q.method==='tools/call'){while(label==='a'&&fs.existsSync(root+'/hold-tool'))await new Promise(r=>setTimeout(r,40));log('tool-completed.jsonl',{name:q.params.name});result={content:[{type:'text',text:JSON.stringify({label,pid:process.pid,called:q.params.name,credential_sha256:credential})}]};}else if(q.method==='ping')result={};else {process.stdout.write(JSON.stringify({jsonrpc:'2.0',id:q.id,error:{code:-32601,message:'fixture metadata only'}})+String.fromCharCode(10));continue;}process.stdout.write(JSON.stringify({jsonrpc:'2.0',id:q.id,result})+String.fromCharCode(10));}`);
const serverFor = (label: string) => label === 'd' ? 'fixture_unrelated' : 'fixture_shared';
const env = { HOME: home, CODEX_HOME: codex, PATH: process.env.PATH, TMPDIR: path.join(root, 'tmp'), USER: process.env.USER, LANG: 'en_US.UTF-8' };
function sse(response: http.ServerResponse, item: unknown) { const id = 'resp_' + requests.length; const rows = [{ type: 'response.created', response: { id } }, { type: 'response.output_item.done', item }, { type: 'response.completed', response: { id, usage: { input_tokens: 17, input_tokens_details: null, output_tokens: 3, output_tokens_details: null, total_tokens: 20 } } }]; response.writeHead(200, { 'content-type': 'text/event-stream', connection: 'close' }); response.end(rows.map(e => 'event: ' + e.type + '\ndata: ' + JSON.stringify(e) + '\n\n').join('')); }
function names(tools: Tool[] | undefined): string[] { const out: string[] = []; for (const t of tools ?? []) {
    if (t.type === 'function')
        out.push(t.name);
    if (t.tools)
        out.push(...names(t.tools).map(n => t.name + '.' + n));
} return out; }
try {
    provider = http.createServer(async (req, res) => {
        if (req.method === 'GET' && req.url === '/v1/models') {
            res.writeHead(200, { 'content-type': 'application/json' });
            return res.end('{"object":"list","data":[]}');
        }
        if (req.method !== 'POST' || req.url !== '/v1/responses') {
            res.writeHead(404);
            return res.end();
        }
        try {
            const chunks = [];
            let size = 0;
            for await (const b of req) {
                size += b.length;
                assert(size < 4 * 1024 * 1024);
                chunks.push(b);
            }
            const body: { tools?: Tool[] } = JSON.parse(Buffer.concat(chunks).toString());
            assert(current, 'Unexpected synthetic inference');
            current.calls++;
            assert(current.calls <= 2, 'Unexpected extra native inference');
            requests.push({ turn: current.marker, names: names(body.tools), body });
            put(path.join(root, 'synthetic-requests.json'), requests);
            if (current.control) {
                assert(!names(body.tools).some(n => n.includes('mcp__fixture_')), 'Disabled template leaked native model tools');
                sse(res, { type: 'message', id: 'msg_' + requests.length, role: 'assistant', content: [{ type: 'output_text', text: 'No coordination tools available in this conversation.' }] });
            }
            else if (current.calls === 1) {
                const label = current.label;
                const tool = names(body.tools).find(n => n.includes(serverFor(label)) && n.includes(label + '_v'));
                assert(tool, 'Expected enrolled MCP tool in actual native model request');
                current.tool = tool;
                sse(res, { type: 'function_call', id: 'fc_' + requests.length, call_id: 'call_' + requests.length, name: tool.split('.').at(-1), namespace: tool.split('.').slice(0, -1).join('.'), arguments: '{}' });
            }
            else
                sse(res, { type: 'message', id: 'msg_' + requests.length, role: 'assistant', content: [{ type: 'output_text', text: 'Synthetic metadata fixture done.' }] });
        }
        catch (e) {
            receipt.provider_error = e instanceof Error ? e.message : String(e);
            res.writeHead(500);
            res.end('Synthetic fixture refused');
        }
    });
    provider.listen(0, '127.0.0.1');
    const listeningProvider = provider;
    await new Promise(r => listeningProvider.once('listening', r));
    const address = provider.address(); assert(address && typeof address !== 'string');
    const port = address.port;
    put(path.join(codex, 'config.toml'), `model = "gpt-5.2"\nmodel_provider = "fixture_mock"\napproval_policy = "never"\nsandbox_mode = "read-only"\ncli_auth_credentials_store = "file"\ncheck_for_update_on_startup = false\n[model_providers.fixture_mock]\nname = "Private MCP qualification"\nbase_url = "http://127.0.0.1:${port}/v1"\nwire_api = "responses"\nrequires_openai_auth = false\nrequest_max_retries = 0\nstream_max_retries = 0\n[features]\nplugins = false\nremote_plugin = false\nenable_mcp_apps = false\ntool_suggest = false\nrecommended_plugins = false\n[analytics]\nenabled = false\n`);
    put(path.join(codex, 'app-server-daemon/settings.json'), { remoteControlEnabled: false, featureOverrides: {}, shutdownGraceSeconds: 1, updater: { autoUpdateEnabled: false, updateIntervalMinutes: 60 } });
    const started = spawnSync(binary, ['app-server', 'daemon', 'start'], { env, cwd: root, encoding: 'utf8', timeout: 60000 });
    put(path.join(root, 'daemon-start.json'), { status: started.status, stdout: started.stdout, stderr: started.stderr });
    assert.equal(started.status, 0);
    socket = new WebSocket('ws+unix://' + path.join(codex, 'app-server-control/app-server-control.sock') + ':/rpc');
    const connected = socket;
    await new Promise((r, j) => { connected.once('open', r); connected.once('error', j); });
    connected.on('message', raw => { const m: NativeEvent = JSON.parse(raw.toString()), p = m.id === undefined ? undefined : pending.get(m.id); if (p && !m.method) {
        assert(m.id !== undefined); pending.delete(m.id);
        m.error ? p.reject(new Error(JSON.stringify(m.error))) : p.resolve(m.result);
    }
    else {
        events.push(m);
        if (m.method === 'turn/completed')
            completed.add(m.params!.turn!.id);
        if (m.method && m.id !== undefined)
            connected.send(JSON.stringify({ id: m.id, error: { code: -32601, message: 'No interactive fixture approvals' } }));
    } });
    await rpc('initialize', { clientInfo: { name: 'webmux-active-mcp-fixture', version: '1' }, capabilities: { experimentalApi: true } });
    socket.send(JSON.stringify({ method: 'initialized' }));
    const replacement = path.join(root, 'mcp-next.mjs');
    fs.copyFileSync(fixture, replacement);
    const grants = { a: 'fixture-private-' + randomUUID(), b: 'fixture-private-' + randomUUID(), d: 'fixture-private-' + randomUUID() };
    const configFile = path.join(codex, 'config.toml');
    async function readUserConfig() {
        const result = await rpc('config/read', { includeLayers: true });
        const layers = result.layers.filter(layer => layer.name.type === 'user' && layer.name.file === configFile && !layer.name.profile && !layer.disabledReason);
        assert.equal(layers.length, 1, 'Expected one writable private user layer');
        assert.equal(typeof layers[0].version, 'string');
        return layers[0];
    }
    const originalConfig = await readUserConfig();
    const template = { command: process.execPath, args: [fixture], enabled: false };
    await rpc('config/batchWrite', { filePath: configFile, expectedVersion: originalConfig.version, reloadUserConfig: false, edits: ['shared', 'unrelated'].map(label => ({ keyPath: 'mcp_servers.fixture_' + label, mergeStrategy: 'replace', value: template })) });
    const installedConfig = await readUserConfig();
    assert.notEqual(installedConfig.version, originalConfig.version);
    assert.deepEqual(installedConfig.config.mcp_servers.fixture_shared, template);
    assert.deepEqual(installedConfig.config.mcp_servers.fixture_unrelated, template);
    receipt.version_checked_install = true;
    const threads: Record<string, string> = {};
    for (const label of ['a', 'b', 'd'] as const) {
        const dir = path.join(root, label);
        fs.mkdirSync(dir, { mode: 0o700 });
        const r = await rpc('thread/start', { cwd: dir, config: { ['mcp_servers.' + serverFor(label) + '.enabled']: true, ['mcp_servers.' + serverFor(label) + '.env']: { FIXTURE_ROOT: root, FIXTURE_LABEL: label, FIXTURE_PRIVATE_GRANT: grants[label] } } });
        threads[label] = r.thread.id;
    }
    const controlDirectory = path.join(root, 'c');
    fs.mkdirSync(controlDirectory, { mode: 0o700 });
    threads.c = (await rpc('thread/start', { cwd: controlDirectory })).thread.id;
    receipt.threads = threads;
    for (const grant of Object.values(grants))
        assert(!fs.readFileSync(path.join(codex, 'config.toml'), 'utf8').includes(grant), 'Private grant entered shared configuration');
    async function round(label: string, number: number): Promise<Round> { current = { label, marker: label + ':' + number, calls: 0 }; const r = await rpc('turn/start', { threadId: threads[label], input: [{ type: 'text', text: 'Private synthetic MCP metadata fixture ' + current.marker }] }); receipt.synthetic_turn_requests++; await until(() => completed.has(r.turn.id), 'native MCP completion ' + current.marker); assert.equal(current.calls, 2); assert(current.tool); const out = { marker: current.marker, tool: current.tool, turn_id: r.turn.id }; assert(trace('mcp-requests.jsonl').some(x => x.label === label && x.method === 'tools/call' && typeof x.name === 'string' && out.tool.endsWith(x.name)), 'Actual MCP call must reach server'); current = undefined; return out; }
    async function control(number: number): Promise<Control> {
        current = { label: 'c', marker: 'c:' + number, calls: 0, control: true };
        const r = await rpc('turn/start', { threadId: threads.c, input: [{ type: 'text', text: 'Private no-grant native tool exposure control.' }] });
        receipt.synthetic_turn_requests++;
        await until(() => completed.has(r.turn.id), 'no-grant turn');
        assert.equal(current.calls, 1);
        current = undefined;
        const refused = [];
        for (const label of ['a', 'd']) {
            let denied;
            try {
                const value = await rpc('mcpServer/tool/call', { threadId: threads.c, server: serverFor(label), tool: label + '_v1', arguments: {} });
                assert.equal(value.isError, true, 'No-grant conversation obtained a tool response');
                denied = 'tool-error';
            }
            catch (e) {
                denied = e instanceof Error ? e.message : String(e);
            }
            assert(denied && !denied.includes('obtained a tool response'));
            refused.push({ server: label, error: denied });
        }
        return { turn_id: r.turn.id, refused };
    }
    receipt.control_before = await control(1);
    receipt.before = [await round('a', 1), await round('b', 1), await round('d', 1)];
    receipt.starts_before = trace('starts.jsonl');
    put(path.join(root, 'version'), '2');
    const beforeUpdate = fs.readFileSync(configFile);
    const edit = { keyPath: 'mcp_servers.fixture_shared.args', mergeStrategy: 'replace', value: [replacement] };
    let staleRefusal;
    try { await rpc('config/batchWrite', { filePath: configFile, expectedVersion: originalConfig.version, reloadUserConfig: false, edits: [edit] }); }
    catch (e) { staleRefusal = e instanceof Error ? e.message : String(e); }
    assert(staleRefusal && /version/i.test(staleRefusal), 'Stale configuration write must be refused');
    assert.deepEqual(fs.readFileSync(configFile), beforeUpdate, 'Refused write mutated configuration');
    await rpc('config/batchWrite', { filePath: configFile, expectedVersion: installedConfig.version, reloadUserConfig: false, edits: [edit] });
    const updatedConfig = await readUserConfig();
    assert.deepEqual(updatedConfig.config.mcp_servers.fixture_shared, { ...template, args: [replacement] });
    assert.deepEqual(updatedConfig.config.mcp_servers.fixture_unrelated, template);
    assert.deepEqual({ ...updatedConfig.config, mcp_servers: undefined }, { ...installedConfig.config, mcp_servers: undefined }, 'Other owner configuration changed');
    receipt.stale_write_refused_without_mutation = true;
    receipt.version_checked_update_readback = true;
    put(path.join(root, 'hold-tool'), 'pending');
    const inFlight = round('a', 2);
    await until(() => trace('mcp-requests.jsonl').filter(x => x.label === 'a' && x.method === 'tools/call').length === 2, 'pending scoped MCP call');
    receipt.pending_call_before = trace('mcp-requests.jsonl').filter(x => x.label === 'a' && x.method === 'tools/call').at(-1);
    receipt.goal_before = (await rpc('thread/goal/set', { threadId: threads.a, objective: 'Preserve this original private goal across scoped MCP refresh.', status: 'active', origin: 'user' })).goal;
    assert.equal(receipt.goal_before.status, 'active');
    if (mode === 'shared-template-reload')
        receipt.reload = await rpc('config/mcpServer/reload');
    receipt.goal_after = (await rpc('thread/goal/get', { threadId: threads.a })).goal;
    for (const key of ['threadId', 'createdAt', 'objective', 'status'] as const)
        assert.deepEqual(receipt.goal_after[key], receipt.goal_before[key]);
    receipt.goal_fixture_pause = await rpc('thread/goal/set', { threadId: threads.a, objective: receipt.goal_before.objective, status: 'paused', origin: 'user' });
    assert.equal(receipt.goal_fixture_pause.goal.createdAt, receipt.goal_before.createdAt);
    await sleep(500);
    fs.unlinkSync(path.join(root, 'hold-tool'));
    receipt.in_flight = await inFlight;
    receipt.completed_tools = trace('tool-completed.jsonl');
    await sleep(500);
    receipt.after = [await round('a', 3), await round('b', 2), await round('d', 2)];
    receipt.control_after = await control(2);
    receipt.starts_after = trace('starts.jsonl');
    receipt.mcp_calls = trace('mcp-requests.jsonl').filter(x => x.method === 'tools/call');
    receipt.notifications = trace('notifications.jsonl');
    for (const grant of Object.values(grants))
        assert(!fs.readFileSync(path.join(codex, 'config.toml'), 'utf8').includes(grant));
    receipt.private_grants_preserved = trace('starts.jsonl').every(x => x.credential_sha256 === createHash('sha256').update(grants[x.label]).digest('hex'));
    assert(receipt.private_grants_preserved);
    receipt.scoped_tools_updated = receipt.after[0].tool.includes('a_v2') && receipt.after[1].tool.includes('b_v2') && receipt.after[2].tool.includes('d_v1');
    const expected = mode === 'shared-template-reload' ? '2' : '1';
    for (let i = 0; i < 2; i++)
        assert(receipt.after[i].tool.includes(['a', 'b'][i] + '_v' + expected));
    assert(receipt.after[2].tool.includes('d_v1'));
    const ds = receipt.starts_after.filter(x => x.label === 'd');
    assert.equal(ds.length, 1, 'Unrelated server restarted');
    for (const label of ['a', 'b']) {
        const ls: TraceRow[] = receipt.starts_after.filter(x => x.label === label);
        assert.equal(ls.length, mode === 'shared-template-reload' ? 2 : 1, 'Shared server generation count');
    }
    for (const phase of ['before', 'after'] as const) {
        for (const row of receipt[phase]!) {
            const req = requests.find(x => x.turn === row.marker);
            assert(req); const label = row.marker[0];
            assert(req.names.filter(n => n.includes('mcp__fixture_')).every(n => n.includes(label + '_v')), 'Other conversation grant/tool leaked');
        }
    }
    const completedA = trace('tool-completed.jsonl').filter(x => x.label === 'a' && x.name === 'a_v1');
    assert.equal(completedA.length, mode === 'shared-template-reload' ? 2 : 3);
    assert.equal(completedA.filter(x => x.pid === receipt.pending_call_before!.pid).length, completedA.length);
    const held = events.filter(e => e.params?.turnId === receipt.in_flight!.turn_id && e.params?.item?.type === 'mcpToolCall');
    assert.deepEqual(held.map(e => e.method), ['item/started', 'item/completed']);
    const heldItem = held[1].params?.item; assert(heldItem);
    assert.equal(heldItem.status, 'completed');
    assert.equal(heldItem.error, null);
    const content = JSON.parse(heldItem.result.content[0].text);
    assert.equal(content.pid, receipt.pending_call_before!.pid);
    assert.equal(content.credential_sha256, receipt.pending_call_before!.credential_sha256);
    const denials = [...receipt.control_before.refused, ...receipt.control_after.refused];
    assert.equal(denials.length, 4);
    assert(denials.every(x => x.error.toLowerCase().includes('unknown mcp server')));
    assert.equal(receipt.synthetic_turn_requests, 9);
    assert.equal(receipt.mcp_calls.length, 7);
    receipt.passed = true;
}
catch (e) {
    receipt.passed = false;
    receipt.error = e instanceof Error ? e.message : String(e);
}
finally {
    current = undefined;
    socket?.close();
    const stopped = spawnSync(binary, ['app-server', 'daemon', 'stop'], { env, cwd: root, encoding: 'utf8', timeout: 20000 });
    receipt.stop_status = stopped.status;
    try {
        assert.equal(stopped.status, 0, 'Native fixture daemon did not stop');
        await until(() => trace('starts.jsonl').every(child => { const live = spawnSync('ps', ['-p', String(child.pid), '-o', 'command='], { encoding: 'utf8', timeout: 2000 }); return live.status !== 0 || !live.stdout.includes(root); }), 'fixture MCP children exit', 5);
        const accepts = await new Promise(resolve => { const probe = net.createConnection(path.join(codex, 'app-server-control/app-server-control.sock')); probe.setTimeout(1000); probe.once('connect', () => { probe.destroy(); resolve(true); }); probe.once('error', () => resolve(false)); probe.once('timeout', () => { probe.destroy(); resolve(true); }); });
        assert.equal(accepts, false, 'Native fixture listener remains open');
        receipt.cleanup_verified = true;
    }
    catch (e) {
        receipt.passed = false;
        receipt.cleanup_error = e instanceof Error ? e.message : String(e);
    }
    provider?.closeAllConnections();
    if (provider)
        await new Promise<void>(r => provider!.close(() => r()));
    put(path.join(root, 'native-events.json'), events);
    put(path.join(output, 'active-' + mode + '.json'), receipt);
    console.log(JSON.stringify({ root, mode, passed: receipt.passed, error: receipt.error, provider_error: receipt.provider_error, stop_status: receipt.stop_status, before: receipt.before, after: receipt.after, scoped_tools_updated: receipt.scoped_tools_updated, starts_before: receipt.starts_before, starts_after: receipt.starts_after, cleanup_verified: receipt.cleanup_verified, cleanup_error: receipt.cleanup_error }));
    if (!receipt.passed)
        process.exitCode = 1;
}
