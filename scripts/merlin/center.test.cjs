"use strict";
const {test} = require("node:test");
const assert = require("node:assert/strict");
const {readFileSync} = require("node:fs");
const {join} = require("node:path");
const {webcrypto} = require("node:crypto");
const {runInNewContext} = require("node:vm");

const source = readFileSync(join(__dirname,"center.js"), "utf8");
const path = "/Module_routepanel.asp";

function page(saved, fetch) {
  const nodes = new Map();
  function el(id) {
    if (!nodes.has(id)) nodes.set(id, {
      outerHTML:"marker", content:"policy", hidden:true, value:"", focus(){}, classList:{toggle(){}}, setAttribute(){}, removeAttribute(){}
    });
    return nodes.get(id);
  }
  const document = {hidden:true, querySelector:el, getElementById:el, addEventListener(){}};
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
  const done = el("pair").onclick();
  assert.match(el("note").textContent,/正在配对/);
  assert.equal(el("pair").textContent,"正在配对…");
  assert.ok(!el("main").inert);
  assert.equal(el("pair").disabled,true);
  await done;
  assert.equal(el("pair").textContent,"配对此浏览器");
  assert.deepEqual(paths,[path,"/user/routepanel-enroll.asp"]);
  assert.match(el("note").textContent,/邀请.*已使用/);
  assert.equal(el("enroll").hidden,true);
  assert.equal(el("read").hidden,false);
});
