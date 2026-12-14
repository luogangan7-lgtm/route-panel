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
