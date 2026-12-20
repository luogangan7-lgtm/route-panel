const { test } = require("node:test");
const assert = require("node:assert/strict");
const { parseSamples, displayRate, amount, stale, readLocal } = require("./readings.js");

const got = value => ({state:"observed", value});
const missing = {state:"unknown"};
function frame(at, bytes = "0") {
  return {
    source: "mihomo", evidenceAtMs: at, controllerVersion: got("v1.19.35"),
    mode: got("rule"), groups: got([]), proxyProviders: got([]),
    ruleProviders: got({sets:0, reportedEntries:"0"}),
    kernelTraffic: got({downloadBytesPerSecond:bytes,uploadBytesPerSecond:"0",
      downloadTotalBytes:"9007199254740993",uploadTotalBytes:"0"})
  };
}
const lines = (...data) => data.map(x=>JSON.stringify(x)).join("\n");

function partialInventory() {
  const unknown = "a".repeat(24), known = "b".repeat(24), empty = "c".repeat(24);
  const nodeId = "d".repeat(24);
  return {...frame(100, "125000"),
    proxyProviders: got([{id:unknown, reportedNodes:null}, {id:known, reportedNodes:2}, {id:empty, reportedNodes:0}]),
    groups: got([{id:empty, kind:"Selector", reportedMembers:1, reportedSelection:got({providerId:unknown, nodeId})}]),
    activeExits: got({total:4, direct:1, unresolved:1, nodes:[{nodeId, providerId:known, index:2, connections:2}]})
  };
}

test("only an explicit null marks a missing provider inventory", () => {
  const f = partialInventory();
  const v = parseSamples(lines(f));
  assert.deepEqual(v.providers, [null, 2, 0]);
  assert.equal(v.groups[0].choice, "未知");
  assert.equal(v.active.nodes[0].source, "来源 2");
  assert.deepEqual([v.active.total, v.active.proxy, v.active.direct, v.active.unresolved], [4, 2, 1, 1]);
  assert.deepEqual([v.last.down, v.last.up], [1, 0]);
  const source = f.proxyProviders.value[0];
  for (const value of [undefined, -1, 0.5, "0", false]) {
    source.reportedNodes = value;
    assert.throws(() => parseSamples(lines(f)));
  }
});

test("a node cannot be bound to a provider with an unknown inventory", () => {
  const f = partialInventory();
  f.activeExits.value.nodes[0].providerId = f.proxyProviders.value[0].id;
  assert.throws(() => parseSamples(lines(f)));
});

test("unknown exit reasons are optional, counted exactly and stripped of raw input", () => {
  const f = partialInventory(), a = f.activeExits.value;
  const read = () => parseSamples(lines(f)).active;
  assert.equal(read().unresolvedReasons, undefined);
  a.unresolvedReasons = {incompleteChain:0, unmatchedInventory:1, detail:"PRIVATE-VALUE"};
  assert.deepEqual(read().unresolvedReasons, {incompleteChain:0, unmatchedInventory:1});
  for (const reasons of [null, [], {}, {incompleteChain:1}, {unmatchedInventory:1},
    {incompleteChain:1, unmatchedInventory:1}, {incompleteChain:-1, unmatchedInventory:2},
    {incompleteChain:0.5, unmatchedInventory:0.5}, {incompleteChain:0, unmatchedInventory:"1"}]) {
    a.unresolvedReasons = reasons;
    assert.throws(read, /采样格式不匹配/);
  }
  a.unresolved = 0;
  a.total--;
  a.unresolvedReasons = {incompleteChain:0, unmatchedInventory:0};
  assert.throws(read, /采样格式不匹配/);
});

function dashboardElements() {
  function element() {
    return {
      children:[], dataset:{}, style:{}, parentElement:{dataset:{},style:{}},
      append(...nodes) { this.children.push(...nodes); },
      replaceChildren(...nodes) { this.children = nodes; },
      focus() { document.activeElement = this; },
      showModal() { this.open = true; document.activeElement = byID("close"); }, close() { this.open = false; },
      querySelector:element, setAttribute(key, value) { this[key] = value; },
      removeAttribute(key) { delete this[key]; }, addEventListener() {}
    };
  }
  const elements = new Map();
  function byID(id) {
    if (!elements.has(id)) elements.set(id, element());
    return elements.get(id);
  }
  const contents = e => [e.textContent ?? "", ...e.children.map(contents)].join(" ").trim();
  const document = {getElementById:byID, createElement:element, createElementNS:element};
  return {byID,contents,document};
}

function exitFrame() {
  const f = partialInventory(), first = f.activeExits.value.nodes[0];
  const second = first.nodeId.slice(0, 23) + "e";
  first.connections = 16;
  Object.assign(f.activeExits.value, {total:96, direct:27, unresolved:51,
    nodes:[first, {nodeId:second, index:1, connections:2}]});
  f.bootId = "a".repeat(24);
  f.evidenceAtMs = 9000;
  f.exitWindow = {readAtMs:8000, elapsedMs:1500, previousUnmatched:3, nodes:[
    {nodeId:first.nodeId, matched:12, moving:3, uploadBytes:"375000", downloadBytes:"187500"}
  ]};
  return f;
}

test("local exit windows reject invalid measurements and ambiguous node references", async () => {
  const f = exitFrame(), w = f.exitWindow, n = w.nodes[0];
  const read = patch => readLocal(new Blob([lines({...f, ...patch})]), false);
  for (const patch of [{bootId:undefined}, {bootId:""}, {bootId:"bad"}, {activeExits:missing},
    {controllerVersion:missing}, {exitWindow:null}]) await assert.rejects(read(patch));
  for (const patch of [{readAtMs:undefined}, {readAtMs:0}, {readAtMs:9001}, {readAtMs:7000.5},
    {elapsedMs:0}, {elapsedMs:6001}, {elapsedMs:1.5}, {elapsedMs:"2"},
    {previousUnmatched:-1}, {previousUnmatched:4097}, {previousUnmatched:0.1}, {previousUnmatched:null},
    {nodes:null}, {nodes:[n,n]}, {nodes:[{...n,nodeId:n.nodeId.slice(0,8)}]}]) {
    await assert.rejects(read({exitWindow:{...w, ...patch}}));
  }
  for (const patch of [{nodeId:"f".repeat(24)}, {matched:0}, {matched:17}, {matched:1.5},
    {moving:-1}, {moving:13}, {moving:0.5}, {moving:0}, {uploadBytes:"0", downloadBytes:"0"},
    {uploadBytes:"18446744073709551616"}, {downloadBytes:0}, {downloadBytes:"01"}, {downloadBytes:null}]) {
    await assert.rejects(read({exitWindow:{...w, nodes:[{...n,...patch}]}}));
  }
  for (const [elapsedMs, previousUnmatched, moving, uploadBytes, downloadBytes] of [
    [1, 0, 0, "0", "0"], [6000, 4084, 12, "0", "18446744073709551615"]
  ]) {
    const v = await read({exitWindow:{...w, elapsedMs, previousUnmatched, nodes:[{...n, moving, uploadBytes, downloadBytes}]}});
    assert.equal(v.active.exitWindow.elapsedMs, elapsedMs);
    assert.equal(v.active.nodes[0].transfer.moving, moving);
    assert.equal(v.active.nodes[1].transfer, undefined);
    assert.ok(!JSON.stringify(v).includes(n.nodeId));
  }
});

test("a local interval cannot credit more connections than bytes or exceed the previous list", async () => {
  const f = exitFrame(), w = f.exitWindow, n = w.nodes[0];
  const read = () => readLocal(new Blob([lines(f)]), false);
  Object.assign(n, {moving:3, uploadBytes:"1", downloadBytes:"1"});
  await assert.rejects(read(), /采样格式不匹配/);
  n.downloadBytes = "2";
  w.previousUnmatched = 4084;
  await read();
  w.nodes.push({...n, nodeId:f.activeExits.value.nodes[1].nodeId, matched:1, moving:1});
  await assert.rejects(read(), /采样格式不匹配/);
  w.nodes = [];
  w.previousUnmatched = 4096;
  await read();
});

test("local uncovered rows stay in unresolved and must balance its two existing causes", async () => {
  const f = exitFrame(), a = f.activeExits.value;
  const read = () => readLocal(new Blob([lines(f)]), false);
  a.unresolvedReasons = {incompleteChain:0, unmatchedInventory:0, uncovered:51};
  const {active} = await read();
  assert.deepEqual([active.total, active.direct, active.proxy, active.unresolved], [96,27,18,51]);
  assert.equal(active.unresolvedReasons.uncovered, 51);
  for (const value of [undefined, 0, 50, 52, -1, 50.5, "51", null]) {
    a.unresolvedReasons.uncovered = value;
    await assert.rejects(read());
  }
});

test("embedded and imported details show observed window rates, coverage and fresh node rows", async () => {
  const {readFileSync} = require("node:fs"), {runInNewContext} = require("node:vm");
  const {byID,contents,document} = dashboardElements(), f = exitFrame();
  byID("data").textContent = JSON.stringify({...f, window:[{at:f.evidenceAtMs, traffic:f.kernelTraffic.value}]});
  document.querySelectorAll = () => [];
  document.addEventListener = () => {};
  const page = {document,window:{addEventListener(){}},ResizeObserver:class { observe() {} },clearTimeout};
  runInNewContext(["readings.js","dashboard.js"].map(name=>readFileSync(__dirname+"/"+name,"utf8")).join("\n"),page);
  const details = () => { page.showPanel("details"); return contents(byID("panelBody")); };
  const load = async (...frames) => {
    page.showPanel("open");
    await byID("file").onchange({target:{files:[new Blob([lines(...frames)])]}});
    assert.equal(byID("notice").hidden, true);
    return details();
  };
  const embedded = details();
  assert.match(embedded, /1\.5 秒/);
  assert.match(embedded, /连接列表.*:08.*内核速率单独取样/);
  assert.match(embedded, /节点 02 编号 dddddddd.*当前 16 条.*可比 12 条.*有收发 3 条.*下载均速 1 Mbps.*上传均速 2 Mbps/);
  assert.match(embedded, /节点 01 编号 dddddddd 当前 2 条 · 无法比较 仅覆盖部分连接/);
  assert.match(embedded, /部分.*上一帧.*3 条.*未配对/);
  assert.match(contents(byID("events")), /节点 02.*有收发.*节点 01.*无法比较/);
  assert.match(embedded, /直连 27 条.*来源未知 51 条.*活动连接 96 条/);
  assert.doesNotMatch(embedded, /未覆盖/);
  assert.match(embedded, /不能推算线路带宽/);
  f.activeExits.value.unresolvedReasons = {incompleteChain:0, unmatchedInventory:0, uncovered:51};
  f.exitWindow.previousUnmatched = 0;
  assert.match(await load(f), /未覆盖 51 条/);
  assert.match(details(), /部分/);
  delete f.activeExits.value.unresolvedReasons;
  const [n] = f.exitWindow.nodes;
  n.matched = 16;
  f.exitWindow.nodes.push({...n, nodeId:f.activeExits.value.nodes[1].nodeId, matched:2, moving:0, uploadBytes:"0", downloadBytes:"0"});
  f.exitWindow.previousUnmatched = 1;
  assert.match(await load(f), /部分.*上一帧.*1 条.*未配对/);
  f.exitWindow.previousUnmatched = 0;
  assert.match(await load(f), /部分/);
  Object.assign(f.activeExits.value, {total:45, unresolved:0});
  const complete = await load(f);
  assert.match(complete, /节点 01.*当前 2 条.*可比 2 条.*有收发 0 条.*下载均速 0 Mbps.*上传均速 0 Mbps/);
  assert.match(contents(byID("events")), /节点 01.*未见收发/);
  assert.doesNotMatch(complete, /部分|未覆盖|无法比较/);
  f.exitWindow.nodes.shift();
  const secondOnly = await load(f);
  assert.match(secondOnly, /节点 02 编号 dddddddd 当前 16 条 · 无法比较/);
  assert.match(secondOnly, /节点 01.*可比 2 条.*有收发 0 条/);
  f.exitWindow.nodes = [];
  assert.match(await load(f), /无法比较.*无法比较/);
  assert.doesNotMatch(details(), /均速/);
  delete f.exitWindow;
  assert.doesNotMatch(await load(f), /均速|可比|无法比较|未配对|未覆盖/);
  const events = byID("events");
  assert.match(contents(events), /节点 02.*16 条连接.*收发无法比较.*节点 01.*2 条连接.*收发无法比较/);
  assert.equal(events.dataset.transfers, "true");
  await load({...f, evidenceAtMs:7000, activeExits:missing}, exitFrame());
  assert.match(contents(events), /节点 02.*16 条连接.*收发无法比较/);
  assert.doesNotMatch(contents(events), /有收发|未见收发/);
  assert.equal(events.dataset.transfers, "true");
  assert.doesNotMatch(await load({...frame(2000), controllerVersion:missing}), /节点 02|均速|可比|无法比较|未配对|未覆盖/);
  assert.equal(events.dataset.transfers, "false");
  byID("back").onclick();
  assert.equal(details(), embedded);
});

test("local history opens the chosen sample, preserves the latest frame and returns to its row", async () => {
  const {readFileSync} = require("node:fs"), {runInNewContext} = require("node:vm");
  const {byID,contents,document} = dashboardElements(), f = exitFrame();
  byID("data").textContent = "null";
  document.querySelectorAll = () => [];
  document.addEventListener = () => {};
  const page = {document,window:{addEventListener(){}},ResizeObserver:class { observe() {} },clearTimeout};
  runInNewContext(["readings.js","dashboard.js"].map(name=>readFileSync(__dirname+"/"+name,"utf8")).join("\n"),page);
  const count = {...f, evidenceAtMs:10000, kernelTraffic:missing, exitWindow:undefined};
  const gap = {...count, evidenceAtMs:11000, activeExits:missing};
  const zero = {...count, evidenceAtMs:12000, activeExits:got({total:0, direct:0, unresolved:0, nodes:[]})};
  page.showPanel("open");
  await byID("file").onchange({target:{files:[new Blob([lines(f,count,gap,zero)])]}});
  page.showPanel("series");
  const body = byID("panelBody").children[1], rows = body.children.at(-1).children;
  assert.equal(rows.length,5);
  assert.match(contents(rows[3]),/回看/);
  assert.doesNotMatch(contents(rows[2]),/回看/);
  const open = i => rows[i].children.at(-1).children[0];
  const before = contents(body);
  byID("panel").scrollTop = 37;
  open(4).onclick();
  assert.equal(byID("panelTitle").textContent,"历史出口");
  assert.equal(document.activeElement,body.children[0]);
  assert.match(contents(body),/采样时间.*:09.*内核下载 \/ 上传 1 \/ 0 Mbps.*连接列表读取于.*:08.*节点 02.*有收发 3 条.*下载均速 1 Mbps.*上传均速 2 Mbps/);
  assert.equal(byID("headline").textContent,"当前无活动连接");
  document.activeElement.onclick();
  assert.equal(contents(body),before);
  assert.equal(document.activeElement,open(4));
  assert.equal(byID("panel").scrollTop,37);
  open(3).onclick();
  assert.match(contents(body),/内核下载 \/ 上传 —/);
  assert.match(contents(body),/没有可比较的收发窗口/);
  assert.match(contents(body),/连接列表读取时刻未知/);
  assert.doesNotMatch(contents(body),/均速/);
  document.activeElement.onclick();
  open(1).onclick();
  assert.match(contents(body),/活动连接 0 条/);
  byID("back").onclick();
  assert.doesNotMatch(contents(body),/回看|节点 02|均速|历史出口/);
});

test("the private page offers only active exits, rates and sampling information", () => {
  const {readFileSync} = require("node:fs");
  const {runInNewContext} = require("node:vm");
  const {byID,contents,document} = dashboardElements();
  byID("data").textContent = JSON.stringify({live:true,tailnet:true});
  document.querySelector = () => byID("checks");
  document.querySelectorAll = () => [];
  document.addEventListener = () => {};
  const page = {document,window:{addEventListener(){}}, ResizeObserver:class { observe() {} }};
  const src = ["readings.js","dashboard.js"].map(name=>readFileSync(__dirname+"/"+name,"utf8")).join("\n");
  runInNewContext(src,page);
  assert.equal(byID("resource").parentElement.hidden,true);
  assert.equal(byID("checks").hidden,true);
  page.showActivity(parseSamples(lines(partialInventory())));
  assert.match(contents(byID("events")), /节点 02.*2 条连接.*已观测/);
  page.showPanel("checks");
  assert.ok(!byID("panel").open);
  for (const [name,expected] of [["details","活动出口"],["series","内核流量"],["about","查看凭证"]]) {
    page.showPanel(name);
    const copy = contents(byID("panelBody"));
    assert.ok(copy.includes(expected));
    assert.doesNotMatch(copy,/策略组|来源数量|模式|累计|规则集|采样进程|公网 IP/);
  }
});

test("dashboard refreshes open details on loss, preserves good data on file errors and explains page time", async t => {
  const {readFileSync} = require("node:fs");
  const {runInNewContext} = require("node:vm");
  const {byID,contents,document} = dashboardElements();
  const details = byID("details"), open = byID("choose"), series = byID("series");
  details.dataset.open = "details";
  open.dataset.open = "open";
  series.dataset.open = "series";
  byID("data").textContent = "null";
  let notifyClosed = () => {};
  byID("panel").addEventListener = (type, listener) => {
    if (type === "close") notifyClosed = listener;
  };
  let fileText = "", scheduled, visibilityChanged, reads = 0;
  const handle = {getFile() { reads++; return new Blob([fileText]); }};
  document.querySelectorAll = () => [details, open, series, byID("explore").parentElement];
  document.addEventListener = (type,fn) => { if (type === "visibilitychange") visibilityChanged = fn; };
  runInNewContext(["readings.js", "dashboard.js"].map(name => readFileSync(__dirname+"/"+name,"utf8")).join("\n"), {
    document, window:{showOpenFilePicker:async () => [handle], addEventListener() {}},
    ResizeObserver:class { observe() {} }, setTimeout(fn) { scheduled = fn; }, clearTimeout() { scheduled = undefined; }
  });
  open.onclick();
  assert.match(contents(byID("panelBody")), /新建.*文件/);
  await byID("follow").onclick();
  await new Promise(setImmediate);
  assert.equal(byID("choose").hidden, true);
  assert.equal(byID("explore").textContent, "打开本地采样");
  document.hidden = true;
  await scheduled();
  await t.test("a hidden poll pauses the badge even without a visibility event", () => {
    assert.equal(reads, 1);
    assert.equal(byID("badge").textContent, "已暂停");
  });
  document.hidden = false;
  visibilityChanged();
  await new Promise(setImmediate);
  assert.equal(reads, 2);
  assert.equal(byID("badge").textContent, "等待采样");
  byID("explore").parentElement.onclick();
  const load = file => byID("file").onchange({target:{files:[file]}});
  const cancelledFollow = load(new Blob([lines(partialInventory())]));
  byID("panel").close();
  await cancelledFollow;
  await t.test("cancelling a replacement of an empty follow leaves a usable toolbar", () => {
    assert.equal(scheduled, undefined);
    assert.equal(byID("choose").hidden, false);
    assert.equal(byID("stop").hidden, true);
    assert.equal(byID("badge").textContent, "本地只读");
    assert.equal(byID("down").textContent, "—");
  });
  open.onclick();
  await byID("follow").onclick();
  await new Promise(setImmediate);
  byID("explore").parentElement.onclick();
  assert.equal(byID("panelTitle").textContent, "打开本地采样");
  document.activeElement = byID("follow");
  const dialogStatus = () => byID("panelBody").children.find(e => e.role === "status");
  const region = dialogStatus();
  fileText = lines(partialInventory()) + "\n";
  await scheduled();
  assert.equal(byID("down").textContent, "1");
  assert.equal(byID("notice").hidden, true);
  fileText += "{\n";
  await scheduled();
  assert.equal(scheduled, undefined);
  assert.equal(byID("down").textContent, "1");
  assert.equal(byID("panel").open, true);
  assert.match(contents(byID("panelBody")), /跟随已停止.*修复.*重新选择/);
  assert.equal(byID("fileButtons").hidden, false);
  assert.equal(document.activeElement, byID("follow"));
  await t.test("the same dialog status announces a stopped follow and recovery action", () => {
    assert.ok(region);
    assert.equal(dialogStatus(), region);
    assert.match(contents(region), /跟随已停止.*修复.*重新选择/);
  });
  fileText = lines(partialInventory()) + "\n";
  await byID("follow").onclick();
  await new Promise(setImmediate);
  assert.equal(byID("panel").open, false);
  assert.equal(byID("notice").hidden, true);
  assert.equal(contents(region), "");
  assert.equal(byID("down").textContent, "1");
  assert.equal(byID("up").textContent, "0");
  details.onclick();
  assert.match(contents(byID("panelBody")), /来源 1 未知.*来源 2 2 个节点.*来源 3 0 个节点/);
  assert.doesNotMatch(contents(byID("panelBody")), /连接链信息不完整|来源清单无法唯一匹配/);
  const lost = (at, reason) => ({...frame(at), controllerVersion:{state:"unavailable",reason},
    mode:missing, groups:missing, proxyProviders:missing, ruleProviders:missing, kernelTraffic:missing});
  fileText += lines(lost(2100,"process_changed")) + "\n";
  await scheduled();
  assert.equal(byID("panel").open, true);
  assert.match(contents(byID("panelBody")), /内核 不可用/);
  assert.doesNotMatch(contents(byID("panelBody")), /来源 2|节点 02|活动连接 4 条/);
  fileText = lines(partialInventory()) + "\n";
  await scheduled();
  assert.match(contents(byID("panelBody")), /节点 02/);
  byID("panel").close();
  series.onclick();
  assert.match(contents(byID("panelBody")), /9,007,199,254,740,993 B/);
  assert.match(contents(byID("panelBody")), /停止跟随后，可按时间回看出口/);
  assert.doesNotMatch(contents(byID("panelBody")), /回看$/);
  const cursor = byID("cursor");
  cursor.onfocus();
  assert.match(cursor["aria-valuetext"],/下载 1/);
  fileText += lines(lost(2100,"denied")) + "\n";
  await scheduled();
  assert.equal(byID("tip").textContent,"");
  assert.equal(cursor["aria-valuetext"],undefined);
  assert.equal(cursor.onfocus,null);
  assert.equal(byID("panel").open, true);
  assert.match(contents(byID("panelBody")), /没有取得可显示的流量样本/);
  assert.doesNotMatch(contents(byID("panelBody")), /9,007,199,254,740,993|本机时间|回看/);
  byID("panel").close();
  fileText = lines(partialInventory()) + "\n";
  fileText += "{";
  await scheduled();
  assert.equal(byID("notice").hidden, true);
  details.onclick();
  fileText += "\n";
  await scheduled();
  assert.equal(scheduled, undefined);
  assert.equal(byID("stop").hidden, true);
  assert.equal(byID("down").textContent, "1");
  assert.match(byID("notice").textContent, /跟随.*停止/);
  assert.match(byID("notice").textContent, /修复.*重新选择/);
  assert.equal(byID("panel").open, true);
  assert.match(contents(byID("panelBody")), /跟随已停止.*修复.*重新选择/);
  assert.match(contents(byID("panelBody")), /节点 02/);
  byID("panel").close();
  open.onclick();
  const map = {source:"asus-map", model:"RT-AX82U", firmware:"3004.388.10_2", at:5000,
    rx:null, tx:0, used:256, total:512, free:256, cpu:[1,2,3]};
  // A close notification from the previous details view may arrive during this read.
  const reading = load(new Blob([lines(map)]));
  assert.equal(byID("once").disabled, true);
  notifyClosed();
  await reading;
  assert.equal(byID("panel").open, false);
  assert.equal(byID("down").textContent, "—");
  assert.equal(byID("up").textContent, "0");
  assert.match(byID("sampleTime").textContent, /读取.*设备.*滞后/);

  for (const text of [lines(partialInventory()), "{"]) {
    open.onclick();
    const cancelled = load(new Blob([text]));
    byID("panel").close();
    open.onclick();
    await cancelled;
    notifyClosed();
    assert.equal(byID("panel").open, true);
    assert.equal(byID("once").disabled, false);
    assert.equal(byID("notice").hidden, true);
    assert.equal(byID("down").textContent, "—");
    byID("panel").close();
  }
  const classified = partialInventory();
  Object.assign(classified.activeExits.value, {total:6, unresolved:3, unresolvedReasons:{incompleteChain:1, unmatchedInventory:2}});
  open.onclick();
  await load(new Blob([lines(classified)]));
  details.onclick();
  assert.match(contents(byID("panelBody")), /连接链信息不完整 1 条.*来源清单无法唯一匹配 2 条/);
});

test("the experimental viewer drops authorization and stops on a locked or unconfirmed read", async t => {
  const {readFileSync} = require("node:fs");
  const {runInNewContext} = require("node:vm");
  const source = ["readings.js", "live.js"].map(name => readFileSync(__dirname+"/"+name,"utf8")).join("\n");
  for (const [phase, result, badge] of [
    ["prepare", "locked", "读取已锁定"], ["sample", "locked", "读取已锁定"],
    ["sample", "denied", "读取被拒绝"], ["prepare", "viewer", "查看凭证未通过"],
    ["prepare", "login", "需登录"], ["sample", "redirect", "授权未确认"],
    ["prepare", 401, "读取被拒绝"], ["sample", 403, "读取被拒绝"],
    ["prepare", "unexpected", "授权未确认"], ["sample", "numeric error", "授权未确认"],
    ["check", 503, "授权未确认"], ["check", "interrupted", "授权未确认"],
    ["check", "rp2.123", "授权未确认"], ["check", "<html>unavailable</html>", "授权未确认"],
    ["check", "<html>login</html>", "需登录"], ["check", "<title>登录</title>", "需登录"],
    ["sample", "busy", "等待读数"], ["sample", "offline", "读取中断"]
  ]) await t.test(phase+" "+result, async () => {
    const calls = [], timers = new Map(), choose = {}, file = {files:[
      {name:"test.rpkey", size:48, arrayBuffer:async () => new ArrayBuffer(48)}
    ]};
    let visible, label, explanation, fault = false, requests = 0;
    const window = {addEventListener() {}};
    window.top = window;
    const context = {
      raw:{live:true},window, location:{protocol:"https:",pathname:"/Module_routepanel.asp"},
      document:{querySelector:()=>({append() {}, content:"test-csp"}), addEventListener(_, fn) { visible=fn; }},
      node:()=>({}), el:id=>id==="choose" ? choose : file, current:null,
      render() {}, notice(text) { explanation=text; }, status(_, text) { label = text; },
      setTimeout(fn, ms) { timers.set(ms,fn); return ms; }, clearTimeout:ms=>timers.delete(ms),
      AbortController, TextDecoder, TextEncoder, atob,
      crypto:{getRandomValues:a=>a, subtle:{importKey:async()=>({}), sign:async()=>new ArrayBuffer(64)}},
      async fetch(url, options) {
        requests++;
        if (url==="/Module_routepanel.asp") return new Response("test-csp");
        if (url==="/user/routepanel-check.asp") {
          if (!fault || phase!=="check") return new Response("rp2.1234567890."+"a".repeat(32)+"\n");
          if (result===503) return new Response("<html>login</html>",{status:503});
          if (result==="interrupted") return new Response(new ReadableStream({start(c){ c.error(new Error("interrupted")); }}));
          return new Response(result);
        }
        const {id,params:[step]} = JSON.parse(options.body);
        calls.push(step);
        const fail = fault && step===phase;
        if (fail && typeof result==="number") return new Response(null,{status:result});
        if (fail && result==="numeric error") return Response.json({id,result:-1});
        if (fail && result==="login") return new Response("<html>login</html>");
        if (fail && result==="redirect") throw new TypeError("redirect blocked");
        const data = {...partialInventory(), bootId:"a".repeat(24), evidenceAtMs:Date.now(), exitWindow:{elapsedMs:-1}};
        const value = fail ? result : step==="prepare" ? "ready" : btoa(lines(data));
        return Response.json({id,result:"rp1."+value});
      }
    };
    runInNewContext(source,context);
    await file.onchange();
    await new Promise(setImmediate);
    assert.equal(context.current.active.total,4);
    assert.equal(context.current.active.exitWindow, undefined);
    fault = true;
    const next = timers.get(2000);
    timers.delete(2000);
    await next();
    if (result==="busy") {
      assert.equal(label,badge);
      assert.ok(timers.has(2000));
      return;
    }
    assert.equal(context.current,null);
    assert.deepEqual([label,...timers.keys()], result==="offline" ? [badge,4000] : [badge]);
    if (result==="offline") return;
    if (badge==="授权未确认") {
      assert.match(explanation,/后台连接.*重新选择查看凭证/);
      assert.doesNotMatch(explanation,/登录/);
    }
    if (badge==="需登录") assert.match(explanation,/重新登录/);
    assert.equal(choose.textContent,"选择查看凭证");
    const before = requests;
    context.document.hidden=true;
    visible();
    context.document.hidden=false;
    visible();
    await new Promise(setImmediate);
    assert.equal(requests,before);
    assert.deepEqual(calls,phase==="sample" ? ["prepare","sample","prepare","sample"] : ["prepare","sample","prepare"]);
  });
});

test("the experimental viewer separates explicit login pages from unknown page or RPC states", async t => {
  const {readFileSync} = require("node:fs");
  const {runInNewContext} = require("node:vm");
  const source = ["readings.js","live.js"].map(name=>readFileSync(__dirname+"/"+name,"utf8")).join("\n");
  for (const [entry, expected, login] of [
    ["login","需登录",true], ["html","授权未确认",false],
    ["empty","授权未确认",false], ["status","授权未确认",false],
    ["rpc-html","授权未确认",false], ["rpc-empty","授权未确认",false],
    ["rpc-status","授权未确认",false], ["rpc-login","需登录",true]
  ]) await t.test(entry, async () => {
    const calls = [], timers = new Map(), choose = {}, file = {files:[
      {name:"test.rpkey", size:48, arrayBuffer:async () => new ArrayBuffer(48)}
    ]};
    let label, explanation;
    const window = {addEventListener() {}};
    window.top = window;
    const page = () => {
      if (entry==="login") return new Response("<html>login</html>");
      if (entry==="html") return new Response("<html>maintenance</html>");
      if (entry==="empty") return new Response(null,{status:200});
      if (entry==="status") return new Response("<html>login</html>",{status:503});
      return new Response("test-csp");
    };
    const context = {
      raw:{live:true},window, location:{protocol:"https:",pathname:"/Module_routepanel.asp"},
      document:{querySelector:()=>({append() {}, content:"test-csp"}), addEventListener() {}},
      node:()=>({}), el:id=>id==="choose" ? choose : file, current:null,
      render() {}, notice(text) { explanation=text; }, status(_, text) { label = text; },
      setTimeout(fn, ms) { timers.set(ms,fn); return ms; }, clearTimeout:ms=>timers.delete(ms),
      AbortController, TextDecoder, TextEncoder, atob,
      crypto:{getRandomValues:a=>a, subtle:{importKey:async()=>({}), sign:async()=>new ArrayBuffer(64)}},
      async fetch(url, options) {
        if (url==="/Module_routepanel.asp") return page();
        if (url==="/user/routepanel-check.asp") return new Response("rp2.1234567890."+"a".repeat(32)+"\n");
        const {id,params:[step]} = JSON.parse(options.body);
        calls.push(step);
        if (step==="sample") {
          if (entry==="rpc-html") return new Response("<html>unavailable</html>");
          if (entry==="rpc-empty") return new Response(null,{status:200});
          if (entry==="rpc-status") return new Response("{}",{status:500});
          if (entry==="rpc-login") return new Response("<title>登录</title>");
        }
        const data = {...partialInventory(), bootId:"a".repeat(24), evidenceAtMs:Date.now()};
        const value = step==="prepare" ? "ready" : btoa(lines(data));
        return Response.json({id,result:"rp1."+value});
      }
    };
    runInNewContext(source,context);
    await file.onchange();
    await new Promise(setImmediate);
    assert.equal(label,expected);
    assert.equal(context.current,null);
    assert.deepEqual([...timers.keys()],[]);
    assert.equal(choose.textContent,"选择查看凭证");
    if (login) assert.match(explanation,/重新登录/);
    else {
      assert.match(explanation,/后台连接.*重新选择查看凭证/);
      assert.doesNotMatch(explanation,/登录/);
    }
    assert.deepEqual(calls,entry.startsWith("rpc-") ? ["prepare","sample"] : []);
  });
});

test("private view signs one read for this origin and stops when either check fails", async t => {
  const {readFileSync} = require("node:fs");
  const {runInNewContext} = require("node:vm");
  const {webcrypto,generateKeyPairSync,verify} = require("node:crypto");
  const source = ["readings.js","live.js"].map(name=>readFileSync(__dirname+"/"+name,"utf8")).join("\n");
  const origin = "https://router.example.ts.net";
  for (const [phase, code] of [["challenge",403],["sample",403],["sample",401],["sample",302],["challenge",200],
    ["sample","denied"],["sample","version"],["sample","limit"],["sample","stale"],
    ["sample","same time"],["sample","invalid same time"]]) {
    await t.test(phase+" "+code,async()=>{
      const pair = generateKeyPairSync("ed25519");
      const at = Date.now();
      const file = {files:[{name:"test.rpkey",size:48,arrayBuffer:async()=>pair.privateKey.export({format:"der",type:"pkcs8"})}]};
      const window = {}, choose = {}, calls = [], timers = new Map();
      let nonce, label, visible, ready, stop=false;
      const firstRead = new Promise(resolve=>{ready=resolve;});
      window.top = window;
      window.addEventListener=()=>{};
      const context = {
        raw:{live:true,tailnet:true},window,location:{origin,protocol:"https:",pathname:"/"},
        document:{querySelector:()=>({append(){}}),addEventListener(_,fn){visible=fn;}},
        node:()=>({}),el:id=>id==="choose"?choose:file,current:null,
        render(){},notice(){},status(_,text){label=text;},
        setTimeout(fn,ms){timers.set(ms,fn);return ms;},
        clearTimeout(ms){timers.delete(ms);if(ms===5500) ready();},
        AbortController,TextDecoder,TextEncoder,atob,crypto:webcrypto,
        async fetch(url,opts){
          calls.push([url,opts.method,opts.credentials,opts.redirect,opts.cache,opts.mode]);
          if(stop && url==="/"+phase && typeof code==="number") return new Response("invalid",{status:code});
          if(url==="/challenge"){
            nonce=webcrypto.randomUUID().replaceAll("-","").repeat(2);
            return new Response(nonce);
          }
          const proof=Buffer.from(opts.body.slice(64),"hex");
          const text="RoutePanel.tailnet.v1.read\n"+origin+"\n"+nonce;
          if(url!=="/sample" || opts.body.slice(0,64)!==nonce || opts.body.length!==192 ||
             !verify(null,Buffer.from(text),pair.publicKey,proof)) return new Response(null,{status:401});
          if(stop && ["denied","version","limit"].includes(code)) return new Response("rp1."+code);
          const data={bootId:"c".repeat(24),evidenceAtMs:at,activeExits:partialInventory().activeExits.value,
            kernelTraffic:{downloadBytesPerSecond:"125000",uploadBytesPerSecond:"0"}};
          if(stop && code==="stale") data.evidenceAtMs=at-7000;
          if(stop && code==="invalid same time") delete data.activeExits;
          if(stop && code==="same time") data.activeExits={total:0,direct:0,unresolved:0,nodes:[]};
          return new Response("rp1."+btoa(lines(data)));
        }
      };
      runInNewContext(source,context);
      assert.equal(calls.length,0);
      await file.onchange();
      await firstRead;
      const next=timers.get(2000);
      assert.equal(typeof next,"function",label);
      assert.equal(context.current.active.total,4);
      assert.equal(context.current.active.nodes[0].source,"来源 1");
      assert.equal(context.current.last.down,1);
      assert.equal(context.current.last.downTotal,undefined);
      assert.equal(context.current.groups,undefined);
      stop=true;
      timers.delete(2000);
      await next();
      if(code==="same time") {
        assert.equal(context.current.active.total,0);
        assert.equal(context.current.points.length,1);
        return;
      }
      assert.equal(context.current,null);
      const labels={403:"读取被拒绝",denied:"读取被拒绝",401:"查看凭证未通过",version:"版本不匹配",limit:"读数超限",stale:"读数已过期"};
      assert.equal(label,labels[code]??"授权未确认");
      assert.equal(choose.textContent,"选择查看凭证");
      visible();
      await new Promise(setImmediate);
      assert.equal(timers.size,0);
      const paths=["/challenge","/sample","/challenge"];
      if(phase==="sample") paths.push("/sample");
      assert.deepEqual(calls,paths.map(p=>[p,"POST","omit","error","no-store","same-origin"]));
    });
  }
});

test("follow waits for LF and rejects each completed bad record, including a blank line", async () => {
  const first = lines(frame(1)), second = lines(frame(2001));
  const read = text => readLocal(new Blob([text]), true);
  assert.equal(await read(first), null);
  assert.equal((await read(first + "\r\n" + second)).at, 1);
  assert.equal((await read(first + "\r\n" + second + "\n")).at, 2001);
  for (const tail of ["{\n", " \n", "\n"]) await assert.rejects(() => read(first + "\n" + tail));
  const invalid = {...frame(1001), proxyProviders:got([{id:"a".repeat(24)}])};
  await assert.rejects(() => read(lines(frame(1), invalid, frame(2001)) + "\n"));
  const full = lines(...Array.from({length:30}, (_, i) => frame(i + 1))) + "\n";
  assert.equal((await read(full + second)).points.length, 30);
  await assert.rejects(() => read(full + second + "\n"), /30.*新建/);
});

test("measured zero, break and decimal byte counters", () => {
  const r = parseSamples(lines(frame(1),{...frame(2001),kernelTraffic:missing},frame(4001,"125000")));
  assert.deepEqual(r.points.map(p=>p.down),[0,null,1]);
  assert.equal(displayRate(0),"0");
  assert.notEqual(displayRate(0.000008),"0");
  assert.equal(amount(r.last.downTotal),"9,007,199,254,740,993");
  assert.equal(stale(1,6001),false);
  assert.equal(stale(2,1),true);
  assert.equal(stale(1,6002),true);
});

test("disconnection, old window, rollback and clock change never splice two intervals", () => {
  const lost={...frame(2001), controllerVersion:{state:"unavailable"}, kernelTraffic:missing};
  assert.equal(parseSamples(lines(frame(1),lost)).points.length,0);
  assert.equal(parseSamples(lines(frame(1),lost,frame(4001))).points.length,1);
  const reset=frame(2100);
  reset.kernelTraffic.value.downloadTotalBytes="7";
  for(const next of [frame(7101),frame(999),reset,{...frame(2100),bootId:"another"}]) {
    assert.equal(parseSamples(lines(frame(1000),next)).points.length,1);
  }
  assert.throws(()=>parseSamples(lines(...Array(31).fill(frame(1)))));
});

test("only display whitelisted fields and never infer a pool or a node from a duplicate", () => {
  const from="1".repeat(24), id="2".repeat(24), other="3".repeat(24);
  const f={...frame(1),hint:"PRIVATE-VALUE",proxyProviders:got([{id:from,reportedNodes:4},{id:other,reportedNodes:2}]),
    groups:got([{id,kind:"URLTest",reportedMembers:5,reportedSelection:got({providerId:other,nodeId:"4".repeat(24)})},
                {id:other,kind:"Selector",reportedMembers:3,reportedSelection:missing}])};
  const out=parseSamples(lines(f));
  assert.deepEqual(out.providers,[4,2]);
  assert.equal(out.groups[0].choice,"来源 2");
  assert.equal(out.groups[1].choice,"未知");
  assert.ok(!JSON.stringify(out).includes("PRIVATE-VALUE"));
  assert.ok(!JSON.stringify(out).includes(other));
  f.proxyProviders=missing;
  assert.equal(parseSamples(lines(f)).groups[0].choice,"未知");
  f.proxyProviders=got([{id:from,reportedNodes:2},{id:from,reportedNodes:1}]);
  assert.throws(()=>parseSamples(lines(f)));
});

test("reject malformed data and oversized imports without leaking a fragment", async () => {
  for(const bad of ["","{}","{hidden","javascript:",lines({source:"asus-ui"}),lines({...frame(1),mode:got("bad")}),
       lines({...frame(1),kernelTraffic:got(null)}),lines(frame(1,"-2")),lines(frame(1,"18446744073709551616")),
       lines(frame(1,9007199254740992)),lines({...frame(1),evidenceAtMs:-1})]) {
    assert.throws(()=>parseSamples(bad));
  }
  await assert.rejects(()=>readLocal({size:99999999,text:async()=>lines(frame(1))},false));
  await assert.rejects(()=>readLocal(new Blob([lines(frame(1))+"\n{"]),false));
  const partial=await readLocal(new Blob([lines(frame(1))+"\n{"]),true);
  assert.equal(partial.at,1);
});

test("an ASUS network map file has its own units and no inferred MC2 status", () => {
  const f={source:"asus-map",model:"RT-AX82U",firmware:"3004.388.10_2",at:5000,
      rx:4.22,tx:0,used:256,total:512,free:256,cpu:[1,2,3],plugin:{running:true},secret:"PRIVATE"};
  const view=parseSamples(lines(f,{...f,at:7000,rx:null}));
  assert.equal(view.last.down,null);
  assert.equal(view.points[0].down,4.22);
  assert.equal(view.points[0].up,0);
  assert.equal(view.device.plugin,undefined);
  assert.ok(!JSON.stringify(view).includes("PRIVATE"));
  for (const change of [{at:1},{model:"other"},{cpu:[10,1,102]},{used:null},{rx:-1},{tx:"1.5"},{source:"other"}]) {
    assert.throws(()=>parseSamples(lines(f,{...f,at:8000,...change})));
  }
  assert.throws(()=>parseSamples(lines(f,frame(8000))));
  assert.equal(parseSamples(lines(f,{...f,at:14000})).points.length,1);
});

test("do not turn corrupted observed values into missing readings or zeros", () => {
  for(const patch of [{kernelTraffic:got(false)}, {groups:got("invalid")}, {controllerVersion:got("")}, {mode:got("future")}]){
    assert.throws(()=>parseSamples(lines({...frame(1), ...patch})));
  }
});

test("dashboard tokens match the Figma export", () => {
  const fs = require("node:fs");
  const tokens = require("../../../../docs/design/tokens.json");
  const css = fs.readFileSync(__dirname+"/dashboard.css","utf8");
  const expected = {};
  for (const [category, group] of Object.entries(tokens)) {
    for(const [key,value] of Object.entries(group)) {
      expected[(category==="colors" ? "" : category+"-") + key] = typeof value === "number" ? value+"px" : value;
    }
  }
  const declarations=[...css.matchAll(/--([\w-]+)\s*:\s*([^;]+);/g)];
  assert.equal(declarations.length, Object.keys(expected).length);
  assert.deepEqual(Object.fromEntries(declarations.map(([,key,value])=>[key,value])),expected);
});

test("active paths use the observed source and not the current selection",()=>{
 const a="a".repeat(24), b="b".repeat(24), n="c".repeat(24), m="d".repeat(24);
 const f=frame(100);
 f.proxyProviders=got([{id:a,reportedNodes:2},{id:b,reportedNodes:1}]);
 f.groups=got([{id:m,kind:"Selector",reportedMembers:1,reportedSelection:got({providerId:b,nodeId:n})}]);
 const node={nodeId:n,providerId:a,index:2,connections:2};
 f.activeExits=got({total:5,direct:1,unresolved:1,nodes:[node,{nodeId:m,index:1,connections:1}]});
 const get=()=>parseSamples(lines(f)).active;
 const v=get();
 assert.equal(v.total,5);
 assert.equal(v.nodes[0].source,"来源 1");
 assert.equal(v.nodes[0].name,"节点 02");
 assert.equal(v.nodes[1].source,"配置内节点");
 assert.equal(v.proxy,3);
 assert.equal(v.unresolved,1);
 assert.equal(v.direct,1);
 assert.throws(()=>parseSamples(lines({...f,activeExits:got({...f.activeExits.value,total:6})})));
 for (const patch of [{index:0},{index:3},{providerId:"untrusted"},{nodeId:"x"},{connections:0},{nodeId:m}]){
  const old={...node};Object.assign(node,patch);assert.throws(get);Object.assign(node,old);
 }
 f.activeExits=got({total:0,direct:0,unresolved:0,nodes:[]});
 assert.equal(get().total,0);
 f.activeExits=missing;assert.equal(get(),null);
 delete f.activeExits;assert.equal(get(),undefined);
});

test("local JSONL keeps only the sanitized exits observed at each kernel point", async () => {
  const f = exitFrame(), [first, second] = f.activeExits.value.nodes;
  const provider = f.proxyProviders.value[2];
  provider.reportedNodes = 2;
  Object.assign(second, {index:first.index, providerId:provider.id, name:"PRIVATE-NODE"});
  f.exitWindow.nodes[0].raw = "PRIVATE-WINDOW";
  const countOnly = {...f, evidenceAtMs:10000, exitWindow:undefined};
  const zero = {...countOnly, evidenceAtMs:11000, activeExits:got({total:0, direct:0, unresolved:0, nodes:[]})};
  const unknown = {...zero, evidenceAtMs:12000, activeExits:missing};
  const absent = {...unknown, evidenceAtMs:13000, activeExits:undefined};
  const view = await readLocal(new Blob([lines(f, countOnly, zero, unknown, absent)]), false);
  const [measured, counted, empty, unavailable, last] = view.points;
  assert.deepEqual(measured.exits, parseSamples(lines(f), true).active);
  assert.deepEqual(measured.exits.nodes.map(n => [n.name,n.source]), [["节点 02","来源 2"],["节点 02","来源 3"]]);
  assert.equal(measured.exits.exitWindow.elapsedMs, 1500);
  assert.equal(measured.exits.nodes[0].transfer.moving, 3);
  assert.deepEqual(counted.exits, parseSamples(lines(countOnly)).active);
  assert.deepEqual(empty.exits, {total:0, direct:0, proxy:0, unresolved:0, nodes:[]});
  assert.equal(Object.hasOwn(unavailable,"exits"), false);
  assert.equal(Object.hasOwn(last,"exits"), false);
  assert.equal(view.active, undefined);
  const serialized = JSON.stringify(view.points);
  for (const raw of ["PRIVATE-", first.nodeId, second.nodeId, first.providerId, second.providerId]) {
    assert.ok(!serialized.includes(raw));
  }
});

test("local exit history expires with its kernel points", () => {
  const first = exitFrame(), at = first.evidenceAtMs;
  const next = {...frame(at + 1000), bootId:first.bootId};
  const rollback = {...next, kernelTraffic:got({...next.kernelTraffic.value, uploadTotalBytes:"0", downloadTotalBytes:"1"})};
  const lost = {...next, controllerVersion:missing};
  for (const records of [[{...next, bootId:"b".repeat(24)}], [{...next, evidenceAtMs:at-1}],
    [{...next, evidenceAtMs:at+6001}], [rollback], [lost, {...next, evidenceAtMs:at+2000}]]) {
    const view = parseSamples(lines(first, ...records), true);
    assert.deepEqual(view.points.map(p => p.at), [records.at(-1).evidenceAtMs]);
    assert.equal(Object.hasOwn(view.last,"exits"), false);
  }
  const later = Array.from({length:10}, (_, i) => ({...next, evidenceAtMs:at + (i+1)*6000}));
  const view = parseSamples(lines(first, ...later), true);
  assert.deepEqual(view.points.map(p => p.at), later.map(f => f.evidenceAtMs));
  assert.ok(view.points.every(p => !Object.hasOwn(p,"exits")));
});

test("local exit history checks the last measured totals across a traffic gap", async () => {
  const first = {...partialInventory(), bootId:"a".repeat(24), evidenceAtMs:10000};
  const totals = first.kernelTraffic.value;
  totals.downloadTotalBytes = "100";
  totals.uploadTotalBytes = "9007199254740993";
  const gap = {...first, evidenceAtMs:12000, kernelTraffic:{state:"unavailable"}};
  const last = {...first, evidenceAtMs:14000, activeExits:got({total:0, direct:0, unresolved:0, nodes:[]})};
  for (const [change, expected] of [
    [{}, [4,4,0]],
    [{downloadTotalBytes:"99"}, [0]],
    [{uploadTotalBytes:"9007199254740992"}, [0]]
  ]) {
    const end = {...last, kernelTraffic:got({...totals, ...change})};
    const file = new Blob([lines(first, gap, end) + "\n"]);
    for (const following of [false, true]) {
      const {points} = await readLocal(file, following);
      assert.deepEqual(points.map(p => p.exits.total), expected);
    }
  }
});

test("a local restart keeps current counts but never presents transfers from the prior window", () => {
  const f = exitFrame();
  const first = {...f, evidenceAtMs:10000, exitWindow:undefined};
  const gap = {...first, evidenceAtMs:12000, kernelTraffic:missing};
  const end = {...f, evidenceAtMs:14000, exitWindow:{...f.exitWindow, readAtMs:13900, elapsedMs:2000, previousUnmatched:6}};
  end.kernelTraffic = got({...first.kernelTraffic.value, downloadTotalBytes:"99"});
  const read = (...records) => parseSamples(lines(...records), true);
  const next = {...end, evidenceAtMs:16000, exitWindow:{...end.exitWindow, readAtMs:15900}};
  for (const before of [[first,gap], [first], [{...gap, bootId:"b".repeat(24)}],
    [{...gap, controllerVersion:missing}], [{...gap, activeExits:missing}], [{...gap, evidenceAtMs:7000}]]) {
    const view = read(...before, end);
    assert.equal(view.active.proxy, 18);
    assert.equal(view.active.exitWindow, undefined);
    assert.equal(view.last.exits, view.active);
    assert.ok(view.active.nodes.every(n => !n.transfer));
    assert.equal(read(...before, end, next).active.exitWindow.elapsedMs, 2000);
  }
  assert.equal(read(end).active.exitWindow.readAtMs, 13900);
  assert.equal(read(gap, end).active.nodes[0].transfer.moving, 3);
  assert.throws(() => read(first, gap, {...end, exitWindow:{...end.exitWindow, elapsedMs:0}}));
});

test("local transfers must agree with the preceding visible sample, even when proxy totals agree", async () => {
  const first = exitFrame();
  const last = {...first, evidenceAtMs:13000, delta:{fromMs:11000},
    exitWindow:{...first.exitWindow, previousUnmatched:6, readAtMs:12900, elapsedMs:2000}};
  const middle = {...first, evidenceAtMs:11000, exitWindow:undefined};
  const [a, b] = first.activeExits.value.nodes;
  const split = {...middle, activeExits:got({...first.activeExits.value,
    nodes:[{...a, connections:11}, {...b, connections:7}]})};
  // Both IDs have the same displayed prefix. Only one has enough connections.
  for (const following of [false, true]) {
    const read = (...frames) => readLocal(new Blob([lines(...frames) + "\n"]), following);
    for (const [before, current] of [
      [first, last],
      [split, {...last, delta:undefined}],
      [middle, {...last, exitWindow:{...last.exitWindow, previousUnmatched:3}}],
      [first, {...last, delta:undefined, exitWindow:{...last.exitWindow, readAtMs:first.exitWindow.readAtMs}}],
      [middle, {...last, activeExits:got({...last.activeExits.value, nodes:[{...a, providerId:undefined}, b]})}]
    ]) {
      const v = await read(before, current);
      assert.equal(v.points.length, 2);
      assert.equal(v.active.proxy, 18);
      assert.equal(v.active.exitWindow, undefined);
      assert.equal(v.active.readAtMs, current.exitWindow.readAtMs);
      assert.equal(v.last.exits, v.active);
      assert.ok(v.active.nodes.every(n => !n.transfer));
    }
    for (const seq of [[first, middle, last], [last], [middle, {...last, delta:undefined}]]) {
      const v = await read(...seq);
      assert.equal(v.active.nodes[0].transfer.matched, 12);
      assert.ok(!JSON.stringify(v).includes(a.nodeId));
    }
  }
});

test("only totals still inside the local 60 second window can invalidate history", () => {
  const first = {...partialInventory(), evidenceAtMs:10000};
  const gap = Array.from({length:11}, (_, i) => ({...first, evidenceAtMs:15000+i*5000, kernelTraffic:missing}));
  const end = {...first, kernelTraffic:got({...first.kernelTraffic.value, downloadTotalBytes:"99"})};
  for (const at of [69999,70000,70001]) {
    const {points} = parseSamples(lines(first, ...gap, {...end, evidenceAtMs:at}), true);
    assert.deepEqual(points.map(p=>p.at), at<70000 ? [at] : [...gap.map(f=>f.evidenceAtMs),at]);
    assert.ok(points.every(p=>p.exits.total===4));
  }
});

test("remote, ASUS map and embedded history points omit exits", () => {
  const f = exitFrame();
  const remote = parseSamples(lines(f));
  assert.equal(remote.active.total, 96);
  assert.equal(Object.hasOwn(remote.last,"exits"), false);
  const map = {source:"asus-map",model:"RT-AX82U",firmware:"3004.388.10_2",at:5000,
    rx:0,tx:0,used:256,total:512,free:256,cpu:[1,2,3],activeExits:f.activeExits};
  assert.equal(Object.hasOwn(parseSamples(lines(map),true).last,"exits"), false);
  const {readFileSync} = require("node:fs"), {runInNewContext} = require("node:vm");
  const {byID,document} = dashboardElements();
  byID("data").textContent = JSON.stringify({...f, window:[{at:9000,traffic:f.kernelTraffic.value}]});
  document.querySelectorAll = () => [];
  document.addEventListener = () => {};
  const page = {document,window:{addEventListener(){}},ResizeObserver:class { observe() {} },clearTimeout};
  const scripts = ["readings.js","dashboard.js"].map(name => readFileSync(__dirname+"/"+name,"utf8"));
  assert.equal(runInNewContext([...scripts,'original.points.every(p => !Object.hasOwn(p,"exits"))'].join("\n"),page), true);
});
