"use strict";
const {test, afterEach} = require("node:test");
const assert = require("node:assert/strict");
const {readFileSync} = require("node:fs");
const {gunzipSync} = require("node:zlib");
const {join} = require("node:path");
const {webcrypto, createHash} = require("node:crypto");
const {createContext, runInContext} = require("node:vm");

const source = readFileSync(join(__dirname,"center.js"), "utf8");
const paritySource = readFileSync(join(__dirname,"center-parity.js"), "utf8");
const pageHtml = readFileSync(join(__dirname,"center.html"), "utf8");
const path = "/Module_routepanel.asp";

const voidTags = new Set(["area","base","br","col","embed","hr","img","input","link","meta","param","source","track","wbr"]);

function parseAttributes(text) {
  const attributes = new Map();
  for (const match of text.matchAll(/([^\s=/>]+)(?:\s*=\s*(?:"([^"]*)"|'([^']*)'|([^\s"'=<>`]+)))?/g)) {
    attributes.set(match[1].toLowerCase(), match[2] ?? match[3] ?? match[4] ?? "");
  }
  return attributes;
}

function matches(node, selector) {
  const match = selector.match(/^([a-zA-Z][\w-]*)?(?:#([\w-]+))?(?:\[([\w-]+)(?:=["']?([^\]"']*)["']?)?\])?$/);
  if (!match) return false;
  const [, tag, id, attr, value] = match;
  if (tag && node.tagName !== tag.toUpperCase()) return false;
  if (id && node.id !== id) return false;
  if (attr) {
    if (!node.hasAttribute(attr)) return false;
    if (value !== undefined && node.getAttribute(attr) !== value) return false;
  }
  return true;
}

function element(tag, attributes, parentNode) {
  return {
    tagName: tag.toUpperCase(),
    attributes,
    parentNode,
    children: [],
    hidden: attributes.has("hidden"),
    value: attributes.get("value") ?? "",
    _text: "",
    disabled: false,
    checked: attributes.has("checked"),
    files: [],
    outerHTML: "",
    content: "",
    focus() { focusedNode = this; },
    setSelectionRange(start, end) { this.selectionStart = start; this.selectionEnd = end; },
    click() {},
    replaceChildren() {},
    classList: {toggle() {}},
    get id() { return this.attributes.get("id") ?? ""; },
    get inert() { return this.attributes.has("inert"); },
    set inert(on) { if (on) this.attributes.set("inert", ""); else this.attributes.delete("inert"); },
    hasAttribute(name) { return this.attributes.has(name.toLowerCase()); },
    getAttribute(name) { const value = this.attributes.get(name.toLowerCase()); return value === undefined ? null : value; },
    setAttribute(name, value) { this.attributes.set(name.toLowerCase(), String(value)); },
    get textContent() { return this.children.length ? this.children.map(child => child.textContent).join("") : this._text; },
    set textContent(value) { this._text = value == null ? "" : String(value); this.children = []; },
    removeAttribute(name) { this.attributes.delete(name.toLowerCase()); },
    closest(selector) {
      for (let current = this; current && current.tagName; current = current.parentNode) {
        if (matches(current, selector)) return current;
      }
      return null;
    }
  };
}

function parsePage(markup, registry) {
  const root = element("#document", new Map(), null);
  root.tagName = "#DOCUMENT";
  const stack = [root];
  const lower = markup.toLowerCase();
  let pos = 0;
  while (pos < markup.length) {
    const start = markup.indexOf("<", pos);
    if (start === -1) break;
    if (markup.startsWith("<!--", start)) {
      const end = markup.indexOf("-->", start + 4);
      pos = end === -1 ? markup.length : end + 3;
      continue;
    }
    const end = markup.indexOf(">", start + 1);
    if (end === -1) break;
    const raw = markup.slice(start + 1, end).trim();
    pos = end + 1;
    if (!raw || raw.startsWith("!")) continue;
    if (raw.startsWith("/")) {
      const tag = raw.slice(1).trim().split(/\s+/)[0].toLowerCase();
      let index = stack.length - 1;
      while (index > 0 && stack[index].tagName.toLowerCase() !== tag) index--;
      if (index > 0) stack.length = index;
      continue;
    }
    const selfClosing = raw.endsWith("/");
    const body = selfClosing ? raw.slice(0, -1).trim() : raw;
    const gap = body.search(/\s/);
    const tag = (gap === -1 ? body : body.slice(0, gap)).toLowerCase();
    const parent = stack[stack.length - 1];
    const node = element(tag, parseAttributes(gap === -1 ? "" : body.slice(gap + 1)), parent, registry);
    parent.children.push(node);
    if (!selfClosing && !voidTags.has(tag)) stack.push(node);
    if (tag === "style" || tag === "script" || tag === "noscript") {
      const closing = lower.indexOf("</" + tag, pos);
      if (closing !== -1) pos = closing;
    }
  }
  return root;
}

function findAll(node, selector, found = []) {
  for (const child of node.children) {
    if (matches(child, selector)) found.push(child);
    findAll(child, selector, found);
  }
  return found;
}

let focusedNode = null;

function page(_saved, fetch, where) {
  focusedNode = null;
  const nodes = new Map();
  const root = parsePage(pageHtml);
  (function index(node) {
    if (node.id) {
      if (nodes.has(node.id)) throw new Error("duplicate id in center.html: " + node.id);
      nodes.set(node.id, node);
    }
    for (const child of node.children) index(child);
  })(root);
  const routeMeta = findAll(root, "meta[name=routepanel]")[0];
  assert.ok(routeMeta, "center.html has meta[name=routepanel]");
  routeMeta.outerHTML = "marker";
  const cspMeta = findAll(root, "meta[http-equiv]")[0];
  assert.ok(cspMeta, "center.html has meta[http-equiv]");
  cspMeta.content = "policy";
  function el(id) {
    if (!nodes.has(id)) throw new Error("center.html has no #" + id);
    return nodes.get(id);
  }
  const puts = [], urls = [];
  function arm(node) {
    const set = node.setAttribute.bind(node);
    node.setAttribute = (name, value) => {
      set(name, value);
      if (String(name).toLowerCase() === "id") nodes.set(String(value), node);
    };
    node.appendChild = child => {
      child.parentNode = node;
      node.children.push(child);
      if (child.id) nodes.set(child.id, child);
      return child;
    };
    node.replaceChildren = (...kids) => {
      node.children = [];
      for (const child of kids) node.appendChild(child);
    };
  }
  (function walk(node) {
    if (node.tagName) arm(node);
    for (const child of [...node.children]) walk(child);
  })(root);
  const visListeners = [], hideListeners = [], delays = [];
  const document = {hidden:true, querySelector: selector => findAll(root, selector)[0] ?? null, getElementById:el, get activeElement() { return focusedNode; }, addEventListener(type, fn) { if (type === "visibilitychange") visListeners.push(fn); },
    createElement(tag) { const node = element(tag, new Map(), null); node.namespaceURI = "http://www.w3.org/1999/xhtml"; arm(node); return node; },
    createElementNS(ns, tag) { const node = element(tag, new Map(), null); node.namespaceURI = ns; arm(node); return node; }};
  const window = {};
  const scrolled = [];
  window.scrollTo = (x, y) => scrolled.push([x, y]);
  const replaced = [];
  const sandbox = {window, top:window, document, crypto:where?.subtle===false?{getRandomValues:webcrypto.getRandomValues.bind(webcrypto)}:webcrypto, isSecureContext:where?.secure??true,
    location:{origin:"https://router.test",protocol:"https:",pathname:path,hostname:"router.test",replace(url){replaced.push(String(url));},...where?.location}, TextEncoder, TextDecoder,
    addEventListener(type, fn) { if (type === "pagehide") hideListeners.push(fn); }, fetch:(url,opts)=>{ urls.push(String(url)); return fetch(url,opts); }, AbortController, AbortSignal, atob, btoa, Blob,
    Option: class { constructor(text,value) { this.textContent = text; this.value = value; } },
    setTimeout:(fn,ms)=>{ delays.push(ms); return setTimeout(fn,ms>=120000 ? 150 : ms>=60000 ? 75 : ms>=18000 ? 150 : ms>=8000 ? 120 : ms); }, clearTimeout};
  const context = createContext(sandbox);
  runInContext(paritySource, context);
  runInContext(source, context);
  document.hidden = false;
  el.puts = puts;
  el.urls = urls;
  el.scrolled = scrolled;
  el.replaced = replaced;
  el.delays = delays;
  el.hide = () => { document.hidden = true; for (const fn of visListeners) fn(); };
  el.show = () => { document.hidden = false; for (const fn of visListeners) fn(); };
  el.pagehide = () => { for (const fn of hideListeners) fn(); };
  el.pause = () => { document.hidden = true; for (const fn of [...visListeners, ...hideListeners]) fn(); };
  el.nav = document.querySelector("nav");
  el.focused = () => focusedNode;
  opened.push(el);
  return el;
}
const opened = [];
afterEach(() => { while (opened.length) opened.pop().pause(); });

test("http admin page opens the router https management address", async () => {
  const el = page(null, url => {
    if (String(url).includes("http_enable")) return new Response('{ "http_enable":"2" }');
    if (String(url).includes("https_lanport")) return new Response('{ "https_lanport":"8443" }');
    return valid();
  }, {secure:false, subtle:false, location:{origin:"http://192.168.50.1",protocol:"http:",hostname:"192.168.50.1",pathname:path}});
  await el("read").onclick();
  for (let i = 0; i < 20 && !el.replaced.length; i++) await new Promise(resolve => setTimeout(resolve, 10));
  assert.deepEqual(el.replaced, ["https://192.168.50.1:8443/Module_routepanel.asp"]);
  assert.doesNotMatch(el("note").textContent, /请使用受信任的 HTTPS/);
});

test("http admin page stays put when https management is off", async () => {
  const el = page(null, url => {
    if (String(url).includes("http_enable")) return new Response('{ "http_enable":"0" }');
    if (String(url).includes("https_lanport")) return new Response('{ "https_lanport":"8443" }');
    return valid();
  }, {secure:false, subtle:false, location:{origin:"http://192.168.50.1",protocol:"http:",hostname:"192.168.50.1",pathname:path}});
  await el("read").onclick();
  assert.deepEqual(el.replaced, []);
  assert.match(el("note").textContent, /请使用受信任的 HTTPS/);
});

test("loopback import rejects HTTP URLs and keeps them on subscription links", async () => {
  const {el} = await session([paired]);
  el("loopback").onclick();
  el("link").value = "http://feed.example.org/path";
  await el("preview").onclick();
  assert.doesNotMatch(pageHtml,/id="plain"/);
  assert.match(el("note").textContent,/只接受单个受支持的节点链接/);
});

test("retired loopback form rejects YAML and pasted node lists without echo", async () => {
  const {el} = await session([paired]);
  el("loopback").onclick();
  for (const input of ["proxies:\n  - name: secret", "vless://fixture\nss://fixture"]) {
    el("link").value = input;
    await el("preview").onclick();
    assert.match(el("note").textContent,/只接受单个受支持的节点链接/);
    assert.equal(el("note").textContent.includes("secret"),false);
  }
  assert.doesNotMatch(pageHtml,/id="file"/);
});

const valid = () => new Response("<!doctype html>marker policy");

const encodeReply = view => Response.json({result:"rp2."+Buffer.from(JSON.stringify(view)).toString("base64url")});
const decodeRequest = packet => JSON.parse(Buffer.from(packet,"base64url").toString("utf8"));

test("retired loopback HTTP confirmation (#plain/#refresh) and file-picker text are absent", async () => {
  const {el} = await session([paired, {...paired, Code:"incomplete"}]);
  assert.doesNotMatch(pageHtml, /id="plain"|id="refresh"|id="decline"|id="allow"/);
  assert.equal(source.includes("或选择文件"), false);
  await el("read").onclick();
  assert.equal(el("note").textContent, "上次传输未完成，尚未应用。请重新粘贴。");
  assert.equal(el("note").textContent.includes("选择文件"), false);
});

test("a stalled POST reads its own result once and never resubmits", async () => {
  for (const expired of [false,true]) {
    const paths = [];
    let id;
    const el = page(null, (url,opts) => {
      paths.push(url);
      if (url===path) return expired && id ? new Response("login") : valid();
      if (opts.method==="POST") {
        id = JSON.parse(opts.body).id;
        return new Promise((_,reject)=>opts.signal.addEventListener("abort",()=>reject(opts.signal.reason)));
      }
      return Response.json({result:-1});
    });
    await el("read").onclick();
    assert.match(String(id),/^[0-9]{8}$/);
    assert.deepEqual(paths, [path,"/_api/",path,...(expired?[]:["/_result/"+id])]);
    assert.equal(el("read").hidden,false);
  }
});

test("page talks to the router admin session without browser pairing", async () => {
  const paths = [];
  let calls = 0;
  const el = page(null, async (url, options) => {
    paths.push(String(url));
    if (url===path) return valid();
    const body = JSON.parse(options.body);
    assert.equal(body.method,"routepanel_center.sh");
    assert.equal(body.params[0],"direct");
    assert.deepEqual(body.fields,{});
    calls++;
    return encodeReply({...paired, Code:"idle"});
  });
  await el("read").onclick();
  assert.equal(calls,1);
  assert.deepEqual(paths,[path,"/_api/"]);
  assert.equal(paths.some(p => p.includes("routepanel-enroll")),false);
  assert.equal(el.puts.length,0,"no browser key is stored");
  assert.equal(el("overview").hidden,false);
  assert.equal(el("heading").textContent,"网络总览");
  assert.equal(el("badge").textContent,"本机代理运行中");
  assert.equal(pageHtml.includes('id="pair"'),false);
  assert.equal(pageHtml.includes('id="enroll"'),false);
  assert.equal(/配对|indexedDB|crypto\.subtle\.(importKey|generateKey|deriveBits|encrypt|decrypt)/.test(pageHtml),false);
});

test("review shows the fixed risk warning only for risky nodes before confirmation", async () => {
  const warning = "该节点跳过证书校验或未启用传输 TLS，连接可能被监听或篡改。确认即表示你已知晓风险。";
  const base = {Code:"preview",Revision:1,Running:true,Ready:true,Known:true,Count:1,Selected:0,Protocol:"vmess",Local:false,HTTP:false};
  for (const risk of [false,true]) {
    const el = page(null, async (url,options) => {
      if (url===path) return valid();
      const [verb,packet] = JSON.parse(options.body).params;
      assert.equal(verb,"direct");
      const request = decodeRequest(packet);
      const preview = {Protocols:["vmess"],Index:0,Excluded:0,Expires:Date.now()+60000,Confirm:"c".repeat(32),Checked:true,Risk:risk};
      return encodeReply({...base,Preview:preview,Operation:request.Operation});
    });
    await el("read").onclick();
    assert.equal(el("review").hidden,false);
    assert.equal(el("risk").closest("#review"),el("review"),"risk warning lives inside #review");
    assert.equal(el("risk").hidden,!risk);
    assert.equal(el("apply").disabled,false);
    assert.equal(el("apply").textContent,"确认切换");
    if (risk) {
      assert.equal(el("risk").textContent,warning);
      assert.ok(!el("risk").textContent.includes("ws.example.org"));
      assert.ok(!el("risk").textContent.includes("node-01"));
      assert.ok(!el("risk").textContent.includes("fixture"));
    } else {
      assert.equal(el("risk").textContent,"");
    }
  }
});

function flat(node) {
  const walk = item => [item.textContent, ...(item.children || []).flatMap(walk)];
  return walk(node).filter(Boolean).join("\n");
}

function previewDoc(calls) {
  const parts = calls.filter(call => call.Action==="router_preview");
  let bytes = [];
  for (const call of parts) bytes.push(...Uint8Array.from(atob(call.Data), c => c.charCodeAt(0)));
  bytes = Buffer.from(bytes);
  if (parts[0]?.Gzip) bytes = gunzipSync(bytes);
  return {request:parts[0], doc:JSON.parse(new TextDecoder().decode(bytes))};
}

const paired = {Code:"idle",Revision:1,Running:true,Ready:true,Known:true,Count:1,Selected:0,Protocol:"vless",Local:false,HTTP:false};

function routerState(extra = {}) {
  const router = {
    Fallback:"DIRECT", Checked:true, HTTP:false, Boot:true, Applied:false, DNS:true, Rules:2,
    Sources:[{ID:"home",Type:"inline",Nodes:1,URL:"http://secret.example/token-value"},{ID:"feed",Type:"http"}],
    Pools:[{ID:"manual",Type:"select",Sources:["home"]},{ID:"auto",Type:"url-test",Sources:["feed"],Interval:300,Tolerance:50,Timeout:5000}],
    Groups:["ENTRY"], Providers:["ads"], Change:"change-secret",
    Listen:{AllowLan:false,Bind:"127.0.0.1",Redir:0,Tproxy:0,Tun:false},
    ...extra.Router
  };
  return {Code:"idle",Revision:3,Running:true,Ready:true,Known:true,Protocol:"router",Count:2,Selected:0,Local:true,HTTP:false,Rollback:true,
    ...extra, Router:router};
}

async function session(views) {
  const calls = [];
  let n = 0;
  const el = page(null, async (url, options) => {
    if (url===path) return valid();
    const [verb,packet] = JSON.parse(options.body).params;
    assert.equal(verb,"direct");
    const request = decodeRequest(packet);
    calls.push(request);
    if (request.Data && request.Size) {
      const size = Uint8Array.from(atob(request.Data), c => c.charCodeAt(0)).length;
      if (request.Offset + size < request.Size) {
        return encodeReply({Code:"received",Operation:request.Operation,Offset:request.Offset+size});
      }
    }
    const picked = views[Math.min(n, views.length-1)];
    n++;
    let view = typeof picked==="function" ? picked(request) : picked;
    if (view && typeof view.then === "function") view = await view;
    const reply = {...view};
    if (request.Action === "status") {
      if (!("Operation" in reply)) delete reply.Operation;
    } else {
      reply.Operation = request.Operation;
    }
    return encodeReply(reply);
  });
  await el("read").onclick();
  return {el,calls};
}

function visible(el) {
  return [el("note").textContent, el("heading").textContent, el("intro").textContent, el("routeDigest").textContent,
    el("savedRoute").textContent, flat(el("sourceList")), flat(el("routerCard")), flat(el("provList"))].join("\n");
}

test("router status shows a safe summary and keeps loopback and rollback", async () => {
  const {el} = await session([routerState()]);
  assert.equal(el("overview").hidden,false);
  assert.equal(el("router").hidden,true);
  assert.equal(el("liveTitle").textContent,"当前出口");
  assert.equal(el("routerCard").hidden,false);
  assert.match(el("routerRev").textContent,/版本 3/);
  assert.match(el("routerSources").textContent,/home · inline · 1 个节点/);
  assert.match(el("routerSources").textContent,/feed · http · 订阅/);
  assert.match(el("routerPools").textContent,/manual · select · home/);
  assert.match(el("routerPools").textContent,/auto · url-test · feed · 300\/50\/5000/);
  assert.match(el("routerRules").textContent,/2 条/);
  assert.match(el("routerRules").textContent,/ads/);
  assert.equal(el("routerDNS").textContent,"启用");
  assert.match(el("routerListen").textContent,/仅本机 · 127.0.0.1 · redir 0 · tproxy 0 · TUN 关/);
  assert.equal(el("routerBoot").textContent,"停止后不恢复");
  assert.equal(el("routerApplied").textContent,"未接管");
  assert.equal(el("lan").textContent,"未接管");
  assert.equal(el("rollback").hidden,false);
  assert.equal(el("routeEdit").hidden,false);
  assert.equal(visible(el).includes("token-value"),false);
  assert.equal(visible(el).includes("secret.example"),false);
  assert.equal(visible(el).includes("change-secret"),false);
  el("loopback").onclick();
  assert.equal(el("loopbackPage").hidden,false);
  assert.doesNotMatch(pageHtml,/id="edit"/);
  assert.equal(el("overview").hidden,true);
  assert.equal(el("router").hidden,true);
  assert.equal(el("subs").getAttribute("aria-current"),null);
  assert.doesNotMatch(pageHtml,/手工导入节点|Clash\/Mihomo/);
  assert.equal(el("heading").textContent,"本机回环订阅");
});

test("a loopback view keeps the original overview", async () => {
  const {el} = await session([paired]);
  assert.equal(el("overview").hidden,false);
  assert.equal(el("router").hidden,true);
  assert.equal(el("routerCard").hidden,true);
  assert.equal(el("liveTitle").textContent,"路由器本机代理");
  assert.equal(el("live").textContent,"运行中");
  assert.equal(el("local").textContent,"127.0.0.1 · 28741　仅路由器本机可用");
  assert.equal(el("saved").textContent,"家庭订阅 · 版本 1");
  assert.equal(el("active").textContent,"节点 01 · VLESS");
  assert.equal(el("lan").textContent,"未接管");
  assert.equal(el("routeEdit").hidden,true);
});

test("RP-INT-D / UI-06: empty toggle opens 订阅管理 and loopback opens its dedicated page", async () => {
  const empty = await session([routerState({Revision: 0, Ready: false, Running: false})]);
  assert.equal(empty.el("toggle").textContent, "添加订阅");
  await empty.el("toggle").onclick();
  assert.equal(empty.el("morePage").hidden, false);
  assert.equal(empty.el("overview").hidden, true);
  assert.doesNotMatch(pageHtml,/id="edit"/);
  assert.equal(empty.el("heading").textContent, "订阅管理");
  assert.equal(empty.el("subs").getAttribute("aria-current"), "page");

  const router = await session([routerState()]);
  await router.el("loopback").onclick();
  assert.equal(router.el("overview").hidden, true);
  assert.equal(router.el("loopbackPage").hidden, false);
  assert.doesNotMatch(pageHtml,/id="edit"/);
  assert.equal(router.el("subs").getAttribute("aria-current"),null);
  assert.equal(router.el("heading").textContent, "本机回环订阅");
});

test("RP-INT-D / ARCH-09: event ring shows all 16/16 fixed specific labels without event payloads", async () => {
  const all16 = [
    ["share_invalid", "分享链接无效"],
    ["router_source", "来源无效"],
    ["feed_address", "订阅地址无效"],
    ["feed_connect", "连接失败"],
    ["feed_certificate", "证书校验失败"],
    ["feed_redirect", "订阅跳转被拒绝"],
    ["feed_denied", "订阅访问被拒绝"],
    ["feed_status", "订阅状态异常"],
    ["feed_size", "订阅内容过大"],
    ["feed_incomplete", "订阅响应不完整"],
    ["feed_encoding", "订阅编码不支持"],
    ["feed_usage", "订阅用量信息无效"],
    ["feed_expired", "订阅已过期"],
    ["feed_format", "订阅格式无效"],
    ["feed_nodes", "没有可用节点"],
    ["source_failed", "订阅读取失败"],
  ];
  const s = await session([routerState({Observe:{State:"observed"}, Events:[
    ...all16.map(([Code], idx) => ({Code, At: 1700000000000 + idx})),
    {Code:"https://fixture.invalid/?token=hidden", At:1700000000999}
  ]})]);
  const events = flat(s.el("observeEvents"));
  for (const [code, label] of all16) assert.match(events, new RegExp(label), "missing label for " + code);
  assert.equal(events.includes("fixture.invalid"), false);
  assert.equal(events.includes("token=hidden"), false);
});

test("sources can be added, disabled and removed without mixing nodes", async () => {
  const preview = routerState({Code:"preview",Running:true,Preview:{Confirm:"c".repeat(32),Expires:Date.now()+120000,Checked:true},
    Router:{Confirm:"c".repeat(32),Expires:Date.now()+120000,Checked:true,HTTP:false,Sources:[{ID:"home",Type:"inline",Nodes:1}],Pools:[{ID:"manual",Type:"select",Sources:["home"]}]}});
  const {el,calls} = await session([paired,preview]);
  const sample = ["pa","55"].join("");
  const word = [sample,"word"].join("-");
  const other = ["oth","er-","mark"].join("");
  const field = ["pass","word"].join("");
  const alpha = {name:"alpha",type:"socks5",server:"127.0.0.1",port:1};
  const beta = {name:"beta",type:"socks5",server:"127.0.0.1",port:2};
  alpha[field] = word;
  beta[field] = other;
  el("route").onclick();
  el("srcId").value = "home";
  el("srcType").value = "inline";
  el("srcNodes").value = JSON.stringify([alpha]);
  el("srcAdd").onclick();
  el("srcId").value = "away";
  el("srcNodes").value = JSON.stringify([beta]);
  el("srcAdd").onclick();
  el("srcId").value = "extra";
  el("srcNodes").value = JSON.stringify([{name:"gamma",type:"socks5",server:"127.0.0.1",port:3}]);
  el("srcAdd").onclick();
  assert.equal(el("srcNodes").value,"");
  el("src-del-extra").onclick();
  el("src-on-away").onclick();
  const list = flat(el("sourceList"));
  assert.equal(list.includes("extra"),false);
  assert.match(list,/home · inline · 1 个节点 · 启用/);
  assert.match(list,/away · inline · 1 个节点 · 停用/);
  assert.equal(list.includes("alpha"),false);
  assert.equal(list.includes(word),false);
  assert.equal(list.includes(other),false);
  el("poolId").value = "manual";
  el("poolType").value = "select";
  el("poolMembers").value = "home";
  el("poolAdd").onclick();
  await el("routePreview").onclick();
  const {request,doc} = previewDoc(calls);
  assert.equal(request.AllowHTTP,undefined);
  assert.equal(request.Revision,1);
  assert.deepEqual(doc.sources.map(s => s.id),["home"]);
  assert.equal(doc.sources[0].nodes[0].name,"alpha");
  assert.equal(doc.sources[0].nodes[0][field],word);
  assert.equal(JSON.stringify(doc.sources).includes("beta"),false);
  assert.equal(JSON.stringify(doc.pools).includes("beta"),false);
  assert.deepEqual(doc.pools[0].sources,["home"]);
  assert.equal(visible(el).includes(word),false);
  assert.equal(visible(el).includes(other),false);
  assert.equal(visible(el).includes("alpha"),false);
  assert.equal(el.puts.some(value => JSON.stringify(value).includes(word)),false);
  assert.equal(el.puts.some(value => JSON.stringify(value).includes(other)),false);
});

test("HTTP sources need both consents and HTTPS does not", async () => {
  const url = "http://feed.example/sub?token=do-not-echo";
  const preview = routerState({Code:"preview",Preview:{Confirm:"c".repeat(32),Expires:Date.now()+120000,Checked:true},
    Router:{Confirm:"c".repeat(32),Checked:true,Expires:Date.now()+120000,HTTP:true,Sources:[{ID:"feed",Type:"http"}]}});
  const {el,calls} = await session([paired,preview]);
  el("route").onclick();
  el("srcId").value = "feed";
  el("srcType").value = "http";
  el("srcUrl").value = url;
  el("srcInterval").value = "7200";
  el("srcAdd").onclick();
  assert.equal(el("srcUrl").value,"");
  assert.equal(flat(el("sourceList")).includes("do-not-echo"),false);
  el("poolId").value = "manual";
  el("poolMembers").value = "feed";
  el("poolAdd").onclick();
  await el("routePreview").onclick();
  assert.equal(el("routePlain").hidden,false);
  assert.equal(el("routeAllow").disabled,true);
  assert.match(el("note").textContent,/明文 HTTP/);
  assert.equal(calls.some(call => call.Action==="router_preview"),false);
  el("routeDecline").onclick();
  assert.equal(el("routePlain").hidden,true);
  assert.equal(el("routeForm").hidden,false);
  assert.match(flat(el("sourceList")),/feed · http/);
  await el("routePreview").onclick();
  await el("routeAllow").onclick();
  assert.equal(calls.some(call => call.Action==="router_preview"),false);
  el("allowPlain").checked = true;
  el("allowPlain").onchange();
  assert.equal(el("routeAllow").disabled,false);
  await el("routeAllow").onclick();
  const {request,doc} = previewDoc(calls);
  assert.equal(request.AllowHTTP,true);
  assert.equal(doc.allowInsecureHTTP,true);
  assert.equal(doc.sources[0].url,url);
  assert.equal(doc.sources[0].nodes,undefined);
  assert.equal(visible(el).includes("do-not-echo"),false);
  assert.equal(visible(el).includes("feed.example"),false);
  assert.equal(el.urls.every(item => item===path || item==="/_api/" || item.startsWith("/_result/")),true);
  assert.equal(JSON.stringify(el.puts).includes("do-not-echo"),false);
});

test("pools reject include-all, empty members, unknown sources, duplicates and bad url-test bounds", async () => {
  const {el,calls} = await session([paired]);
  el("route").onclick();
  el("srcId").value = "home";
  el("srcType").value = "inline";
  el("srcNodes").value = JSON.stringify([{name:"alpha",type:"socks5",server:"127.0.0.1",port:1}]);
  el("srcAdd").onclick();
  el("poolId").value = "bad";
  el("poolType").value = "select";
  el("poolMembers").value = "include-all";
  el("poolAdd").onclick();
  assert.match(el("note").textContent,/include-all/);
  assert.equal(flat(el("poolList")).includes("bad"),false);
  el("poolMembers").value = "";
  el("poolAdd").onclick();
  assert.match(el("note").textContent,/空池|节点池不符合要求/);
  el("poolMembers").value = "missing";
  el("poolAdd").onclick();
  assert.match(el("note").textContent,/未知来源/);
  el("poolId").value = "manual";
  el("poolMembers").value = "home";
  el("poolAdd").onclick();
  el("poolId").value = "manual";
  el("poolMembers").value = "home";
  el("poolAdd").onclick();
  assert.match(el("note").textContent,/重名/);
  el("poolId").value = "auto";
  el("poolType").value = "url-test";
  el("poolMembers").value = "home";
  el("poolInterval").value = "10";
  el("poolTolerance").value = "9000";
  el("poolTimeout").value = "50";
  el("poolAdd").onclick();
  assert.match(el("note").textContent,/探测间隔|节点池不符合要求/);
  assert.equal(flat(el("poolList")).includes("auto"),false);
  el("poolInterval").value = "300";
  el("poolTolerance").value = "50";
  el("poolTimeout").value = "5000";
  el("poolAdd").onclick();
  assert.match(flat(el("poolList")),/manual · select · home/);
  assert.match(flat(el("poolList")),/auto · url-test · home · 300\/50\/5000/);
  assert.equal(calls.some(call => call.Action==="router_preview"),false);
});

test("groups show fixed errors for cycles, unknown references and include-all", async () => {
  const {el,calls} = await session([paired]);
  el("route").onclick();
  el("srcId").value = "home";
  el("srcType").value = "inline";
  el("srcNodes").value = JSON.stringify([{name:"alpha",type:"socks5",server:"127.0.0.1",port:1}]);
  el("srcAdd").onclick();
  el("poolId").value = "manual";
  el("poolMembers").value = "home";
  el("poolAdd").onclick();
  el("groupId").value = "wide";
  el("groupProxies").value = "include-all";
  el("groupAdd").onclick();
  assert.match(el("note").textContent,/include-all/);
  el("groupId").value = "a";
  el("groupProxies").value = "b";
  el("groupAdd").onclick();
  el("groupId").value = "b";
  el("groupProxies").value = "a";
  el("groupAdd").onclick();
  assert.match(el("note").textContent,/成环/);
  assert.equal(flat(el("groupList")).includes("\nb "),false);
  await el("routePreview").onclick();
  assert.match(el("note").textContent,/策略组不符合要求/);
  assert.equal(calls.some(call => call.Action==="router_preview"),false);
  assert.equal(el("router").hidden,false);
});

test("preview sends a version-2 router document without fixed ports or include-all", async () => {
  const preview = routerState({Code:"preview",Preview:{Confirm:"c".repeat(32),Expires:Date.now()+120000,Checked:true},
    Router:{Confirm:"c".repeat(32),Expires:Date.now()+120000,Checked:true,HTTP:false,Boot:true,DNS:true,Rules:2,Fallback:"ENTRY",
      Sources:[{ID:"home",Type:"inline",Nodes:1},{ID:"feed",Type:"http"}],
      Pools:[{ID:"manual",Type:"select",Sources:["home"]},{ID:"auto",Type:"url-test",Sources:["feed"],Interval:600,Tolerance:50,Timeout:4000}],
      Groups:["ENTRY"],Providers:["ads"],Listen:{AllowLan:true,Bind:"0.0.0.0",Redir:17990,Tproxy:17991,Tun:false}}});
  const {el,calls} = await session([paired,preview]);
  el("route").onclick();
  el("srcId").value = "home";
  el("srcType").value = "inline";
  el("srcNodes").value = JSON.stringify([{name:"alpha",type:"socks5",server:"127.0.0.1",port:1}]);
  el("srcAdd").onclick();
  el("srcId").value = "feed";
  el("srcType").value = "http";
  el("srcUrl").value = "https://fixture.invalid/sub?token=do-not-echo";
  el("srcInterval").value = "3600";
  el("srcAdd").onclick();
  el("poolId").value = "manual";
  el("poolType").value = "select";
  el("poolMembers").value = "home";
  el("poolInterval").value = "10";
  el("poolAdd").onclick();
  el("poolId").value = "auto";
  el("poolType").value = "url-test";
  el("poolMembers").value = "feed";
  el("poolInterval").value = "600";
  el("poolTolerance").value = "50";
  el("poolTimeout").value = "4000";
  el("poolAdd").onclick();
  el("groupId").value = "ENTRY";
  el("groupProxies").value = "auto DIRECT";
  el("groupAdd").onclick();
  el("provId").value = "ads";
  el("provBehavior").value = "domain";
  el("provFormat").value = "mrs";
  el("provUrl").value = "https://fixture.invalid/rules?token=do-not-echo";
  el("provInterval").value = "86400";
  el("provProxy").value = "DIRECT";
  el("provAdd").onclick();
  assert.equal(flat(el("provList")).includes("do-not-echo"),false);
  el("ruleType").value = "DOMAIN-SUFFIX";
  el("ruleValue").value = "example.org";
  el("ruleTarget").value = "manual";
  el("ruleAdd").onclick();
  el("ruleType").value = "DOMAIN";
  el("ruleValue").value = "example.net";
  el("ruleTarget").value = "auto";
  el("ruleAdd").onclick();
  el("rule-up-1").onclick();
  el("fallback").value = "ENTRY";
  el("dnsOn").checked = true;
  el("dnsMode").value = "fake-ip";
  el("dnsDefault").value = "1.1.1.1";
  el("dnsNames").value = "8.8.8.8";
  el("allowLan").checked = true;
  el("bindAddress").value = "0.0.0.0";
  el("redirPort").value = "17990";
  el("tproxyPort").value = "17991";
  el("bootOn").checked = true;
  el("ruleType").value = "DOMAIN-SUFFIX";
  el("ruleTarget").value = "manual";
  for (let index = 0; index < 18; index++) {
    el("ruleValue").value = "sample-" + String(index).padStart(2,"0") + ".example";
    el("ruleAdd").onclick();
  }
  const aspReadsBeforeUpload = el.urls.filter(url => url === path).length;
  await el("routePreview").onclick();
  assert.ok(calls.filter(call => call.Action === "router_preview").length > 1,"router preview should cross a 720-byte chunk boundary");
  assert.equal(el.urls.filter(url => url === path).length,aspReadsBeforeUpload + 1,"later 720-byte chunks reuse the first ASP check");
  const {request,doc} = previewDoc(calls);
  assert.equal(request.AllowHTTP,undefined);
  assert.equal(request.Link,undefined);
  for (const key of ["version","mode","mixedPort","controllerPort"]) assert.equal(Object.hasOwn(doc,key),false);
  assert.equal(JSON.stringify(doc).includes("include-all"),false);
  assert.equal(doc.sources[1].url.includes("do-not-echo"),true);
  assert.equal(doc.sources[1].nodes,undefined);
  assert.equal(doc.pools[0].type,"select");
  assert.equal(doc.pools[0].interval,undefined);
  assert.deepEqual(doc.pools[1],{id:"auto",type:"url-test",sources:["feed"],interval:600,tolerance:50,timeout:4000});
  assert.deepEqual(doc.groups,[{id:"ENTRY",type:"select",proxies:["auto","DIRECT"]}]);
  assert.equal(doc.rules[0].type,"DOMAIN");
  assert.equal(doc.rules[1].type,"DOMAIN-SUFFIX");
  assert.equal(doc.fallback,"ENTRY");
  assert.equal(doc.ruleProviders[0].behavior,"domain");
  assert.equal(doc.ruleProviders[0].proxy,"DIRECT");
  assert.equal(doc.dns.enable,true);
  assert.equal(doc.dns.enhancedMode,"fake-ip");
  assert.deepEqual(doc.dns.defaultNameserver,["1.1.1.1"]);
  assert.deepEqual(doc.listen,{allowLan:true,bindAddress:"0.0.0.0",redirPort:17990,tproxyPort:17991,tun:false});
  assert.equal(doc.boot,true);
  assert.equal(el("routeReview").hidden,false);
  assert.match(el("routeDigest").textContent,/feed · http · 订阅/);
  assert.match(el("routeRisk").textContent,/不会改成直连/);
  assert.match(el("routeRisk").textContent,/WAN/);
  assert.equal(visible(el).includes("do-not-echo"),false);
  assert.equal(visible(el).includes("fixture.invalid"),false);
  await el("routeCancel").onclick();
  assert.equal(calls.at(-1).Action,"router_cancel");
  assert.equal(calls.at(-1).Confirm,"c".repeat(32));
});

test("expired and conflicting confirms stay disabled and keep the summary", async () => {
  const confirm = "c".repeat(32);
  for (const [code,pattern] of [["expired",/预览已过期/],["conflict",/状态已变化/]]) {
    const shown = routerState({Code:"preview",Preview:{Confirm:confirm,Expires:Date.now()+120000,Checked:true},Router:{Confirm:confirm,Expires:Date.now()+120000,Checked:true}});
    const again = routerState({Code:code,Preview:{Confirm:confirm,Expires:Date.now()+120000,Checked:true},Router:{Confirm:confirm,Checked:true,Sources:[{ID:"kept",Type:"inline",Nodes:2}]}});
    const {el,calls} = await session([shown,again]);
    assert.equal(el("routeReview").hidden,false);
    assert.equal(el("routeApply").textContent,"确认切换");
    await el("routeApply").onclick();
    assert.equal(calls.at(-1).Action,"router_apply");
    assert.equal(calls.at(-1).Confirm,confirm);
    assert.equal(calls.at(-1).Revision,3);
    assert.match(el("note").textContent,pattern);
    assert.match(el("routeDigest").textContent,/kept · inline · 2 个节点/);
    assert.equal(el("routeApply").disabled,true);
    const count = calls.length;
    await el("routeApply").onclick();
    assert.equal(calls.length,count);
    assert.equal(visible(el).includes("change-secret"),false);
  }
});

test("network failures keep the previous router summary and do not claim takeover", async () => {
  const stopped = routerState({Running:false,Ready:false,Router:{Applied:false}});
  const unavailable = routerState({Code:"network_unavailable",Running:false,Ready:false,Router:{Applied:false,Sources:[{ID:"kept",Type:"http"}]}});
  const {el,calls} = await session([stopped,unavailable]);
  assert.equal(el("toggle").textContent,"启动服务");
  await el("toggle").onclick();
  assert.equal(calls.at(-1).Action,"router_start");
  assert.match(el("note").textContent,/尚未接线/);
  assert.match(el("note").textContent,/没有改成直连/);
  assert.equal(el("note").textContent.includes("已接管"),false);
  assert.equal(el("lan").textContent,"未接管");
  assert.match(el("routerSources").textContent,/kept · http · 订阅/);
  const confirm = "d".repeat(32);
  const shown = routerState({Code:"preview",Preview:{Confirm:confirm,Expires:Date.now()+120000,Checked:true},Router:{Confirm:confirm,Checked:true}});
  const failed = routerState({Code:"network_failed",Router:{Applied:false,Sources:[{ID:"kept",Type:"inline",Nodes:1}]}});
  const next = await session([shown,failed]);
  await next.el("routeApply").onclick();
  assert.equal(next.calls.at(-1).Action,"router_apply");
  assert.match(next.el("note").textContent,/没有改成直连/);
  assert.equal(next.el("routeReview").hidden,false);
  assert.equal(next.el("routeApply").disabled,true);
  assert.match(next.el("routeDigest").textContent,/kept · inline/);
  assert.equal(next.el("routeDigest").textContent.includes("已接管"),false);
});

test("rollback, stop and server router errors keep fixed copy", async () => {
  const rolling = routerState();
  const preview = routerState({Code:"preview",Preview:{Confirm:"e".repeat(32),Expires:Date.now()+120000,Checked:true,Rollback:true},
    Router:{Rollback:true,Confirm:"e".repeat(32),Checked:true,Sources:[{ID:"oldsrc",Type:"inline",Nodes:1}]}});
  const {el,calls} = await session([rolling,preview]);
  await el("rollback").onclick();
  assert.equal(calls.at(-1).Action,"router_rollback");
  assert.equal(el("routeReview").hidden,false);
  assert.equal(el("routeApply").textContent,"确认回退");
  assert.match(el("intro").textContent,/确认回退/);
  assert.equal(el("intro").textContent.includes("确认切换"),false);
  assert.match(el("routeDigest").textContent,/oldsrc · inline · 1 个节点/);
  const stopping = routerState({Running:true,Ready:true});
  const stopped = routerState({Code:"stopped",Running:false,Ready:false,Router:{Applied:false}});
  const stop = await session([stopping,stopped]);
  assert.equal(stop.el("toggle").textContent,"停止服务");
  await stop.el("toggle").onclick();
  assert.equal(stop.calls.at(-1).Action,"router_stop");
  assert.equal(stop.calls.at(-1).Revision,3);
  assert.match(stop.el("note").textContent,/代理已停止/);
  assert.equal(stop.el("live").textContent,"内核已停止");
  assert.equal(stop.el("lan").textContent,"未接管");
  for (const code of ["save_failed","http_denied","router_pool","router_dns"]) {
    const {el:form,calls:sent} = await session([paired,{...paired,Code:code}]);
    form("route").onclick();
    form("srcId").value = "home";
    form("srcType").value = "inline";
    form("srcNodes").value = JSON.stringify([{name:"alpha",type:"socks5",server:"127.0.0.1",port:1}]);
    form("srcAdd").onclick();
    form("poolId").value = "manual";
    form("poolMembers").value = "home";
    form("poolAdd").onclick();
    await form("routePreview").onclick();
    assert.equal(form("router").hidden,false,code);
    assert.equal(form("routeReview").hidden,true,code);
    assert.match(form("note").textContent,/当前配置没有更换|订阅未保存/,code);
    assert.match(flat(form("sourceList")),/home · inline/,code);
    assert.equal(sent.filter(call => call.Action==="router_preview").length,1,code);
  }
});

test("invalid inline nodes stay out of the error text", async () => {
  const {el,calls} = await session([paired]);
  el("route").onclick();
  el("srcId").value = "home";
  el("srcType").value = "inline";
  el("srcNodes").value = "{not-json secret-node-name";
  el("srcAdd").onclick();
  assert.match(el("note").textContent,/节点内容不符合要求/);
  assert.equal(el("note").textContent.includes("secret-node-name"),false);
  assert.equal(flat(el("sourceList")).includes("home"),false);
  el("srcNodes").value = "x".repeat(262145);
  el("srcAdd").onclick();
  assert.match(el("note").textContent,/节点内容不符合要求/);
  assert.equal(el("note").textContent.includes("xxxx"),false);
  assert.equal(calls.some(call => call.Action==="router_preview"),false);
});

test("the page keeps its local content security policy", () => {
  assert.match(pageHtml,/default-src 'none'/);
  assert.match(pageHtml,/script-src 'sha256-[^']+' 'self'/);
  assert.match(pageHtml,/style-src 'self'/);
  assert.match(pageHtml,/<link rel="stylesheet" href="\/res\/routepanel\.css">/);
  assert.equal(pageHtml.includes("/Module_routepanel.css"), false);
  assert.equal(pageHtml.includes("<style>"), false);
  assert.match(pageHtml,/<script src="\/Module_routepanel_parity\.js"><\/script>/);
  assert.match(pageHtml,/connect-src 'self'/);
  assert.match(pageHtml,/form-action 'none'/);
  assert.equal(pageHtml.includes("unsafe-inline"),false);
  assert.equal(pageHtml.includes("localStorage"),false);
  assert.equal(pageHtml.includes("sessionStorage"),false);
  assert.equal(source.includes("localStorage"),false);
  assert.equal(source.includes("sessionStorage"),false);
  assert.equal(source.includes("console."),false);
  assert.equal(source.includes("WebSocket"),false);
  assert.match(pageHtml,/type="password"/);
});

function baseRoute(el) {
  el("route").onclick();
  el("srcId").value = "home";
  el("srcType").value = "inline";
  el("srcNodes").value = JSON.stringify([{name:"alpha",type:"socks5",server:"127.0.0.1",port:1}]);
  el("srcAdd").onclick();
  el("poolId").value = "manual";
  el("poolType").value = "select";
  el("poolMembers").value = "home";
  el("poolAdd").onclick();
  el("groupId").value = "ENTRY";
  el("groupProxies").value = "manual DIRECT";
  el("groupAdd").onclick();
}

function putRule(el, type, value, target) {
  el("ruleType").value = type;
  el("ruleValue").value = value;
  el("ruleTarget").value = target;
  el("ruleAdd").onclick();
}

test("router summaries drop untrusted fields and keep a valid summary", async () => {
  const host = ["secret",".example"].join("");
  const leak = ["https",":/","/",host,"/?","to","ken=","zz"].join("");
  const bearer = ["Bea","rer "].join("")+"zz";
  const ctrl = String.fromCharCode(1)+host;
  const poison = {
    Sources:[
      {ID:"home",Type:"inline",Nodes:1},
      {ID:leak,Type:"inline",Nodes:1},
      {ID:"feed",Type:leak},
      {ID:ctrl,Type:"http"}
    ],
    Pools:[
      {ID:"manual",Type:"select",Sources:["home"]},
      {ID:"auto",Type:"url-test",Sources:["feed",leak],Interval:leak,Tolerance:50,Timeout:5000},
      {ID:bearer,Type:"select",Sources:["home"]}
    ],
    Groups:["ENTRY",leak,bearer,ctrl],
    Providers:["ads",leak],
    Rules:leak,
    Fallback:leak,
    Listen:{AllowLan:leak,Bind:leak,Redir:leak,Tproxy:0,Tun:bearer},
    HTTP:leak,DNS:true,Boot:true,Applied:false,Change:leak
  };
  const quiet = text => {
    assert.equal(text.includes(host),false);
    assert.equal(text.includes(bearer.trim()),false);
    assert.equal(text.includes(String.fromCharCode(1)),false);
    assert.equal(text.includes(["to","ken="].join("")),false);
  };
  const shown = await session([routerState({Router:poison})]);
  quiet([flat(shown.el("overview")),flat(shown.el("routerCard")),shown.el("note").textContent,JSON.stringify(shown.el.puts)].join("\n"));
  assert.match(shown.el("routerSources").textContent,/home · inline · 1 个节点/);
  assert.equal(shown.el("routerSources").textContent.includes("feed"),false);
  assert.match(shown.el("routerPools").textContent,/manual · select · home/);
  assert.match(shown.el("routerPools").textContent,/auto · url-test · feed · —/);
  assert.match(shown.el("routerRules").textContent,/— 条/);
  assert.match(shown.el("routerRules").textContent,/ads/);
  assert.match(shown.el("routerRules").textContent,/兜底 —/);
  assert.equal(shown.el("routerListen").textContent,"监听未显示");
  assert.equal(shown.el("routerDNS").textContent,"启用");
  assert.equal(shown.el("routerApplied").textContent,"未接管");
  shown.el("route").onclick();
  quiet(shown.el("savedRoute").textContent);
  assert.match(shown.el("savedRoute").textContent,/home · inline · 1 个节点/);
  const review = routerState({Code:"preview",Preview:{Confirm:"c".repeat(32),Expires:Date.now()+120000,Checked:true},Router:{...poison,Confirm:"c".repeat(32),Expires:Date.now()+120000,Checked:true}});
  const next = await session([review]);
  quiet([next.el("routeDigest").textContent,next.el("routeRisk").textContent,next.el("note").textContent,JSON.stringify(next.el.puts)].join("\n"));
  assert.match(next.el("routeDigest").textContent,/home · inline · 1 个节点/);
  assert.match(next.el("routeDigest").textContent,/ENTRY/);
  assert.match(next.el("routeRisk").textContent,/不会改成直连/);
  const star = await session([routerState({Router:{Listen:{AllowLan:true,Bind:"*",Redir:1,Tproxy:2,Tun:false}}})]);
  assert.match(star.el("routerListen").textContent,/允许局域网 · \* · redir 1 · tproxy 2 · TUN 关/);
});

test("rules are checked on add and again before preview", async () => {
  const host = ["secret",".example"].join("");
  const leak = ["https",":/","/",host,"/?","to","ken=","zz"].join("");
  const shown = routerState({Code:"preview",Running:true,Preview:{Confirm:"c".repeat(32),Expires:Date.now()+120000,Checked:true},
    Router:{Confirm:"c".repeat(32),Expires:Date.now()+120000,Checked:true,Sources:[{ID:"home",Type:"inline",Nodes:1}]}});
  const {el,calls} = await session([paired,shown]);
  baseRoute(el);
  const rejected = [
    ["DOMAIN",leak,"manual"],["DOMAIN","example.org.","manual"],["DOMAIN","1.2.3.4","DIRECT"],["DOMAIN","-bad.com","REJECT"],
    ["DOMAIN-SUFFIX","*.example.org","manual"],["IP-CIDR","192.0.2.1/24","REJECT"],["IP-CIDR","10.1.2.0/16","manual"],
    ["IP-CIDR","192.168.001.0/24","manual"],["IP-CIDR","2001:db8::/32","DIRECT"],["IP-CIDR6","192.0.2.0/24","DIRECT"],
    ["IP-CIDR6","::ffff:0:0/96","REJECT"],["IP-CIDR6","2001:db8::1/32","manual"],["IP-CIDR6","2001:db8::/129","DIRECT"],
    ["GEOIP","cn","manual"],["GEOIP","CHN","DIRECT"],["GEOIP","C1","REJECT"],["RULE-SET","ads","REJECT"],
    ["DOMAIN","example.org","nope"],["DOMAIN","example.org","home"],["DOMAIN","example.org","include-all"],["SRC-IP","example.org","DIRECT"]
  ];
  for (const [type,value,target] of rejected) {
    putRule(el,type,value,target);
    assert.match(el("note").textContent,/规则不符合要求/);
    assert.equal(el("note").textContent.includes(host),false);
    assert.match(flat(el("ruleList")),/尚未添加规则/);
  }
  const accepted = [
    ["DOMAIN","test.example","manual"],["DOMAIN-SUFFIX","example.org","ENTRY"],["IP-CIDR","192.0.2.0/24","REJECT"],
    ["IP-CIDR","0.0.0.0/0","DIRECT"],["IP-CIDR6","2001:db8::/32","manual"],["IP-CIDR6","2001:DB8::/48","DIRECT"],
    ["IP-CIDR6","fe80::/10","REJECT"],["IP-CIDR6","::/0","ENTRY"],["GEOIP","CN","manual"],["GEOIP","US","DIRECT"]
  ];
  for (const [type,value,target] of accepted) putRule(el,type,value,target);
  el("provId").value = "ads";
  el("provUrl").value = "https://fixture.invalid/rules.mrs";
  el("provInterval").value = "86400";
  el("provAdd").onclick();
  putRule(el,"RULE-SET","ads","REJECT");
  el("rule-up-1").onclick();
  assert.match(flat(el("ruleList")),/1 DOMAIN-SUFFIX/);
  assert.match(flat(el("ruleList")),/2 DOMAIN/);
  el("prov-del-ads").onclick();
  await el("routePreview").onclick();
  assert.match(el("note").textContent,/规则不符合要求/);
  assert.equal(calls.some(call => call.Action==="router_preview"),false);
  el("provId").value = "ads";
  el("provUrl").value = "https://fixture.invalid/rules.mrs";
  el("provInterval").value = "86400";
  el("provAdd").onclick();
  await el("routePreview").onclick();
  const {doc} = previewDoc(calls);
  assert.deepEqual(doc.rules.map(rule => [rule.type,rule.value,rule.target]), [
    ["DOMAIN-SUFFIX","example.org","ENTRY"],["DOMAIN","test.example","manual"],["IP-CIDR","192.0.2.0/24","REJECT"],
    ["IP-CIDR","0.0.0.0/0","DIRECT"],["IP-CIDR6","2001:db8::/32","manual"],["IP-CIDR6","2001:DB8::/48","DIRECT"],
    ["IP-CIDR6","fe80::/10","REJECT"],["IP-CIDR6","::/0","ENTRY"],["GEOIP","CN","manual"],["GEOIP","US","DIRECT"],
    ["RULE-SET","ads","REJECT"]
  ]);
  assert.equal(JSON.stringify(doc).includes(host),false);
});

test("dropping a pool or rule set blocks a stale rule before preview", async () => {
  const {el,calls} = await session([paired]);
  baseRoute(el);
  el("poolId").value = "spare";
  el("poolMembers").value = "home";
  el("poolAdd").onclick();
  putRule(el,"DOMAIN","example.org","spare");
  el("pool-del-spare").onclick();
  await el("routePreview").onclick();
  assert.match(el("note").textContent,/规则不符合要求/);
  assert.equal(calls.some(call => call.Action==="router_preview"),false);
  assert.match(flat(el("sourceList")),/home · inline/);
  const next = await session([paired]);
  baseRoute(next.el);
  next.el("provId").value = "ads";
  next.el("provUrl").value = "https://fixture.invalid/rules.mrs";
  next.el("provInterval").value = "86400";
  next.el("provProxy").value = "REJECT";
  next.el("provAdd").onclick();
  assert.match(next.el("note").textContent,/规则集不符合要求/);
  next.el("provProxy").value = "manual";
  next.el("provAdd").onclick();
  putRule(next.el,"RULE-SET","ads","REJECT");
  next.el("prov-del-ads").onclick();
  await next.el("routePreview").onclick();
  assert.match(next.el("note").textContent,/规则不符合要求/);
  assert.equal(next.calls.some(call => call.Action==="router_preview"),false);
});

test("expired and conflicting confirms stay disabled until a new preview", async () => {
  const oldC = "a".repeat(32), neu = "b".repeat(32);
  const kept = {Sources:[{ID:"kept",Type:"inline",Nodes:2}],Fallback:"DIRECT",Checked:true};
  for (const view of [
    routerState({Code:"preview",Preview:{Confirm:oldC,Expires:Date.now()-5,Checked:true},Router:{Confirm:oldC,Expires:Date.now()-5,Checked:true,...kept}}),
    routerState({Code:"conflict",Preview:{Confirm:oldC,Expires:Date.now()+120000,Checked:true},Router:{Confirm:oldC,Checked:true,...kept}}),
    routerState({Code:"expired",Preview:{Confirm:oldC,Expires:Date.now()+120000,Checked:true},Router:{Confirm:oldC,Checked:true,...kept}})
  ]) {
    const {el,calls} = await session([view]);
    assert.equal(el("routeApply").disabled,true);
    assert.match(el("routeDigest").textContent,/kept · inline · 2 个节点/);
    const n = calls.length;
    await el("routeApply").onclick();
    await el("routeApply").onclick();
    assert.equal(calls.length,n);
  }
  const preview = routerState({Code:"preview",Running:true,Preview:{Confirm:oldC,Expires:Date.now()+120000,Checked:true},Router:{Confirm:oldC,Expires:Date.now()+120000,Checked:true,...kept}});
  const expired = routerState({Code:"expired",Running:true,Router:{Confirm:oldC,Checked:true,...kept}});
  const canceled = routerState({Code:"canceled",Running:true,Router:{Confirm:oldC,Checked:true,...kept}});
  const again = routerState({Code:"preview",Running:true,Preview:{Confirm:neu,Expires:Date.now()+120000,Checked:true},Router:{Confirm:neu,Expires:Date.now()+120000,Checked:true,...kept}});
  const {el,calls} = await session([routerState({Running:true}),preview,expired,canceled,again]);
  baseRoute(el);
  await el("routePreview").onclick();
  const first = el("routeApply").onclick();
  await el("routeApply").onclick();
  await first;
  const sent = calls.filter(call => call.Action==="router_apply");
  assert.equal(sent.length,1);
  assert.equal(sent[0].Confirm,oldC);
  assert.equal(el("routeApply").disabled,true);
  assert.match(el("note").textContent,/预览已过期/);
  assert.match(el("routeDigest").textContent,/kept · inline · 2 个节点/);
  const n = calls.length;
  await el("routeApply").onclick();
  assert.equal(calls.length,n);
  await el("routeCancel").onclick();
  assert.equal(calls.at(-1).Action,"router_cancel");
  assert.equal(el("router").hidden,false);
  assert.match(flat(el("sourceList")),/home · inline/);
  assert.match(el("savedRoute").textContent,/kept · inline · 2 个节点/);
  await el("routePreview").onclick();
  assert.equal(el("routeApply").disabled,false);
  await el("routeApply").onclick();
  const next = calls.filter(call => call.Action==="router_apply");
  assert.equal(next.length,2);
  assert.equal(next[1].Confirm,neu);
  assert.equal(next[0].Confirm,oldC);
});

function observeState() {
  return {
    Code:"idle",Revision:3,Running:true,Ready:true,Known:true,Protocol:"router",Count:2,Selected:0,Local:true,HTTP:false,
    Observe:{
      State:"observed", Version:"v1.19.35", PID:321,
      Mode:{State:"observed",Value:"rule"},
      Exit:{State:"observed",Group:"ENTRY",Now:"home:01",Kind:"selector"},
      Traffic:{State:"observed",UploadBPS:"1024",DownloadBPS:"2048"},
      Connections:{State:"observed",Total:7},
      Groups:{State:"observed",Items:[
        {ID:"ENTRY",Kind:"Selector",Members:2,Now:"home:01",NowState:"observed"},
        {ID:"pool:hidden",Kind:"URLTest",Members:3,NowState:"unknown"}
      ]},
      Providers:{State:"observed",Items:[
        {ID:"feed",Vehicle:"http",Status:"ready",Nodes:12,Health:[{ID:"feed:01",DelayMS:35,CheckedMS:1}]}
      ]}
    },
    Events:[{At:1,Code:"start"},{At:2,Code:"delay"},{At:3,Code:"http://evil/secret"}]
  };
}

test("observed runtime shows only safe labels and never raw names or urls", async () => {
  const {el} = await session([observeState()]);
  const urls = el.urls;
  assert.equal(el("overview").hidden,false);
  assert.equal(el("observeCard").hidden,false);
  const facts = flat(el("observeFacts"));
  assert.match(facts,/Mihomo v1\.19\.35/);
  assert.match(facts,/模式.*rule/);
  assert.match(facts,/内核进程.*321/);
  assert.match(facts,/实际出口/);
  assert.match(facts,/home:01/);
  assert.match(facts,/\d+(\.\d+)? (KiB|MiB|B)\/s/);
  assert.match(facts,/活跃连接.*7/);
  assert.match(flat(el("observeEvents")),/启动/);
  assert.match(flat(el("observeEvents")),/延迟/);
  assert.equal(flat(el("observeEvents")).includes("evil"),false);
  assert.equal(facts.includes("secret.example"),false);
  assert.equal(facts.includes("token-value"),false);
  assert.equal(urls.every(u=>u.startsWith("/")),true);
});

test("missing readings are unknown, never fabricated as zero", async () => {
  const view = observeState();
  view.Observe = {State:"unavailable",Traffic:{State:"unknown"},Connections:{State:"unknown"}};
  const {el} = await session([view]);
  const facts = flat(el("observeFacts"));
  assert.match(facts,/下行.*未知/);
  assert.match(facts,/上行.*未知/);
  assert.match(facts,/活跃连接.*未知/);
  assert.match(el("observeState").textContent,/未知/);
});

test("observe actions send whitelisted group and node labels only", async () => {
  const {el,calls} = await session([observeState(), {...observeState(),Code:"selected"}]);
  const buttons = () => el("observeActions").children;
  const fire = text => { const b = buttons().find(x => x.textContent === text); assert.ok(b, "no observe button: " + text); return b.onclick(); };
  await fire("延迟探测");
  assert.equal(calls.at(-1).Action,"observe_delay");
  assert.equal("Operation" in calls.at(-1),false,"observe_delay must not send Operation");
  assert.equal(calls.at(-1).ObserveNode,"feed:01");
  await fire("自动优选");
  assert.equal(calls.at(-1).Action,"observe_auto");
  assert.equal("Operation" in calls.at(-1),false,"observe_auto must not send Operation");
  assert.equal(calls.at(-1).ObserveGroup,"ENTRY");
  await fire("检查来源");
  assert.equal(calls.at(-1).Action,"observe_refresh");
  assert.equal("Operation" in calls.at(-1),false,"observe_refresh must not send Operation");
  assert.equal(calls.at(-1).ObserveProvider,"feed");
  await fire("带宽测速");
  assert.equal(calls.at(-1).Action,"observe_measure");
  assert.equal("Operation" in calls.at(-1),false,"observe_measure must not send Operation");
});

test("observe card hidden when engine is stopped", async () => {
  const view = observeState();
  view.Running = false;
  const {el} = await session([view]);
  assert.equal(el("observeCard").hidden,true);
});

test("measure result shows rate with unit, source, time and window", async () => {
  const view = {...observeState(), Code:"measured", Measure:{State:"observed",DownloadBPS:"25000",Bytes:"25000",Millis:1000,DelayMS:35,Source:"controller",AtMS:1700000000000}};
  const {el,calls} = await session([observeState(), view]);
  const button = el("observeActions").children.find(x => x.textContent === "带宽测速");
  assert.ok(button);
  await button.onclick();
  assert.equal(calls.at(-1).Action,"observe_measure");
  const rows = el("observeFacts").children;
  const rate = rows.find(r => r.textContent.startsWith("带宽测速"));
  assert.ok(rate);
  assert.equal(rate.textContent,"带宽测速24.4 KiB/s");
  const win = rows.find(r => r.textContent.startsWith("测速窗口"));
  assert.ok(win);
  assert.match(win.textContent,/1000 ms · 25000 B · 控制器流量计数 · \d\d:\d\d:\d\d/);
  const delay = rows.find(r => r.textContent.startsWith("测速时延迟"));
  assert.equal(delay.textContent,"测速时延迟35 ms");
  assert.match(el("note").textContent,/带宽测速完成/);
  assert.equal(flat(el("observeFacts")).includes("://"),false);
});

test("measure failure and cancel stay unknown and never fabricate a rate", async () => {
  for (const [reason,label] of [["canceled","已取消"],["timeout","超时"],["unavailable","暂不可用"],["denied","被拒绝"]]) {
    const code = reason === "timeout" ? "timeout" : "unavailable";
    const view = {...observeState(), Code:code, Measure:{State:["canceled","timeout","unavailable"].includes(reason)?"unavailable":"unknown",Reason:reason}};
    const {el,calls} = await session([observeState(), view]);
    await el("observeActions").children.find(x => x.textContent === "带宽测速").onclick();
    assert.equal(calls.at(-1).Action,"observe_measure");
    const row = el("observeFacts").children.find(r => r.textContent.startsWith("带宽测速"));
    assert.ok(row,reason);
    assert.equal(row.textContent,"带宽测速未知（"+label+"）",reason);
    assert.equal(/\/s/.test(row.textContent),false,reason);
    assert.equal(el("observeFacts").children.some(r => r.textContent.startsWith("测速窗口")),false,reason);
    assert.equal(el("observeFacts").children.some(r => r.textContent.startsWith("测速时延迟")),false,reason);
    assert.ok(el("note").textContent.length > 0, reason);
  }
});

test("incomplete measure windows are unknown and never padded", async () => {
  const view = {...observeState(), Code:"measured", Measure:{State:"observed",DownloadBPS:"25000",Bytes:"25000",Millis:0,Source:"controller",AtMS:0}};
  const {el} = await session([observeState(), view]);
  await el("observeActions").children.find(x => x.textContent === "带宽测速").onclick();
  const rows = el("observeFacts").children;
  const win = rows.find(r => r.textContent.startsWith("测速窗口"));
  assert.ok(win);
  assert.match(win.textContent,/未知时长 · 25000 B · 控制器流量计数 · 未知时间/);
});

test("measure event is labelled and unknown event codes stay hidden", async () => {
  const view = observeState();
  view.Events = [{At:1,Code:"measure"},{At:2,Code:"https://secret.invalid/private"}];
  const {el} = await session([view]);
  const events = flat(el("observeEvents"));
  assert.match(events,/测速/);
  assert.equal(events.includes("secret.invalid"),false);
});

test("network_conflict explains conflicting router settings without claiming takeover", async () => {
  const stopped = routerState({Running:false,Ready:false,Router:{Applied:false}});
  const conflict = routerState({Code:"network_conflict",Running:false,Ready:false,Router:{Applied:false,Sources:[{ID:"kept",Type:"http"}]}});
  const {el,calls} = await session([stopped,conflict]);
  assert.equal(el("toggle").textContent,"启动服务");
  await el("toggle").onclick();
  assert.equal(calls.at(-1).Action,"router_start");
  assert.match(el("note").textContent,/冲突/);
  assert.match(el("note").textContent,/没有改成直连/);
  assert.equal(el("note").textContent.includes("已接管"),false);
  assert.equal(el("lan").textContent,"未接管");
  assert.match(el("routerSources").textContent,/kept · http · 订阅/);
});

test("router mode loopback action does not expose a second subscription manager", async () => {
  const {el,calls} = await session([routerState({})]);
  await el("loopback").onclick();
  assert.equal(el("loopbackPage").hidden,false);
  assert.equal(el("subs").getAttribute("aria-current"),null);
  assert.equal(el("morePage").hidden,true);
  assert.doesNotMatch(visible(el),/手工导入节点|Clash\/Mihomo|追加订阅链接/);
  assert.equal(calls.some(c => c.Action === "router_source_add"),false);
});

test("engine_memory explains the strict overcommit precondition", async () => {
  const stopped = routerState({Running:false,Ready:false,Router:{Applied:false}});
  const memory = routerState({Code:"engine_memory",Running:false,Ready:false,Router:{Applied:false}});
  const {el,calls} = await session([stopped,memory]);
  await el("toggle").onclick();
  assert.equal(calls.at(-1).Action,"router_start");
  assert.match(el("note").textContent,/vm\.overcommit_memory/);
  assert.match(el("note").textContent,/自动调整内存并重试/);
  assert.match(el("note").textContent,/重启后恢复/);
  assert.equal(el("lan").textContent,"未接管");
});

test("engine_memory offers automatic memory fix and calls router_memory_fix", async () => {
  const stopped = routerState({Running:false,Ready:false,Router:{Applied:false}});
  const memory = routerState({Code:"engine_memory",Running:false,Ready:false,Router:{Applied:false}});
  const {el,calls} = await session([stopped,memory]);
  assert.equal(el("prep").hidden,true);
  await el("toggle").onclick();
  assert.equal(el("prep").hidden,false);
  await el("prep").onclick();
  assert.equal(calls.at(-1).Action,"router_memory_fix");
});

test("network_conflict offers automatic conflict fix", async () => {
  const stopped = routerState({Running:false,Ready:false,Router:{Applied:false}});
  const conflict = routerState({Code:"network_conflict",Running:false,Ready:false,Router:{Applied:false}});
  const {el,calls} = await session([stopped,conflict]);
  assert.equal(el("conflictfix").hidden,true);
  await el("toggle").onclick();
  assert.equal(el("conflictfix").hidden,false);
  await el("conflictfix").onclick();
  assert.equal(calls.at(-1).Action,"router_conflict_fix");
});


test("six-section nav: 使用节点 page shows only the current subscription", async () => {
  const observed = observeState();
  observed.Observe.Exit = {State:"observed",Group:"ENTRY",Now:"feed:01",Kind:"selector"};
  observed.Observe.Providers.Items = [
    {ID:"home",Vehicle:"inline",Status:"ready",Nodes:1,Health:[{ID:"home:0",DelayMS:20,CheckedMS:1}]},
    {ID:"feed",Vehicle:"http",Status:"ready",Nodes:12,Health:[{ID:"feed:01",DelayMS:35,CheckedMS:1},{ID:"feed:02",CheckedMS:2}]}
  ];
  const {el} = await session([{...routerState({Router:{Pools:[{ID:"manual",Type:"select",Sources:["feed"]},{ID:"auto",Type:"url-test",Sources:["feed"],Interval:300,Tolerance:50,Timeout:5000}]}}), Observe:observed.Observe}]);
  assert.equal(el("morePage").hidden,true);
  await el("pool").onclick();
  assert.equal(el("morePage").hidden,false);
  assert.equal(el("overview").hidden,true);
  assert.equal(el("pool").getAttribute("aria-current"),"page");
  assert.equal(el("heading").textContent,"使用节点");
  const text = flat(el("moreBody"));
  for (const label of ["当前订阅","feed","节点 02","35 ms","未测","更换订阅"]) {
    assert.match(text,new RegExp(label));
  }
  assert.equal(text.includes("home:0"),false,"其他订阅的节点不应进入当前列表");
  assert.equal(text.includes("节点 0") && text.includes("home"),false);
  assert.equal(/ · select · | · url-test · /.test(text),false,"内部字段措辞不应出现在用户页面");
  assert.equal(text.includes("://"),false);
});

test("six-section nav: 分流规则 page shows rule count, providers and fallback", async () => {
  const {el} = await session([routerState()]);
  await el("rules").onclick();
  assert.equal(el("morePage").hidden,false);
  assert.equal(el("rules").getAttribute("aria-current"),"page");
  const text = flat(el("moreBody"));
  for (const label of ["分流规则集","规则组","源标识","格式","匹配后","状态","2 条规则","兜底 DIRECT","查看顺序"]) {
    assert.match(text,new RegExp(label));
  }
  assert.equal(/规则集 · ads/.test(text),false,"内部字段措辞不应出现在用户页面");
});

test("six-section nav: 带宽实测 page shows observed traffic and calls observe_measure", async () => {
  const {el,calls} = await session([observeState()]);
  await el("bandwidth").onclick();
  assert.equal(el("morePage").hidden,false);
  assert.equal(el("bandwidth").getAttribute("aria-current"),"page");
  assert.match(flat(el("moreBody")),/Mihomo v1\.19\.35/);
  assert.match(flat(el("moreBody")),/下行/);
  assert.match(flat(el("moreBody")),/2\.0 KiB\/s/);
  assert.match(flat(el("moreBody")),/活跃连接/);
  await el("bandMeasure").onclick();
  assert.equal(calls.at(-1).Action,"observe_measure");
});

test("six-section nav: 隐私检查 page is honest about checks it cannot perform", async () => {
  const {el} = await session([routerState()]);
  await el("navPrivacy").onclick();
  assert.equal(el("morePage").hidden,false);
  assert.equal(el("navPrivacy").getAttribute("aria-current"),"page");
  const text = flat(el("moreBody"));
  assert.match(text,/路由器防泄露体检表/);
  assert.match(text,/DNS 解析模式/);
  assert.match(text,/DNS 泄漏/);
  assert.match(text,/待终端复测/);
  assert.match(text,/WebRTC/);
  assert.match(text,/浏览器本地网卡枚举/);
  assert.match(text,/路由器无法改写浏览器本机 mDNS 策略/);
});

test("six-section nav: 隐私检查 keeps unknown readings unknown when Router is absent", async () => {
  const {el} = await session([paired]);
  await el("navPrivacy").onclick();
  assert.equal(el("morePage").hidden,false);
  assert.match(flat(el("moreBody")),/还没有路由器配置/);
});

test("Figma EMPTY parity: no-router pages show designed steps, CTAs and scope note", async () => {
  const {el} = await session([paired]);
  const labels = ["尚未配置","还没有路由器配置","先添加订阅并选用其中一条","1 添加订阅","2 选用一条",
    "3 核对当前出口","编辑路由配置后，再回到这里核对","同一空态也适用于 分流规则、带宽实测、隐私检查 页"];
  for (const nav of ["pool","subs","rules","navPrivacy"]) {
    await el(nav).onclick();
    assert.equal(el(nav).getAttribute("aria-current"),"page");
    const text = flat(el("moreBody"));
    for (const label of labels) assert.match(text,new RegExp(label.replace(/[.?，、]/g,"\\$&")));
    const actions = flat(el("moreActions"));
    assert.match(actions,/编辑路由配置/);
    assert.match(actions,/订阅管理/);
    assert.equal(el("emptyRoute").className,"primary");
  }
  await el("emptyRoute").onclick();
  assert.equal(el("router").hidden,false);
  await el("navPrivacy").onclick();
  await el("emptySubs").onclick();
  assert.equal(el("morePage").hidden,false);
  assert.doesNotMatch(pageHtml,/id="edit"/);
  assert.equal(el("heading").textContent,"订阅管理");
  assert.equal(el("subs").getAttribute("aria-current"),"page");
  assert.doesNotMatch(pageHtml,/id="routerSourceManager"/,"旧订阅来源管理页已移除");
});

test("six-section nav: returning to 网络总览 clears the extra nav page highlight", async () => {
  const {el} = await session([routerState()]);
  await el("pool").onclick();
  assert.equal(el("pool").getAttribute("aria-current"),"page");
  await el("home").onclick();
  assert.equal(el("overview").hidden,false);
  assert.equal(el("home").getAttribute("aria-current"),"page");
  assert.equal(el("pool").getAttribute("aria-current"),null);
});


test("overview uses observed actual exit and realtime traffic for router mode", async () => {
  const st = {...routerState(), Observe: observeState().Observe};
  const {el} = await session([st]);
  assert.equal(el("active").textContent,"节点 02");
  assert.equal(el("live").textContent,"节点 02");
  assert.match(el("local").textContent,/内核运行中/);
  assert.match(flat(el("statStrip")),/2\.0 KiB\/s/);
  assert.match(flat(el("statStrip")),/1\.0 KiB\/s/);
});

test("overview keeps the pool summary when observation readouts are unknown", async () => {
  const st = {...routerState(), Observe: {State:"unavailable"}};
  const {el} = await session([st]);
  assert.equal(el("active").textContent,"直连");
  assert.equal(el("active").textContent.includes("http"),false);
  assert.equal(el("live").textContent,"直连");
  assert.match(el("local").textContent,/内核运行中/);
  assert.ok(!el("live").textContent.includes("↓"));
});


test("subscription line shows node count for http sources when the count is known", async () => {
  const st = routerState();
  st.Router.Sources = [{ID:"feed",Type:"http",Nodes:4}];
  st.Router.Pools = [{ID:"manual",Type:"select",Sources:["feed"]}];
  const {el} = await session([st]);
  await el("subs").onclick();
  assert.match(flat(el("moreBody")),/feed/);
  assert.match(flat(el("moreBody")),/4 个节点/);
});


test("DNS field labels are plain-language (A11)", () => {
  for (const raw of ["defaultNameserver","proxyServerNameserver","directNameserver","nameserverPolicy","respectRules"]) {
    assert.ok(!pageHtml.includes(">"+raw+"<"), raw);
  }
  assert.match(pageHtml, /默认 DNS/);
  assert.match(pageHtml, /上游 DNS/);
});

test("observe measure keeps the overview panel and does not enter recheck", async () => {
  const measured = {...observeState(), Code:"measured", Measure:{State:"observed",DownloadBPS:"25000",Bytes:"25000",Millis:1000,DelayMS:35,Source:"controller",AtMS:1700000000000}};
  const {el,calls} = await session([observeState(), measured]);
  await el("observeActions").children.find(x => x.textContent === "带宽测速").onclick();
  assert.equal(calls.at(-1).Action,"observe_measure");
  assert.equal("Operation" in calls.at(-1),false);
  assert.equal(el("overview").hidden,false);
  assert.equal(el("heading").textContent,"网络总览");
  assert.equal(el("badge").textContent,"本机代理运行中");
  assert.match(el("note").textContent,/带宽测速完成/);
});

test("working keeps the current panel visible instead of collapsing the page", async () => {
  const stopped = {...paired, Running:false, Ready:false, Code:"idle"};
  let op;
  const workingView = () => ({Code:"working",Revision:1,Running:false,Ready:true,Known:true,Operation:op});
  const {el,calls} = await session([
    stopped,
    request => { op = request.Operation; return workingView(); },
    workingView,
    () => ({...stopped, Running:true, Code:"started", Operation:op})
  ]);
  await el("toggle").onclick();
  assert.equal(calls[1].Action,"start");
  assert.equal(calls[1].Operation.length,32);
  assert.equal(el("overview").hidden,false,"working must keep the current panel");
  assert.equal(el("heading").textContent,"网络总览");
  assert.equal(el("badge").textContent,"处理中");
  assert.match(el("note").textContent,/正在处理/);
  const aspReadsBeforePoll = el.urls.filter(url => url === path).length;
  await new Promise(resolve => setTimeout(resolve, 4500));
  assert.equal(el("overview").hidden,false);
  assert.equal(el("heading").textContent,"网络总览");
  assert.equal(el("badge").textContent,"本机代理运行中");
  assert.match(el("note").textContent,/已启动/);
  assert.equal("Operation" in calls.at(-1),false,"status polls never send Operation");
  assert.equal(el.urls.filter(url => url === path).length,aspReadsBeforePoll,"working status poll reuses the recent ASP check");
});


test("pending router preview stays on overview and can be opened without losing its decisions", async () => {
  const confirm = "b".repeat(32);
  const pending = routerState({
    Code:"preview",
    Preview:{Confirm:confirm,Expires:Date.now()+120000,Checked:true},
    Router:{Confirm:confirm,Expires:Date.now()+120000,Checked:true}
  });
  const {el} = await session([routerState(), pending]);
  await el("read").onclick();
  assert.equal(el("overview").hidden,false);
  assert.equal(el.nav.hidden,false);
  assert.match(el("note").textContent,/路由预览待处理/);
  assert.equal(el("routeReview").hidden,true);
  assert.equal(el("route").textContent,"路由预览");
  await el("route").onclick();
  assert.equal(el("routeReview").hidden,false);
  assert.equal(el("routeApply").hidden,false);
  assert.equal(el("routeApply").textContent,"确认切换");
  assert.equal(el("routeApply").disabled,false);
  assert.equal(el("routeCancel").hidden,false);
  assert.equal(typeof el("routeApply").onclick,"function");
  assert.equal(typeof el("routeCancel").onclick,"function");
});

test("pending router preview status stays on subscriptions without clobbering inline preview", async () => {
  const pending = routerState({
    Code:"preview",
    Preview:{Confirm:"a".repeat(32),Expires:Date.now()+120000,Checked:true},
    Router:{Confirm:"a".repeat(32),Expires:Date.now()+120000,Checked:true}
  });
  const {el} = await session([routerState(), pending]);
  await el("subs").onclick();
  await new Promise(resolve => setTimeout(resolve, 250));
  assert.equal(el("morePage").hidden,false);
  assert.equal(el.nav.hidden,false);
  assert.equal(el("heading").textContent,"订阅管理");
  assert.equal(el("note").textContent.includes("路由预览待处理"),false);
  assert.equal(el("subs-confirm").textContent,"确认并应用");
  assert.equal(el("routeReview").hidden,true);
});

test("first known status may open a pending router preview", async () => {
  const pending = routerState({
    Code:"preview",
    Preview:{Confirm:"d".repeat(32),Expires:Date.now()+120000,Checked:true},
    Router:{Confirm:"d".repeat(32),Expires:Date.now()+120000,Checked:true}
  });
  const {el} = await session([pending]);
  assert.equal(el("routeReview").hidden,false);
  assert.equal(el.nav.hidden,false);
  assert.equal(el("routeApply").textContent,"确认切换");
  assert.equal(el("routeCancel").hidden,false);
});

test("protocol preview after overview opens subscription review without router preview notice", async () => {
  const protocols = {...paired,Code:"preview",Preview:{Protocols:["vless","trojan"],Index:0,Excluded:0,Expires:Date.now()+120000,Confirm:"f".repeat(32),Checked:true}};
  const {el} = await session([paired,protocols]);
  await el("read").onclick();
  assert.equal(el("review").hidden,false);
  assert.equal(el("overview").hidden,true);
  assert.doesNotMatch(el("note").textContent,/路由预览待处理/);
  assert.equal(el("route").hidden,true,"protocol previews must not depend on the router preview control");
});

test("recovery and subscription protocol previews keep their required takeovers", async () => {
  const recovered = routerState({Code:"recovery",Recovery:true});
  const recovery = await session([recovered]);
  assert.equal(recovery.el("recovery").hidden,false);
  assert.equal(recovery.el("routeReview").hidden,true);

  const protocols = {...paired,Code:"preview",Preview:{Protocols:["vless","trojan"],Index:0,Excluded:0,Expires:Date.now()+120000,Confirm:"e".repeat(32),Checked:true}};
  const review = await session([protocols]);
  assert.equal(review.el("review").hidden,false);
  assert.equal(review.el("routeReview").hidden,true);
});

test("failed working poll restores known sidebar and replaces the processing banner", async () => {
  const working = {...paired,Running:false,Code:"working"};
  const {el} = await session([
    observeState(),
    request => request.Action==="start" ? working : (() => { throw new Error("status unavailable"); })()
  ]);
  await el("toggle").onclick();
  await new Promise(resolve => setTimeout(resolve, 2200));
  assert.equal(el.nav.hidden,false);
  assert.equal(el("read").hidden,false);
  assert.equal(el("read").textContent,"重新核对状态");
  assert.match(el("note").textContent,/重新核对状态/);
  assert.doesNotMatch(el("note").textContent,/正在处理/);
});

test("failed recheck keeps the current panel visible with a warning", async () => {
  const {el} = await session([observeState(), {Code:"unknown",Known:false,Revision:0}]);
  el.nav.hidden = true;
  await el("read").onclick();
  assert.equal(el.nav.hidden,false,"a failed read restores the sidebar from the last known status");
  assert.equal(el("overview").hidden,false,"recheck failure must not blank the page");
  assert.equal(el("heading").textContent,"网络总览");
  assert.equal(el("badge").textContent,"待核对");
  assert.equal(el("read").hidden,false);
  assert.equal(el("note").className,"warn");
  assert.ok(el("note").textContent.length > 0);
  assert.equal(el("observeCard").hidden,false);
});

test("bandwidth measurement stays on the bandwidth page", async () => {
  const measured = {...observeState(), Code:"measured", Measure:{State:"observed",DownloadBPS:"25000",Bytes:"25000",Millis:1000,DelayMS:35,Source:"controller",AtMS:1700000000000}};
  const {el,calls} = await session([observeState(), measured]);
  await el("bandwidth").onclick();
  assert.equal(el("morePage").hidden,false);
  await el("bandMeasure").onclick();
  assert.equal(calls.at(-1).Action,"observe_measure");
  assert.equal("Operation" in calls.at(-1),false);
  assert.equal(el("morePage").hidden,false,"measure must stay on the bandwidth page");
  assert.equal(el("overview").hidden,true);
  assert.equal(el("bandwidth").getAttribute("aria-current"),"page");
  assert.equal(el("heading").textContent,"带宽实测");
  assert.match(el("note").textContent,/带宽测速完成/);
  assert.match(flat(el("moreBody")),/下行/);
  assert.ok(el("moreActions").children.some(x => x.id === "bandMeasure"), "measure button must be rebuilt");
});

test("rechecking status keeps the current section open", async () => {
  const {el} = await session([observeState(), observeState()]);
  await el("bandwidth").onclick();
  await el("read").onclick();
  assert.equal(el("morePage").hidden,false);
  assert.equal(el("overview").hidden,true);
  assert.equal(el("heading").textContent,"带宽实测");
  assert.equal(el("bandwidth").getAttribute("aria-current"),"page");
});

test("rechecking status keeps loopback node input on its dedicated page", async () => {
  const {el} = await session([paired, paired]);
  await el("loopback").onclick();
  el("link").value = "https://draft.example/sub";
  await el("read").onclick();
  assert.equal(el("loopbackPage").hidden,false);
  assert.doesNotMatch(pageHtml,/id="edit"/);
  assert.equal(el("heading").textContent,"本机回环订阅");
  assert.equal(el("link").value,"https://draft.example/sub");
});

test("observe facts use full-width card rows and empty action bars collapse", () => {
  const css = readFileSync(join(__dirname,"center.css"),"utf8");
  assert.match(pageHtml, /<dl id="observeFacts" class="mini">/);
  assert.match(css, /\.mini \.row\{[^}]*grid-column:1\/-1/);
  assert.match(css, /#observeEvents\{[^}]*flex-wrap:wrap/);
  assert.match(css, /\.buttons:empty\{display:none\}/);
  assert.match(css, /html\{[^}]*scrollbar-gutter:stable/);
  assert.doesNotMatch(css, /#note\{[^}]*position:fixed/);
  assert.match(css, /\.parityFlow\{[^}]*grid-template-columns:1fr auto/);
  assert.match(css, /\.parityCandidate\.on\{/);
});

test("canceling a first router preview returns to the router form", async () => {
  const confirm = "f".repeat(32);
  const preview = {...paired, Code:"preview",
    Preview:{Confirm:confirm,Expires:Date.now()+120000,Checked:true},
    Router:{Confirm:confirm,Expires:Date.now()+120000,Checked:true,Fallback:"DIRECT",
      Sources:[{ID:"home",Type:"inline",Nodes:1}],Pools:[{ID:"manual",Type:"select",Sources:["home"]}]}};
  const canceled = {...paired, Code:"canceled"};
  const {el,calls} = await session([paired, preview, canceled]);
  baseRoute(el);
  await el("routePreview").onclick();
  assert.equal(el("routeReview").hidden,false);
  await el("routeCancel").onclick();
  assert.equal(calls.at(-1).Action,"router_cancel");
  assert.equal(el("router").hidden,false);
  assert.equal(el("heading").textContent,"路由模式");
  assert.match(flat(el("sourceList")),/home · inline/);
});

test("section changes scroll to top while same-section updates keep the position", async () => {
  const {el} = await session([observeState(), observeState()]);
  el.scrolled.length = 0;
  await el("bandwidth").onclick();
  assert.deepEqual(el.scrolled, [[0,0]]);
  el.scrolled.length = 0;
  await el("read").onclick();
  assert.equal(el("morePage").hidden,false);
  assert.deepEqual(el.scrolled, []);
  await el("home").onclick();
  assert.deepEqual(el.scrolled, [[0,0]]);
});

test("Figma parity: 使用节点 lists only current-subscription nodes and keeps unmeasured delay honest", async () => {
  const observed = observeState();
  observed.Observe.Exit = {State:"observed",Group:"manual",Now:"feed:01",Kind:"Selector"};
  observed.Observe.Groups.Items = [
    {ID:"ENTRY",Kind:"Selector",Members:2,Now:"manual",NowState:"observed"},
    {ID:"auto",Kind:"URLTest",Members:2,Now:"feed:01",NowState:"observed"},
    {ID:"manual",Kind:"Selector",Members:2,Now:"feed:01",NowState:"observed"}
  ];
  observed.Observe.Providers.Items = [
    {ID:"home",Vehicle:"inline",Status:"ready",Nodes:1,Health:[{ID:"home:0",DelayMS:18,CheckedMS:1}]},
    {ID:"feed",Vehicle:"http",Status:"ready",Nodes:2,Health:[{ID:"feed:01",DelayMS:35,CheckedMS:1},{ID:"feed:02",CheckedMS:2}]}
  ];
  const {el,calls} = await session([{...routerState({Router:{Pools:[{ID:"manual",Type:"select",Sources:["feed"]},{ID:"auto",Type:"url-test",Sources:["feed"],Interval:300,Tolerance:0,Timeout:5000}]}}), Observe:observed.Observe}]);
  await el("pool").onclick();
  const text = flat(el("moreBody"));
  assert.match(text,/当前订阅/);
  assert.match(text,/feed:01|节点 02/);
  assert.match(text,/35 ms/);
  assert.match(text,/未测/);
  assert.doesNotMatch(text,/未测.*0 ms|0 ms/);
  assert.equal(text.includes("home:0"),false);
  assert.equal(/ · select · /.test(text),false,"内部字段措辞不应出现在用户页面");
  await el("node-pick-1").onclick();
  assert.equal(calls.at(-1).Action,"observe_select");
  assert.equal(calls.at(-1).ObserveGroup,"manual");
  assert.equal(calls.at(-1).ObserveNode,"feed:02");
  await el("poolAuto").onclick();
  assert.equal(calls.at(-1).Action,"observe_auto");
  assert.equal(calls.at(-1).ObserveGroup,"ENTRY","自动优选必须打到带自动成员的选择组，manual 会被后端拒绝");
});

test("Figma parity: 订阅管理 shows real sync reading and a per-source update action", async () => {
  const observe = {...observeState().Observe, Providers:{State:"observed",Items:[
    {ID:"feed",Vehicle:"http",Status:"ready",Nodes:12,UpdatedMS:Date.now()-180000,
      Health:[{ID:"feed:01",DelayMS:35,CheckedMS:1},{ID:"feed:02",CheckedMS:2}]}
  ]}};
  const {el,calls} = await session([routerState({Observe:observe})]);
  await el("subs").onclick();
  const text = flat(el("moreBody"));
  assert.match(text,/3 分钟前/,"最近同步应显示观测到的 provider 更新时间");
  assert.doesNotMatch(text,/最近同步未采集/);
  assert.match(text,/12 个节点/,"节点数应使用观测到的读数");
  assert.match(text,/用量未采集/);
  assert.match(flat(el("usageFacts")),/3 分钟前/,"总览用量卡的最近同步也应使用真实读数");
  const update = el("subs-refresh-1");
  assert.equal(typeof update.onclick,"function","HTTP 来源应有检查更新按钮");
  await update.onclick();
  assert.equal(calls.at(-1).Action,"observe_refresh");
  assert.equal(calls.at(-1).ObserveProvider,"feed");
  assert.throws(()=>el("subs-refresh-0"),/has no/,"内联节点来源不应提供订阅更新按钮");
});

test("Figma parity: 订阅管理 presents a source overview before the editor", async () => {
  const {el,calls} = await session([routerState()]);
  await el("subs").onclick();
  assert.equal(el("morePage").hidden,false);
  assert.equal(el("subs").getAttribute("aria-current"),"page");
  const text = flat(el("moreBody"));
  for (const label of ["当前使用","订阅链接","本地节点","已保存","用量未采集"]) {
    assert.match(text,new RegExp(label.replace(/[.?]/g,"\\$&")));
  }
  assert.equal(el("subsAddLink").textContent,"添加订阅链接");
  assert.throws(()=>el("subName"),/has no/,"添加表单应在点添加订阅链接后才出现");
  assert.equal(/来源 ID|间隔秒|池 ID|全部来源|加入的节点池/.test(text),false);
  assert.equal(text.includes("token-value"),false);
  assert.equal(text.includes("secret.example"),false);
  await el("subsAdd").onclick();
  assert.equal(el("morePage").hidden,false);
  assert.doesNotMatch(pageHtml,/id="edit"/);
  assert.equal(el("heading").textContent,"订阅管理");
  assert.equal(el("subs").getAttribute("aria-current"),"page");
  assert.equal(el.focused(),el("subShareLink"));
});

test("Figma parity: 分流规则 presents a rule-set table with update and edit actions", async () => {
  const {el,calls} = await session([routerState()]);
  await el("rules").onclick();
  const text = flat(el("moreBody"));
  for (const label of ["规则组","源标识","格式","匹配后","状态","条规则","查看顺序"]) {
    assert.match(text,new RegExp(label));
  }
  assert.equal(calls.some(call => call.Action==="observe_refresh"),false);
  await el("rulesRefresh").onclick();
  assert.equal(calls.at(-1).Action,"observe_refresh");
  await el("rulesEdit").onclick();
  assert.equal(el("router").hidden,false);
});

test("Figma parity: 带宽实测 shows the measured reading from the action view", async () => {
  const measured = {...observeState(), Code:"measured", Measure:{State:"observed", DownloadBPS:25000,
    Bytes:25000, Millis:1000, Source:"controller", AtMS:1700000000000, DelayMS:35}};
  const {el} = await session([measured]);
  await el("bandwidth").onclick();
  const text = flat(el("moreBody"));
  assert.match(text,/本次读数/);
  assert.match(text,/24\.4 KiB\/s/);
  assert.match(text,/1000 ms/);
  assert.match(text,/35 ms/);
});

test("Figma parity: 带宽实测 shows a zero reading returned as a decimal string", async () => {
  const measured = {...observeState(), Code:"measured", Measure:{State:"observed", DownloadBPS:"0",
    Bytes:"0", Millis:999, Source:"controller", AtMS:1700000000000, DelayMS:35}};
  const {el} = await session([measured]);
  await el("bandwidth").onclick();
  const rows = flat(el("moreBody"));
  assert.match(rows,/本次读数0 B\/s/);
  assert.match(rows,/999 ms/);
  assert.doesNotMatch(rows,/本次读数未知/);
});

test("Figma parity / UI-09: 带宽实测 explains honest read-only 2s traffic window", async () => {
  const {el,calls} = await session([observeState()]);
  await el("bandwidth").onclick();
  const text = flat(el("moreBody"));
  for (const label of ["采样说明","执行端","当前出口","采样结果","尚未采样","只读 2 秒控制器流量窗口"]) {
    assert.match(text,new RegExp(label));
  }
  assert.equal(text.includes("会占用订阅流量"),false);
  assert.equal(text.includes("模拟预检"),false);
  assert.match(el("intro").textContent,/2 秒流量窗口/);
  await el("bandMeasure").onclick();
  assert.equal(calls.at(-1).Action,"observe_measure");
});

test("Figma parity: 隐私检查 shows three evidence layers and terminal retest", async () => {
  const {el} = await session([routerState()]);
  await el("navPrivacy").onclick();
  const text = flat(el("moreBody"));
  for (const label of ["路由器防泄露体检表","DNS 解析模式","上游 DNS 加密与跟随规则","切节点自动断开旧连接","节点 UDP 转发","WebRTC STUN / DoT / QUIC 防绕过守卫","浏览器本地网卡枚举","怎样复测？"]) {
    assert.match(text,new RegExp(label.replace(/[.?，、/]/g,"\\$&")));
  }
  assert.match(flat(el("moreActions")),/返回网络总览/);
  await el("privacyHome").onclick();
  assert.equal(el("overview").hidden,false);
});

test("privacy audit: unhardened router shows warnings and one-click harden stays inline", async () => {
  const confirm = "c".repeat(32);
  const unhardened = routerState({Router:{DNSEnhancedMode:"redir-host",DNSEncrypted:false,DNSRespectRules:false,PrivacyGuard:false,Wired:true}});
  const preview = routerState({
    Code:"preview",
    Preview:{Confirm:confirm,Expires:Date.now()+120000,Checked:true},
    Router:{Confirm:confirm,Expires:Date.now()+120000,Checked:true,DNSEnhancedMode:"fake-ip",DNSEncrypted:true,DNSRespectRules:true,PrivacyGuard:true,Wired:true}
  });
  const {el,calls} = await session([unhardened, preview]);
  await el("navPrivacy").onclick();
  const text = flat(el("moreBody"));
  assert.match(text,/redir-host/);
  assert.match(text,/建议升级为 fake-ip/);
  assert.match(text,/明文 UDP/);
  assert.match(text,/未启用/);
  assert.match(text,/override\.udp: true/);
  assert.equal(el("privacyHarden").textContent,"一键防泄露加固");
  assert.equal(el("privacyHarden").getAttribute("class"),"primary");
  await el("privacyHarden").onclick();
  assert.equal(calls.at(-1).Action,"router_privacy_harden");
  assert.deepEqual(Object.keys(calls.at(-1)).filter(k => !["Action","Revision","Operation"].includes(k)),[]);
  assert.equal(el("morePage").hidden,false);
  assert.equal(el("navPrivacy").getAttribute("aria-current"),"page");
  assert.equal(el("routeReview").hidden,true);
  assert.equal(el("privacy-confirm").textContent,"确认并应用");
  assert.equal(el("privacy-discard").textContent,"放弃预览");
  assert.equal(flat(el("moreBody")).includes("防泄露已加固"),false);
  assert.equal(el("note").textContent.includes("路由预览待处理"),false);
  assert.equal(flat(el("moreBody")).includes("tls://1.1.1.1"),false);
  assert.equal(flat(el("moreBody")).includes("1.1.1.1"),false);
});

test("privacy audit: hardened router shows mint status and hides the harden CTA", async () => {
  const {el} = await session([routerState({Router:{DNSEnhancedMode:"fake-ip",DNSEncrypted:true,DNSRespectRules:true,PrivacyGuard:true,Wired:true}})]);
  await el("navPrivacy").onclick();
  const text = flat(el("moreBody")) + "\n" + flat(el("moreActions"));
  assert.match(text,/fake-ip（已开启，远端解析无本地泄露）/);
  assert.match(text,/tls:\/\/ 加密 DoT \+ respect-rules（已加固）/);
  assert.match(text,/已启用：阻断局域网 STUN/);
  assert.match(text,/防泄露已加固/);
  assert.doesNotMatch(flat(el("moreActions")),/一键防泄露加固/);
  assert.throws(() => el("privacyHarden"));
});

test("privacy audit: preview keeps saved wired state and does not claim already hardened", async () => {
  const confirm = "c".repeat(32);
  const preview = routerState({
    Code:"preview",
    SavedWired:true,
    Preview:{Confirm:confirm,Expires:Date.now()+120000,Checked:true},
    Router:{Confirm:confirm,Expires:Date.now()+120000,Checked:true,DNSEnhancedMode:"fake-ip",DNSEncrypted:true,DNSRespectRules:true,PrivacyGuard:true,Wired:false}
  });
  const {el} = await session([preview]);
  await el("navPrivacy").onclick();
  const text = flat(el("moreBody"));
  assert.equal(text.includes("防泄露已加固"),false);
  assert.match(text,/已记录套用/);
  assert.equal(text.includes("未接线或未采集"),false);
});

test("Figma parity: 网络总览 adds usage, switch history and cross-page links", async () => {
  const {el} = await session([observeState()]);
  for (const label of ["最近 60 秒","最近切换","家庭订阅用量","分流与隐私","查看分流规则","隐私检查"]) {
    assert.match(pageHtml,new RegExp(label));
  }
  assert.match(flat(el("usageFacts")),/本期用量未采集/);
  assert.match(flat(el("switchList")),/延迟/);
  await el("overviewRules").onclick();
  assert.equal(el("rules").getAttribute("aria-current"),"page");
});

test("subscription management: delete asks for explicit confirmation before removing", async () => {
  const {el,calls} = await session([routerState()]);
  await el("subs").onclick();
  const before = calls.length;
  const del = el("subs-del-1");
  assert.equal(typeof del.onclick,"function","HTTP 订阅应可直接点删除");
  assert.match(flat(el("moreBody")),/订阅链接/,"HTTP 来源应明确标为订阅链接");
  assert.match(flat(el("moreBody")),/本地节点/,"内联来源应明确标为本地节点而非订阅");
  await del.onclick();
  assert.equal(calls.length,before,"点删除应先弹出确认而不是立即改动路由器");
  assert.match(flat(el("moreBody")),/确认删除/,"删除前应有明确确认卡片");
  assert.match(flat(el("moreBody")),/删除 feed/,"确认卡片应点名被删订阅");
  await el("subs-del-cancel").onclick();
  assert.equal(calls.length,before,"取消不应发送动作");
  await el("subs-del-1").onclick();
  await el("subs-del-ok").onclick();
  for (let i=0;i<8 && !calls.some(call => call.Action==="router_source_remove");i++) {
    await new Promise(r => setTimeout(r,3));
  }
  const removal = calls.find(call => call.Action==="router_source_remove");
  assert.ok(removal,"确认删除应发送 router_source_remove");
  assert.equal(removal.SourceID,"feed");
  assert.equal(typeof el("subs-del-0").onclick,"function","内联节点也应可删除");
});

test("subscription management: plain add form calls router_source_add without buried editor", async () => {
  const {el,calls} = await session([routerState()]);
  await el("subs").onclick();
  await el("subsAddLink").onclick();
  el("subName").value = "my_sub";
  el("subUrl").value = "https://sub.example/abc?token=demo";
  el("subInterval").value = "60";
  let add;
  for (let i=0;i<8 && !add;i++) {
    await el("subAddBtn").onclick();
    add = calls.find(call => call.Action==="router_source_add");
    if (!add) await new Promise(r => setTimeout(r,3));
  }
  assert.ok(add,"应发送 router_source_add");
  assert.equal(add.SourceID,"my_sub");
  assert.equal(add.SourceURL,"https://sub.example/abc?token=demo");
  assert.equal(add.SourceInterval,3600);
  assert.equal(add.AllowHTTP,false);
});

test("subscription name is inferred from the link and can be left blank for the router", async () => {
  const {el,calls} = await session([routerState()]);
  await el("subs").onclick();
  await el("subsAddLink").onclick();
  el("subUrl").value = "https://worker.example.org/subscribe/secret?token=demo";
  el("subUrl").oninput();
  assert.equal(el("subName").value, "worker.example.org", "host becomes a clean suggested name");
  el("subName").value = "";
  el("subInterval").value = "60";
  let add;
  for (let i=0;i<8 && !add;i++) {
    await el("subAddBtn").onclick();
    add = calls.find(call => call.Action==="router_source_add");
    if (!add) await new Promise(r => setTimeout(r,3));
  }
  assert.ok(add, "a blank name must still submit so the router can infer it from the subscription header");
  assert.equal(add.SourceID, "");
  assert.equal(add.SourceURL, "https://worker.example.org/subscribe/secret?token=demo");
});

test("subscription preview surfaces the sanitized auto-detected name", async () => {
  const {el} = await session([routerState({Code:"preview",Router:{SuggestedName:"日本竞速",Confirm:"c".repeat(32),Expires:Date.now()+120000}})]);
  await el("read").onclick();
  await el("subs").onclick();
  assert.match(flat(el("moreBody")),/已自动识别订阅名称：日本竞速/);
  assert.doesNotMatch(flat(el("moreBody")),/secret\.example/);
});

test("proxy page offers test-all, group fastest delay and unpin", async () => {
  const view = routerState({Router:{NodeGroups:[
    {Index:0,Label:"日本竞速",Source:"feed",Members:[0,1]},
    {Index:1,Label:"美国竞速",Source:"feed",Members:[2]}
  ]}});
  view.Observe = {
    State:"observed", Version:"v1.19.35", PID:321,
    Exit:{State:"observed",Group:"ENTRY",Now:"feed:01",Kind:"selector"},
    Groups:{State:"observed",Items:[
      {ID:"ENTRY",Kind:"Selector",Members:2,Now:"feed:01",NowState:"observed"},
      {ID:"auto",Kind:"URLTest",Members:3,Now:"feed:01",NowState:"observed"}
    ]},
    Providers:{State:"observed",Items:[
      {ID:"feed",Vehicle:"http",Status:"ready",Nodes:3,Health:[
        {ID:"feed:01",DelayMS:224,CheckedMS:1},{ID:"feed:02",DelayMS:248,CheckedMS:1}
      ]}
    ]}
  };
  const {el,calls} = await session([view,view,view]);
  await el("pool").onclick();
  const text = flat(el("moreBody"));
  assert.match(text, /全部测速/);
  assert.match(text, /日本竞速/);
  assert.match(text, /最快 224 ms/);
  assert.match(text, /取消固定/);
  assert.throws(() => el("poolUnpin"), /has no/, "should not render duplicate #poolUnpin alongside #poolAuto");
  await el("poolTestAll").onclick();
  assert.ok(calls.some(call => call.Action==="observe_delay"), "全部测速应对当前订阅节点发起延迟探测");
  await el("poolAuto").onclick();
  assert.ok(calls.some(call => call.Action==="observe_auto"), "取消固定应恢复自动选最快");
});

test("subscription management: switching the current subscription asks before router_pool_set", async () => {
  const observed = observeState();
  const {el,calls} = await session([{...routerState({Router:{Pools:[{ID:"manual",Type:"select",Sources:["home"]},{ID:"auto",Type:"url-test",Sources:["home"],Interval:300,Tolerance:50,Timeout:5000}]}}), Observe:observed.Observe}]);
  await el("subs").onclick();
  const before = calls.length;
  assert.match(flat(el("moreBody")),/当前使用/);
  assert.match(flat(el("moreBody")),/home/);
  await el("subs-use-1").onclick();
  assert.equal(calls.length,before,"点使用这条应先确认，不立即改路由器");
  const text = flat(el("moreBody"));
  assert.match(text,/从 home 切换到 feed/);
  assert.match(text,/不会把两条订阅的节点混在一起/);
  assert.doesNotMatch(text,/这次不会改：auto/,"只使用原订阅的自动池应一起切换，不能留在旧订阅");
  await el("subs-switch-cancel").onclick();
  assert.equal(calls.length,before,"取消切换不应发送动作");
  await el("subs-use-1").onclick();
  await el("subs-switch-ok").onclick();
  for (let i=0;i<8 && !calls.some(call => call.Action==="router_use_source");i++) {
    await new Promise(r => setTimeout(r,3));
  }
  const change = calls.find(call => call.Action==="router_use_source");
  assert.ok(change,"确认切换应发送 router_use_source");
  assert.equal(change.SourceID,"feed");
  assert.deepEqual(change.SourcePools,["home"]);
  assert.equal(change.SourceURL,undefined);
});

test("subscription management: pending preview shows confirm and discard actions", async () => {
  const {el,calls} = await session([routerState({Router:{Confirm:"confirm-token-1"}})]);
  await el("subs").onclick();
  const text = flat(el("moreBody"));
  assert.match(text,/确认并应用/,"待确认变更应给出明确确认动作");
  assert.match(text,/放弃预览/,"待确认变更应可放弃");
  await el("subs-confirm").onclick();
  assert.equal(calls.at(-1).Action,"router_apply");
  assert.equal(calls.at(-1).Confirm,"confirm-token-1");
  await el("subs-discard").onclick();
  assert.equal(calls.at(-1).Action,"router_cancel");
  assert.equal(calls.at(-1).Confirm,"confirm-token-1");
});

test("node and overview copy say 直连 instead of raw DIRECT", async () => {
  const observed = observeState();
  observed.Observe.Exit = {State:"observed",Group:"GLOBAL",Now:"DIRECT",Kind:"direct"};
  const {el} = await session([{...routerState(), Observe:observed.Observe}]);
  assert.doesNotMatch(el("exitName").textContent,/DIRECT/);
  await el("pool").onclick();
  const text = flat(el("moreBody"));
  assert.match(text,/当前出口 直连/);
  assert.doesNotMatch(text,/当前出口 DIRECT/);
});

test("expired preview stays in the page instead of covering the footer", async () => {
  const {el} = await session([routerState({Code:"expired"})]);
  assert.equal(el("heading").textContent,"网络总览");
  assert.match(el("note").textContent,/预览已过期/);
  assert.equal(el("note").hidden,true,"过期提示不应继续挡住页面底部");
  assert.match(flat(el("overview")),/预览已过期/);
  await el("subs").onclick();
  assert.equal(el("note").hidden,true);
  assert.match(flat(el("moreBody")),/预览已过期/);
});

test("visual overview: shows a readable flow and plain stat cards", async () => {
  const {el} = await session([routerState({Observe:observeState().Observe})]);
  assert.equal(el("flowStrip").hidden,false,"总览应有可读的链路可视化");
  const flow = flat(el("flowStrip"));
  for (const label of ["订阅链接","当前订阅","当前出口","Wi-Fi 终端"]) {
    assert.match(flow,new RegExp(label));
  }
  assert.match(flow,/→/,"链路可视化应画出方向箭头");
  assert.match(flow,/直连（未走订阅）|正在走订阅节点/,"出口应说人话，不只显示 DIRECT");
  assert.match(flow,/内核运行中 · 未选订阅节点|正在走订阅节点|代理已停止/,"直连且内核运行时不能只写「正在使用」");
  assert.match(flow,/家庭设备目前直连上网|家庭设备按出口上网|Wi-Fi 当前直连/,"终端说明应区分直连与订阅出口");
  assert.match(flow,/已保存未使用/,"应指出哪些订阅已保存但未在使用");
  assert.equal(el("statStrip").hidden,false,"总览应有可读的状态卡片");
  const stats = flat(el("statStrip"));
  assert.match(stats,/实时下行/);
  assert.match(stats,/实时上行/);
  assert.match(stats,/活跃连接/);
});

test("overview does not claim home Wi-Fi follows the exit when takeover rules are gone", async () => {
  const {el} = await session([routerState({
    Router:{Applied:true, Wired:false},
    Observe: observeState().Observe
  })]);
  const flow = flat(el("flowStrip"));
  assert.match(flow, /规则未在|接管规则不在/);
  assert.doesNotMatch(flow, /家庭 Wi-Fi 按此出口上网|家庭设备按出口上网/);
  assert.match(el("local").textContent, /接管规则不在/);
  assert.equal(el("local").textContent.includes("已记录套用"), false);
  assert.equal(el("lan").textContent, "规则未在");
  assert.equal(el("routerApplied").textContent, "规则未在");
});

test("overview selected node is the observed exit, not the saved source list", async () => {
  const stopped = routerState({Running:false, Ready:false, Observe:undefined});
  const {el} = await session([stopped]);
  assert.equal(el("active").textContent.includes("http"), false, "停止时选用节点不应变成来源列表");
  assert.match(el("active").textContent, /未选择|直连|内核未运行/);
});

test("rules page imports a rule link against the saved profile", async () => {
  const {el,calls} = await session([routerState()]);
  await el("rules").onclick();
  await el("rulesAdd").onclick();
  assert.equal(el("heading").textContent, "分流规则", "从链接添加不应掉进空白路由编辑器");
  el("ruleName").value = "ads";
  el("ruleUrl").value = "https://rules.example/ads.txt?token=SECRET-RULE";
  el("ruleTarget").value = "REJECT";
  await el("ruleImport").onclick();
  for (let i=0;i<8 && !calls.some(call => call.Action==="router_rule_add"); i++) await new Promise(r => setTimeout(r,3));
  const call = calls.find(item => item.Action==="router_rule_add");
  assert.ok(call, "应从已保存配置追加规则集");
  assert.equal(call.SourceID, "ads");
  assert.equal(call.SourceURL, "https://rules.example/ads.txt?token=SECRET-RULE");
  assert.deepEqual(call.SourcePools, ["domain", "text", "REJECT"]);
  assert.equal(flat(el("moreBody")).includes("SECRET-RULE"), false);
});

test("node page enables fastest selection inside the current subscription", async () => {
  const observed = observeState();
  observed.Observe.Exit = {State:"observed", Group:"pool", Now:"DIRECT", Kind:"Selector"};
  observed.Observe.Groups.Items = [
    {ID:"GLOBAL", Kind:"Selector", Members:1, Now:"DIRECT", NowState:"observed"},
    {ID:"pool", Kind:"Selector", Members:2, Now:"DIRECT", NowState:"observed"}
  ];
  observed.Observe.Providers.Items = [
    {ID:"feed", Vehicle:"http", Status:"ready", Nodes:2, Health:[{ID:"feed:0", DelayMS:40, CheckedMS:1},{ID:"feed:1", DelayMS:90, CheckedMS:1}]}
  ];
  const manual = {...routerState({Router:{Sources:[{ID:"feed", Type:"http", Nodes:2}], Pools:[{ID:"pool", Type:"select", Sources:["feed"]}], Groups:[], Fallback:"pool"}}), Observe:observed.Observe};
  const {el,calls} = await session([manual]);
  await el("pool").onclick();
  assert.equal(flat(el("moreBody")).includes("自动优选"), true);
  await el("poolAuto").onclick();
  for (let i=0;i<8 && !calls.some(call => call.Action==="router_auto_enable"); i++) await new Promise(r => setTimeout(r,3));
  const enable = calls.find(call => call.Action==="router_auto_enable");
  assert.ok(enable, "只有手动池时应先预览开启当前订阅的自动优选");
  assert.equal(enable.SourceID, "feed");
});

test("overview auto select targets the subscription selector, not GLOBAL", async () => {
  const observed = observeState();
  observed.Observe.Groups.Items = [
    {ID:"GLOBAL", Kind:"Selector", Members:1, Now:"DIRECT", NowState:"observed"},
    {ID:"entry", Kind:"Selector", Members:2, Now:"auto", NowState:"observed"},
    {ID:"auto", Kind:"URLTest", Members:2, Now:"feed:01", NowState:"observed"},
    {ID:"pool", Kind:"Selector", Members:2, Now:"feed:01", NowState:"observed"}
  ];
  observed.Observe.Exit = {State:"observed", Group:"entry", Now:"feed:01", Kind:"selector"};
  const {el,calls} = await session([{...routerState({Router:{Pools:[{ID:"pool", Type:"select", Sources:["feed"]},{ID:"auto", Type:"url-test", Sources:["feed"], Interval:300, Tolerance:0, Timeout:5000}], Groups:["entry"], Fallback:"entry"}}), Observe:observed.Observe}]);
  await el("obs-auto").onclick();
  assert.equal(calls.at(-1).Action, "observe_auto");
  assert.equal(calls.at(-1).ObserveGroup, "entry");
});

test("manual pick returns the entry selector to the manual pool", async () => {
  const observed = observeState();
  observed.Observe.Exit = {State:"observed", Group:"auto", Now:"feed:01", Kind:"node"};
  observed.Observe.Groups.Items = [
    {ID:"GLOBAL", Kind:"Selector", Members:1, Now:"DIRECT", NowState:"observed"},
    {ID:"entry", Kind:"Selector", Members:2, Now:"auto", NowState:"observed"},
    {ID:"auto", Kind:"URLTest", Members:2, Now:"feed:01", NowState:"observed"},
    {ID:"pool", Kind:"Selector", Members:2, Now:"feed:01", NowState:"observed"}
  ];
  observed.Observe.Providers.Items = [
    {ID:"feed", Vehicle:"http", Status:"ready", Nodes:2, Health:[{ID:"feed:01", DelayMS:40, CheckedMS:1},{ID:"feed:02", DelayMS:90, CheckedMS:1}]}
  ];
  const {el,calls} = await session([{...routerState({Router:{Sources:[{ID:"feed", Type:"http", Nodes:2}], Pools:[{ID:"pool", Type:"select", Sources:["feed"]},{ID:"auto", Type:"url-test", Sources:["feed"], Interval:300, Tolerance:0, Timeout:5000}], Groups:["entry"], Fallback:"entry"}}), Observe:observed.Observe}]);
  await el("pool").onclick();
  await el("node-pick-1").onclick();
  const picks = calls.filter(call => call.Action==="observe_select");
  assert.equal(picks.length, 2, "自动优选进行中手选节点应先把策略组切回手动池");
  assert.equal(picks[0].ObserveGroup, "entry");
  assert.equal(picks[0].ObserveNode, "pool");
  assert.equal(picks[1].ObserveGroup, "pool");
  assert.equal(picks[1].ObserveNode, "feed:02");
});

test("switching subscription rewrites every pool that only used the previous subscription", async () => {
  const observed = observeState();
  observed.Observe.Exit = {State:"observed", Group:"pool", Now:"home:0", Kind:"Selector"};
  const {el,calls} = await session([{...routerState({Router:{Pools:[{ID:"pool", Type:"select", Sources:["home"]},{ID:"auto", Type:"url-test", Sources:["home"], Interval:300, Tolerance:0, Timeout:5000},{ID:"side", Type:"select", Sources:["feed"]}]}}), Observe:observed.Observe}]);
  await el("subs").onclick();
  await el("subs-use-1").onclick();
  const text = flat(el("moreBody"));
  assert.match(text, /side/, "仍引用其他来源的节点池应被点名");
  assert.match(text, /当前使用的是哪条订阅/);
  await el("subs-switch-ok").onclick();
  for (let i=0;i<8 && !calls.some(call => call.Action==="router_use_source"); i++) await new Promise(r => setTimeout(r,3));
  const change = calls.find(call => call.Action==="router_use_source");
  assert.ok(change, "确认切换应改掉只使用原订阅的节点池");
  assert.equal(change.SourceID, "feed");
  assert.deepEqual(change.SourcePools, ["home"]);
});

test("node page selects a subscription group without showing node names", async () => {
  const observed = observeState();
  observed.Observe.Providers.Items = [
    {ID:"feed",Vehicle:"http",Status:"ready",Nodes:3,Health:[{ID:"feed:0",DelayMS:40,CheckedMS:1},{ID:"feed:1",DelayMS:90,CheckedMS:1},{ID:"feed:2",DelayMS:20,CheckedMS:1}]}
  ];
  observed.Observe.Exit = {State:"observed", Group:"entry", Now:"feed:0", Kind:"Selector"};
  const state = routerState({
    Router:{
      Sources:[{ID:"feed",Type:"http",Nodes:3}],
      Pools:[{ID:"pool",Type:"select",Sources:["feed"]}],
      NodeGroups:[{Source:"feed",Index:4,Label:"港区 节点",Members:[0,2]}],
      Fallback:"pool"
    },
    Observe:observed.Observe
  });
  const {el,calls} = await session([state]);
  await el("pool").onclick();
  const text = flat(el("moreBody"));
  assert.match(text,/港区 节点/);
  assert.match(text,/2 个节点/);
  assert.equal(text.includes("Node-A"), false);
  await el("node-group-4").onclick();
  for (let i=0;i<8 && !calls.some(call => call.Action==="router_use_group"); i++) await new Promise(r => setTimeout(r,3));
  const call = calls.find(item => item.Action==="router_use_group");
  assert.ok(call, "选用节点组应先预览");
  assert.equal(call.SourceID, "feed");
  assert.deepEqual(call.SourcePools, ["4"]);
});

test("rules page previews the route-kit chain", async () => {
  const {el,calls} = await session([routerState({Router:{RuleSets:[{ID:"ads",Behavior:"domain",Format:"mrs",Target:"REJECT"}]}})]);
  await el("rules").onclick();
  const text = flat(el("moreBody"));
  assert.match(text,/域名 · MRS/);
  assert.match(text,/拒绝/);
  assert.match(text,/route-kit/);
  assert.match(text,/v2026\.12\.13\.1/);
  await el("rulesChain").onclick();
  for (let i=0;i<8 && !calls.some(call => call.Action==="router_rule_chain"); i++) await new Promise(r => setTimeout(r,3));
  assert.ok(calls.some(call => call.Action==="router_rule_chain"), "规则链应走页面预览");
});

test("overview leads with the selected node and does not repeat the raw exit id", async () => {
  const observed = observeState();
  observed.Observe.Exit = {State:"observed", Group:"pool", Now:"feed:0", Kind:"node"};
  const {el} = await session([{...routerState({Router:{Pools:[{ID:"pool", Type:"select", Sources:["feed"]}]}}), Observe:observed.Observe}]);
  assert.equal(el("liveTitle").textContent, "当前出口");
  assert.equal(el("live").textContent, "节点 01");
  assert.match(el("exitName").textContent, /订阅 feed/);
  assert.equal(el("active").textContent, "节点 01");
  assert.equal(el("active").textContent.includes("feed:0"), false);
  assert.match(el("local").textContent, /内核运行中/);
  assert.equal(el("trafficCard").hidden, false);
  assert.match(flat(el("flowStrip")), /节点 01/);
  assert.doesNotMatch(flat(el("flowStrip")), /节点 1(?!\d)/);
});

test("node page treats a zero delay as unmeasured", async () => {
  const observed = observeState();
  observed.Observe.Providers.Items = [
    {ID:"feed",Vehicle:"http",Status:"ready",Nodes:2,Health:[{ID:"feed:0",DelayMS:0,CheckedMS:1},{ID:"feed:1",DelayMS:35,CheckedMS:1}]}
  ];
  observed.Observe.Exit = {State:"observed", Group:"manual", Now:"feed:1", Kind:"Selector"};
  const {el} = await session([{...routerState({Router:{Sources:[{ID:"feed",Type:"http",Nodes:2}], Pools:[{ID:"manual",Type:"select",Sources:["feed"]}], Fallback:"manual"}}), Observe:observed.Observe}]);
  await el("pool").onclick();
  const text = flat(el("moreBody"));
  assert.match(text,/35 ms/);
  assert.match(text,/未测/);
  assert.doesNotMatch(text,/0 ms/);
  const rows = nodePageRows(el);
  const unmeasured = rows.find(r => r.startsWith("节点 01"));
  assert.ok(unmeasured);
  assert.match(unmeasured,/延迟未测/);
  assert.match(unmeasured,/未测/);
  assert.equal(unmeasured.includes("可用"),false);
});

test("overview usable nodes follow the active group and skip a zero delay", async () => {
  const observed = observeState();
  observed.Observe.Exit = {State:"observed", Group:"entry", Now:"feed:1", Kind:"node"};
  observed.Observe.Providers.Items = [
    {ID:"feed",Vehicle:"http",Status:"ready",Nodes:4,Health:[
      {ID:"feed:0",DelayMS:40,CheckedMS:1},
      {ID:"feed:1",DelayMS:90,CheckedMS:1},
      {ID:"feed:2",DelayMS:0,CheckedMS:1},
      {ID:"feed:3",DelayMS:20,CheckedMS:1}
    ]}
  ];
  const {el} = await session([{...routerState({Router:{
    Sources:[{ID:"feed",Type:"http",Nodes:4}],
    Pools:[{ID:"pool",Type:"select",Sources:["feed"]}],
    ActiveNodeGroup:{Source:"feed",Index:1,Label:"港区",Members:[1,2]},
    Fallback:"pool"
  }}), Observe:observed.Observe}]);
  assert.match(el("local").textContent, /可用节点 1/);
  assert.doesNotMatch(el("local").textContent, /可用节点 [234]/);
  assert.doesNotMatch(el("local").textContent, /(^|[^\d])0 ms/);
  assert.match(flat(el("statStrip")), /90 ms/);
  assert.doesNotMatch(flat(el("statStrip")), /1316 ms|(^|[^\d])0 ms/);
});

test("bandwidth names the exit without the raw node id", async () => {
  const {el} = await session([observeState()]);
  await el("bandwidth").onclick();
  const text = flat(el("moreBody"));
  assert.match(text, /节点 02/);
  assert.equal(text.includes("home:01"), false);
});

test("rules page hides the chain action after the eight groups are loaded", async () => {
  const ids = ["rk-private","rk-webrtc-guard","rk-ai-block","rk-ai","rk-ai-ip","rk-proxy","rk-direct","rk-cn-ip"];
  const {el} = await session([routerState({Router:{RuleSets:ids.map(ID => ({ID, Behavior:"domain", Format:"mrs", Target:"DIRECT"}))}})]);
  await el("rules").onclick();
  assert.match(flat(el("moreBody")), /8 组已加载/);
  assert.throws(() => el("rulesChain"), /has no/);
});

test("overview bars follow string traffic rates and the exit delay", async () => {
  const observed = observeState();
  observed.Observe.Exit = {State:"observed", Group:"ENTRY", Now:"feed:01", Kind:"selector"};
  observed.Observe.Providers.Items[0].Health = [
    {ID:"feed:01", DelayMS:35, CheckedMS:1},
    {ID:"feed:02", DelayMS:90, CheckedMS:1}
  ];
  const {el} = await session([routerState({Observe: observed.Observe})]);
  const cards = [];
  const walk = node => {
    if (node.getAttribute && node.getAttribute("class") === "parityEvidenceItem") {
      const bar = (node.children || []).find(child => child.tagName === "PROGRESS");
      cards.push({
        label: node.children[0].textContent,
        value: node.children[1].textContent,
        bar: bar ? bar.getAttribute("value") : ""
      });
    }
    for (const child of node.children || []) walk(child);
  };
  walk(el("statStrip"));
  assert.deepEqual(cards.map(card => card.label), ["实时下行","实时上行","活跃连接","节点延迟"]);
  assert.match(cards[0].value, /KiB\/s/);
  assert.equal(cards[0].bar, "100");
  assert.equal(cards[1].bar, "50");
  assert.equal(cards[2].bar, "");
  assert.equal(cards[3].value, "35 ms");
  assert.equal(cards[3].bar, "91");
});

test("overview styles stay in the stylesheet so device CSP can apply them", async () => {
  const css = readFileSync(join(__dirname, "center.css"), "utf8");
  assert.equal(paritySource.includes('setAttribute("style"'), false);
  assert.match(css, /\.parityBar/);
  assert.match(css, /\.parityCandidate>strong/);
  assert.match(pageHtml, /href="\/res\/routepanel\.css"/);
  assert.equal(pageHtml.includes("/Module_routepanel.css"), false);
  const {el} = await session([routerState()]);
  const styled = [];
  const bars = [];
  const walk = node => {
    if (node.getAttribute && node.getAttribute("style")) styled.push(node.tagName);
    if (node.tagName === "PROGRESS" && node.getAttribute("class") === "parityBar") bars.push(node.getAttribute("value"));
    for (const child of node.children || []) walk(child);
  };
  walk(el("flowStrip"));
  walk(el("statStrip"));
  assert.deepEqual(styled, []);
  assert.equal(bars.length, 3);
  assert.ok(bars.every(value => /^\d+$/.test(value) && Number(value) >= 0 && Number(value) <= 100));
});

test("router start note says applied instead of unwired", async () => {
  const stopped = routerState({Running:false, Ready:false, Router:{Applied:false}});
  const started = routerState({Code:"started", Running:true, Ready:true, Router:{Applied:true}});
  const {el, calls} = await session([stopped, started]);
  await el("toggle").onclick();
  assert.equal(calls.at(-1).Action, "router_start");
  assert.match(el("note").textContent, /已记录套用/);
  assert.equal(el("note").textContent.includes("尚未接线"), false);
});

function trafficView(download, upload, extra = {}) {
  const observed = observeState();
  observed.Observe.Traffic = {State:"observed", DownloadBPS:String(download), UploadBPS:String(upload)};
  return routerState({Observe: observed.Observe, ...extra});
}

function chartLines(node) {
  const lines = [];
  const walk = item => {
    if (item.tagName === "POLYLINE") lines.push(item.getAttribute("points") || "");
    for (const child of item.children || []) walk(child);
  };
  walk(node);
  return lines;
}

test("overview keeps the 60 second card and says samples are short after one reading", async () => {
  const {el} = await session([trafficView(2048, 1024)]);
  assert.equal(el("trafficCard").hidden, false);
  assert.match(flat(el("trafficCard")), /样本不足/);
  assert.equal(chartLines(el("trafficCard")).length, 0);
  assert.equal(flat(el("trafficCard")).includes("128.6"), false);
  assert.match(flat(el("usageFacts")), /本期用量未采集/);
  assert.match(flat(el("usageFacts")), /订阅到期未采集/);
});

test("overview draws only the rates this page actually received", async () => {
  const {el} = await session([trafficView(2048, 0), trafficView(4096, 1024)]);
  await el("read").onclick();
  const lines = chartLines(el("trafficCard"));
  assert.equal(el("trafficCard").hidden, false);
  assert.equal(flat(el("trafficCard")).includes("样本不足"), false);
  assert.equal(lines.length >= 2, true);
  assert.equal(lines.some(points => points.split(" ").some(point => point.endsWith(",124"))), true, "读到的 0 应落在基线，而不是被丢掉");
  assert.match(flat(el("trafficFacts")), /4(\.0)? KiB\/s/);
  assert.equal(flat(el("trafficCard")).includes("128.6"), false);
});

test("overview chart marks are real SVG so the rates can paint", async () => {
  const {el} = await session([trafficView(2048, 0), trafficView(4096, 1024)]);
  await el("read").onclick();
  const chart = el("trafficChart");
  const svg = chart.children.find(node => node.tagName === "SVG");
  assert.equal(svg?.namespaceURI, "http://www.w3.org/2000/svg");
  const marks = [];
  const walk = node => {
    if (node.tagName === "POLYLINE" || node.tagName === "CIRCLE") marks.push(node);
    for (const child of node.children || []) walk(child);
  };
  walk(chart);
  assert.equal(marks.length >= 2, true);
  assert.equal(marks.every(node => node.namespaceURI === "http://www.w3.org/2000/svg"), true);
});

test("overview sampling does not present itself as a manual recheck", async () => {
  let release;
  const gate = new Promise(resolve => { release = resolve; });
  const {el} = await session([
    trafficView(2048, 1024),
    async () => { await gate; return trafficView(4096, 1024); }
  ]);
  await new Promise(resolve => setTimeout(resolve, 2300));
  assert.equal(el("note").textContent.includes("正在核对"), false);
  assert.equal(el("overview").inert, false);
  release();
  await new Promise(resolve => setTimeout(resolve, 30));
});

test("idle chart keeps the zero download line visible above the upload line", async () => {
  const {el} = await session([trafficView(0, 0), trafficView(0, 0)]);
  await el("read").onclick();
  const chart = el("trafficChart");
  const marks = [];
  const grids = [];
  const walk = node => {
    if (node.tagName === "POLYLINE") marks.push(node.getAttribute("class") || "");
    if (node.tagName === "LINE" && node.getAttribute("class") === "trafficGrid") grids.push(node.getAttribute("y1"));
    for (const child of node.children || []) walk(child);
  };
  walk(chart);
  assert.deepEqual(marks, ["up", "down"]);
  assert.equal(grids.includes("124"), false, "零速率线不能和底轴画在同一高度");
  assert.equal(chartLines(chart).every(points => points.split(" ").every(point => point.endsWith(",124"))), true);
  const css = readFileSync(join(__dirname, "center.css"), "utf8");
  assert.match(css, /\.trafficChart polyline\.up\{[^}]*stroke-dasharray:/);
});

test("a missing traffic reading breaks the line instead of becoming zero", async () => {
  const missing = trafficView(0, 0);
  missing.Observe.Traffic = {State:"unknown"};
  const {el} = await session([trafficView(2048, 1024), missing, trafficView(4096, 1024)]);
  await el("read").onclick();
  await el("read").onclick();
  const lines = chartLines(el("trafficCard"));
  assert.equal(lines.length >= 2, true);
  assert.equal(lines.every(points => points.split(" ").length === 1), true, "缺读数前后的点不能连成一条线");
  assert.match(flat(el("trafficFacts")), /4(\.0)? KiB\/s/);
});

test("a later canceled status keeps the overview open", async () => {
  const running = routerState({Code:"started", Running:true, Ready:true});
  const canceled = routerState({Code:"canceled", Running:true, Ready:true});
  const {el, calls} = await session([running, canceled]);
  assert.equal(el("heading").textContent, "网络总览");
  const pending = el("home").onclick();
  for (let i = 0; i < 40 && (calls.length < 2 || el("note").textContent === "正在核对路由器状态…"); i++) {
    await new Promise(resolve => setTimeout(resolve, 10));
  }
  if (pending && typeof pending.then === "function") await pending;
  assert.equal(calls.at(-1).Action, "status");
  assert.match(el("note").textContent, /已放弃本次预览/);
  assert.equal(el("heading").textContent, "网络总览");
  assert.equal(el("overview").hidden, false);
  assert.equal(el("router").hidden, true);
});

test("使用节点 lists the current exit first and omits an empty group card", async () => {
  const observed = observeState();
  observed.Observe.Exit = {State:"observed", Group:"manual", Now:"feed:02", Kind:"Selector"};
  observed.Observe.Providers.Items = [
    {ID:"feed", Vehicle:"http", Status:"ready", Nodes:2, Health:[{ID:"feed:01", DelayMS:35, CheckedMS:1},{ID:"feed:02", DelayMS:90, CheckedMS:1}]}
  ];
  const {el} = await session([{...routerState({Router:{Pools:[{ID:"manual",Type:"select",Sources:["feed"]},{ID:"auto",Type:"url-test",Sources:["feed"],Interval:300,Tolerance:0,Timeout:5000}]}}), Observe:observed.Observe}]);
  await el("pool").onclick();
  const rows = [];
  const walk = node => {
    const cls = node.getAttribute && node.getAttribute("class") || "";
    if (cls.split(/\s+/).includes("row") && /延迟/.test(node.textContent)) rows.push(node.textContent);
    for (const child of node.children || []) walk(child);
  };
  walk(el("moreBody"));
  assert.equal(rows.length, 2);
  assert.match(rows[0], /^节点 03/, "当前出口应排在节点列表最前");
  assert.match(rows[0], /当前出口/);
  assert.match(rows[1], /^节点 02/);
  const text = flat(el("moreBody"));
  assert.equal(text.includes("没有可单独选择的节点组"), false, "没有节点组时不应再占一张空卡片");
  assert.equal(el("nodeSearch").placeholder, "搜索这条订阅里的节点");
  assert.doesNotMatch(text, /(^|[^\d])0 ms/);
});

test("route preview reports the saved boot/wired state, not the preview document", async () => {
  const confirm = "f".repeat(32);
  const saved = routerState({Boot:true,Applied:true,Wired:true,SavedBoot:true,SavedApplied:true,SavedWired:true,
    Router:{Applied:true,Wired:true}});
  const preview = routerState({Code:"preview",Boot:true,Applied:true,Wired:true,SavedBoot:true,SavedApplied:true,SavedWired:true,
    Preview:{Confirm:confirm,Expires:Date.now()+120000,Checked:true},
    Router:{Boot:true,Applied:false,Wired:false,Confirm:confirm,Expires:Date.now()+120000,Checked:true,Sources:[{ID:"home",Type:"inline",Nodes:2}]}});
  const {el} = await session([saved,preview]);
  assert.equal(el("routerBoot").textContent,"重启后恢复");
  assert.equal(el("routerApplied").textContent,"已记录套用");
  assert.equal(el("lan").textContent,"已记录套用");
  await el("read").onclick();
  assert.equal(el("overview").hidden,false,"a status read must stay on the current overview");
  assert.equal(el("routeReview").hidden,true);
  assert.equal(el("route").hidden,false);
  assert.equal(el("route").textContent,"路由预览");
  assert.match(el("note").textContent,/路由预览待处理/);
  await el("route").onclick();
  assert.equal(el("routeReview").hidden,false);
  assert.match(el("routeDigest").textContent,/开机：重启后恢复/,"preview shows saved boot state");
  assert.match(el("routeDigest").textContent,/网络：已记录套用/,"preview shows saved wired state");
  assert.equal(el("routeDigest").textContent.includes("停止后不恢复"),false);
  assert.equal(el("routeDigest").textContent.includes("未接管"),false);
});

function quotaState(providers) {
  const view = routerState();
  view.Observe = {
    State:"observed", Version:"v1.19.35", PID:321,
    Mode:{State:"observed",Value:"rule"},
    Exit:{State:"observed",Group:"ENTRY",Now:"home:01",Kind:"selector"},
    Traffic:{State:"observed",UploadBPS:"1024",DownloadBPS:"2048"},
    Connections:{State:"observed",Total:7},
    Providers:{State:"observed",Items:providers}
  };
  return view;
}

test("quota renders only observed per-source usage and expiry, never fabricated zeros", async () => {
  const providers = [
    {ID:"home",Vehicle:"HTTP",Status:"ready",Nodes:2,UpdatedMS:Date.now()-180000,
      Usage:{UsedBytes:"3221225472",TotalBytes:"10737418240",ObservedMS:Date.now()-180000},
      Expires:1893456000000},
    {ID:"feed",Vehicle:"HTTP",Status:"ready",Nodes:3,UpdatedMS:Date.now()-360000}
  ];
  const {el} = await session([quotaState(providers)]);
  const subs = flat(el("moreBody"));
  const expDate = (() => { const d = new Date(1893456000000); return d.getFullYear()+"-"+String(d.getMonth()+1).padStart(2,"0")+"-"+String(d.getDate()).padStart(2,"0"); })();
  assert.match(el("usageFacts").textContent,/本期用量3\.0 GiB \/ 10\.0 GiB/);
  assert.match(el("usageFacts").textContent,new RegExp("订阅到期"+expDate));
  await el("subs").onclick();
  const text = flat(el("moreBody"));
  assert.match(text,/3\.0 GiB \/ 10\.0 GiB/,"已观测来源应显示用量");
  assert.match(text,new RegExp(expDate),"已观测来源应显示到期");
  assert.equal(text.includes("用量未采集"),true,"未观测来源仍保持未采集");
  assert.equal(text.includes("token-value"),false);
});

test("quota rejects malformed or cross-source values and keeps unknown labels", async () => {
  const providers = [
    {ID:"home",Vehicle:"HTTP",Status:"ready",Nodes:2,
      Usage:{UsedBytes:"-1",TotalBytes:"10",ObservedMS:Date.now()},Expires:"2030-01-01"},
    {ID:"feed",Vehicle:"HTTP",Status:"ready",Nodes:3,
      Usage:{UsedBytes:"999999999999999999999",TotalBytes:"100",ObservedMS:Date.now()},Expires:"2030-01-01"}
  ];
  const {el} = await session([quotaState(providers)]);
  assert.match(flat(el("usageFacts")),/本期用量未采集/);
  assert.match(flat(el("usageFacts")),/订阅到期未采集/);
  await el("subs").onclick();
  const text = flat(el("moreBody"));
  assert.equal(text.includes("999999999999999999999"),false,"非法数值不得回显");
  assert.equal(text.includes("2030-01-01"),false,"非法数值的来源不得串到当前订阅");
});

test("overview sampling reuses a recently verified ASP instead of refetching every 2s", async () => {
  const {el} = await session([trafficView(2048, 1024), trafficView(4096, 2048)]);
  const asp = () => el.urls.filter(u => u === path).length;
  assert.equal(asp(), 1, "initial status verifies ASP once");
  await new Promise(resolve => setTimeout(resolve, 2300));
  assert.equal(asp(), 1, "background 2s sample must not refetch the full ASP page");
  assert.equal(el("note").textContent.includes("正在核对"), false);
  await el("read").onclick();
  assert.equal(asp(), 2, "explicit manual recheck still verifies ASP before decrypting");
});

test("expired router admin login page asks for re-login instead of HTTPS or pending", async () => {
  const login = "<HTML><HEAD><script>window.top.location.href='/Main_Login.asp';</script></HEAD></HTML>";
  const {el} = await session([routerState()]);
  await el("read").onclick();
  el.urls.length = 0;
  const expired = page(null, async url => {
    if (url === path) return new Response(login, {status:200});
    return Response.json({result:-403});
  });
  await expired("read").onclick();
  assert.match(expired("note").textContent, /重新登录/);
  assert.doesNotMatch(expired("note").textContent, /请使用受信任的 HTTPS|结果未确认/);
  assert.equal(expired("badge").textContent, "会话过期");
  assert.equal(expired("read").hidden, false);
});

test("software center -403 means the admin session expired", async () => {
  let calls = 0;
  const el = page(null, async (url, options) => {
    if (url === path) return valid();
    assert.equal(JSON.parse(options.body).params[0], "direct");
    return calls++ ? Response.json({result:-403}) : encodeReply(routerState());
  });
  await el("read").onclick();
  assert.equal(el("heading").textContent, "网络总览");
  await el("read").onclick();
  assert.match(el("note").textContent, /重新登录/);
  assert.equal(el("badge").textContent, "会话过期");
  assert.equal(el("heading").textContent, "网络总览", "keep the last view instead of switching to a generic pending page");
});

test("an explicit action hitting rp2.locked reports busy instead of unknown", async () => {
  const el = page(null, async (url, options) => {
    if (url === path) return valid();
    return Response.json({result:"rp2.locked"});
  });
  await el("read").onclick();
  assert.match(el("note").textContent, /已有操作正在进行/);
  assert.doesNotMatch(el("note").textContent, /结果未确认/);
});

test("v2 design gate: token diff = 0, no neon on white, and no double-nested subpage border", () => {
  const css = readFileSync(join(__dirname, "center.css"), "utf8");
  const tokens = JSON.parse(readFileSync(join(__dirname, "../../docs/design/tokens.json"), "utf8"));
  assert.equal(/#[0-9a-fA-F]{3,8}\b/.test(css), false, "center.css must not hardcode raw hex colors; use @token@ from tokens.json");
  const refs = [...css.matchAll(/@([a-zA-Z]+)@/g)].map(m => m[1]);
  assert.ok(refs.length > 0, "center.css must reference design tokens");
  for (const name of refs) {
    assert.ok(Object.hasOwn(tokens.colors, name), "unknown token @" + name + "@ in center.css");
  }
  const metricRule = css.match(/\.parityMetric\{[^}]*\}/)?.[0] || "";
  assert.equal(metricRule.includes("@signal@"), false, ".parityMetric on light cards must never use low-contrast @signal@");
  assert.match(css, /#morePage\s*>\s*section\.span\{[^}]*border:\s*0/, "#morePage wrapper must be borderless to prevent double-nested cards");
});

test("v2 visualization: traffic chart renders area fill + axis labels, and quota renders progress bar only when observed", async () => {
  const {el} = await session([trafficView(2048, 0), trafficView(4096, 1024)]);
  await el("read").onclick();
  const chart = el("trafficChart");
  const polygons = [];
  const texts = [];
  const walk = node => {
    if (node.tagName === "POLYGON") polygons.push(node.getAttribute("class") || "");
    if (node.tagName === "TEXT") texts.push(node.textContent);
    for (const child of node.children || []) walk(child);
  };
  walk(chart);
  assert.ok(polygons.includes("downArea"), "60s traffic chart should render translucent area polygon under download curve");
  assert.ok(texts.some(t => /60/.test(t) || /现在/.test(t)), "60s traffic chart should show time axis cues");

  const providers = [
    {ID:"home",Vehicle:"HTTP",Status:"ready",Nodes:2,UpdatedMS:Date.now()-60000,
      Usage:{UsedBytes:"3221225472",TotalBytes:"10737418240",ObservedMS:Date.now()-60000},Expires:1893456000000}
  ];
  const withQuota = await session([quotaState(providers)]);
  const qBars = [];
  const findBars = node => {
    if (node.tagName === "PROGRESS" && (node.getAttribute("class") || "").includes("quotaBar")) qBars.push(node.getAttribute("value"));
    for (const child of node.children || []) findBars(child);
  };
  findBars(withQuota.el("usageCard"));
  assert.equal(qBars.length, 1, "observed quota should render a progress bar");
  assert.equal(qBars[0], "30");
});

test("v2 proxies: cancellable Test All aborts remaining probes and shows group Kind + latency bars", async () => {
  let releaseFirst;
  const firstGate = new Promise(resolve => { releaseFirst = resolve; });
  let delayCalls = 0;
  const view = routerState({Router:{
    Sources:[{ID:"feed",Label:"极速机场",Type:"http",Nodes:3}],
    Pools:[{ID:"pool",Type:"select",Sources:["feed"]},{ID:"auto",Type:"url-test",Sources:["feed"],Interval:300,Tolerance:0,Timeout:5000}],
    NodeGroups:[{Index:0,Label:"日本竞速",Kind:"url-test",Source:"feed",Members:[0,1,2]}],
    Fallback:"pool"
  }});
  view.Observe = {
    State:"observed", Version:"v1.19.35", PID:321,
    Exit:{State:"observed",Group:"pool",Now:"feed:0",Kind:"selector"},
    Groups:{State:"observed",Items:[
      {ID:"pool",Kind:"Selector",Members:3,Now:"feed:0",NowState:"observed"},
      {ID:"auto",Kind:"URLTest",Members:3,Now:"feed:0",NowState:"observed"}
    ]},
    Providers:{State:"observed",Items:[
      {ID:"feed",Vehicle:"http",Status:"ready",Nodes:3,Health:[
        {ID:"feed:0",DelayMS:38,CheckedMS:1},{ID:"feed:1",DelayMS:140,CheckedMS:1},{ID:"feed:2",DelayMS:0,CheckedMS:1}
      ]}
    ]}
  };
  const {el, calls} = await session([
    view,
    async req => {
      if (req.Action === "observe_delay") {
        delayCalls++;
        if (delayCalls === 1) await firstGate;
      }
      return view;
    }
  ]);
  await el("pool").onclick();
  const bodyText = flat(el("moreBody"));
  assert.match(bodyText, /极速机场/, "proxies header should show sanitized display name");
  assert.match(bodyText, /URLTest/, "group card should show whitelisted group type badge");
  const lBars = [];
  const walkBars = node => {
    if (node.tagName === "PROGRESS" && (node.getAttribute("class") || "").includes("latencyBar")) lBars.push(node.getAttribute("value"));
    for (const child of node.children || []) walkBars(child);
  };
  walkBars(el("moreBody"));
  assert.ok(lBars.length >= 2, "measured nodes should render latency quality bars");

  // Start Test All, then cancel while first probe is in flight
  const run = el("poolTestAll").onclick();
  await new Promise(r => setTimeout(r, 15));
  assert.match(el("poolTestAll").textContent, /取消测速/);
  await el("poolTestAll").onclick();
  releaseFirst();
  await run;
  assert.equal(calls.filter(c => c.Action === "observe_delay").length, 1, "cancelling Test All must abort remaining probes");
});

test("v2 subscriptions: shows display Label, supports inline rename, and surfaces SuggestedName on route preview", async () => {
  const {el, calls} = await session([routerState({Router:{
    Sources:[{ID:"sub-a1b2",Label:"极速机场",Type:"http",Nodes:4},{ID:"feed",Type:"http",Nodes:2}],
    Pools:[{ID:"pool",Type:"select",Sources:["sub-a1b2"]}]
  }})]);
  await el("subs").onclick();
  assert.match(flat(el("moreBody")), /极速机场/);
  await el("subs-rename-0").onclick();
  el("subs-rename-input").value = "主力日本线";
  await el("subs-rename-save").onclick();
  for (let i = 0; i < 8 && !calls.some(c => c.Action === "router_source_rename"); i++) await new Promise(r => setTimeout(r, 3));
  const ren = calls.find(c => c.Action === "router_source_rename");
  assert.ok(ren, "inline rename should send router_source_rename");
  assert.equal(ren.SourceID, "sub-a1b2");
  assert.equal(ren.SourceName, "主力日本线");

  // Chinese / spaced custom display name on add must keep SourceID empty so backend derives safe ASCII ID
  await el("subsAddLink").onclick();
  el("subName").value = "极速日本 专线";
  el("subUrl").value = "https://example.invalid/feed";
  el("subInterval").value = "60";
  await el("subAddBtn").onclick();
  for (let i = 0; i < 8 && !calls.some(c => c.Action === "router_source_add"); i++) await new Promise(r => setTimeout(r, 3));
  const added = calls.find(c => c.Action === "router_source_add");
  assert.ok(added, "add should send router_source_add");
  assert.equal(added.SourceID, "");
  assert.equal(added.SourceName, "极速日本 专线");

  const preview = routerState({Code:"preview",
    Preview:{Confirm:"c".repeat(32),Expires:Date.now()+120000,Checked:true},
    Router:{Confirm:"c".repeat(32),Expires:Date.now()+120000,Checked:true,SuggestedName:"日本专线"}
  });
  const pv = await session([preview]);
  assert.equal(pv.el("routeReview").hidden, false);
  assert.match(pv.el("routeDigest").textContent, /已自动识别订阅名称：日本专线/);
});

test("successful known status hides the recheck button", async () => {
  const {el} = await session([routerState()]);
  assert.equal(el("overview").hidden, false);
  assert.equal(el("read").hidden, true, "a successful known read should not ask for recheck");
});

test("failed or unknown status shows the recheck button", async () => {
  const {el} = await session([
    routerState(),
    () => { throw new Error("status unavailable"); },
    {Code:"unknown",Known:false,Revision:0}
  ]);
  assert.equal(el("read").hidden, true);
  await el("read").onclick();
  assert.equal(el("read").hidden, false, "failed status read should show recheck");
  assert.equal(el("badge").textContent, "待核对");
  await el("read").onclick();
  assert.equal(el("read").hidden, false, "unknown status should show recheck");
});

test("opening the subscription page schedules another status read without a click", async () => {
  const {el, calls} = await session([routerState(), routerState()]);
  const statuses = () => calls.filter(call => call.Action === "status").length;
  assert.equal(statuses(), 1);
  await el("subs").onclick();
  assert.equal(el("morePage").hidden, false);
  for (let i = 0; i < 160 && statuses() < 2; i++) {
    await new Promise(resolve => setTimeout(resolve, 20));
  }
  assert.equal(statuses() >= 2, true, "subscription page should sample status on its own");
});

test("opening the node page schedules another status read without a click", async () => {
  const {el, calls} = await session([routerState(), routerState()]);
  const statuses = () => calls.filter(call => call.Action === "status").length;
  assert.equal(statuses(), 1);
  await el("pool").onclick();
  assert.equal(el("morePage").hidden, false);
  for (let i = 0; i < 160 && statuses() < 2; i++) {
    await new Promise(resolve => setTimeout(resolve, 20));
  }
  assert.equal(statuses() >= 2, true, "node page should sample status on its own");
});

test("a status refresh does not lock the page or nav and stays clickable", async () => {
  let release;
  const gate = new Promise(resolve => { release = resolve; });
  let calls = 0;
  const el = page(null, async (url) => {
    if (url === path) return valid();
    calls++;
    if (calls === 2) await gate;
    return encodeReply(routerState());
  });
  await el("read").onclick();
  assert.equal(el("read").hidden, true);
  const pending = el("read").onclick();
  await new Promise(resolve => setTimeout(resolve, 10));
  assert.equal(calls, 2);
  try {
    assert.equal(el("overview").inert, false, "page must stay usable during a status refresh");
    assert.equal(el.nav.inert, false, "nav must stay usable during a status refresh");
    assert.equal(el("read").disabled, false, "recheck must not be disabled during a status refresh");
    await el("pool").onclick();
    assert.equal(el("morePage").hidden, false, "nav click must still work during a status refresh");
    assert.equal(el("heading").textContent, "使用节点");
  } finally {
    release();
  }
  await pending;
  assert.equal(el.nav.inert, false, "nav must not be left inert after a status refresh");
  assert.equal(el("overview").inert, false, "page must not be left inert after a status refresh");
  assert.equal(el("morePage").inert, false, "current page must not be left inert after a status refresh");
  assert.equal(el("read").hidden, true);
});

test("status pages keep subscription URLs and tokens out of visible text", async () => {
  const {el} = await session([routerState(), routerState()]);
  const leaked = () => [visible(el), flat(el("moreBody"))].join("\n");
  assert.equal(leaked().includes("token-value"), false);
  assert.equal(leaked().includes("secret.example"), false);
  await el("subs").onclick();
  assert.equal(leaked().includes("token-value"), false);
  assert.equal(leaked().includes("secret.example"), false);
  await el("pool").onclick();
  assert.equal(leaked().includes("token-value"), false);
  assert.equal(leaked().includes("secret.example"), false);
});

test("packaged admin page stays within the 65536 byte ASP budget", () => {
  const digest = createHash("sha256").update(source, "utf8").digest("base64");
  const built = pageHtml.replace("@SCRIPTHASH@", digest).replace("@SCRIPT@", source);
  assert.equal(/@[A-Z]+@/.test(built) || built.includes("<%"), false);
  const bytes = Buffer.byteLength(built, "utf8");
  assert.ok(bytes <= 65536, "packaged admin page is " + bytes + " bytes (limit 65536)");
});

test("a failed background status sample shows a warning and the recheck button", async () => {
  const {el, calls} = await session([
    routerState(),
    () => { throw new Error("sample offline"); }
  ]);
  assert.equal(el("read").hidden, true);
  await el("subs").onclick();
  const statuses = () => calls.filter(call => call.Action === "status").length;
  for (let i = 0; i < 160 && statuses() < 2; i++) {
    await new Promise(resolve => setTimeout(resolve, 20));
  }
  assert.equal(statuses() >= 2, true, "background sample should have run");
  for (let i = 0; i < 100 && el("read").hidden; i++) {
    await new Promise(resolve => setTimeout(resolve, 20));
  }
  assert.equal(el("read").hidden, false, "failed background sample must show recheck");
  assert.equal(el("note").hidden, false, "failed background sample must show a warning");
  assert.ok(el("note").textContent.length > 0);
  assert.match(el("note").textContent, /结果未确认|重新核对/);
  assert.equal(el("badge").textContent, "待核对");
});

test("background status sampling keeps subscription add and rename drafts", async () => {
  const {el, calls} = await session([routerState(), routerState()]);
  await el("subs").onclick();
  await el("subsAddLink").onclick();
  await el("subs-rename-0").onclick();
  el("subName").value = "草稿名称";
  el("subUrl").value = "https://draft.example/sub";
  el("subInterval").value = "120";
  el("subAllowHTTP").checked = true;
  el("subs-rename-input").value = "改到一半的名称";
  const statuses = () => calls.filter(call => call.Action === "status").length;
  for (let i = 0; i < 160 && statuses() < 2; i++) {
    await new Promise(resolve => setTimeout(resolve, 20));
  }
  await new Promise(resolve => setTimeout(resolve, 50));
  assert.equal(statuses() >= 2, true, "background sample should have run");
  assert.equal(el("subName").value, "草稿名称");
  assert.equal(el("subUrl").value, "https://draft.example/sub");
  assert.equal(el("subInterval").value, "120");
  assert.equal(el("subAllowHTTP").checked, true);
  assert.equal(el("subs-rename-input").value, "改到一半的名称");
});

test("failed background sample keeps the add draft and a manual recheck keeps it too", async () => {
  const {el, calls} = await session([
    routerState(),
    () => { throw new Error("sample offline"); },
    routerState()
  ]);
  await el("subs").onclick();
  await el("subsAddLink").onclick();
  el("subName").value = "草稿名称";
  el("subUrl").value = "https://draft.example/sub";
  el("subInterval").value = "120";
  el("subAllowHTTP").checked = true;
  const statuses = () => calls.filter(call => call.Action === "status").length;
  for (let i = 0; i < 160 && statuses() < 2; i++) {
    await new Promise(resolve => setTimeout(resolve, 20));
  }
  for (let i = 0; i < 100 && el("read").hidden; i++) {
    await new Promise(resolve => setTimeout(resolve, 20));
  }
  assert.equal(el("read").hidden, false, "failed background sample must show recheck");
  assert.equal(el("subName").value, "草稿名称");
  assert.equal(el("subUrl").value, "https://draft.example/sub");
  await el("read").onclick();
  assert.equal(statuses() >= 3, true, "manual status recheck should have run");
  assert.equal(el("subName").value, "草稿名称", "manual recheck must keep add draft name");
  assert.equal(el("subUrl").value, "https://draft.example/sub", "manual recheck must keep add draft link");
  assert.equal(el("subInterval").value, "120");
  assert.equal(el("subAllowHTTP").checked, true);
});

test("manual status recheck keeps unsaved add and rename drafts", async () => {
  const {el, calls} = await session([routerState(), routerState()]);
  await el("subs").onclick();
  await el("subsAddLink").onclick();
  await el("subs-rename-0").onclick();
  el("subName").value = "草稿名称";
  el("subUrl").value = "https://draft.example/sub";
  el("subs-rename-input").value = "改到一半的名称";
  const before = calls.filter(call => call.Action === "status").length;
  await el("read").onclick();
  assert.equal(calls.filter(call => call.Action === "status").length, before + 1);
  assert.equal(el("subName").value, "草稿名称");
  assert.equal(el("subUrl").value, "https://draft.example/sub");
  assert.equal(el("subs-rename-input").value, "改到一半的名称");
});

function nodeHealthFixture(health, nodes = health.length) {
  const observed = observeState();
  observed.Observe.Exit = {State:"observed", Group:"manual", Now:"feed:0", Kind:"node"};
  observed.Observe.Providers.Items = [
    {ID:"feed", Vehicle:"http", Status:"ready", Nodes:nodes, Health:health}
  ];
  return {...routerState({
    Router:{
      Sources:[{ID:"feed", Label:"极速机场", Type:"http", Nodes:nodes}],
      Pools:[{ID:"manual", Type:"select", Sources:["feed"]}],
      Fallback:"manual"
    }
  }), Observe:observed.Observe};
}

function nodePageRows(el) {
  const rows = [];
  const walk = node => {
    const cls = node.getAttribute && node.getAttribute("class") || "";
    if (cls.split(/\s+/).includes("row") && /延迟/.test(node.textContent)) rows.push(node.textContent);
    for (const child of node.children || []) walk(child);
  };
  walk(el("moreBody"));
  return rows;
}

test("RP-USE-C: node page shows sanitized health labels and protocols", async () => {
  const health = [
    {ID:"feed:0", Label:"东京 01", Protocol:"trojan", DelayMS:38, CheckedMS:1},
    {ID:"feed:1", Label:"洛杉矶 02", Protocol:"vless", DelayMS:140, CheckedMS:1},
    {ID:"feed:2", Label:"", Protocol:"hy2", DelayMS:0, CheckedMS:1}
  ];
  const {el} = await session([nodeHealthFixture(health)]);
  await el("pool").onclick();
  const rows = nodePageRows(el);
  assert.equal(rows.length, 3);
  assert.match(rows[0], /^东京 01/);
  assert.match(rows[0], /trojan/i);
  assert.match(rows[0], /38 ms/);
  assert.equal(/^节点 01/.test(rows[0]), false);
  assert.match(rows[1], /^洛杉矶 02/);
  assert.match(rows[1], /vless/i);
  assert.match(rows[1], /140 ms/);
  assert.match(rows[2], /^节点 03/);
  assert.match(rows[2], /hy2/i);
  assert.match(rows[2], /未测/);
  assert.doesNotMatch(rows[2], /0 ms/);
});

test("RP follow-up: backend-accepted punctuation and Unicode labels stay visible on node rows", async () => {
  const accepted = ["Tokyo + west!", "Cafe\u0301", "heart\ufe0f", "family 👩‍👩‍👧‍👦", "Ⅻ node"];
  const health = accepted.map((Label, i) => ({ID:"feed:"+i, Label, Protocol:"vless", DelayMS:30+i, CheckedMS:1}));
  const {el} = await session([nodeHealthFixture(health, health.length)]);
  await el("pool").onclick();
  const rows = nodePageRows(el);
  assert.equal(rows.length, accepted.length);
  accepted.forEach((label, i) => assert.equal(rows[i].startsWith(label), true));
});

test("RP-USE-C: rejected health labels fall back to 节点 NN", async () => {
  const rejected = ["", "rejected://value", "user@host", "my-token-word", "password", "passwd", "secret", "uuid", "www.example.org", "node.example.org", "192.0.2.1", "550e8400-e29b-41d4-a716-446655440000", "long".repeat(13), "bad\u202evalue", "bad\u2066value", "长".repeat(49)];
  const health = [
    {ID:"feed:0", Label:"", Protocol:"trojan", DelayMS:20, CheckedMS:1},
    ...rejected.map((label, i) => ({ID:"feed:"+(i+1), Label:label, Protocol:"vless", DelayMS:30, CheckedMS:1}))
  ];
  const {el} = await session([nodeHealthFixture(health, health.length)]);
  await el("pool").onclick();
  const rows = nodePageRows(el);
  assert.equal(rows.length, health.length);
  rows.forEach((row, i) => assert.equal(new RegExp("^节点 " + String(i + 1).padStart(2, "0")).test(row), true, "row " + (i + 1) + " should use the fallback label"));
  const text = flat(el("moreBody"));
  for (const label of rejected.filter(Boolean)) assert.equal(text.includes(label), false);
});

test("RP-USE-C: overview current exit uses the sanitized health label", async () => {
  const observed = observeState();
  observed.Observe.Exit = {State:"observed", Group:"ENTRY", Now:"feed:0", Kind:"node"};
  observed.Observe.Providers.Items = [
    {ID:"feed", Vehicle:"http", Status:"ready", Nodes:1, Health:[
      {ID:"feed:0", Label:"东京 01", Protocol:"trojan", DelayMS:35, CheckedMS:1}
    ]}
  ];
  const state = {...routerState({
    Router:{
      Sources:[{ID:"feed", Label:"极速机场", Type:"http", Nodes:1}],
      Pools:[{ID:"manual", Type:"select", Sources:["feed"]}],
      Fallback:"manual"
    }
  }), Observe:observed.Observe};
  const {el} = await session([state]);
  assert.equal(el("live").textContent, "东京 01");
  assert.equal(el("active").textContent, "东京 01");
  assert.match(el("exitName").textContent, /极速机场/);
  assert.equal(el("exitName").textContent.includes("东京 01"), false, "exitName must not repeat exitLabel already in #live");
  assert.match(flat(el("flowStrip")), /东京 01/);
  assert.match(flat(el("flowStrip")), /极速机场/);
});

test("RP-USE-C: node search matches the sanitized label, protocol and fallback label", async () => {
  const health = [
    {ID:"feed:0", Label:"东京 01", Protocol:"trojan", DelayMS:38, CheckedMS:1},
    {ID:"feed:1", Label:"洛杉矶 02", Protocol:"vless", DelayMS:140, CheckedMS:1},
    {ID:"feed:2", Label:"", Protocol:"hy2", DelayMS:0, CheckedMS:1}
  ];
  const {el} = await session([nodeHealthFixture(health)]);
  await el("pool").onclick();
  const search = (value) => {
    const input = el("nodeSearch");
    input.value = value;
    input.oninput();
  };
  search("洛杉矶");
  let rows = nodePageRows(el);
  assert.equal(rows.length, 1);
  assert.match(rows[0], /^洛杉矶 02/);
  search("vless");
  rows = nodePageRows(el);
  assert.equal(rows.length, 1);
  assert.match(rows[0], /^洛杉矶 02/);
  search("节点 03");
  rows = nodePageRows(el);
  assert.equal(rows.length, 1);
  assert.match(rows[0], /^节点 03/);
});

test("RP-USE-C: node-group card drops the raw-name disclaimer and keeps every group", async () => {
  const health = [
    {ID:"feed:0", Label:"东京 01", Protocol:"trojan", DelayMS:38, CheckedMS:1},
    {ID:"feed:1", Label:"洛杉矶 02", Protocol:"vless", DelayMS:140, CheckedMS:1}
  ];
  const state = nodeHealthFixture(health);
  state.Router.NodeGroups = [
    {Index:0, Label:"日本竞速", Kind:"url-test", Source:"feed", Members:[0,1]},
    {Index:1, Label:"港区 节点", Kind:"select", Source:"feed", Members:[0]}
  ];
  const {el} = await session([state]);
  await el("pool").onclick();
  const text = flat(el("moreBody"));
  assert.equal(text.includes("节点原名不会显示"), false);
  assert.match(text, /选一个节点组后，只在这一组里自动选择速度最快的节点。/);
  assert.match(text, /日本竞速/);
  assert.match(text, /港区 节点/);
});

test("RP-USE-C: privacy assertions keep subscription URLs, tokens and rejected labels out of visible text", async () => {
  const health = [
    {ID:"feed:0", Label:"东京 01", Protocol:"trojan", DelayMS:38, CheckedMS:1},
    {ID:"feed:1", Label:"rejected://value", Protocol:"vless", DelayMS:140, CheckedMS:1}
  ];
  const {el} = await session([nodeHealthFixture(health)]);
  const leaked = () => [visible(el), flat(el("moreBody"))].join("\n");
  assert.equal(leaked().includes("token-value"), false);
  assert.equal(leaked().includes("secret.example"), false);
  assert.equal(leaked().includes("rejected://value"), false);
  await el("pool").onclick();
  assert.equal(leaked().includes("token-value"), false);
  assert.equal(leaked().includes("secret.example"), false);
  assert.equal(leaked().includes("rejected://value"), false);
});

test("RP-USE-C P1: dotted region fragment with extra text stays as node row label", async () => {
  const health = [
    {ID:"feed:0", Label:"Region.West extra", Protocol:"trojan", DelayMS:38, CheckedMS:1},
    {ID:"feed:1", Label:"", Protocol:"vless", DelayMS:140, CheckedMS:1}
  ];
  const {el} = await session([nodeHealthFixture(health)]);
  await el("pool").onclick();
  const rows = nodePageRows(el);
  assert.equal(rows.length, 2);
  assert.equal(rows[0].startsWith("Region.West extra"), true, "dotted region label with extra text should render");
  assert.equal(/^节点 01/.test(rows[0]), false, "dotted region label should not fall back");
  assert.equal(rows[1].startsWith("节点 02"), true);
});

test("RP-USE-C P1: 16-character ASCII alphanumeric label stays as node row label", async () => {
  const health = [
    {ID:"feed:0", Label:"Abcdefghijklmnop", Protocol:"vless", DelayMS:45, CheckedMS:1}
  ];
  const {el} = await session([nodeHealthFixture(health)]);
  await el("pool").onclick();
  const rows = nodePageRows(el);
  assert.equal(rows.length, 1);
  assert.equal(rows[0].startsWith("Abcdefghijklmnop"), true, "16-character alphanumeric label should render");
  assert.equal(/^节点 01/.test(rows[0]), false, "16-character label should not fall back");
});

test("RP-USE-C P1: overview live and active show a dotted current-exit label", async () => {
  const observed = observeState();
  observed.Observe.Exit = {State:"observed", Group:"ENTRY", Now:"feed:0", Kind:"node"};
  observed.Observe.Providers.Items = [
    {ID:"feed", Vehicle:"http", Status:"ready", Nodes:1, Health:[
      {ID:"feed:0", Label:"Region.West extra", Protocol:"trojan", DelayMS:35, CheckedMS:1}
    ]}
  ];
  const state = {...routerState({
    Router:{
      Sources:[{ID:"feed", Label:"极速机场", Type:"http", Nodes:1}],
      Pools:[{ID:"manual", Type:"select", Sources:["feed"]}],
      Fallback:"manual"
    }
  }), Observe:observed.Observe};
  const {el} = await session([state]);
  assert.equal(el("live").textContent, "Region.West extra");
  assert.equal(el("active").textContent, "Region.West extra");
  assert.match(el("exitName").textContent, /极速机场/);
  assert.match(flat(el("flowStrip")), /Region\.West extra/);
});

function groupCardTexts(el) {
  const cards = [];
  const walk = node => {
    const cls = node.getAttribute && node.getAttribute("class") || "";
    if (cls.split(/\s+/).includes("groupCard")) cards.push(node.textContent);
    for (const child of node.children || []) walk(child);
  };
  walk(el("moreBody"));
  return cards;
}

test("RP-OPT-E: rules refresh updates the current http subscription, not the first http source", async () => {
  const observed = observeState();
  observed.Observe.Exit = {State:"observed", Group:"manual", Now:"second:0", Kind:"node"};
  const state = {...routerState({
    Router:{
      Sources:[
        {ID:"first", Label:"第一条订阅", Type:"http", Nodes:2},
        {ID:"second", Label:"当前订阅", Type:"http", Nodes:2}
      ],
      Pools:[{ID:"manual", Type:"select", Sources:["second"]}],
      Fallback:"manual"
    }
  }), Observe:observed.Observe};
  const {el, calls} = await session([state]);
  await el("rules").onclick();
  await el("rulesRefresh").onclick();
  assert.equal(calls.at(-1).Action, "observe_refresh");
  assert.equal(calls.at(-1).ObserveProvider, "second", "rules refresh must target the current subscription");
  assert.notEqual(calls.at(-1).ObserveProvider, "first");
});

test("RP-OPT-E: node search keeps focus while typing", async () => {
  const health = [
    {ID:"feed:0", Label:"东京 01", Protocol:"trojan", DelayMS:38, CheckedMS:1},
    {ID:"feed:1", Label:"洛杉矶 02", Protocol:"vless", DelayMS:140, CheckedMS:1}
  ];
  const {el} = await session([nodeHealthFixture(health)]);
  await el("pool").onclick();
  const input = el("nodeSearch");
  input.focus();
  input.value = "洛";
  input.oninput();
  assert.equal(el("nodeSearch").value, "洛");
  assert.equal(el.focused(), el("nodeSearch"), "node search must keep focus after the filtered re-render");
  el("nodeSearch").value = "洛杉矶";
  el("nodeSearch").oninput();
  assert.equal(el.focused(), el("nodeSearch"), "node search must keep focus while typing more characters");
  assert.equal(nodePageRows(el).length, 1);
});

test("RP-OPT-E: subscription draft re-render restores focus", async () => {
  const {el, calls} = await session([routerState(), routerState()]);
  await el("subs").onclick();
  await el("subsAddLink").onclick();
  el("subUrl").value = "https://draft.example/sub";
  el("subUrl").focus();
  const statuses = () => calls.filter(call => call.Action === "status").length;
  for (let i = 0; i < 160 && statuses() < 2; i++) {
    await new Promise(resolve => setTimeout(resolve, 20));
  }
  await new Promise(resolve => setTimeout(resolve, 50));
  assert.equal(statuses() >= 2, true, "background sample should have run");
  assert.equal(el("subUrl").value, "https://draft.example/sub");
  assert.equal(el.focused(), el("subUrl"), "subscription draft re-render must restore focus to the live input");
});

test("RP-OPT-E: select group cards do not say 自动选最快", async () => {
  const health = [
    {ID:"feed:0", Label:"东京 01", Protocol:"trojan", DelayMS:38, CheckedMS:1},
    {ID:"feed:1", Label:"洛杉矶 02", Protocol:"vless", DelayMS:140, CheckedMS:1}
  ];
  const state = nodeHealthFixture(health);
  state.Router.NodeGroups = [
    {Index:0, Label:"日本竞速", Kind:"url-test", Source:"feed", Members:[0,1]},
    {Index:1, Label:"港区 节点", Kind:"select", Source:"feed", Members:[0]}
  ];
  const {el} = await session([state]);
  await el("pool").onclick();
  const cards = groupCardTexts(el);
  const auto = cards.find(text => text.includes("日本竞速"));
  const select = cards.find(text => text.includes("港区 节点"));
  assert.ok(auto, "url-test group card should render");
  assert.ok(select, "select group card should render");
  assert.match(auto, /自动选最快/);
  assert.equal(select.includes("自动选最快"), false, "select group card must not say 自动选最快");
});

test("RP-OPT-E: route preview summary shows the sanitized source label", async () => {
  const confirm = "c".repeat(32);
  const preview = routerState({
    Code:"preview",
    Preview:{Confirm:confirm, Expires:Date.now()+120000, Checked:true},
    Router:{
      Confirm:confirm, Expires:Date.now()+120000, Checked:true,
      Sources:[
        {ID:"home", Label:"家里节点", Type:"inline", Nodes:1},
        {ID:"feed", Label:"极速机场", Type:"http", URL:"http://secret.example/token-value"}
      ]
    }
  });
  const {el} = await session([preview]);
  assert.equal(el("routeReview").hidden, false);
  const digest = el("routeDigest").textContent;
  assert.match(digest, /极速机场/);
  assert.match(digest, /家里节点/);
  assert.equal(digest.includes("token-value"), false);
  assert.equal(digest.includes("secret.example"), false);
  assert.equal(digest.includes("http://"), false);
});

test("RP-OPT-E: bandwidth page does not say 家中已配对浏览器", async () => {
  const {el} = await session([observeState()]);
  await el("bandwidth").onclick();
  const text = flat(el("moreBody")) + "\n" + el("intro").textContent;
  assert.equal(text.includes("家中已配对浏览器"), false);
  assert.match(text, /执行端/);
});

test("RP-OPT-E: page safeProtocol matches backend displayNodeProtocol", async () => {
  const longOk = "abcdefghijklmnopqrstuvwxy";
  const maxOk = "a".repeat(32);
  const tooLong = "a".repeat(33);
  const health = [
    {ID:"feed:0", Label:"东京 01", Protocol:longOk, DelayMS:38, CheckedMS:1},
    {ID:"feed:1", Label:"洛杉矶 02", Protocol:"ss+obfs", DelayMS:40, CheckedMS:1},
    {ID:"feed:2", Label:"大阪 03", Protocol:"hy2_test", DelayMS:41, CheckedMS:1},
    {ID:"feed:3", Label:"名古屋 04", Protocol:maxOk, DelayMS:42, CheckedMS:1},
    {ID:"feed:4", Label:"神户 05", Protocol:tooLong, DelayMS:43, CheckedMS:1},
    {ID:"feed:5", Label:"横滨 06", Protocol:"VLESS", DelayMS:44, CheckedMS:1}
  ];
  const {el} = await session([nodeHealthFixture(health, health.length)]);
  await el("pool").onclick();
  const rows = nodePageRows(el);
  assert.equal(rows.length, 6);
  assert.match(rows[0], new RegExp(longOk));
  assert.equal(rows[1].includes("ss+obfs"), false);
  assert.equal(rows[2].includes("hy2_test"), false);
  assert.match(rows[3], new RegExp(maxOk));
  assert.equal(rows[4].includes(tooLong), false);
  assert.match(rows[5], /vless/);
});

test("RP-INT-A: daily invalid add does not send router_source and shows mapped local message", async () => {
  const {el, calls} = await session([routerState()]);
  await el("subs").onclick();
  await el("subsAddLink").onclick();
  const cases = [
    ["", "60", ""],
    ["vless://11111111-2222-3333-4444-555555555555@node.invalid:443#raw-node-secret", "60", "11111111-2222-3333-4444-555555555555"],
    ["ftp://fixture.invalid/sub?token=tok-secret", "60", "tok-secret"],
    ["https://", "60", ""],
    ["https://fixture.invalid/sub with space", "60", "fixture.invalid"],
    ["https://fixture.invalid/sub#frag-secret", "60", "frag-secret"],
    ["https://fixture.invalid/sub?token=ok-url", "", "ok-url"],
    ["https://fixture.invalid/sub?token=ok-url", "4", "ok-url"],
    ["https://fixture.invalid/sub?token=ok-url", "1441", "ok-url"],
    ["https://fixture.invalid/sub?token=ok-url", "abc", "ok-url"],
    ["https://fixture.invalid/sub?token=ok-url", "60.5", "ok-url"],
  ];
  const before = calls.length;
  for (const [url, iv, secret] of cases) {
    el("subUrl").value = url;
    el("subInterval").value = iv;
    await el("subAddBtn").onclick();
    assert.equal(calls.length, before, "invalid add must send nothing for " + url + " / " + iv);
    assert.equal(calls.some(c => c.Action === "router_source"), false);
    assert.equal(el("morePage").hidden, false);
    assert.doesNotMatch(pageHtml,/id="edit"/);
    assert.equal(el("note").hidden, false);
    assert.equal(el("note").className, "warn");
    assert.match(el("note").textContent, /订阅名称或链接无效/);
    assert.equal(el("note").textContent.includes("结果未确认"), false);
    if (secret) assert.equal(el("note").textContent.includes(secret), false);
    assert.equal(el("note").textContent.includes("raw-node-secret"), false);
    assert.equal(el("note").textContent.includes("node.invalid"), false);
    assert.equal(el("note").textContent.includes("fixture.invalid"), false);
  }
});

test("RP-INT-A / UI-19: 订阅管理, empty-state 订阅管理, and 添加单个节点链接 open 订阅管理", async () => {
  const router = await session([routerState()]);
  await router.el("manage").onclick();
  assert.equal(router.el("morePage").hidden, false);
  assert.doesNotMatch(pageHtml,/id="edit"/);
  assert.equal(router.el("heading").textContent, "订阅管理");
  assert.equal(router.el("subs").getAttribute("aria-current"), "page");

  await router.el("subsAdd").onclick();
  assert.equal(router.el("morePage").hidden, false);
  assert.doesNotMatch(pageHtml,/id="edit"/);
  assert.equal(router.el("heading").textContent, "订阅管理");
  assert.equal(router.el("subs").getAttribute("aria-current"), "page");
  assert.equal(router.el.focused(), router.el("subShareLink"));

  const empty = await session([paired]);
  await empty.el("manage").onclick();
  assert.equal(empty.el("morePage").hidden, false);
  assert.doesNotMatch(pageHtml,/id="edit"/);
  assert.equal(empty.el("heading").textContent, "订阅管理");
  assert.equal(empty.el("subs").getAttribute("aria-current"), "page");

  await empty.el("navPrivacy").onclick();
  await empty.el("emptySubs").onclick();
  assert.equal(empty.el("morePage").hidden, false);
  assert.doesNotMatch(pageHtml,/id="edit"/);
  assert.equal(empty.el("heading").textContent, "订阅管理");
  assert.equal(empty.el("subs").getAttribute("aria-current"), "page");
});

test("RP-INT-A: daily add and update failures stay on 订阅链接 with mapped non-secret messages", async () => {
  const codes = [
    ["source_failed", 3],
    ["feed_address", 3],
    ["feed_connect", 3],
    ["feed_certificate", 3],
    ["feed_redirect", 3],
    ["feed_denied", 3],
    ["feed_status", 3],
    ["feed_size", 3],
    ["feed_incomplete", 3],
    ["feed_encoding", 3],
    ["feed_usage", 3],
    ["feed_expired", 3],
    ["feed_format", 3],
    ["feed_nodes", 3],
    ["incomplete", 3],
    ["source_failed", 0],
    ["router_source", 0],
  ];
  for (const [code, rev] of codes) {
    const failed = routerState({Code: code, Revision: rev});
    const addSess = await session([routerState(), failed]);
    await addSess.el("subs").onclick();
    await addSess.el("subsAddLink").onclick();
    addSess.el("subUrl").value = "https://fixture.invalid/sub?token=do-not-echo&uuid=11111111-2222-3333-4444-555555555555";
    addSess.el("subInterval").value = "60";
    await addSess.el("subAddBtn").onclick();
    for (let i = 0; i < 40 && !addSess.calls.some(c => c.Action === "router_source_add"); i++) await new Promise(r => setTimeout(r, 3));
    await new Promise(r => setTimeout(r, 10));
    assert.equal(addSess.calls.at(-1).Action, "router_source_add", code + "@" + rev);
    assert.equal(addSess.el("morePage").hidden, false, code + "@" + rev);
    assert.doesNotMatch(pageHtml,/id="edit"/,code + "@" + rev);
    assert.equal(addSess.el("routeReview").hidden, true, code + "@" + rev);
    assert.equal(addSess.el("subs").getAttribute("aria-current"), "page", code + "@" + rev);
    assert.equal(addSess.el("note").hidden, false, code + "@" + rev);
    assert.ok(addSess.el("note").textContent.length > 0, code + "@" + rev);
    for (const secret of ["fixture.invalid", "do-not-echo", "11111111-2222-3333-4444-555555555555"]) {
      assert.equal(addSess.el("note").textContent.includes(secret), false, code + " leaked " + secret);
    }

    const updSess = await session([routerState(), failed]);
    await updSess.el("subs").onclick();
    await updSess.el("subs-refresh-1").onclick();
    for (let i = 0; i < 40 && !updSess.calls.some(c => c.Action === "observe_refresh"); i++) await new Promise(r => setTimeout(r, 3));
    await new Promise(r => setTimeout(r, 10));
    assert.equal(updSess.calls.at(-1).Action, "observe_refresh", "refresh " + code + "@" + rev);
    assert.equal(updSess.el("morePage").hidden, false, "refresh " + code + "@" + rev);
    assert.doesNotMatch(pageHtml,/id="edit"/,"refresh " + code + "@" + rev);
    assert.equal(updSess.el("routeReview").hidden, true, "refresh " + code + "@" + rev);
    assert.equal(updSess.el("subs").getAttribute("aria-current"), "page", "refresh " + code + "@" + rev);
    assert.equal(updSess.el("note").hidden, false, "refresh " + code + "@" + rev);
  }
});

test("RP-INT-A: successful daily add with router preview stays on 订阅链接 with confirm card", async () => {
  const confirm = "d".repeat(32);
  const preview = routerState({
    Code: "preview",
    Preview: {Confirm: confirm, Expires: Date.now() + 120000, Checked: true},
    Router: {Confirm: confirm, Expires: Date.now() + 120000, Checked: true, SuggestedName: "日本专线"}
  });
  const {el, calls} = await session([routerState(), preview]);
  await el("subs").onclick();
  await el("subsAddLink").onclick();
  el("subUrl").value = "https://fixture.invalid/feed";
  el("subInterval").value = "60";
  await el("subAddBtn").onclick();
  for (let i = 0; i < 40 && !calls.some(c => c.Action === "router_source_add"); i++) await new Promise(r => setTimeout(r, 3));
  await new Promise(r => setTimeout(r, 10));
  assert.equal(calls.at(-1).Action, "router_source_add");
  assert.equal(el("morePage").hidden, false);
  assert.equal(el("routeReview").hidden, true);
  assert.doesNotMatch(pageHtml,/id="edit"/);
  assert.equal(el("heading").textContent, "订阅管理");
  assert.equal(el("subs").getAttribute("aria-current"), "page");
  assert.equal(el("subs-confirm").textContent, "确认并应用");
  assert.equal(el("subs-discard").textContent, "放弃预览");
  assert.match(flat(el("moreBody")), /待确认的变更/);
  assert.match(flat(el("moreBody")), /已自动识别订阅名称：日本专线/);
  assert.match(el("note").textContent, /已核对候选配置/);
  assert.equal(el("note").textContent.includes("路由预览待处理"), false);
});

test("RP-INT-A: route form and route review highlight 路由配置", async () => {
  const confirm = "e".repeat(32);
  const preview = routerState({
    Code: "preview",
    Preview: {Confirm: confirm, Expires: Date.now() + 120000, Checked: true},
    Router: {Confirm: confirm, Expires: Date.now() + 120000, Checked: true}
  });
  const {el} = await session([routerState(), preview]);
  await el("route").onclick();
  assert.equal(el("router").hidden, false);
  assert.equal(el("route").getAttribute("aria-current"), "page");
  assert.equal(el("home").getAttribute("aria-current"), null);
  assert.equal(el("subs").getAttribute("aria-current"), null);

  await el("read").onclick();
  await el("route").onclick();
  assert.equal(el("routeReview").hidden, false);
  assert.equal(el("route").getAttribute("aria-current"), "page");
  assert.equal(el("home").getAttribute("aria-current"), null);
  assert.equal(el("subs").getAttribute("aria-current"), null);

  await el("home").onclick();
  assert.equal(el("route").getAttribute("aria-current"), null);
  assert.equal(el("home").getAttribute("aria-current"), "page");
});

test("RP-INT-C: daily subscription field rejects share URIs; dedicated single-link path previews one node", async () => {
  const confirm = "f".repeat(32);
  const preview = routerState({Code:"preview",Preview:{Confirm:confirm,Expires:Date.now()+120000,Checked:true},Router:{Confirm:confirm,Expires:Date.now()+120000,Checked:true}});
  const share = "trojan://secret@edge.example:443?sni=edge.example#node";
  const {el,calls} = await session([routerState(),preview]);
  await el("subs").onclick(); await el("subsAddLink").onclick();
  el("subUrl").value = share;
  await el("subAddBtn").onclick();
  assert.equal(calls.some(c=>c.Action==="router_source_add"),false);
  assert.equal(el("note").textContent.includes(share),false);
  assert.ok(el("subShareLink"),"dedicated share field should be present");
  el("subShareLink").value = share;
  await el("subShareAddBtn").onclick();
  for(let i=0;i<40&&!calls.some(c=>c.Action==="router_share_add");i++) await new Promise(r=>setTimeout(r,3));
  assert.equal(calls.at(-1).Action,"router_share_add");
  assert.equal(calls.at(-1).ShareLink,share);
  await new Promise(r=>setTimeout(r,10));
  assert.equal(el("heading").textContent,"订阅管理");
  assert.equal(el("subs").getAttribute("aria-current"),"page");
  assert.equal(el("routeReview").hidden,true);
  assert.equal(el("subs-confirm").textContent,"确认并应用");
});

test("RP-INT-C: daily share path rejects multiline, YAML, and HTTP without echo", async () => {
  for (const value of ["ss://synthetic@edge.example:443\ntrojan://synthetic@edge.example:443", "proxies:\n  - name: secret\nrules: []\ndns: {}", "https://feed.example/sub?token=synthetic-secret"]) {
    const {el,calls} = await session([routerState()]);
    await el("subs").onclick(); await el("subsAddLink").onclick();
    assert.ok(el("subShareLink")); el("subShareLink").value=value;
    await el("subShareAddBtn").onclick(); await new Promise(r=>setTimeout(r,10));
    assert.equal(calls.some(c=>c.Action==="router_share_add"),false);
    assert.equal(calls.some(c=>c.Action==="router_source_add"),false);
    assert.equal(el("note").textContent.includes(value),false);
  }
});

test("RP-INT-C follow-up: pasted share draft survives background status polling and manual recheck", async () => {
  const share = "trojan://synthetic-pass@synthetic.invalid:443?sni=synthetic.invalid";
  const {el, calls} = await session([routerState(), routerState(), routerState()]);
  await el("subs").onclick();
  await el("subsAddLink").onclick();
  el("subShareLink").value = share;
  const statuses = () => calls.filter(call => call.Action === "status").length;
  for (let i = 0; i < 160 && statuses() < 2; i++) await new Promise(resolve => setTimeout(resolve, 20));
  await new Promise(resolve => setTimeout(resolve, 50));
  assert.equal(statuses() >= 2, true, "background status sample should have run");
  assert.equal(el("subShareLink").value, share, "background sample must preserve the pasted share draft");
  assert.equal(el("note").textContent.includes(share), false, "share draft must not appear in the status note");
  const before = statuses();
  await el("read").onclick();
  assert.equal(statuses(), before + 1, "manual status recheck should have run");
  assert.equal(el("subShareLink").value, share, "manual recheck must preserve the pasted share draft");
  assert.equal(el("note").textContent.includes(share), false, "share draft must not appear in the status note");
});


// --- RP-OPT26-2 Comprehensive Unit Tests (UI-01 .. UI-26 & ARCH gates) ---

test("UI-01: observe_delay does not set inert on #morePage or nav, and leaving pool cancels Test All", async () => {
  let releaseFirst;
  const firstGate = new Promise(resolve => { releaseFirst = resolve; });
  let delayCalls = 0;
  const view = nodeHealthFixture([
    {ID:"feed:0", Label:"东京 01", Protocol:"trojan", DelayMS:38, CheckedMS:Date.now()-5000},
    {ID:"feed:1", Label:"洛杉矶 02", Protocol:"vless", DelayMS:140, CheckedMS:Date.now()-5000}
  ]);
  const {el, calls} = await session([
    view,
    async req => {
      if (req.Action === "observe_delay") {
        delayCalls++;
        if (delayCalls === 1) await firstGate;
      }
      return view;
    }
  ]);
  await el("pool").onclick();
  const run = el("poolTestAll").onclick();
  await new Promise(r => setTimeout(r, 15));
  assert.equal(el("morePage").inert, false, "#morePage must not be inert during observe_delay so cancel stays clickable");
  assert.equal(el.nav.inert, false, "nav must not be inert during observe_delay");
  // Navigate away while Test All is running -> should cancel remaining probes
  el("home").onclick();
  releaseFirst();
  await run;
  assert.equal(calls.filter(c => c.Action === "observe_delay").length, 1, "navigating away from pool must stop Test All");
});

test("UI-02: visibilitychange pauses and auto-resumes polling without wiping #router drafts; pagehide clears secrets", async () => {
  const {el, calls} = await session([routerState(), routerState(), routerState()]);
  // Open #router and add a draft source
  el("route").onclick();
  el("srcId").value = "draftsrc";
  el("srcType").value = "inline";
  el("srcNodes").value = JSON.stringify([{name:"alpha",type:"socks5",server:"127.0.0.1",port:1}]);
  el("srcAdd").onclick();
  assert.match(flat(el("sourceList")), /draftsrc · inline/);
  // Simulate tab switch (hidden -> visible)
  el.hide();
  assert.equal(el("note").textContent.includes("已暂停读取"), false, "visibilitychange hidden must not show sticky pause banner");
  assert.match(flat(el("sourceList")), /draftsrc · inline/, "visibilitychange hidden must not wipe #router drafts");
  el.show();
  assert.match(flat(el("sourceList")), /draftsrc · inline/);
  // Navigate to overview and verify tab switch auto-resumes polling on visible
  await el("home").onclick();
  const before = calls.filter(c => c.Action === "status").length;
  el.hide();
  el.show();
  for (let i = 0; i < 40 && calls.filter(c => c.Action === "status").length <= before; i++) {
    await new Promise(r => setTimeout(r, 10));
  }
  assert.ok(calls.filter(c => c.Action === "status").length > before, "returning visible must auto-resume status polling");
  assert.equal(el("note").textContent.includes("已暂停读取"), false);
  // pagehide must still wipe secret inputs and drafts
  el("route").onclick();
  el("srcUrl").value = "https://secret.invalid/sub";
  el("provUrl").value = "https://secret.invalid/rule";
  el("link").value = "vless://secret@host:443";
  el.pagehide();
  assert.equal(el("srcUrl").value, "");
  assert.equal(el("provUrl").value, "");
  assert.equal(el("link").value, "");
  assert.match(el("note").textContent, /已暂停读取/);
});

test("UI-03: subs, pool, and rules resolve Exit.Now through group chains via resolveExit()", async () => {
  const observed = observeState();
  observed.Observe.Exit = {State:"observed", Group:"entry", Now:"auto", Kind:"selector"};
  observed.Observe.Groups.Items = [
    {ID:"entry", Kind:"Selector", Members:2, Now:"auto", NowState:"observed"},
    {ID:"auto", Kind:"URLTest", Members:2, Now:"feed:01", NowState:"observed"},
    {ID:"manual", Kind:"Selector", Members:2, Now:"feed:00", NowState:"observed"}
  ];
  observed.Observe.Providers.Items = [
    {ID:"home", Vehicle:"inline", Status:"ready", Nodes:1, Health:[{ID:"home:00", Label:"家里", Protocol:"vless", DelayMS:20, CheckedMS:Date.now()-1000}]},
    {ID:"feed", Vehicle:"http", Status:"ready", Nodes:2, Health:[
      {ID:"feed:00", Label:"大阪 01", Protocol:"trojan", DelayMS:55, CheckedMS:Date.now()-1000},
      {ID:"feed:01", Label:"东京 02", Protocol:"vless", DelayMS:30, CheckedMS:Date.now()-1000}
    ]}
  ];
  const st = {...routerState({
    Router:{
      Sources:[{ID:"home", Label:"本地", Type:"inline", Nodes:1}, {ID:"feed", Label:"极速线", Type:"http", Nodes:2}],
      Pools:[{ID:"manual", Type:"select", Sources:["home"]}, {ID:"auto", Type:"url-test", Sources:["feed"], Interval:300, Tolerance:0, Timeout:5000}],
      Groups:["entry"], Fallback:"entry"
    }
  }), Observe:observed.Observe};
  const {el, calls} = await session([st]);
  await el("pool").onclick();
  const rows = nodePageRows(el);
  assert.equal(rows.length, 2);
  assert.match(rows[0], /^东京 02/, "resolved active exit feed:01 must sort first even when Exit.Now is group ID auto");
  assert.match(rows[0], /当前出口/);
  assert.equal(flat(el("moreBody")).includes("当前出口 auto"), false);
  await el("subs").onclick();
  assert.match(flat(el("moreBody")), /当前使用极速线/);
  await el("rules").onclick();
  await el("rulesRefresh").onclick();
  assert.equal(calls.at(-1).ObserveProvider, "feed", "rules must resolve feed as current source via resolveExit");
});

test("UI-04: real AUTO vs Pinned indicator on Overview & Proxies with single stateful control", async () => {
  const makeState = (entryNow) => {
    const observed = observeState();
    observed.Observe.Exit = {State:"observed", Group:"entry", Now:entryNow === "auto" ? "auto" : "feed:0", Kind:"selector"};
    observed.Observe.Groups.Items = [
      {ID:"entry", Kind:"Selector", Members:2, Now:entryNow, NowState:"observed"},
      {ID:"auto", Kind:"URLTest", Members:2, Now:"feed:0", NowState:"observed"},
      {ID:"pool", Kind:"Selector", Members:2, Now:"feed:0", NowState:"observed"}
    ];
    observed.Observe.Providers.Items = [
      {ID:"feed", Vehicle:"http", Status:"ready", Nodes:2, Health:[
        {ID:"feed:0", Label:"东京 01", Protocol:"vless", DelayMS:40, CheckedMS:Date.now()-1000},
        {ID:"feed:1", Label:"大阪 02", Protocol:"vless", DelayMS:60, CheckedMS:Date.now()-1000}
      ]}
    ];
    return {...routerState({
      Router:{
        Sources:[{ID:"feed", Label:"极速线", Type:"http", Nodes:2}],
        Pools:[{ID:"pool", Type:"select", Sources:["feed"]}, {ID:"auto", Type:"url-test", Sources:["feed"], Interval:300, Tolerance:0, Timeout:5000}],
        Groups:["entry"], Fallback:"entry"
      }
    }), Observe:observed.Observe};
  };

  // AUTO mode: entry.Now === "auto" (in urltest set)
  const autoSess = await session([makeState("auto")]);
  assert.equal(autoSess.el("exitMode").hidden, false);
  assert.equal(autoSess.el("exitMode").textContent, "自动优选");
  assert.match(autoSess.el("exitMode").getAttribute("class"), /mint/);
  await autoSess.el("pool").onclick();
  assert.match(flat(autoSess.el("moreBody")), /自动优选/);
  assert.equal(autoSess.el("poolAuto").disabled, true);
  assert.equal(autoSess.el("poolAuto").textContent, "自动优选中");
  assert.throws(() => autoSess.el("poolUnpin"), /has no/);

  // Pinned mode: entry.Now === "pool" (not in urltest set)
  const pinSess = await session([makeState("pool")]);
  assert.equal(pinSess.el("exitMode").hidden, false);
  assert.equal(pinSess.el("exitMode").textContent, "手动固定");
  assert.match(pinSess.el("exitMode").getAttribute("class"), /blue/);
  await pinSess.el("pool").onclick();
  assert.match(flat(pinSess.el("moreBody")), /手动固定/);
  assert.equal(pinSess.el("poolAuto").disabled, false);
  assert.match(pinSess.el("poolAuto").textContent, /取消固定/);
  assert.throws(() => pinSess.el("poolUnpin"), /has no/);
  await pinSess.el("poolAuto").onclick();
  assert.equal(pinSess.calls.at(-1).Action, "observe_auto");
  assert.equal(pinSess.calls.at(-1).ObserveGroup, "entry");
});

test("UI-05: daily mutations stay inline with previewCard and status poll does not clobber #note", async () => {
  const confirm = "c".repeat(32);
  const preview = routerState({
    Code:"preview",
    Preview:{Confirm:confirm, Expires:Date.now()+120000, Checked:true},
    Router:{Confirm:confirm, Expires:Date.now()+120000, Checked:true,
      Sources:[{ID:"home",Type:"inline",Nodes:1},{ID:"feed",Type:"http",Nodes:2}],
      Pools:[{ID:"manual",Type:"select",Sources:["home"]}]
    }
  });
  // Switch on subs stays on subs with inline confirm card, even after a subsequent status poll
  const sw = await session([routerState({Router:{Pools:[{ID:"manual",Type:"select",Sources:["home"]}]}}), preview, preview]);
  await sw.el("subs").onclick();
  await sw.el("subs-use-1").onclick();
  await sw.el("subs-switch-ok").onclick();
  assert.equal(sw.el("morePage").hidden, false);
  assert.equal(sw.el("routeReview").hidden, true);
  assert.equal(sw.el("subs-confirm").textContent, "确认并应用");
  assert.equal(sw.el("note").textContent.includes("路由预览待处理"), false);
  await sw.el("read").onclick();
  assert.equal(sw.el("note").textContent.includes("路由预览待处理"), false);

  // Rule chain on rules stays on rules with inline preview card
  const rl = await session([routerState(), preview]);
  await rl.el("rules").onclick();
  await rl.el("rulesChain").onclick();
  assert.equal(rl.el("morePage").hidden, false);
  assert.equal(rl.el("routeReview").hidden, true);
  assert.equal(rl.el("rules-confirm").textContent, "确认并应用");
  assert.equal(rl.el("note").textContent.includes("路由预览待处理"), false);

  // Auto enable on pool stays on pool with inline preview card
  const pl = await session([nodeHealthFixture([{ID:"feed:0",Label:"东京",Protocol:"vless",DelayMS:40,CheckedMS:1}]), preview]);
  await pl.el("pool").onclick();
  await pl.el("poolAuto").onclick();
  assert.equal(pl.el("morePage").hidden, false);
  assert.equal(pl.el("routeReview").hidden, true);
  assert.equal(pl.el("pool-confirm").textContent, "确认并应用");
  assert.equal(pl.el("note").textContent.includes("路由预览待处理"), false);
});

test("UI-07: IME-safe #nodeSearch preserves input DOM node, focused #morePage input skips silent rebuild, and subs polls at 10s", async () => {
  const health = [
    {ID:"feed:0", Label:"东京 01", Protocol:"trojan", DelayMS:38, CheckedMS:Date.now()-5000},
    {ID:"feed:1", Label:"洛杉矶 02", Protocol:"vless", DelayMS:140, CheckedMS:Date.now()-5000}
  ];
  const {el} = await session([nodeHealthFixture(health)]);
  await el("pool").onclick();
  const inputBefore = el("nodeSearch");
  inputBefore.focus();
  inputBefore.value = "东京";
  inputBefore.setSelectionRange(1, 1);
  inputBefore.oninput();
  assert.equal(el("nodeSearch"), inputBefore, "#nodeSearch must not be recreated on oninput (IME-safe)");
  assert.equal(el("nodeSearch").selectionStart, 1, "mid-string caret position must survive oninput");
  assert.equal(nodePageRows(el).length, 1);

  // subs polls at 10s interval and skips silent DOM rebuild while #subName is focused
  const s = await session([routerState(), routerState()]);
  s.el.delays.length = 0;
  await s.el("subs").onclick();
  assert.ok(s.el.delays.some(ms => ms >= 9000 && ms <= 10000), "subs silent poll interval must be 10s");
  await s.el("subsAddLink").onclick();
  const nameInput = s.el("subName");
  nameInput.focus();
  nameInput.value = "正在输入";
  await new Promise(r => setTimeout(r, 200));
  assert.equal(s.el("subName"), nameInput, "focused input on subs must not be destroyed by silent background poll");
  assert.equal(s.el("subName").value, "正在输入");
});

test("UI-08 & UI-24: per-node test, latency sort, usable filter, match counter, empty-search state, group heading & non-pinnable note", async () => {
  const now = Date.now();
  const health = [
    {ID:"feed:0", Label:"节点慢", Protocol:"trojan", DelayMS:220, CheckedMS:now-60000},
    {ID:"feed:1", Label:"节点未测", Protocol:"vless", DelayMS:0, CheckedMS:now-60000},
    {ID:"feed:2", Label:"节点快", Protocol:"hy2", DelayMS:35, CheckedMS:now-60000}
  ];
  const st = nodeHealthFixture(health);
  st.Router.ActiveNodeGroup = {Source:"feed", Index:0, Label:"日本竞速", Members:[0,1,2]};
  const {el, calls} = await session([st, st]);
  await el("pool").onclick();
  // Active group label & count in heading (UI-24)
  assert.match(el("nodeListTitle").textContent, /日本竞速 · 显示 3 \/ 3/);
  // Per-node latency test button (UI-08)
  await el("node-test-0").onclick();
  assert.equal(calls.at(-1).Action, "observe_delay");
  assert.equal(calls.at(-1).ObserveNode, "feed:0");
  // Latency sort puts fastest first and unmeasured last
  el("poolSort").onclick();
  assert.equal(el("poolSort").textContent, "按延迟排序");
  let rows = nodePageRows(el);
  assert.match(rows[0], /^节点快/);
  assert.match(rows[1], /^节点慢/);
  assert.match(rows[2], /^节点未测/);
  // Filter chip "仅看可用" filters out unmeasured
  el("poolOnlyUsable").onclick();
  rows = nodePageRows(el);
  assert.equal(rows.length, 2);
  assert.match(el("nodeListTitle").textContent, /显示 2 \/ 3/);
  // Unmatched search shows "没有匹配的节点" + "清除搜索" (NOT "节点未采集")
  el("nodeSearch").value = "不存在的关键词";
  el("nodeSearch").oninput();
  assert.equal(nodePageRows(el).length, 0);
  assert.match(flat(el("nodeListSub")), /没有匹配的节点/);
  assert.equal(flat(el("nodeListSub")).includes("节点未采集"), false);
  el("poolClearFilter").onclick();
  assert.equal(nodePageRows(el).length, 3);
  assert.equal(el("nodeSearch").value, "");

  // Non-pinnable note when only url-test pool exists (UI-24)
  const autoOnly = nodeHealthFixture(health);
  autoOnly.Router.Pools = [{ID:"auto", Type:"url-test", Sources:["feed"], Interval:300, Tolerance:0, Timeout:5000}];
  const noPin = await session([autoOnly]);
  await noPin.el("pool").onclick();
  assert.match(flat(noPin.el("moreBody")), /当前为纯自动优选池，不支持固定单节点/);
});

test("UI-09: bandwidth page disables measure button and explains stopped state when not running", async () => {
  const stopped = routerState({Running:false, Ready:false, Observe:undefined});
  const {el, calls} = await session([stopped]);
  await el("bandwidth").onclick();
  assert.equal(el("bandMeasure").disabled, true);
  assert.match(flat(el("moreBody")), /暂不可采样|内核未运行/);
  const before = calls.length;
  await el("bandMeasure").onclick();
  assert.equal(calls.length, before);
});

function hasIdInTree(node, id) {
  if (node.id === id) return true;
  return (node.children || []).some(c => hasIdInTree(c, id));
}

test("UI-10: #subsAdd focuses #subShareLink, #subAddCancel collapses form, #subShareAddBtn lives in .buttons, apply/cancel resets adding", async () => {
  const confirm = "c".repeat(32);
  const preview = routerState({Code:"preview", Preview:{Confirm:confirm, Expires:Date.now()+120000, Checked:true}, Router:{Confirm:confirm, Expires:Date.now()+120000, Checked:true}});
  const {el} = await session([routerState(), preview, routerState({Code:"canceled"})]);
  await el("subs").onclick();
  assert.equal(el("subsAdd").textContent, "添加单个节点链接");
  el("subsAdd").onclick();
  assert.equal(el.focused(), el("subShareLink"));
  assert.equal(el("subShareAddBtn").parentNode.getAttribute("class"), "buttons");
  el("subAddCancel").onclick();
  assert.equal(hasIdInTree(el("moreBody"), "subShareLink"), false, "#subAddCancel must collapse the add form");
  // Re-open, submit share add -> preview -> discard resets adding
  el("subsAdd").onclick();
  assert.equal(hasIdInTree(el("moreBody"), "subShareLink"), true);
  el("subShareLink").value = "trojan://pass@edge.example:443#n1";
  await el("subShareAddBtn").onclick();
  await el("subs-discard").onclick();
  assert.equal(hasIdInTree(el("moreBody"), "subShareLink"), false, "router_cancel must reset adding = false");
});

test("UI-11: rules page validates inline add, supports behavior/format select (blocks mrs+classical), cancels cleanly, uses honest row pills", async () => {
  const {el, calls} = await session([routerState()]);
  await el("rules").onclick();
  assert.throws(() => el("rules-open-0"), /has no/, "misleading per-row jump buttons should be replaced by status pills");
  assert.match(flat(el("moreBody")), /跟随配置|内置保护/);
  el("rulesAdd").onclick();
  // Empty submit shows warning instead of silent no-op
  const before = calls.length;
  el("ruleName").value = "";
  el("ruleUrl").value = "not-a-url";
  await el("ruleImport").onclick();
  assert.equal(calls.length, before);
  assert.equal(el("note").hidden, false);
  assert.equal(el("note").className, "warn");
  // classical + mrs blocked
  el("ruleName").value = "custom";
  el("ruleBehavior").value = "classical";
  el("ruleFormat").value = "mrs";
  el("ruleUrl").value = "https://rules.example/list.mrs";
  el("ruleTarget").value = "REJECT";
  await el("ruleImport").onclick();
  assert.equal(calls.length, before, "classical + mrs must be rejected locally");
  // ipcidr + mrs allowed and sent
  el("ruleBehavior").value = "ipcidr";
  el("ruleFormat").value = "mrs";
  await el("ruleImport").onclick();
  assert.equal(calls.at(-1).Action, "router_rule_add");
  assert.deepEqual(calls.at(-1).SourcePools, ["ipcidr", "mrs", "REJECT"]);
  // Cancel collapses form
  el("ruleAddCancel").onclick();
  assert.equal(hasIdInTree(el("moreBody"), "ruleName"), false, "#ruleAddCancel must collapse rule form");
});

test("UI-12: quotaOf accepts UsedBytes === '0' without fabricating missing usage", async () => {
  const providers = [
    {ID:"home", Vehicle:"HTTP", Status:"ready", Nodes:2, UpdatedMS:Date.now()-60000,
      Usage:{UsedBytes:"0", TotalBytes:"10737418240", ObservedMS:Date.now()-60000}},
    {ID:"feed", Vehicle:"HTTP", Status:"ready", Nodes:3, UpdatedMS:Date.now()-60000}
  ];
  const {el} = await session([quotaState(providers)]);
  assert.match(el("usageFacts").textContent, /本期用量0 B \/ 10\.0 GiB/);
  const bars = [];
  const walk = n => {
    if (n.tagName === "PROGRESS" && (n.getAttribute("class") || "").includes("quotaBar")) bars.push(n.getAttribute("value"));
    for (const c of n.children || []) walk(c);
  };
  walk(el("usageCard"));
  assert.deepEqual(bars, ["0"]);
  await el("subs").onclick();
  assert.match(flat(el("moreBody")), /0 B \/ 10\.0 GiB/);
  assert.match(flat(el("moreBody")), /用量未采集/);
});

test("UI-13: 60s traffic SVG widens left gutter to 76 so Y-axis labels never clip", async () => {
  const {el} = await session([trafficView(1048000, 524000), trafficView(1048000, 262000)]);
  await el("read").onclick();
  const chart = el("trafficChart");
  const lines = [], texts = [], polys = [];
  const walk = n => {
    if (n.tagName === "LINE") lines.push(n);
    if (n.tagName === "TEXT") texts.push(n);
    if (n.tagName === "POLYLINE") polys.push(n.getAttribute("points") || "");
    for (const c of n.children || []) walk(c);
  };
  walk(chart);
  assert.ok(lines.every(l => Number(l.getAttribute("x1")) >= 76), "grid x1 must be >= 76");
  const yLabels = texts.filter(t => t.getAttribute("text-anchor") === "end" && Number(t.getAttribute("y")) < 130);
  assert.ok(yLabels.length === 3 && yLabels.every(t => Number(t.getAttribute("x")) === 70));
  for (const pts of polys) {
    for (const pt of pts.split(" ").filter(Boolean)) {
      const px = Number(pt.split(",")[0]);
      assert.ok(px >= 75.9, "plot x coordinate " + px + " must stay >= left gutter");
    }
  }
});

test("UI-14: mobile ergonomics use max-width queries, .tableWrap scroll, visible #badge, and 44px nav targets", async () => {
  const css = readFileSync(join(__dirname, "center.css"), "utf8");
  assert.equal(/width\s*<=/.test(css), false, "center.css must use max-width: instead of Level 4 width<=");
  assert.match(css, /@media \(max-width:710px\)/);
  assert.match(css, /\.tableWrap\{[^}]*overflow-x:auto/);
  const mobileBlock = css.slice(css.indexOf("@media (max-width:710px)"));
  assert.equal(/\.device,/.test(mobileBlock), false, "mobile media query must not display:none .device (which hides #badge)");
  assert.match(mobileBlock, /\.device small,\.device strong/);
  assert.match(mobileBlock, /nav button\{[^}]*min-height:44px/);
  // Verify rules table is wrapped in .tableWrap
  const {el} = await session([routerState()]);
  await el("rules").onclick();
  let wrapped = false;
  const walk = n => {
    if (n.getAttribute && n.getAttribute("class") === "tableWrap" && n.children.some(c => c.tagName === "TABLE")) wrapped = true;
    for (const c of n.children || []) walk(c);
  };
  walk(el("moreBody"));
  assert.equal(wrapped, true, "parityTable must be wrapped in .tableWrap");
});

test("UI-17 & UI-18 & ARCH-08: #review clears #subs highlight; multi-share space/tab pastes rejected while #fragment space allowed", async () => {
  const protocols = {...paired, Code:"preview", Preview:{Protocols:["vless"], Index:0, Excluded:0, Expires:Date.now()+120000, Confirm:"a".repeat(32), Checked:true}};
  const rev = await session([protocols]);
  assert.equal(rev.el("review").hidden, false);
  assert.equal(rev.el("subs").getAttribute("aria-current"), null, "#review must not highlight #subs");

  // Loopback multi-share space/tab rejection vs valid #fragment space
  const lp = await session([paired, protocols]);
  lp.el("loopback").onclick();
  for (const bad of ["vless://a@host:443 ss://b@host:443", "vless://a@host:443\ttrojan://b@host:443", "vless://a@host:443#HK 01 ss://b@host:443"]) {
    lp.el("link").value = bad;
    await lp.el("preview").onclick();
    assert.equal(lp.calls.some(c => c.Action === "import"), false, "loopback must reject multi-share: " + bad);
  }
  lp.el("link").value = "vless://a@host:443#HK 01";
  await lp.el("preview").onclick();
  assert.equal(lp.calls.some(c => c.Action === "import"), true, "loopback must allow space in #fragment remark");

  // Daily #subShareLink multi-share space/tab rejection vs valid #fragment space
  const ds = await session([routerState(), routerState()]);
  await ds.el("subs").onclick();
  ds.el("subsAdd").onclick();
  for (const bad of ["vless://a@host:443 ss://b@host:443", "vless://a@host:443\ttrojan://b@host:443", "vless://a@host:443#HK 01 trojan://b@host:443"]) {
    ds.el("subShareLink").value = bad;
    await ds.el("subShareAddBtn").onclick();
    assert.equal(ds.calls.some(c => c.Action === "router_share_add"), false, "daily share must reject multi-share: " + bad);
  }
  ds.el("subShareLink").value = "vless://a@host:443#HK 01";
  await ds.el("subShareAddBtn").onclick();
  assert.equal(ds.calls.some(c => c.Action === "router_share_add"), true, "daily share must allow space in #fragment remark");
});

test("UI-20: tab switch resets transient subpage flags & stale #note; #home refreshes silently", async () => {
  const {el} = await session([routerState(), routerState()]);
  await el("subs").onclick();
  el("subs-del-0").onclick();
  assert.match(flat(el("moreBody")), /确认删除/);
  await el("home").onclick();
  assert.equal(el("note").textContent.includes("正在核对"), false, "#home click must not flash busy banner when Known");
  await el("subs").onclick();
  assert.equal(flat(el("moreBody")).includes("确认删除"), false, "returning to subs after tab switch must reset pendingDelete");
});

test("UI-21: overview #switchNode opens pool, #trafficFacts hidden in router mode, unwired shows prominent warnCard", async () => {
  const unwired = routerState({Router:{Applied:true, Wired:false}, Observe:observeState().Observe});
  const {el} = await session([unwired]);
  assert.equal(el("switchNode").hidden, false);
  assert.equal(el("trafficFacts").hidden, true, "#trafficFacts must hide in router mode when statStrip is shown");
  assert.match(flat(el("flowStrip")), /接管规则未生效/);
  await el("switchNode").onclick();
  assert.equal(el("morePage").hidden, false);
  assert.equal(el("heading").textContent, "使用节点");
  // In loopback mode, #trafficFacts stays visible and #switchNode stays hidden
  const lb = await session([paired]);
  assert.equal(lb.el("switchNode").hidden, true);
  assert.equal(lb.el("trafficFacts").hidden, false);
});

test("UI-22: latency bar polarity (lower ms = higher value), node CheckedMS age, and switchList event time & warn dot", async () => {
  const now = Date.now();
  const makeObs = (ms) => {
    const o = observeState();
    o.Observe.Exit = {State:"observed", Group:"ENTRY", Now:"feed:0", Kind:"selector"};
    o.Observe.Providers.Items = [{ID:"feed", Vehicle:"http", Status:"ready", Nodes:1, Health:[{ID:"feed:0", Label:"东京", Protocol:"vless", DelayMS:ms, CheckedMS:now-180000}]}];
    o.Events = [{At:now-120000, Code:"apply"}, {At:now-60000, Code:"feed_expired"}];
    return routerState({Observe:o.Observe, Events:o.Events});
  };
  const fast = await session([makeObs(40)]);
  const slow = await session([makeObs(350)]);
  const getLatBar = (el) => {
    const bars = [];
    const walk = n => { if (n.tagName === "PROGRESS" && (n.getAttribute("class") || "").includes("parityBar")) bars.push(Number(n.getAttribute("value"))); for (const c of n.children || []) walk(c); };
    walk(el("statStrip"));
    return bars.at(-1);
  };
  assert.ok(getLatBar(fast.el) > getLatBar(slow.el), "lower latency must produce a fuller bar on overview");
  // switchList shows relative time and warn class on failure event
  const swHtml = fast.el("switchList").children;
  assert.ok(swHtml.some(r => (r.getAttribute("class") || "").includes("warn") && /订阅已过期/.test(r.textContent) && /1 分钟前/.test(r.textContent)));
  // node row shows CheckedMS relative age
  await fast.el("pool").onclick();
  assert.match(nodePageRows(fast.el)[0], /3 分钟前/);
});

test("UI-23: last-source delete warning, aligned multi-source delete copy, expired previewCard disabled, invalid rename warning", async () => {
  // Single source delete warning
  const single = await session([routerState({Router:{Sources:[{ID:"only", Type:"http", Nodes:2}], Pools:[{ID:"p", Type:"select", Sources:["only"]}]}})]);
  await single.el("subs").onclick();
  single.el("subs-del-0").onclick();
  assert.match(flat(single.el("moreBody")), /这是最后一条订阅，确认删除后将立即停止服务并清空配置/);

  // Multi-source delete copy aligns with 确认并应用 + expired previewCard disables confirm + invalid rename shows warning
  const multi = await session([routerState({Router:{Confirm:"exp-tok", Expires:Date.now()-5000}})]);
  await multi.el("subs").onclick();
  assert.equal(multi.el("subs-confirm").disabled, true, "expired previewCard confirm button must be disabled");
  assert.match(flat(multi.el("moreBody")), /预览已过期/);
  multi.el("subs-rename-0").onclick();
  multi.el("subs-rename-input").value = "   ";
  await multi.el("subs-rename-save").onclick();
  assert.equal(multi.el("note").hidden, false);
  assert.equal(multi.el("note").className, "warn");
  multi.el("subs-del-0").onclick();
  assert.match(flat(multi.el("moreBody")), /确认并应用/);
});

test("UI-26: WCAG AA >= 4.5:1 contrast on all light-surface token pairs, #route has SVG icon, quota warning tiers", async () => {
  const tokens = JSON.parse(readFileSync(join(__dirname, "../../docs/design/tokens.json"), "utf8")).colors;
  const lum = hex => {
    const rgb = [1,3,5].map(i => parseInt(hex.slice(i, i+2), 16) / 255).map(c => c <= 0.03928 ? c / 12.92 : ((c + 0.055) / 1.055) ** 2.4);
    return 0.2126 * rgb[0] + 0.7152 * rgb[1] + 0.0722 * rgb[2];
  };
  const ratio = (a, b) => { const l1 = lum(a), l2 = lum(b); return (Math.max(l1, l2) + 0.05) / (Math.min(l1, l2) + 0.05); };
  for (const [fg, bg] of [["warn","warnBg"],["muted","mutedBg"],["muted","paper"],["sub","paper"],["mintInk","mintSoft"],["blue","blueBg"],["warm","warmBg"],["ink","paper"]]) {
    assert.ok(ratio(tokens[fg], tokens[bg]) >= 4.5, `${fg} on ${bg} contrast ${ratio(tokens[fg], tokens[bg]).toFixed(2)} < 4.5`);
  }
  const {el} = await session([routerState()]);
  assert.ok(el("route").children.some(c => c.tagName === "SVG"), "#route nav button must include an SVG icon");
  // Quota warning tiers at 88% (warm) and 98% (warn) + expired badge
  const q88 = await session([quotaState([{ID:"home", Vehicle:"HTTP", Status:"ready", Nodes:2, Usage:{UsedBytes:"880", TotalBytes:"1000"}, Expires:Date.now()-864e5}])]);
  const barClasses = (root) => { const cs = []; const w = n => { if (n.tagName === "PROGRESS") cs.push(n.getAttribute("class") || ""); for (const c of n.children || []) w(c); }; w(root); return cs; };
  assert.ok(barClasses(q88.el("usageCard")).some(c => c.includes("quotaBar") && c.includes("warm")));
  assert.match(q88.el("usageFacts").textContent, /已过期/);
  const q98 = await session([quotaState([{ID:"home", Vehicle:"HTTP", Status:"ready", Nodes:2, Usage:{UsedBytes:"980", TotalBytes:"1000"}, Expires:Date.now()+5*864e5}])]);
  assert.ok(barClasses(q98.el("usageCard")).some(c => c.includes("quotaBar") && c.includes("warn")));
  assert.match(q98.el("usageFacts").textContent, /剩 \d+ 天/);
});

test("SUB-02: HTTP source offers 更换链接 inline card, validates locally, previews without URL echo, and resets on nav/apply/cancel", async () => {
  const confirm = "u".repeat(32);
  const preview = routerState({
    Code: "preview",
    Preview: {Confirm: confirm, Expires: Date.now() + 120000, Checked: true},
    Router: {
      Confirm: confirm, Expires: Date.now() + 120000, Checked: true,
      Sources: [{ID: "home", Type: "inline", Nodes: 1}, {ID: "feed", Label: "主力线", Type: "http", Nodes: 4}]
    }
  });
  const base = routerState({
    Router: {
      Sources: [{ID: "home", Type: "inline", Nodes: 1}, {ID: "feed", Label: "主力线", Type: "http", Nodes: 4}]
    }
  });
  const applied = routerState({Code: "applied", Router: base.Router});
  const {el, calls} = await session([base, preview, applied, preview, routerState({Code: "canceled", Router: base.Router})]);

  await el("subs").onclick();
  assert.throws(() => el("subs-url-0"), /has no/, "inline/share source must not show 更换链接");
  assert.equal(el("subs-url-1").textContent, "更换链接", "HTTP source must show 更换链接");

  el("subs-url-1").onclick();
  assert.equal(hasIdInTree(el("moreBody"), "subs-url-input"), true);
  assert.equal(el("subs-url-input").type, "password");
  assert.equal(el("subs-url-input").autocomplete, "off");
  assert.equal(el("subs-url-http").type, "checkbox");
  assert.equal(el("subs-url-submit").textContent, "预览更新");
  assert.equal(el("subs-url-cancel").textContent, "取消");

  // Local rejections: invalid URL and plain http:// without consent do not call /_api/
  const before = calls.length;
  for (const bad of ["", "vless://secret@edge.example:443", "ftp://feed.example/sub", "https://bad host/sub"]) {
    el("subs-url-input").value = bad;
    await el("subs-url-submit").onclick();
    assert.equal(calls.length, before, "invalid URL must be rejected locally: " + bad);
    assert.equal(el("note").hidden, false);
    assert.equal(el("note").textContent.includes("secret"), false);
  }
  const plainUrl = "http://plain.example/sub?token=SENTINEL-PLAIN-TOKEN";
  el("subs-url-input").value = plainUrl;
  el("subs-url-http").checked = false;
  await el("subs-url-submit").onclick();
  assert.equal(calls.length, before, "plain http:// without consent must reject locally");
  assert.match(el("note").textContent, /明文 HTTP/);
  assert.equal(el("note").textContent.includes("SENTINEL-PLAIN-TOKEN"), false);

  // Valid HTTPS sends router_source_update_url, stays on 订阅管理 with inline previewCard, never echoes URL
  const httpsUrl = "https://updated.example/sub?token=SENTINEL-HTTPS-TOKEN";
  el("subs-url-input").value = httpsUrl;
  await el("subs-url-submit").onclick();
  assert.equal(calls.at(-1).Action, "router_source_update_url");
  assert.equal(calls.at(-1).SourceID, "feed");
  assert.equal(calls.at(-1).SourceURL, httpsUrl);
  assert.equal(calls.at(-1).AllowHTTP, false);
  assert.equal(el("morePage").hidden, false);
  assert.equal(el("routeReview").hidden, true);
  assert.equal(el("heading").textContent, "订阅管理");
  assert.equal(el("subs").getAttribute("aria-current"), "page");
  assert.equal(el("subs-confirm").textContent, "确认并应用");
  assert.equal(flat(el("moreBody")).includes("SENTINEL-HTTPS-TOKEN"), false);
  assert.equal(flat(el("moreBody")).includes("updated.example"), false);
  assert.equal(el("note").textContent.includes("SENTINEL-HTTPS-TOKEN"), false);

  // router_apply clears pendingUrlEdit
  await el("subs-confirm").onclick();
  assert.equal(calls.at(-1).Action, "router_apply");
  assert.equal(hasIdInTree(el("moreBody"), "subs-url-input"), false, "router_apply must clear pendingUrlEdit");

  // Consented plain HTTP sends AllowHTTP: true and router_cancel clears pendingUrlEdit
  el("subs-url-1").onclick();
  el("subs-url-input").value = plainUrl;
  el("subs-url-http").checked = true;
  await el("subs-url-submit").onclick();
  assert.equal(calls.at(-1).Action, "router_source_update_url");
  assert.equal(calls.at(-1).SourceID, "feed");
  assert.equal(calls.at(-1).SourceURL, plainUrl);
  assert.equal(calls.at(-1).AllowHTTP, true);
  assert.equal(flat(el("moreBody")).includes("SENTINEL-PLAIN-TOKEN"), false);
  await el("subs-discard").onclick();
  assert.equal(calls.at(-1).Action, "router_cancel");
  assert.equal(hasIdInTree(el("moreBody"), "subs-url-input"), false, "router_cancel must clear pendingUrlEdit");

  // Cancel button closes card, and tab switch clears pendingUrlEdit
  el("subs-url-1").onclick();
  assert.equal(hasIdInTree(el("moreBody"), "subs-url-input"), true);
  el("subs-url-cancel").onclick();
  assert.equal(hasIdInTree(el("moreBody"), "subs-url-input"), false);

  el("subs-url-1").onclick();
  assert.equal(hasIdInTree(el("moreBody"), "subs-url-input"), true);
  await el("home").onclick();
  await el("subs").onclick();
  assert.equal(hasIdInTree(el("moreBody"), "subs-url-input"), false, "navigating away must clear pendingUrlEdit");
});
