"use strict";
const {test} = require("node:test");
const assert = require("node:assert/strict");
const {readFileSync} = require("node:fs");
const {join} = require("node:path");
const {webcrypto} = require("node:crypto");
const {runInNewContext} = require("node:vm");

const source = readFileSync(join(__dirname,"center.js"), "utf8");
const pageHtml = readFileSync(join(__dirname,"center.html"), "utf8");
const path = "/Module_routepanel.asp";
const negativeControl = process.env.RP_PAIRING_NEGATIVE_CONTROL;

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
    value: "",
    textContent: "",
    disabled: false,
    files: [],
    outerHTML: "",
    content: "",
    focus() {},
    click() {},
    replaceChildren() {},
    classList: {toggle() {}},
    get id() { return this.attributes.get("id") ?? ""; },
    get inert() { return this.attributes.has("inert"); },
    set inert(on) { if (on) this.attributes.set("inert", ""); else this.attributes.delete("inert"); },
    hasAttribute(name) { return this.attributes.has(name.toLowerCase()); },
    getAttribute(name) { const value = this.attributes.get(name.toLowerCase()); return value === undefined ? null : value; },
    setAttribute(name, value) { this.attributes.set(name.toLowerCase(), String(value)); },
    removeAttribute(name) { this.attributes.delete(name.toLowerCase()); },
    closest(selector) {
      for (let current = this; current && current.tagName; current = current.parentNode) {
        if (matches(current, selector)) return current;
      }
      return null;
    }
  };
}

function parsePage(markup) {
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
    const node = element(tag, parseAttributes(gap === -1 ? "" : body.slice(gap + 1)), parent);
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

function page(saved, fetch) {
  const root = parsePage(pageHtml);
  const nodes = new Map();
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
  if (negativeControl && negativeControl !== "note-in-inert") {
    throw new Error("unknown RP_PAIRING_NEGATIVE_CONTROL: " + negativeControl);
  }
  // Negative control: RP_PAIRING_NEGATIVE_CONTROL=note-in-inert moves #note into the inert panel.
  if (negativeControl === "note-in-inert") {
    const note = el("note");
    const panel = el("enroll");
    note.parentNode.children = note.parentNode.children.filter(child => child !== note);
    panel.children.push(note);
    note.parentNode = panel;
  }
  const document = {hidden:true, querySelector: selector => findAll(root, selector)[0] ?? null, getElementById:el, addEventListener(){}};
  const indexedDB = {open() {
    const req = {result:{close(){}, transaction() {
      const read = {result:saved};
      const tx = {objectStore:() => ({get:()=>read})};
      queueMicrotask(() => { read.onsuccess(); tx.oncomplete(); });
      return tx;
    }}};
    queueMicrotask(() => req.onsuccess());
    return req;
  }};
  const window = {};
  runInNewContext(source, {window, top:window, document, indexedDB, crypto:webcrypto, isSecureContext:true,
    location:{origin:"https://router.test",protocol:"https:",pathname:path}, TextEncoder, TextDecoder,
    addEventListener(){}, fetch, AbortController, AbortSignal, atob, btoa, Blob,
    Option: class { constructor(text,value) { this.textContent = text; this.value = value; } },
    setTimeout:(fn,ms)=>setTimeout(fn,ms>=18000 ? 150 : 1), clearTimeout});
  document.hidden = false;
  return el;
}

test("plain HTTP requires explicit consent before every read", async () => {
  const paths = [];
  const el = page(null, url => {paths.push(url);return valid();});
  for (let i = 0; i < 2; i++) {
    el("link").value = "http://feed.example.org/path";
    await el("preview").onclick();
    assert.equal(el("plain").hidden,false);
    assert.deepEqual(paths,[]);
    if (!i) {
      el("decline").onclick();
      assert.equal(el("plain").hidden,true);
    }
  }
  await el("allow").onclick();
  assert.equal(el("link").value,"");
  assert.deepEqual(paths,[path]);
});

test("oversized local file stays on this browser", () => {
  const el = page(null, () => assert.fail("no request"));
  el("file").files = [new Blob([new Uint8Array(262145)])];
  el("file").onchange();
  assert.match(el("note").textContent,/256 KiB/);
  assert.equal(el("file").value,"");
});

test("file and long URL fit the software center and a bad first reply stops the upload", async () => {
  const key = await webcrypto.subtle.generateKey({name:"AES-GCM",length:256},false,["encrypt","decrypt"]);
  for (const local of [true,false]) {
    const sizes = [];
    const el = page(key, async (url,options) => {
      if (url===path) return valid();
      const [verb,packet] = JSON.parse(options.body).params;
      if (verb==="challenge") return Response.json({result:"rp2."+"a".repeat(32)});
      sizes.push(packet.length);
      return Response.json({result:-1});
    });
    if (local) {
      el("file").files = [new Blob([new Uint8Array(262144)])];
      el("file").onchange();
    } else {
      el("link").value = "https://example.invalid/"+"x".repeat(8000);
    }
    await el("preview").onclick();
    assert.equal(sizes.length,1);
    assert.ok(sizes[0]<=1800, "encrypted payload too large");
    assert.equal(el("link").value,"");
    assert.equal(el("heading").textContent,"待核对");
  }
});

const valid = () => new Response("<!doctype html>marker policy");

async function answer(key, packet, view) {
  const utf = new TextEncoder();
  const iv = webcrypto.getRandomValues(new Uint8Array(12));
  const data = await webcrypto.subtle.encrypt({name:"AES-GCM",iv,
    additionalData:utf.encode("reply:"+packet)}, key, utf.encode(JSON.stringify(view)));
  const all = new Uint8Array(12+data.byteLength);
  all.set(iv); all.set(new Uint8Array(data),12);
  const encoded = btoa(String.fromCharCode(...all)).replaceAll("+","-").replaceAll("/","_").replace(/=+$/,"");
  return Response.json({result:"rp2."+encoded});
}

async function openRequest(key, packet) {
  const raw = Uint8Array.from(atob(packet.replaceAll("-","+").replaceAll("_","/")), x => x.charCodeAt(0));
  const plain = await webcrypto.subtle.decrypt({name:"AES-GCM",iv:raw.slice(0,12),
    additionalData:new TextEncoder().encode("call")}, key, raw.slice(12));
  return JSON.parse(new TextDecoder().decode(plain)).body;
}

test("fixed subscription failures keep the form and never echo input", async () => {
  const key = await webcrypto.subtle.generateKey({name:"AES-GCM",length:256},false,["encrypt","decrypt"]);
  const codes = ["feed_address","feed_connect","feed_certificate","feed_redirect","feed_denied","feed_status",
    "feed_size","feed_incomplete","feed_encoding","feed_usage","feed_expired","feed_format","feed_nodes"];
  for (const code of codes) {
    let calls = 0;
    const base = {Code:"idle",Revision:1,Running:true,Known:true,Count:1,Selected:0,Protocol:"vless",Local:false,HTTP:false};
    const el = page(key, async (url,options) => {
      if (url===path) return valid();
      const body = JSON.parse(options.body);
      const [verb,packet] = body.params;
      if (verb==="challenge") return Response.json({result:"rp2."+"a".repeat(32)});
      const request = await openRequest(key,packet);
      return answer(key,packet,calls++ ? {...base,Code:code,Operation:request.Operation} : base);
    });
    await el("read").onclick();
    el("manage").onclick();
    el("link").value = "https://fixture.invalid/private?token=do-not-echo";
    await el("preview").onclick();
    assert.equal(el("edit").hidden,false,code);
    assert.equal(el("overview").hidden,true,code);
    assert.equal(el("existing").hidden,false,code);
    assert.match(el("details").textContent,/1 个候选/,code);
    assert.ok(el("note").textContent.length>0,code);
    assert.ok(!el("note").textContent.includes("fixture.invalid"),code);
    assert.ok(!el("note").textContent.includes("do-not-echo"),code);
    assert.equal(el("link").value,"",code);
  }
});

test("failed refresh keeps the saved source, form and HTTP confirmation", async () => {
  const key = await webcrypto.subtle.generateKey({name:"AES-GCM",length:256},false,["encrypt","decrypt"]);
  let calls = 0;
  let refresh;
  const base = {Code:"idle",Revision:2,Running:true,Known:true,Count:2,Selected:1,Protocol:"trojan",Local:false,HTTP:true};
  const paths = [];
  const el = page(key, async (url,options) => {
    paths.push(url);
    if (url===path) return valid();
    const body = JSON.parse(options.body);
    const [verb,packet] = body.params;
    if (verb==="challenge") return Response.json({result:"rp2."+"a".repeat(32)});
    const request = await openRequest(key,packet);
    if (request.Action==="refresh") refresh = request;
    return answer(key,packet,calls++ ? {...base,Code:"feed_expired",Operation:request.Operation} : base);
  });
  await el("read").onclick();
  el("manage").onclick();
  el("refresh").onclick();
  assert.equal(el("plain").hidden,false);
  assert.equal(paths.filter(p => p==="/_api/").length,2);
  await el("allow").onclick();
  assert.equal(refresh.AllowHTTP,true);
  assert.equal(refresh.Action,"refresh");
  assert.equal(el("edit").hidden,false);
  assert.equal(el("plain").hidden,true);
  assert.equal(el("source").textContent,"家庭订阅");
  assert.equal(el("details").textContent,"2 个候选 · 节点 02 · TROJAN");
  assert.match(el("note").textContent,/订阅已过期/);
});

test("a stalled POST reads its own result once and never resubmits", async () => {
  for (const expired of [false,true]) {
    const paths = [];
    let id;
    const el = page({point:"trial",key:{}}, (url,opts) => {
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
    assert.equal(el("enroll").hidden,true);
    assert.equal(el("read").hidden,false);
  }
});

test("pairing gives immediate feedback and a missing invitation stops retries", async () => {
  const paths = [];
  const el = page(null, url => {
    paths.push(url);
    return url===path ? valid() : new Response(null,{status:404});
  });
  // The real page shows the enroll screen after its initial status read.
  await el("read").onclick();
  paths.length = 0;
  const done = el("pair").onclick();
  const note = el("note");
  assert.match(note.textContent,/正在配对/);
  assert.equal(el("pair").textContent,"正在配对…");
  assert.equal(el("pair").disabled,true);
  assert.equal(note.inert,false);
  const ancestors = [];
  for (let node = note.parentNode; node && node.tagName; node = node.parentNode) {
    ancestors.push(node.tagName);
    assert.equal(node.hasAttribute("inert"), false, `<${node.tagName.toLowerCase()}> ancestor of #note must not be inert`);
  }
  assert.ok(ancestors.includes("MAIN"), "center.html places #note under <main>");
  assert.equal(note.closest("[inert]"), null, "#note must stay outside inert regions");
  assert.equal(el("pair").closest("[inert]"), el("enroll"), "the disabled panel is inert while pairing");
  await done;
  assert.equal(el("pair").textContent,"配对此浏览器");
  assert.deepEqual(paths,[path,"/user/routepanel-enroll.asp"]);
  assert.match(el("note").textContent,/邀请.*已使用/);
  assert.equal(el("enroll").hidden,true);
  assert.equal(el("read").hidden,false);
});

test("review shows the fixed risk warning only for risky nodes before confirmation", async () => {
  const key = await webcrypto.subtle.generateKey({name:"AES-GCM",length:256},false,["encrypt","decrypt"]);
  const warning = "该节点跳过证书校验或未启用传输 TLS，连接可能被监听或篡改。确认即表示你已知晓风险。";
  const base = {Code:"preview",Revision:1,Running:true,Ready:true,Known:true,Count:1,Selected:0,Protocol:"vmess",Local:false,HTTP:false};
  for (const risk of [false,true]) {
    const el = page(key, async (url,options) => {
      if (url===path) return valid();
      const body = JSON.parse(options.body);
      const [verb,packet] = body.params;
      if (verb==="challenge") return Response.json({result:"rp2."+"a".repeat(32)});
      const request = await openRequest(key,packet);
      const preview = {Protocols:["vmess"],Index:0,Excluded:0,Expires:Date.now()+60000,Confirm:"c".repeat(32),Checked:true,Risk:risk};
      return answer(key,packet,{...base,Preview:preview,Operation:request.Operation});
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
