"use strict";

// Imported files are untrusted. Keep only the fields used to draw the view.
function check(ok) {
  if (!ok) throw new Error("采样格式不匹配");
}

function observed(reading) {
  check(reading && ["observed", "unknown", "unavailable"].includes(reading.state));
  if (reading.state !== "observed") return null;
  check(reading.value != null);
  return reading.value;
}

function integer(n) {
  check(Number.isSafeInteger(n) && n >= 0);
  return n;
}

function deviceView(r) {
  const points = r.samples.map(s => ({at:s.at, down:s.rx, up:s.tx}));
  return {device:r, at:points.at(-1).at, points, last:points.at(-1)};
}

function mapSample(f) {
  const {source, model, firmware, at, rx, tx, cpu, used, free, total} = f;
  check(source === "asus-map" && model === "RT-AX82U" && firmware === "3004.388.10_2");
  check(integer(at) > 0 && at <= 253402300799999);
  check(Array.isArray(cpu) && cpu.length === 3 && cpu.every(x => integer(x) <= 100));
  check(integer(total) > 0 && total <= 4096 && integer(used) > 0 && used <= total && integer(free) <= total);
  check(Math.abs(used + free - total) <= 1);
  for (const n of [rx, tx]) check(n === null || (Number.isFinite(n) && n >= 0 && n <= 1e9));
  return {source, model, firmware, at, rx, tx, cpu, used, free, total};
}

function mapWindow(lines) {
  const samples = [];
  let prev;
  for (const line of lines) {
    const f = mapSample(JSON.parse(line));
    if (prev) {
      check(f.at > prev.at);
      if (stale(prev.at,f.at)) samples.length = 0;
    }
    samples.push(f);
    prev = f;
  }
  return deviceView({model:prev.model,firmware:prev.firmware,samples:samples.filter(s=>prev.at-s.at<60000)});
}

function counter(n) {
  check(typeof n === "string" && /^(0|[1-9]\d{0,19})$/.test(n) && BigInt(n) <= 18446744073709551615n);
  return n;
}

function amount(n) {
  return BigInt(n).toLocaleString("en-US");
}

function displayRate(x) {
  if (x == null) return "—";
  if (x === 0) return "0";
  if (x < 0.01) return "<0.01";
  return x.toLocaleString("en-US", {maximumFractionDigits: x < 100 ? 2 : 1});
}

function stale(at, now) {
  return now < at || now - at > 6000;
}

function rates(at, t) {
  if (t == null) return {at, down: null, up: null};
  return {
    at, down: Number(counter(t.downloadBytesPerSecond)) / 125000,
    up: Number(counter(t.uploadBytesPerSecond)) / 125000
  };
}

function point(at, t) {
  const p = rates(at,t);
  if (t == null) return p;
  return {...p, downTotal: counter(t.downloadTotalBytes), upTotal: counter(t.uploadTotalBytes)};
}

function indexOfIDs(items) {
  const ids = new Map();
  if (items == null) return ids;
  check(Array.isArray(items) && items.length <= 4096);
  items.forEach(({id}, i) => {
    check(typeof id === "string" && /^[a-f0-9]{24}$/.test(id) && !ids.has(id));
    ids.set(id, i + 1);
  });
  return ids;
}

const groupKinds = new Map([
  ["URLTest", "自动优选"], ["Fallback", "故障切换"],
  ["Selector", "手动选择"], ["LoadBalance", "负载均衡"]
]);
const modes = new Map([["rule", "规则模式"], ["global", "全局模式"], ["direct", "直连模式"]]);

function exitWindowView(w, byID, at) {
  const readAtMs = integer(w?.readAtMs), elapsedMs = integer(w.elapsedMs), previousUnmatched = integer(w.previousUnmatched);
  check(readAtMs > 0 && readAtMs <= at && elapsedMs > 0 && elapsedMs <= 6000);
  let matchedTotal = 0;
  check(Array.isArray(w.nodes) && w.nodes.length <= byID.size);
  for (const item of w.nodes) {
    const node = byID.get(item?.nodeId);
    check(node && !node.transfer);
    const matched = integer(item.matched), moving = integer(item.moving);
    check(matched > 0 && matched <= node.count && moving <= matched);
    matchedTotal += matched;
    const up = counter(item.uploadBytes), down = counter(item.downloadBytes);
    check(moving ? Number(up) + Number(down) >= moving : up === "0" && down === "0");
    node.transfer = {matched, moving, up:Number(up) / (125 * elapsedMs), down:Number(down) / (125 * elapsedMs)};
  }
  check(previousUnmatched + matchedTotal <= 4096);
  return {readAtMs, elapsedMs, previousUnmatched, matched:matchedTotal};
}

function activeView(a, sourceNumber, localFrame) {
  if (a == null) return a;
  const total = integer(a.total), direct = integer(a.direct), unresolved = integer(a.unresolved);
  check(total <= 4096 && Array.isArray(a.nodes) && a.nodes.length <= total);
  const byID = new Map();
  let proxy = 0;
  const nodes = a.nodes.map(n => {
    const index = integer(n.index), count = integer(n.connections);
    check(index > 0 && index <= 65536 && count > 0 && count <= total);
    check(typeof n.nodeId === "string" && /^[a-f0-9]{24}$/.test(n.nodeId) && !byID.has(n.nodeId));
    const source = n.providerId === undefined ? "配置内节点" : "来源 " + sourceNumber(n.providerId,index);
    proxy += count;
    const node = {name: "节点 " + String(index).padStart(2,"0"), source, count, code:n.nodeId.slice(0,8)};
    byID.set(n.nodeId, node);
    return node;
  });
  check(total === proxy + direct + unresolved);
  const view = {total, proxy, direct, unresolved, nodes};
  const reasons = a.unresolvedReasons;
  if (reasons !== undefined) {
    const incompleteChain = integer(reasons?.incompleteChain), unmatchedInventory = integer(reasons?.unmatchedInventory);
    const uncovered = localFrame && reasons.uncovered !== undefined ? integer(reasons.uncovered) : undefined;
    check(unresolved > 0 && incompleteChain + unmatchedInventory + (uncovered ?? 0) === unresolved);
    view.unresolvedReasons = {incompleteChain, unmatchedInventory};
    if (uncovered !== undefined) view.unresolvedReasons.uncovered = uncovered;
  }
  if (localFrame?.exitWindow !== undefined) view.exitWindow = exitWindowView(localFrame.exitWindow, byID, localFrame.evidenceAtMs);
  return view;
}

function kernelView(f, points, localInput = false) {
  const at = f.evidenceAtMs;
  const version = observed(f.controllerVersion);
  if (localInput && f.exitWindow !== undefined) {
    check(f.source === "mihomo" && version === "v1.19.35" && f.activeExits?.state === "observed");
    check(typeof f.bootId === "string" && /^[a-f0-9]{24}$/.test(f.bootId));
  }
  if (!version) return {at, points: [], last: {at, down: null, up: null}, version: null};
  check(version === "v1.19.35");
  const mode = observed(f.mode), rules = observed(f.ruleProviders);
  check(mode === null || modes.has(mode));
  const sources = observed(f.proxyProviders), groups = observed(f.groups);
  const sourceIDs = indexOfIDs(sources), groupIDs = indexOfIDs(groups);
  const providers = sources?.map(p => p.reportedNodes === null ? null : integer(p.reportedNodes));
  return {
    at, points, last: points.at(-1), version, mode: modes.get(mode),
    active: activeView(f.activeExits === undefined ? undefined : observed(f.activeExits), (id,index) => {
      const i = sourceIDs.get(id);
      check(i && providers[i - 1] !== null && index <= providers[i - 1]);
      return i;
    }, localInput ? f : undefined),
    rules: rules === null ? null : {sets: integer(rules.sets), entries: counter(rules.reportedEntries)},
    providers,
    groups: groups?.map(g => {
      check(groupKinds.has(g.kind));
      const pick = observed(g.reportedSelection);
      let choice = "未知";
      if (pick && g.kind !== "LoadBalance") {
        const provider = sourceIDs.get(pick.providerId);
        if (groupIDs.has(pick.groupId) && g.id !== pick.groupId && !pick.providerId && !pick.nodeId) {
          choice = "策略组 " + groupIDs.get(pick.groupId);
        } else if (!pick.groupId && provider && providers[provider - 1] !== null && typeof pick.nodeId === "string" && /^[a-f0-9]{24}$/.test(pick.nodeId)) {
          choice = "来源 " + provider;
        }
      }
      return {kind: groupKinds.get(g.kind), members: integer(g.reportedMembers), choice};
    })
  };
}

const sampleLimitError = new Error("每个文件最多 30 行。请为下一轮采样新建文件并重新选择。");

function exitKey(node) {
  return (node.providerId ?? "") + "/" + node.nodeId;
}

function matchesPreviousList(f, active, previous) {
  const w = active.exitWindow;
  if (!previous || (f.delta !== undefined && f.delta?.fromMs !== previous.at) ||
      w.readAtMs <= previous.readAtMs || w.matched + w.previousUnmatched !== previous.proxy) return false;
  return f.activeExits.value.nodes.every((node, i) =>
    (active.nodes[i].transfer?.matched ?? 0) <= (previous.counts.get(exitKey(node)) ?? 0));
}

function parseSamples(text, localInput = false) {
  const records = text.endsWith("\n") ? text.slice(0, -1) : text;
  const lines = records.split("\n", 31);
  if (lines.length > 30) throw sampleLimitError;
  lines[0] = lines[0].trimStart();
  if (JSON.parse(lines[0])?.source === "asus-map") return mapWindow(lines);
  const points = [];
  let view, boot, previousList;
  for (const line of lines) {
    const f = JSON.parse(line);
    const at = integer(f.evidenceAtMs);
    check(f.source === "mihomo" && at > 0 && at <= 253402300799999);
    const version = observed(f.controllerVersion);
    check(version === null || version === "v1.19.35");
    const p = point(at, version && observed(f.kernelTraffic));
    while (points.length && at - points[0].at >= 60000) points.shift();
    const prev = points.at(-1);
    const lastTraffic = points.findLast(q => q.downTotal != null);
    const rollback = lastTraffic && p.downTotal != null &&
      (BigInt(p.downTotal) < BigInt(lastTraffic.downTotal) || BigInt(p.upTotal) < BigInt(lastTraffic.upTotal));
    if (!version || boot !== f.bootId || (prev && (at <= prev.at || stale(prev.at, at))) || rollback) points.length = 0;
    const first = !view;
    if (!points.length) previousList = undefined;
    if (version) points.push(p);
    view = kernelView(f, points, localInput);
    if (localInput && view.active != null) {
      const active = view.active, w = active.exitWindow;
      // A slow reader can skip a frame. A standalone first record has no visible predecessor.
      if (!first && w && !matchesPreviousList(f, active, previousList)) {
        active.readAtMs = w.readAtMs;
        delete active.exitWindow;
        for (const node of active.nodes) delete node.transfer;
      }
      previousList = {at, readAtMs:w?.readAtMs ?? 0, proxy:active.proxy,
        counts:new Map(f.activeExits.value.nodes.map(n => [exitKey(n), n.connections]))};
      p.exits = active;
    } else previousList = undefined;
    boot = f.bootId;
  }
  return view;
}

async function readLocal(file, following) {
  check(file.size <= 8 * 1024 * 1024);
  let text = await file.text();
  // The CLI terminates every complete sample with LF. A writer can still be appending.
  if (following && !text.endsWith("\n")) text = text.slice(0, text.lastIndexOf("\n") + 1);
  if (!text && following) return null;
  return parseSamples(text, true);
}

if (typeof module !== "undefined") module.exports = {parseSamples, displayRate, amount, stale, readLocal, mapSample};
