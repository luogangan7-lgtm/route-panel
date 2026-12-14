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

function point(at, t) {
  if (t == null) return {at, down: null, up: null};
  return {
    at, down: Number(counter(t.downloadBytesPerSecond)) / 125000,
    up: Number(counter(t.uploadBytesPerSecond)) / 125000,
    downTotal: counter(t.downloadTotalBytes), upTotal: counter(t.uploadTotalBytes)
  };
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

function activeView(input, sources, ids) {
  if (input === undefined) return undefined;
  const a = observed(input);
  if (!a) return null;
  const total = integer(a.total), direct = integer(a.direct), unresolved = integer(a.unresolved);
  check(total <= 4096 && Array.isArray(a.nodes) && a.nodes.length <= total);
  const seen = new Set();
  let proxy = 0;
  const nodes = a.nodes.map(n => {
    const index = integer(n.index), count = integer(n.connections);
    check(index > 0 && index <= 65536 && count > 0 && count <= total);
    check(typeof n.nodeId === "string" && /^[a-f0-9]{24}$/.test(n.nodeId) && !seen.has(n.nodeId));
    seen.add(n.nodeId);
    let source = "配置内节点";
    if (n.providerId !== undefined) {
      const i = ids.get(n.providerId);
      check(i && index <= integer(sources[i - 1].reportedNodes));
      source = "来源 " + i;
    }
    proxy += count;
    return {name: "节点 " + String(index).padStart(2,"0"), source, count, code:n.nodeId.slice(0,8)};
  });
  check(total === proxy + direct + unresolved);
  return {total, proxy, direct, unresolved, nodes};
}

function kernelView(f, points) {
  const at = f.evidenceAtMs;
  const version = observed(f.controllerVersion);
  if (!version) return {at, points: [], last: {at, down: null, up: null}, version: null};
  check(version === "v1.19.35");
  const mode = observed(f.mode), rules = observed(f.ruleProviders);
  check(mode === null || modes.has(mode));
  const sources = observed(f.proxyProviders), groups = observed(f.groups);
  const sourceIDs = indexOfIDs(sources), groupIDs = indexOfIDs(groups);
  return {
    at, points, last: points.at(-1), version, mode: modes.get(mode),
    active: activeView(f.activeExits, sources, sourceIDs),
    rules: rules === null ? null : {sets: integer(rules.sets), entries: counter(rules.reportedEntries)},
    providers: sources?.map(p => integer(p.reportedNodes)),
    groups: groups?.map(g => {
      check(groupKinds.has(g.kind));
      const pick = observed(g.reportedSelection);
      let choice = "未知";
      if (pick && g.kind !== "LoadBalance") {
        if (groupIDs.has(pick.groupId) && g.id !== pick.groupId && !pick.providerId && !pick.nodeId) {
          choice = "策略组 " + groupIDs.get(pick.groupId);
        } else if (!pick.groupId && sourceIDs.has(pick.providerId) && typeof pick.nodeId === "string" && /^[a-f0-9]{24}$/.test(pick.nodeId)) {
          choice = "来源 " + sourceIDs.get(pick.providerId);
        }
      }
      return {kind: groupKinds.get(g.kind), members: integer(g.reportedMembers), choice};
    })
  };
}

function parseSamples(text) {
  const lines = text.trim().split("\n", 31);
  check(lines.length <= 30);
  if (JSON.parse(lines[0])?.source === "asus-map") return mapWindow(lines);
  const points = [];
  let last, boot;
  for (const line of lines) {
    const f = JSON.parse(line);
    const at = integer(f.evidenceAtMs);
    check(f.source === "mihomo" && at > 0 && at <= 253402300799999);
    const version = observed(f.controllerVersion);
    check(version === null || version === "v1.19.35");
    const p = point(at, version && observed(f.kernelTraffic));
    const prev = points.at(-1);
    if (!version || boot !== f.bootId || (prev && (
      at <= prev.at || stale(prev.at, at) ||
      (prev.down != null && p.down != null &&
       (BigInt(p.downTotal) < BigInt(prev.downTotal) || BigInt(p.upTotal) < BigInt(prev.upTotal)))
    ))) points.length = 0;
    while (points.length && at - points[0].at >= 60000) points.shift();
    if (version) points.push(p);
    last = f;
    boot = f.bootId;
  }
  return kernelView(last, points);
}

async function readLocal(file, following) {
  check(file.size <= 8 * 1024 * 1024);
  let text = await file.text();
  // The CLI terminates every complete sample with LF. A writer can still be appending.
  if (following && !text.endsWith("\n")) text = text.slice(0, text.lastIndexOf("\n") + 1);
  if (!text && following) return null;
  return parseSamples(text);
}

if (typeof module !== "undefined") module.exports = {parseSamples, displayRate, amount, stale, readLocal, mapSample};
