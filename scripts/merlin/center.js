(() => {
"use strict";
const el = id => document.getElementById(id);
const nav = document.querySelector("nav");
const utf = new TextEncoder(), decode = bytes => new TextDecoder("utf-8", {fatal:true}).decode(bytes);
const check = value => { if (!value) throw new Error(); };
const encode = bytes => btoa(String.fromCharCode(...new Uint8Array(bytes))).replaceAll("+","-").replaceAll("/","_").replace(/=+$/, "");
function unpack(text) {
check(/^[\w-]+$/.test(text));
return Uint8Array.from(atob(text.replaceAll("-","+").replaceAll("_","/")), x => x.charCodeAt(0));
}

let key, pending, state, waiting, timer, active, screen;
const origin = location.origin;
const invitation = "/user/routepanel-enroll.asp";
const missing = Symbol(), locked = Symbol();
// Until an authenticated call succeeds, keep the browser's public point
// and the invitation digest so a retry can use the same non-extractable key.
async function pairingKey(candidate, confirmed) {
const db = await new Promise((resolve, reject) => {
const req = indexedDB.open("routepanel-center-v1", 1);
req.onupgradeneeded = () => req.result.createObjectStore("device");
req.onsuccess = () => resolve(req.result);
req.onerror = req.onblocked = reject;
});
try {
const saved = await new Promise((resolve,reject) => {
const tx = db.transaction("device", candidate || confirmed ? "readwrite" : "readonly");
const store = tx.objectStore("device");
const read = store.get("key");
let value;
read.onsuccess = () => {
value = read.result;
// Serialize competing tabs. A late retry cannot overwrite an owner.
if (candidate && (!value || value.point && value.digest !== candidate.digest)) value = candidate;
if (confirmed && value?.point === confirmed) value = value.key;
if (value !== read.result) store.put(value, "key");
};
tx.oncomplete = () => resolve(value);
tx.onabort = tx.onerror = reject;
});
pending = saved?.point;
key = pending ? saved.key : saved;
} finally { db.close(); }
}

async function request(path, limit, init = {}) {
const r = await fetch(path, {mode:"same-origin",credentials:"same-origin",redirect:"error",
cache:"no-store",signal:active.signal,...init});
if (path === invitation && r.status === 404) throw missing;
check(r.ok && r.body);
const stream = r.body.getReader(), decoder = new TextDecoder("utf-8",{fatal:true});
let size = 0, text = "";
try {
for (;;) {
const {done,value} = await stream.read();
if (done) break;
size += value.length;
check(size <= limit);
text += decoder.decode(value,{stream:true});
}
return text+decoder.decode();
} finally { await stream.cancel(); }
}

// Some firmware responds to an expired login with HTML and status 200.
async function checkPage() {
const text = await request("/Module_routepanel.asp", 65536);
check(text.startsWith("<!doctype html>") && text.includes(document.querySelector("meta[name=routepanel]").outerHTML)
&& text.includes(document.querySelector("meta[http-equiv]").content));
}

async function rpc(verb, packet) {
const id = crypto.getRandomValues(new Uint32Array(1))[0] % 90000000 + 10000000;
check(packet.length <= 16384 && /^[\w.-]+$/.test(packet));
const post = new AbortController();
const stop = () => post.abort();
active.signal.throwIfAborted();
active.signal.addEventListener("abort",stop,{once:true});
const deadline = setTimeout(stop,3000);
let text;
try {
text = await request("/_api/", 32768, {method:"POST",signal:post.signal,headers:{"Content-Type":"application/json"},
body:JSON.stringify({id,method:"routepanel_center.sh",params:[verb,packet],fields:{}})});
} catch (error) {
if (!post.signal.aborted || active.signal.aborted || document.hidden) throw error;
// The router may already have committed the operation. Never resend it.
note("正在向软件中心核对本次请求的结果…","busy");
await checkPage();
text = await request("/_result/"+id, 32768);
} finally {
clearTimeout(deadline);
active.signal.removeEventListener("abort",stop);
}
const result = JSON.parse(text);
check(!result.error && (result.id == null || String(result.id) === String(id)));
if (verb === "call" && result.result === "rp2.locked") throw locked;
check(typeof result.result === "string" && /^rp2\.[\w-]+$/.test(result.result) && result.result !== "rp2.locked");
return result.result.slice(4);
}

async function encrypt(binding, plain) {
const iv = crypto.getRandomValues(new Uint8Array(12));
const data = await crypto.subtle.encrypt({name:"AES-GCM",iv,additionalData:utf.encode(binding)}, key, utf.encode(plain));
return encode([...iv,...new Uint8Array(data)]);
}
async function submit(verb, packet) {
const reply = unpack(await rpc(verb, packet));
check(reply.length > 28);
const plain = await crypto.subtle.decrypt({name:"AES-GCM",iv:reply.slice(0,12),
additionalData:utf.encode("reply:"+packet)}, key, reply.slice(12));
return decode(plain);
}
async function pair() {
const grant = unpack(await request(invitation, 256));
check(grant.length === 97);
const algo = {name:"ECDH",namedCurve:"P-256"};
const peer = await crypto.subtle.importKey("raw",grant.slice(0,65),algo,false,[]);
const local = await crypto.subtle.generateKey(algo,false,["deriveBits"]);
const shared = await crypto.subtle.deriveBits({name:"ECDH",public:peer},local.privateKey,256);
const seed = await crypto.subtle.importKey("raw",shared,"HKDF",false,["deriveKey"]);
const session = await crypto.subtle.deriveKey({name:"HKDF",hash:"SHA-256",salt:grant.slice(65),
info:utf.encode("routepanel/center/v1")},seed,{name:"AES-GCM",length:256},false,["encrypt","decrypt"]);
const pub = await crypto.subtle.exportKey("raw",local.publicKey);
await pairingKey({key:session,point:encode(pub),digest:encode(await crypto.subtle.digest("SHA-256",grant))});
check(key && !key.extractable);
if (pending) check(await submit("pair",pending+"."+await encrypt("enroll",origin)) === "paired");
}

const messages = {
preview:"已核对候选配置。确认前不会切换出口。", applied:"已保存订阅，已核对新版本正在运行。",
started:"路由器本机代理已启动。", stopped:"代理已停止，订阅仍保存在路由器上。",
incomplete:"上次传输未完成，尚未应用。请重新粘贴或选择文件。",
source_failed:"无法读取订阅或配置。请检查地址、网络和内容格式。",
feed_address:"订阅地址或指向不受支持。请检查地址格式、公网域名或 IPv4、端口和路径。",
feed_connect:"无法连接订阅服务或解析域名。请检查路由器网络后重试。",
feed_certificate:"订阅服务的 HTTPS 证书未通过校验。请检查服务商证书或改用受信任的 HTTPS 地址。",
feed_redirect:"订阅服务返回了跳转，路由器没有跟随。请改用跳转后的最终订阅地址。",
feed_denied:"订阅服务拒绝了本次读取。请检查订阅是否仍然有效，或联系服务商核对访问权限。",
feed_status:"订阅服务返回了非预期状态。请稍后重试，或核对订阅地址是否仍然有效。",
feed_size:"订阅内容超过 256 KiB 上限。请精简节点或更换订阅。",
feed_incomplete:"订阅响应不完整或校验不一致。请稍后重试，并避免在传输中断时切换。",
feed_encoding:"订阅响应的压缩编码不受支持或内容已损坏。请检查订阅服务返回的格式。",
feed_usage:"订阅服务返回的用量或到期信息无法识别。请稍后重试或联系服务商。",
feed_expired:"订阅已过期。请续订或更换订阅，并检查路由器时间后重试。",
feed_format:"订阅正文无法识别为节点配置。请确认返回 Clash/Mihomo YAML、Base64 或受支持的节点列表。",
feed_nodes:"订阅中没有当前支持的节点。请检查节点类型和传输参数，或更换订阅。",
engine_failed:"内核准备失败。请检查路由器可用内存和下载连接，稍后重试。",
node_failed:"无法解析所选节点，请尝试其他节点。", unsupported:"当前节点参数暂不支持，请选其他节点。",
check_failed:"内核未通过配置校验，请更换节点。", expired:"预览已过期，请重新预览。",
restored:"新配置未生效，已恢复上一个版本。", canceled:"已放弃本次预览。",
unchanged:"该节点与正在使用的配置相同，未保存更改。可以选择其他节点。",
start_first:"请先启动已保存的代理，再预览更新。", save_failed:"订阅未保存，请检查路由器存储。",
conflict:"状态已变化，请重新核对。", exited:"代理进程已退出，请先停止服务再启动。",
recovered:"已恢复读回的版本。", busy:"已有操作正在进行，请重新核对状态。", unknown:"结果未确认。请重新核对状态，避免重复提交。",
router_rejected:"路由配置未通过校验。",
router_source:"来源不符合要求。",
router_node:"节点内容不符合要求。",
router_pool:"节点池不符合要求：空池、未知来源、重名、探测间隔或 include-all。",
router_group:"策略组不符合要求：未知引用、重名或成环。",
router_provider:"规则集不符合要求。",
router_rule:"规则不符合要求。",
router_fallback:"兜底目标不符合要求。",
router_dns:"DNS 设置不符合要求。",
router_listen:"监听设置不符合要求。",
http_denied:"明文 HTTP 需同时允许明文并同意本次读取。",
network_unavailable:"路由器网络尚未接线。没有改成直连。请核对已确认配置。",
network_failed:"路由网络未能套用。没有改成直连。请核对已确认配置。",
repeat:"这次确认已提交。请重新预览。"
};
function note(text, kind = "") {
el("note").textContent = text || "";
el("note").className = kind;
el("note").hidden = !text;
}
function show(id, title, intro) {
screen = id;
for (const name of ["enroll","overview","edit","review","recovery","router","routeReview"]) el(name).hidden = id !== name;
nav.hidden = !state?.Known || !!state?.Preview || !!waiting;
const current = id === "overview" ? "home" : id === "router" || id === "routeReview" ? "route" : id === "edit" || id === "review" ? "subs" : "";
for (const b of ["home","subs","route"]) {
if (b === current) el(b).setAttribute("aria-current","page");
else el(b).removeAttribute("aria-current");
}
el("heading").textContent = title;
el("intro").textContent = intro;
clearInput();
}
function badge(text,on = false) {
el("badge").textContent = text;
el("badge").classList.toggle("on",on);
}
const node = (i,protocol) => "节点 "+String(i+1).padStart(2,"0")+" · "+protocol.toUpperCase();
const method = v => v.Local ? "重新导入" : v.HTTP ? "手动更新 · HTTP" : "手动更新";
const sourceName = v => v.Local ? "本地导入" : "家庭订阅";
function edit() {
show("edit", state.Revision ? "订阅管理" : "添加订阅", "由路由器读取订阅或配置。预览后选择一个节点，再确认是否启用。");
el("existing").hidden = !state.Revision;
el("label").textContent = state.Revision ? "更换链接、节点或配置" : "订阅链接、节点或配置";
el("source").textContent = state.Router ? "路由器模式" : sourceName(state);
el("details").textContent = state.Router ? rows(state.Router.Sources).length+" 个来源 · 路由器模式" :
state.Revision ? state.Count+" 个候选 · "+node(state.Selected,state.Protocol) : "";
el("loopHint").hidden = !state.Router;
el("refresh").disabled = el("preview").disabled = !!state.Revision && !state.Running;
if (el("preview").disabled) note(messages.start_first,"warn");
}
function overview() {
const router = state.Router;
show("overview","网络总览", router ? "查看路由器模式。未接线时不会接管家庭终端。" : "查看路由器本机代理的运行状态和当前出口。");
el("liveTitle").textContent = router ? "路由器模式" : "路由器本机代理";
el("routerCard").hidden = !router;
el("routeEdit").hidden = !router;
if (router) {
const info = parts(router);
const rev = ints(state.Revision,0,1e9) ? state.Revision : "—";
el("live").textContent = state.Running ? "内核运行中" : "内核已停止";
el("local").textContent = router.Applied===true ? "已记录套用。" : "未接管，没有改成直连。";
el("saved").textContent = "路由器模式 · 版本 "+rev;
el("method").textContent = info.boot;
el("active").textContent = info.sources;
el("lan").textContent = info.applied;
el("routerRev").textContent = "版本 "+rev;
el("routerSources").textContent = info.sources;
el("routerPools").textContent = info.pools;
el("routerRules").textContent = info.rules;
el("routerDNS").textContent = info.dns;
el("routerListen").textContent = info.listen;
el("routerBoot").textContent = info.boot;
el("routerApplied").textContent = info.applied;
} else {
el("live").textContent = state.Running ? "运行中" : "已停止";
el("local").textContent = state.Running ? "127.0.0.1 · 28741　仅路由器本机可用" : "未开启转发，家庭终端保持原有网络设置。";
el("saved").textContent = state.Revision ? sourceName(state)+" · 版本 "+state.Revision : "未添加";
el("method").textContent = state.Revision ? method(state) : "未设置";
el("active").textContent = state.Revision ? node(state.Selected,state.Protocol) : "未选择";
el("lan").textContent = "未接管";
}
el("toggle").textContent = state.Ready ? (state.Running ? "停止服务" : "关闭内核") : state.Revision ? "启动服务" : "添加订阅";
el("manage").hidden = !state.Ready && !state.Revision;
el("rollback").hidden = !state.Rollback;
}
function review(v) {
show("review",v.Rollback ? "回退预览" : "订阅预览", v.Rollback ?
"使用上一次保存的出口恢复服务，不会重新获取订阅。确认后将生成新版本。" :
"只会应用所选的一个节点。预览到期后需要重新检查。");
el("reviewSource").textContent = sourceName(v);
el("nextMethod").textContent = method(v);
el("previous").textContent = state.Revision ? node(state.Selected,state.Protocol) : "未选择";
el("count").textContent = v.Protocols.length+" 个"+(v.Excluded ? " · 已跳过 "+v.Excluded+" 个" : "");
el("nodes").replaceChildren(...v.Protocols.map((p,i) => new Option(node(v.Rollback ? v.Index : i,p),String(i))));
el("nodes").selectedIndex = v.Rollback ? 0 : v.Index;
el("nodes").disabled = v.Rollback;
el("risk").textContent = v.Risk ? "该节点跳过证书校验或未启用传输 TLS，连接可能被监听或篡改。确认即表示你已知晓风险。" : "";
el("risk").hidden = !v.Risk;
el("verification").textContent = v.Checked ? "配置已通过校验。尚未验证上游连通性。" : "所选节点未通过预览，暂时不能应用。";
el("apply").disabled = !v.Checked;
el("apply").textContent = v.Rollback ? "确认回退" : state.Running ? "确认切换" : "确认并启动";
}

function uncertain(text, retryPair = false) {
state = waiting = null;
badge("待核对");
show(retryPair ? "enroll" : "", "待核对", retryPair ?
"本次核对未通过。若安装邀请仍有效，可手动重试配对。" : "请确认路由器仍已登录，再读取当前状态。");
note(text || messages.unknown,"warn");
el("read").hidden = false;
}
function render(v) {
if (waiting && waiting !== v.Operation) return uncertain(held(v.Code, messages[v.Code]));
if (v.Code === "working") {
waiting = v.Operation;
badge("处理中");
show("","正在处理","首次准备内核可能需要几分钟。请勿重复提交。");
note("正在等待路由器返回结果…","busy");
el("read").hidden = true;
timer = setTimeout(() => run("status"), 2000);
return;
}
waiting = null;
if (v.Code === "recovery" && v.Recovery) {
state = v;
badge("等待恢复");
show("recovery","中断后恢复","上一次保存被中断。路由器已停止代理，请核对以下内容。");
note("恢复前不能更改订阅或启动其他版本。","warn");
el("recoverText").textContent = v.Revision ?
"读回版本 "+v.Revision+"，"+node(v.Selected,v.Protocol)+"。确认后将启动这个版本的本机代理。" :
"路由器未保存首个版本。确认后将清除中断标记，不会转发流量。";
el("read").hidden = false;
return;
}
if (!v.Known) return uncertain(held(v.Code, messages[v.Code]));
state = v;
el("read").hidden = false;
const routerFace = !!(v.Router && !(v.Preview && Array.isArray(v.Preview.Protocols)));
badge(v.Running ? (routerFace ? "路由器模式运行中" : "本机代理运行中") : "已配对",true);
let text = held(v.Code, messages[v.Code]);
if (routerFace && v.Code === "stopped") text = "代理已停止。已确认配置仍保留，没有改成直连。";
if (routerFace && v.Code === "applied") text = "已保存。尚未接线时不会改成直连。";
if (routerFace && v.Code === "started") text = "已启动。尚未接线时不会改成直连。";
if (routerFace && v.Code === "unchanged") text = "与正在使用的路由器配置相同，未保存更改。";
note(text,["preview","canceled","started","applied","stopped","recovered"].includes(v.Code) ? "" : "warn");
if (v.Preview && Array.isArray(v.Preview.Protocols)) review(v.Preview);
else if (v.Router && v.Preview) routeReview(v);
else if ((screen === "router" || screen === "routeReview") && (routerHold.has(v.Code) || v.Code.startsWith("router_"))) {
if (screen === "routeReview") {
el("routeApply").disabled = true;
if (v.Router) el("routeDigest").textContent = digest(v.Router);
} else paintSaved();
return;
}
else if (v.Code === "canceled" && v.Router) openRouter();
else if (v.Code === "canceled" || v.Code === "source_failed" || v.Code.startsWith("feed_") || v.Code === "incomplete" || !v.Revision && v.Code !== "stopped") edit();
else overview();
}

async function call(body) {
const challenge = await rpc("challenge","0");
check(/^[\w-]{32}$/.test(challenge));
const packet = await encrypt("call",JSON.stringify({origin,challenge,body}));
const result = await submit("call",packet);
active.signal.throwIfAborted();
return JSON.parse(result);
}

async function run(action, detail = {}, file) {
if (active || document.hidden) return;
clearTimeout(timer);
active = new AbortController();
const stop = () => active?.abort();
let timeout = setTimeout(stop,18000);
// Keep large subscription URLs on the same measured path as documents.
if (detail.Link && utf.encode(detail.Link).length > 720) {
file = new Blob([detail.Link]);
delete detail.Link;
}
const deadline = file && setTimeout(stop,600000);
// Leave the live status message outside the disabled controls.
const panel = screen && el(screen);
if (panel) panel.inert = true;
nav.inert = true;
el("pair").disabled = el("read").disabled = true;
if (action === "pair") {
el("pair").textContent = "正在配对…";
note("正在配对此浏览器，请稍候…","busy");
} else if (action === "status" && !waiting) {
el("read").textContent = "正在核对…";
note("正在核对路由器状态…","busy");
}
try {
check(window === top && location.protocol === "https:" && location.pathname === "/Module_routepanel.asp" &&
!location.search && !location.username && !location.password && isSecureContext && crypto.subtle);
await checkPage();
if (!key || pending) await pairingKey();
if (action === "pair") {
if (!key || pending) await pair();
action = "status";
}
if (!key) {
badge("尚未配对");
show("enroll","设备配对","仅需在这个浏览器上配对一次。");
note("");
el("read").hidden = true;
return;
}
const body = {Action:action,Revision:state?.Revision || 0,...detail};
if (action !== "status") {
waiting = body.Operation = Array.from(crypto.getRandomValues(new Uint8Array(16)), n=>n.toString(16).padStart(2,"0")).join("");
note("正在发送…","busy");
}
let result;
if (file) {
let data = new Uint8Array(await file.arrayBuffer());
check(data.length > 0 && data.length <= 256*1024);
const Digest = encode(await crypto.subtle.digest("SHA-256",data));
// Larger arguments may not reach the script on Software Center 1.9.67.
const step = 720;
if ((action==="import" || action==="router_preview") && data.length>step && typeof CompressionStream==="function") {
const stream = file.stream().pipeThrough(new CompressionStream("gzip"));
const packed = new Uint8Array(await new Response(stream).arrayBuffer());
if (packed.length < data.length) {
data = packed;
body.Gzip = true;
}
}
for (let offset = 0; offset < data.length; offset += step) {
if (offset) {
clearTimeout(timeout);
timeout = setTimeout(stop,18000);
await checkPage();
}
const part = data.subarray(offset,offset+step);
const next = offset+part.length;
note("正在加密发送 · "+Math.floor(next*100/data.length)+"%","busy");
result = await call({...body,Offset:offset,Size:data.length,Digest,Data:btoa(String.fromCharCode(...part))});
if (next < data.length) check(result.Code==="received" && result.Operation===body.Operation && result.Offset===next);
}
check(result.Code!=="received");
} else {
result = await call(body);
}
if (pending) await pairingKey(null,pending);
render(result);
} catch (error) {
const retryPair = !!pending && error === locked;
uncertain(!isSecureContext || location.protocol !== "https:" ? "请使用受信任的 HTTPS 管理地址打开插件。" :
error === missing ? "配对邀请已使用或已失效。请保留网站数据，使用原浏览器核对状态。" :
retryPair ? "请使用首次配对的浏览器和相同的管理地址。" :
action === "pair" || pending ? "配对未确认。请保留网站数据，点击「重新核对状态」。" :
!key ? "无法核对配对环境。请从软件中心重新打开，允许此网站保存数据。" : messages.unknown, retryPair);
} finally {
clearTimeout(timeout);
if (deadline) clearTimeout(deadline);
if (panel) panel.inert = false;
nav.inert = false;
el("pair").textContent = "配对此浏览器";
el("read").textContent = "重新核对状态";
el("pair").disabled = el("read").disabled = false;
active = null;
}
}
el("pair").onclick = () => run("pair");
el("read").onclick = () => run("status");
el("recover").onclick = () => run("recover",{Confirm:state.Recovery});
el("rollback").onclick = () => run(state?.Router ? "router_rollback" : "rollback");
el("home").onclick = el("back").onclick = () => { note(""); overview(); };
el("subs").onclick = el("manage").onclick = () => { note(""); edit(); };
el("toggle").onclick = () => state.Ready ? run(state.Router ? "router_stop" : "stop") : state.Revision ? run(state.Router ? "router_start" : "start") : edit();
el("route").onclick = el("routeEdit").onclick = () => { note(""); openRouter(); };
el("loopback").onclick = () => { note(""); edit(); };
let selected, plainRequest;
const fileHelp = el("fileInfo").textContent;
function clearInput() {
selected = plainRequest = null;
el("link").value = el("file").value = "";
el("fileInfo").textContent = fileHelp;
el("clear").hidden = el("plain").hidden = true;
el("inputArea").hidden = el("link").disabled = false;
el("refresh").hidden = !!state?.Local;
}
function selectDocument(blob, label) {
clearInput();
if (!blob.size || blob.size > 256*1024) {
note("请选择非空内容，最大 256 KiB。","warn");
return;
}
selected = blob;
el("link").disabled = true;
el("clear").hidden = false;
el("fileInfo").textContent = label+" · "+Math.ceil(blob.size/1024)+" KiB";
note("");
}
el("browse").onclick = () => el("file").click();
el("file").onchange = () => {
const file = el("file").files[0];
if (file) selectDocument(file.slice(), "已选择文件");
};
el("clear").onclick = () => { clearInput(); el("link").focus(); };
// A password input drops newlines. Preserve the original paste in memory.
el("link").onpaste = event => {
const text = event.clipboardData?.getData("text/plain");
if (!text || !/[\r\n]/.test(text) && text.length <= 8192) return;
event.preventDefault();
const value = text.trim();
if (/^https?:\/\//.test(value) && !/[\r\n]/.test(value)) el("link").value = value;
else selectDocument(new Blob([text]), "已粘贴内容");
};
function confirmHTTP(action, detail) {
clearInput();
plainRequest = {action, detail};
el("inputArea").hidden = el("refresh").hidden = true;
el("plain").hidden = false;
note("");
el("decline").focus();
}
el("decline").onclick = () => { clearInput(); el("link").focus(); };
el("allow").onclick = () => {
if (!plainRequest) return;
const {action,detail} = plainRequest;
clearInput();
return run(action,{...detail,AllowHTTP:true});
};
el("refresh").onclick = () => {
clearInput();
if (state.HTTP) return confirmHTTP("refresh",{});
return run("refresh");
};
el("preview").onclick = () => {
const raw = el("link").value;
const Link = raw.trim();
const file = selected;
clearInput();
if (file) return run("import",{},file);
if (!Link) {
note("请粘贴订阅链接、节点或配置，或选择文件。","warn");
el("link").focus();
return;
}
if (!/^https?:\/\//.test(Link)) {
const content = new Blob([raw]);
if (content.size > 256*1024) return note("配置最大 256 KiB。","warn");
return run("import",{},content);
}
if (utf.encode(Link).length > 8192) return note("订阅链接最长 8192 字节。","warn");
if (Link.startsWith("http://")) return confirmHTTP("preview",{Link});
return run("preview",{Link});
};
el("nodes").onchange = () => run("select",{Index:el("nodes").selectedIndex,Confirm:state.Preview.Confirm});
el("cancel").onclick = () => run("cancel",{Confirm:state.Preview.Confirm});
el("apply").onclick = () => run("apply",{Confirm:state.Preview.Confirm});

const routerHold = new Set(["expired","conflict","unchanged","save_failed","http_denied","network_unavailable","network_failed","engine_failed","check_failed","restored","start_first"]);
const held = (code, text) => /^(router_|feed_)|http_denied|source_failed/.test(String(code)) ? (text||"")+"当前配置没有更换。" : text;
const route = {sources:[],pools:[],groups:[],providers:[],rules:[]};
const ident = /^[A-Za-z0-9][A-Za-z0-9_.-]{0,63}$/;
const reserved = new Set(["DIRECT","REJECT","REJECT-DROP","PASS","COMPATIBLE","GLOBAL","DNS","MATCH"]);
const tokens = value => String(value || "").trim().split(/[\s,]+/).filter(Boolean);
const ranged = (value, min, max, fallback) => {
const text = String(value ?? "").trim();
if (!text) return fallback;
if (!/^\d+$/.test(text)) return null;
const n = Number(text);
return n < min || n > max ? null : n;
};
const usableURL = value => typeof value === "string" && value.length >= 8 && value.length <= 2048 && /^https?:\/\/[\x21-\x7e]+$/.test(value) && !/[\s\\#@]/.test(value);
const plainURL = value => typeof value === "string" && /^http:\/\//i.test(value);
function fail(code) { note(held(code, messages[code] || messages.unknown),"warn"); return null; }
const rows=v=>Array.isArray(v)?v:[];
const sid=s=>typeof s=="string"&&ident.test(s)&&!/[\s\u0000-\u001f\u007f:]|pass|bearer|token|secret/i.test(s)?s:"";
const ints=(v,a,b)=>Number.isInteger(v)&&v>=a&&v<=b;
const yn=(v,y,n)=>v==null?n:v===true?y:v===false?n:"—";
const pack=(xs,sep)=>xs.filter(Boolean).join(sep)||"无";
const num=(v,d,a,b)=>v==null?d:ints(v,a,b)?v:null;
function parts(r){
r=r||{};
const sources=pack(rows(r.Sources).map(s=>{
const id=sid(s&&s.ID),type=s&&(s.Type==="inline"||s.Type==="http")?s.Type:"";
if(!id||!type)return"";
return type==="http"?id+" · http · 订阅":ints(s.Nodes,1,256)?id+" · inline · "+s.Nodes+" 个节点":"";
}),"；");
const pools=pack(rows(r.Pools).map(p=>{
const id=sid(p&&p.ID),type=p&&(p.Type==="select"||p.Type==="url-test")?p.Type:"";
const members=rows(p&&p.Sources).map(sid).filter(Boolean);
if(!id||!type||!members.length)return"";
if(type!=="url-test")return id+" · "+type+" · "+members.join(" ");
const iv=num(p.Interval,300,300,86400),tol=num(p.Tolerance,0,0,5000),to=num(p.Timeout,5000,1000,10000);
return id+" · url-test · "+members.join(" ")+" · "+(iv==null||tol==null||to==null?"—":iv+"/"+tol+"/"+to);
}),"；");
let listen="与回环相同";
if(r.Listen){
const L=r.Listen,bind=L.Bind==="*"||L.Bind==="0.0.0.0"||L.Bind==="127.0.0.1"?L.Bind:"";
listen=bind&&(L.AllowLan===true||L.AllowLan===false)&&(L.Tun===true||L.Tun===false)&&ints(L.Redir,0,65535)&&ints(L.Tproxy,0,65535)?(L.AllowLan?"允许局域网":"仅本机")+" · "+bind+" · redir "+L.Redir+" · tproxy "+L.Tproxy+" · TUN "+(L.Tun?"开":"关"):"监听未显示";
}
const fb=r.Fallback==null||r.Fallback===""?"DIRECT":sid(r.Fallback)||"—";
const rulesN=r.Rules==null?0:ints(r.Rules,0,256)?r.Rules:"—";
return{sources,pools,listen,groups:pack(rows(r.Groups).map(sid),"、"),
rules:rulesN+" 条 · 规则集 "+pack(rows(r.Providers).map(sid),"、")+" · 兜底 "+fb,
dns:yn(r.DNS,"启用","关闭"),boot:yn(r.Boot,"开机恢复","不自动开机"),applied:yn(r.Applied,"已记录套用","未接管"),http:yn(r.HTTP,"已允许","不允许")};
}
function digest(r) {
const info = parts(r);
return ["来源："+info.sources,"节点池："+info.pools,"策略组："+info.groups,"规则："+info.rules,"DNS："+info.dns,"监听："+info.listen,"明文："+info.http,"开机："+info.boot,"网络："+info.applied].join("\n");
}
function routeReview(v){
const info=v.Router||{},L=info.Listen||{},risks=[];
show("routeReview",info.Rollback===true?"回退预览":"路由预览","确认前不会切换。过期后需重新预览。");
el("routeDigest").textContent=digest(info);
if(info.HTTP===true)risks.push("此配置允许明文 HTTP。");
if(L.AllowLan===true)risks.push("允许局域网会监听全部 IPv4，包括 WAN。");
if(L.Tun===true)risks.push("TUN 当前不能在设备上启用。");
risks.push("未接线时不会改成直连。");
el("routeRisk").textContent=risks.join("");
const exp=ints(info.Expires,0,1e15)&&info.Expires<=Date.now();
el("routeApply").disabled=v.Code==="expired"||v.Code==="conflict"||info.Checked===false||exp||spentConfirm.has(info.Confirm||v.Preview?.Confirm);
el("routeApply").textContent=info.Rollback===true?"确认回退":state.Running?"确认切换":"确认并启动";
}
function paintSaved() {
el("savedRoute").textContent = state?.Router ? "已确认 "+parts(state.Router).sources : "尚未确认路由器配置";
}
function row(text, ...buttons) {
const line = document.createElement("div");
line.setAttribute("class","row");
const label = document.createElement("span");
label.textContent = text;
line.appendChild(label);
for (const button of buttons) line.appendChild(button);
return line;
}
function itemButton(id, text, fn) {
const button = document.createElement("button");
button.setAttribute("id", id);
button.setAttribute("type","button");
button.textContent = text;
button.onclick = fn;
return button;
}
function fill(id, rows, empty) {
if (!rows.length) {
const p = document.createElement("p");
p.textContent = empty;
rows = [p];
}
el(id).replaceChildren(...rows);
}
function paintLists() {
fill("sourceList", route.sources.map((s,i) => row(s.id+" · "+s.type+(s.type==="inline"?" · "+s.nodes.length+" 个节点":" · 订阅")+(s.interval?" · "+s.interval+" 秒":"")+" · "+(s.enabled?"启用":"停用"),
itemButton("src-on-"+s.id, s.enabled?"停用":"启用", () => { route.sources[i].enabled = !route.sources[i].enabled; paintLists(); }),
itemButton("src-del-"+s.id, "删除", () => { route.sources.splice(i,1); paintLists(); }))), "尚未添加来源");
fill("poolList", route.pools.map((p,i) => row(p.id+" · "+p.type+" · "+p.sources.join(" ")+(p.type==="url-test"?" · "+p.interval+"/"+p.tolerance+"/"+p.timeout:""),
itemButton("pool-del-"+p.id,"删除",() => { route.pools.splice(i,1); paintLists(); }))), "尚未添加节点池");
fill("groupList", route.groups.map((g,i) => row(g.id+" · "+g.proxies.join(" "),
itemButton("group-del-"+g.id,"删除",() => { route.groups.splice(i,1); paintLists(); }))), "尚未添加策略组");
fill("provList", route.providers.map((p,i) => row(p.id+" · "+p.behavior+" · "+p.format,
itemButton("prov-del-"+p.id,"删除",() => { route.providers.splice(i,1); paintLists(); }))), "尚未添加规则集");
fill("ruleList", route.rules.map((r,i) => row((i+1)+" "+r.type+" → "+r.target,
itemButton("rule-up-"+i,"上移",() => { if (i) { const [rule] = route.rules.splice(i,1); route.rules.splice(i-1,0,rule); paintLists(); } }),
itemButton("rule-del-"+i,"删除",() => { route.rules.splice(i,1); paintLists(); }))), "尚未添加规则");
}
function sourceClash(id) { return !ident.test(id) || reserved.has(id.toUpperCase()) || route.sources.some(s => s.id===id); }
function clash(id) {
return !ident.test(id) || reserved.has(id.toUpperCase()) || route.pools.some(p => p.id===id) || route.groups.some(g => g.id===id) || route.providers.some(p => p.id===id);
}
function groupCycle(groups) {
const ids = new Set(groups.map(g => g.id)), color = {}, graph = {};
for (const g of groups) graph[g.id] = g.proxies.filter(name => ids.has(name));
const visit = id => {
if (color[id]===1) return true;
if (color[id]===2) return false;
color[id] = 1;
if ((graph[id]||[]).some(visit)) return true;
color[id] = 2;
return false;
};
return Object.keys(graph).some(visit);
}
function addSource() {
const id = el("srcId").value.trim(), type = el("srcType").value || "http";
if (route.sources.length>=64 || sourceClash(id) || type!=="http" && type!=="inline") { el("srcId").focus(); return fail("router_source"); }
if (type==="http") {
const url = el("srcUrl").value.trim(), interval = ranged(el("srcInterval").value,300,86400,null);
if (!usableURL(url) || interval==null) { el("srcUrl").focus(); return fail("router_source"); }
route.sources.push({id,type,url,interval,enabled:true});
} else {
const raw = el("srcNodes").value;
if (raw.length>256*1024) { el("srcNodes").focus(); return fail("router_node"); }
let nodes = null;
try { nodes = JSON.parse(raw); } catch { nodes = null; }
const names = new Set();
if (!Array.isArray(nodes) || nodes.length<1 || nodes.length>256 || nodes.some(item => !item || typeof item!=="object" || Array.isArray(item) || typeof item.name!=="string" || !item.name || item.name.length>128 || typeof item.type!=="string" || !item.type || names.has(item.name) || !names.add(item.name))) {
el("srcNodes").focus();
return fail("router_node");
}
route.sources.push({id,type:"inline",nodes,enabled:true});
}
el("srcId").value = el("srcUrl").value = el("srcNodes").value = "";
note("");
paintLists();
}
function addPool() {
const id = el("poolId").value.trim(), type = el("poolType").value || "select", raw = el("poolMembers").value, members = tokens(raw);
const enabled = new Set(route.sources.filter(s => s.enabled).map(s => s.id));
if (raw.includes("include-all") || !members.length || new Set(members).size!==members.length || members.some(m => !enabled.has(m)) || route.pools.length>=64 || clash(id) || type!=="select" && type!=="url-test") return fail("router_pool");
const pool = {id,type,sources:members};
if (type==="url-test") {
const interval = ranged(el("poolInterval").value,300,86400,300), tolerance = ranged(el("poolTolerance").value,0,5000,0), timeout = ranged(el("poolTimeout").value,1000,10000,5000);
if (interval==null || tolerance==null || timeout==null) return fail("router_pool");
Object.assign(pool,{interval,tolerance,timeout});
}
route.pools.push(pool);
el("poolId").value = el("poolMembers").value = "";
note("");
paintLists();
}
function addGroup() {
const id = el("groupId").value.trim(), raw = el("groupProxies").value, proxies = tokens(raw);
const poolIDs = new Set(route.pools.map(p => p.id)), sourceIDs = new Set(route.sources.map(s => s.id));
if (raw.includes("include-all") || proxies.includes("include-all")) return fail("router_pool");
if (proxies.some(name => name==="REJECT" || sourceIDs.has(name) && !poolIDs.has(name))) return fail("router_group");
if (!proxies.length || new Set(proxies).size!==proxies.length || proxies.includes(id) || route.groups.length>=64 || clash(id)) return fail("router_group");
const next = route.groups.concat([{id,proxies}]);
if (groupCycle(next)) return fail("router_group");
route.groups.push({id,proxies});
el("groupId").value = el("groupProxies").value = "";
note("");
paintLists();
}
function addProvider() {
const id = el("provId").value.trim(), behavior = el("provBehavior").value || "domain", format = el("provFormat").value || "mrs";
const url = el("provUrl").value.trim(), interval = ranged(el("provInterval").value,300,86400,null), proxy = el("provProxy").value.trim();
if (route.providers.length>=64 || clash(id) || !["domain","ipcidr","classical"].includes(behavior) || !["mrs","text"].includes(format) || format==="mrs" && behavior==="classical" || !usableURL(url) || interval==null) return fail("router_provider");
if (proxy && proxy!=="DIRECT" && !route.pools.some(p => p.id===proxy) && !route.groups.some(g => g.id===proxy)) return fail("router_provider");
const item = {id,behavior,format,url,interval};
if (proxy) item.proxy = proxy;
route.providers.push(item);
el("provId").value = el("provUrl").value = el("provProxy").value = "";
note("");
paintLists();
}
const label=/^[A-Za-z0-9](?:[A-Za-z0-9-]{0,61}[A-Za-z0-9])?$/;
function hostOK(h){return !!h&&h.length<254&&!!h.replace(/[\d.]/g,"")&&h.split(".").every(x=>label.test(x));}
function ip4(ip){const p=ip.split(".");if(p.length!==4)return -1;let n=0;for(const x of p){if(!/^(0|[1-9]\d{0,2})$/.test(x)||+x>255)return -1;n=n*256+(+x);}return n;}
function mask4(s){const i=s.indexOf("/"),n=ip4(s.slice(0,i)),b=s.slice(i+1);if(i<0||n<0||!/^(0|[1-9]|[12]\d|3[0-2])$/.test(b))return false;const u=n>>>0,k=+b,m=k?(0xffffffff<<(32-k))>>>0:0;return((u&m)>>>0)===u;}
function ip6(s){if(/[%.]/.test(s))return;const h=s.split("::");if(h.length>2)return;const cut=t=>{if(!t)return[];const a=t.split(":");if(a.some(x=>!/^[0-9a-fA-F]{1,4}$/.test(x)))return;return a.map(x=>parseInt(x,16));};const L=cut(h[0]);if(!L)return;if(h.length<2)return L.length===8?L:undefined;const R=cut(h[1]);if(!R||L.length+R.length>7)return;return L.concat(Array(8-L.length-R.length).fill(0),R);}
function mask6(s){const i=s.indexOf("/"),w=ip6(s.slice(0,i)),b=s.slice(i+1);if(i<0||!w||!/^(0|[1-9]\d?|1[01]\d|12[0-8])$/.test(b))return false;if(!(w[0]|w[1]|w[2]|w[3]|w[4])&&w[5]===65535)return false;const k=+b;for(let n=0;n<8;n++){const a=n*16;if(k<=a?w[n]:k<a+16&&(w[n]&((1<<(a+16-k))-1)))return false;}return true;}
function ruleOK(rule,targets,sets){const type=rule&&rule.type,value=rule&&rule.value,target=rule&&rule.target;if(typeof value!="string"||!targets.has(target)||!value||value.includes(",")||value.length>253||value!==value.trim())return false;if(type==="DOMAIN"||type==="DOMAIN-SUFFIX")return hostOK(value);if(type==="IP-CIDR")return mask4(value);if(type==="IP-CIDR6")return mask6(value);if(type==="GEOIP")return /^[A-Z]{2}$/.test(value);return type==="RULE-SET"&&sets.has(value);}
function addRule(){const type=el("ruleType").value||"DOMAIN-SUFFIX",value=el("ruleValue").value.trim(),target=el("ruleTarget").value.trim();const targets=new Set(["DIRECT","REJECT",...route.pools.map(p=>p.id),...route.groups.map(g=>g.id)]);if(route.rules.length>=256||!ruleOK({type,value,target},targets,new Set(route.providers.map(p=>p.id))))return fail("router_rule");route.rules.push({type,value,target});el("ruleValue").value="";note("");paintLists();}
function readListen() {
const allowLan = el("allowLan").checked, bind = (el("bindAddress").value || (allowLan?"0.0.0.0":"127.0.0.1")).trim();
const redir = ranged(el("redirPort").value,0,65535,0), tproxy = ranged(el("tproxyPort").value,0,65535,0), tun = el("tunOn").checked;
if (redir==null || tproxy==null || (allowLan ? bind!=="*" && bind!=="0.0.0.0" : bind!=="127.0.0.1")) return {error:"router_listen"};
if (redir && (redir===tproxy || redir===28741 || redir===28742) || tproxy && (tproxy===28741 || tproxy===28742)) return {error:"router_listen"};
if (!allowLan && bind==="127.0.0.1" && !redir && !tproxy && !tun) return {};
return {value:{allowLan,bindAddress:bind,redirPort:redir,tproxyPort:tproxy,tun}};
}
function readDNS() {
if (!el("dnsOn").checked) return {};
const listen = (el("dnsListen").value || "127.0.0.1:23453").trim(), mode = el("dnsMode").value || "redir-host";
const defaults = tokens(el("dnsDefault").value), names = tokens(el("dnsNames").value);
if (!listen || listen.startsWith("0.0.0.0") || listen==="::" || listen.startsWith("[::]") || mode!=="redir-host" && mode!=="fake-ip" || defaults.length<1 || defaults.length>4 || names.length<1 || names.length>4) return {error:"router_dns"};
const dns = {enable:true,listen,enhancedMode:mode,defaultNameserver:defaults,nameserver:names};
if (el("dnsIpv6").checked) dns.ipv6 = true;
if (el("dnsRespect").checked) {
const proxy = tokens(el("dnsProxyNs").value);
if (proxy.length<1 || proxy.length>4) return {error:"router_dns"};
dns.respectRules = true;
dns.proxyServerNameserver = proxy;
}
const direct = tokens(el("dnsDirectNs").value);
if (direct.length>4) return {error:"router_dns"};
if (direct.length) dns.directNameserver = direct;
const lines = String(el("dnsPolicy").value||"").split(/\n/).map(s => s.trim()).filter(Boolean);
if (lines.length>24) return {error:"router_dns"};
if (lines.length) {
dns.nameserverPolicy = [];
for (const line of lines) {
const bits = line.split(/\s+/);
if (bits.length<2 || bits.length>5) return {error:"router_dns"};
dns.nameserverPolicy.push({match:bits[0],servers:bits.slice(1)});
}
}
return {value:dns};
}
function usesHTTP() {
return route.sources.some(s => s.enabled && plainURL(s.url)) || route.providers.some(p => plainURL(p.url));
}
function assemble() {
const enabled = route.sources.filter(s => s.enabled);
if (!enabled.length || enabled.length>64) return fail("router_source");
if (!route.pools.length) return fail("router_pool");
const enabledIDs = new Set(enabled.map(s => s.id));
if (route.pools.some(p => !p.sources.length || p.sources.some(id => !enabledIDs.has(id) || id==="include-all"))) return fail("router_pool");
const pools = new Set(route.pools.map(p => p.id)), groups = new Set(route.groups.map(g => g.id));
for (const group of route.groups) {
if (!group.proxies.length || group.proxies.some(name => name==="include-all" || name!=="DIRECT" && !pools.has(name) && !groups.has(name))) return fail("router_group");
}
if (groupCycle(route.groups)) return fail("router_group");
const targets = new Set(["DIRECT","REJECT",...pools,...groups]), fallback = (el("fallback").value || "DIRECT").trim();
if (!targets.has(fallback)) return fail("router_fallback");
const sets = new Set(route.providers.map(p => p.id));
if (route.providers.some(p => p.proxy && p.proxy!=="DIRECT" && !pools.has(p.proxy) && !groups.has(p.proxy))) return fail("router_provider");
if (route.rules.some(rule => !ruleOK(rule, targets, sets))) return fail("router_rule");
const doc = {
sources: enabled.map(s => s.type==="inline" ? {id:s.id,type:"inline",nodes:s.nodes} : {id:s.id,type:"http",url:s.url,interval:s.interval}),
pools: route.pools.map(p => {
const out = {id:p.id,type:p.type,sources:p.sources.slice()};
if (p.type==="url-test") Object.assign(out,{interval:p.interval,tolerance:p.tolerance,timeout:p.timeout});
return out;
}),
fallback
};
if (route.groups.length) doc.groups = route.groups.map(g => ({id:g.id,type:"select",proxies:g.proxies.slice()}));
if (route.providers.length) doc.ruleProviders = route.providers.map(p => {
const out = {id:p.id,behavior:p.behavior,format:p.format,url:p.url,interval:p.interval};
if (p.proxy) out.proxy = p.proxy;
return out;
});
if (route.rules.length) doc.rules = route.rules.map(rule => ({type:rule.type,value:rule.value,target:rule.target}));
const listen = readListen();
if (listen.error) return fail(listen.error);
if (listen.value) doc.listen = listen.value;
const dns = readDNS();
if (dns.error) return fail(dns.error);
if (dns.value) doc.dns = dns.value;
if (el("bootOn").checked) doc.boot = true;
if (usesHTTP() && el("allowPlain").checked) doc.allowInsecureHTTP = true;
const json = JSON.stringify(doc);
if (utf.encode(json).length>256*1024) return fail("router_rejected");
return {json,http:usesHTTP()};
}
function openRouter() {
show("router", state?.Revision ? "路由模式" : "添加路由配置", "预览确认后才保存。不回显地址和节点凭据。");
el("routeForm").hidden = false;
el("routePlain").hidden = true;
paintLists();
paintSaved();
el("routePreview").disabled = !!state?.Revision && !state?.Running;
if (el("routePreview").disabled) note(messages.start_first,"warn");
}
function submitRoute(allow) {
const built = assemble();
if (!built) return;
if (built.http && !allow) {
el("routeForm").hidden = true;
el("routePlain").hidden = false;
el("routeAllow").disabled = !el("allowPlain").checked;
note(el("allowPlain").checked ? "" : messages.http_denied, el("allowPlain").checked ? "" : "warn");
(el("routeAllow").disabled ? el("allowPlain") : el("routeDecline")).focus();
return;
}
if (built.http && !el("allowPlain").checked) return fail("http_denied");
el("routeForm").hidden = false;
el("routePlain").hidden = true;
return run("router_preview", built.http ? {AllowHTTP:true} : {}, new Blob([built.json]));
}
function wipeRoute() {
route.sources = []; route.pools = []; route.groups = []; route.providers = []; route.rules = [];
el("srcUrl").value = el("srcNodes").value = el("provUrl").value = "";
}
el("srcAdd").onclick = addSource;
el("poolAdd").onclick = addPool;
el("groupAdd").onclick = addGroup;
el("provAdd").onclick = addProvider;
el("ruleAdd").onclick = addRule;
el("routePreview").onclick = () => { if (!el("routePreview").disabled) return submitRoute(false); };
el("routeAllow").onclick = () => {
if (!el("allowPlain").checked) return fail("http_denied");
return submitRoute(true);
};
el("allowPlain").onchange = () => { if (!el("routePlain").hidden) el("routeAllow").disabled = !el("allowPlain").checked; };
el("routeDecline").onclick = () => { el("routeForm").hidden = false; el("routePlain").hidden = true; note(""); el("srcUrl").focus(); };
el("routeBack").onclick = () => { note(""); overview(); };
el("routeCancel").onclick = () => {
const confirm = state?.Router?.Confirm || state?.Preview?.Confirm;
if (!confirm) return overview();
return run("router_cancel",{Confirm:confirm});
};
const spentConfirm = new Set();
el("routeApply").onclick = () => {
if (active || document.hidden) return;
const confirm = state?.Router?.Confirm || state?.Preview?.Confirm;
if (!confirm) return;
if (spentConfirm.has(confirm)) {
el("routeApply").disabled = true;
note(messages.repeat,"warn");
return;
}
const exp = state?.Router?.Expires ?? state?.Preview?.Expires;
if (el("routeApply").disabled || state?.Code==="expired" || state?.Code==="conflict" || (ints(exp,0,1e15) && exp<=Date.now())) {
el("routeApply").disabled = true;
return;
}
spentConfirm.add(confirm);
el("routeApply").disabled = true;
return run("router_apply",{Confirm:confirm});
};
function pause() {
clearTimeout(timer);
active?.abort();
clearInput();
wipeRoute();
if (screen !== "enroll") uncertain("已暂停读取。请重新核对当前状态。");
}
addEventListener("pagehide",pause);
document.addEventListener("visibilitychange",() => {
if (document.hidden) pause();
else if (!active && !screen) run("status");
});
run("status");
})();
