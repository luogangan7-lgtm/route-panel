const el = id => document.getElementById(id);
const set = (id, value) => { el(id).textContent = value; };
const local = (at, date = false) => {
  if (!at) return "—";
  const d = new Date(at);
  const time = d.toLocaleTimeString("zh-CN", {hourCycle:"h23"});
  return date ? d.toLocaleDateString("sv-SE") + " " + time : time;
};
function node(tag, text, name) {
  const n = document.createElement(tag);
  if (text != null) n.textContent = text;
  if (name) n.className = name;
  return n;
}
function pairs(list, rows) {
  list.replaceChildren();
  for (const [label, value] of rows) {
    const row = node("div");
    row.append(node("dt", label), node("dd", value));
    list.append(row);
  }
}
function eventRow(at, title, note, label) {
  const item = node("li"), copy = node("div");
  copy.append(node("strong", title), node("p", note));
  item.append(node("time", local(at)), copy, node("span", label, "tag"));
  el("events").append(item);
}
function status(id, text, tone = "") {
  set(id, text);
  el(id).className = "tag " + tone;
}
const raw = JSON.parse(el("data").textContent);
const onRouter = raw?.live === true;
const privatePage = raw?.tailnet === true;
if (privatePage) {
  el("resource").parentElement.hidden = true;
  document.querySelector('nav [data-open="checks"]').hidden = true;
  el("events").parentElement.style.gridColumn = "1 / -1";
}
const original = onRouter ? null : raw?.samples ? deviceView(raw) : raw ? kernelView(raw, raw.window.map(p => point(p.at, p.traffic)), true) : null;
let current = original, handle = null, timer, generation = 0;
const empty = {points: [], last: {down:null, up:null}};

function showDevice(r) {
  const p = r.plugin, last = r.samples.at(-1);
  set("sourceTitle","当前设备");
  set("device", r.model);
  set("source","华硕远程后台");
  set("versionTitle", p ? "Merlin Clash 2" : "华硕固件");
  set("version", p?.version ?? r.firmware);
  set("firmware", p ? "Mihomo " + p.core : "");
  set("heroTitle", p ? "内核主进程" : "设备观测");
  status("health", p ? "MC2 读数" : "网络地图", p?.running ? "good" : "");
  set("headline", !p ? r.model : p.running ? "运行正常" : "未确认运行");
  set("summary",p ? "Mihomo " + p.core + "　/　MC2 " + p.version : "固件 " + r.firmware);
  pairs(el("metrics"), [
    ["处理器", last.cpu.length + " 核"], ["内存占用", Math.round(100*last.used/last.total) + "%"],
    p ? ["守护进程", p.guard ? "运行中" : "未运行"] : ["空闲内存",last.free+" MB"]
  ]);
  set("navDetails","设备详情");
  set("explore","查看设备详情");
  set("eventTitle","核对记录");
  const events = [];
  if (r.terminal) {
    const {at, domestic, overseas} = r.terminal;
    const access = yes => yes ? "可访问" : "未能打开";
    events.push([at,"终端网站访问", "国内网站" + access(domestic) + "，海外网站" + access(overseas) + "。", "用户反馈"]);
  }
  if (p) events.push([p.at, p.sameStart ? "内核启动时间未变" : "内核启动时间有变化",
    "两次查看相隔 " + Math.round((p.at-p.before)/1000) + " 秒。" + (p.guard ? "" : "守护进程未运行。"),"插件状态"]);
  events.push([last.at, "设备收发采样", "网络地图记录了 " + r.samples.length + " 个读数，包含管理流量。", "系统信息"]);
  events.sort((a,b)=>b[0]-a[0]).forEach(e=>eventRow(...e));
  set("resourceTitle","系统资源");
  const bar = node("progress");
  bar.max = last.total;
  bar.value = last.used;
  bar.setAttribute("aria-label","已用内存");
  const row = node("div",null,"spread");
  row.append(node("b","已用 " + last.used + " MB"), node("small","共 " + last.total + " MB"));
  const cpu = node("p",null,"spread");
  cpu.append(node("span","CPU 各核心"),node("span",last.cpu.map(x=>x+"%").join("　")));
  el("resourceBody").replaceChildren(row,bar,cpu);
}

function exitTitle(a) {
  if (!a) return "未取得连接";
  if (!a.total) return "当前无活动连接";
  if (!a.nodes.length) return a.unresolved ? "出口未确认" : "仅直连";
  return a.nodes.length === 1 ? a.nodes[0].name : a.nodes.length + " 个节点在用";
}

function showActivity(v) {
  const a=v.active, nodes=a?.nodes ?? [], one=nodes.length===1;
  set("heroTitle","实际代理出口");
  status("health",v.mode ?? (v.version || (privatePage && v.at) ? "已读取" : "等待读数"),a ? "good" : "");
  set("headline",exitTitle(a));
  const source=one ? nodes[0].source + " · " + nodes[0].code : "按活动连接统计";
  set("summary",!a ? "未取得活动连接，不能据此判断转发状态。" :
    source + (a.unresolved ? "　/　" + a.unresolved + " 条归属未知" : "　/　仅内核可见流量"));
  pairs(el("metrics"),[["活动连接",a?.total ?? "—"],["代理连接",a?.proxy ?? "—"],["直连",a?.direct ?? "—"]]);
  set("navDetails","连接与来源");
  set("explore",nodes.length>3 ? "查看全部 "+nodes.length+" 个节点" : "查看连接与来源");
  set("eventTitle","正在使用的节点");
  if (!nodes.length) {
    eventRow(v.at, exitTitle(a), a?.unresolved ? "节点与来源无法核对，归属保持未知。" :
      privatePage ? "只统计当前连接，含暂时没有流量的长连接。" : "只统计当前连接，不使用策略组的预选结果。","内核");
  }
  for (const n of nodes.slice(0,3)) {
    const t = n.transfer;
    let label = "已观测";
    if (a.exitWindow) {
      if (!t) label = "无法比较";
      else if (t.moving) label = "有收发";
      else label = t.matched === n.count ? "未见收发" : "部分可比";
    }
    eventRow(a.exitWindow?.readAtMs ?? a.readAtMs ?? v.at,n.source+"　/　"+n.name,n.count+" 条连接　·　编号 "+n.code,label);
  }
}

function showKernel(v) {
  const ready = !!v.version;
  set("sourceTitle","采样来源");
  set("device",v.at ? "Mihomo" : "未选择");
  set("source",privatePage ? "Tailscale 私网" : onRouter ? "路由器内核" : v.at ? "本地采样文件" : "等待读取");
  set("versionTitle","RoutePanel 只读");
  if (privatePage) {
    set("version","私网授权");
    showActivity(v);
    return;
  }
  set("version", v.version || "版本未知");
  set("firmware","");
  set("heroTitle","内核观测");
  status("health",ready ? "已读取" : v.at ? "不可用" : "未采集",ready ? "good" : "");
  set("headline",!v.at ? "打开采样文件" : ready ? v.mode ?? "模式未知" : "采集不可用");
  set("summary",ready ? "Mihomo " + v.version + "　/　实际出口未知" : v.at ? "未获得本轮内核状态" : "支持 RoutePanel 的 JSONL 采样");
  pairs(el("metrics"), [["节点来源",v.providers?.length ?? "—"], ["策略组",v.groups?.length ?? "—"], ["规则集",v.rules?.sets ?? "—"]]);
  set("navDetails", "策略与来源");
  set("explore", !v.at ? "打开本地采样" : "查看策略与来源");
  el("explore").parentElement.dataset.open = v.at ? "details" : "open";
  set("eventTitle","观测记录");
  if (onRouter || v.active !== undefined) {
    el("explore").parentElement.dataset.open = "details";
    showActivity(v);
  } else if (ready) {
    eventRow(v.at, "读取内核状态", "只显示内核报告的选择，实际连接出口未知。","内核");
    eventRow(v.at, v.last.down == null ? "本轮流量未知" : "采样窗口",
      v.points.length + " 个时间点，缺失值留空。","流量");
    eventRow(v.at, "策略与来源", v.groups ? v.groups.length + " 个策略组，未推断切换原因。" : "策略组信息未知。","策略");
  } else {
    eventRow(v.at, v.at ? "未能读取内核" : "暂无记录",
      v.at ? "采集失联无法判断设备是否仍在转发。" : "请选择由只读命令生成的采样文件。","观测");
  }
  set("resourceTitle","内核累计流量");
  const body = el("resourceBody");
  body.replaceChildren();
  for (const [name, value] of [["下载", v.last.downTotal],["上传", v.last.upTotal]]) {
    const row = node("p",null,"spread");
    row.append(node("span",name),node("b",value == null ? "—" : amount(value) + " B"));
    body.append(row);
  }
}

function render() {
  const v = current ?? empty, device = v.device;
  el("events").replaceChildren();
  el("events").dataset.transfers = v.active?.exitWindow ? "true" : "false";
  el("explore").parentElement.dataset.open = "details";
  if (device) showDevice(device);
  else showKernel(v);
  el("resource").querySelector("button").dataset.open = device ? "details" : "series";
  set("byline",privatePage ? "Tailscale 私网　/　Mihomo 内核 · 最近 30 次读数" :
    onRouter ? "RT-AX82U　/　Mihomo 内核 · 最近 60 秒" : device ? device.model + (device.plugin ? "　/　华硕网络地图与插件读数" : "　/　仅网络地图读数") :
      v.at ? "Mihomo 内核流量，按采样时间显示。" : "本地查看流量、策略组和规则集。");
  if (!privatePage) set("rules",v.rules ? v.rules.sets + " 组" : "未取得");
  set("chartTitle",device ? "设备收发速率" : onRouter ? "内核实时流量" : "内核流量");
  set("unit",device ? "KB/s" : "Mbps");
  set("rx",device ? "接收" : "下载");
  set("tx",device ? "发送" : "上传");
  set("down",displayRate(v.last.down));
  set("up",displayRate(v.last.up));
  set("origin",device ? "华硕网络地图" : "仅内核统计");
  set("sampleTime",device ? "采样端读取网络地图于 " + local(v.at,true) + "，设备读数可能滞后。" :
    v.at ? "流量采样于 " + local(v.at,true) : "尚未采样");
  el("back").hidden = onRouter || current === original;
  el("stop").hidden = !handle;
  el("choose").hidden = !!handle;
  if (!onRouter) refreshBadge();
  if (panel.open && (panel.dataset.view!=="open" || !el("notice").hidden)) showPanel(panel.dataset.view,true);
  if (privatePage && !panel.open && !current) body.replaceChildren();
  draw();
}

function refreshBadge() {
  if (handle) {
    if (document.hidden) status("badge","已暂停");
    else if (!current?.at) status("badge","等待采样");
    else if (!current.version && !current.device) status("badge","采集不可用","warn");
    else if (stale(current.at,Date.now())) status("badge","读数已过期","warn");
    else status("badge","正在跟随","good");
  } else status("badge", current?.device ? "实机快照" : current ? "内核快照" : "本地只读","warn");
}

function svg(tag, attrs, label) {
  const n = document.createElementNS("http://www.w3.org/2000/svg",tag);
  for (const [k,v] of Object.entries(attrs)) n.setAttribute(k,v);
  if (label != null) n.textContent = label;
  el("chart").append(n);
  return n;
}

function draw() {
  const data = current?.points ?? [], chart = el("chart"), cursor = el("cursor"), tip = el("tip");
  chart.replaceChildren();
  tip.hidden = true;
  tip.textContent = "";
  cursor.hidden = true;
  cursor.removeAttribute("aria-valuetext");
  const values = data.flatMap(p=>[p.down,p.up]).filter(n=>n != null);
  el("noData").hidden = values.length > 0;
  if (!values.length) {
    cursor.oninput = cursor.onfocus = cursor.onpointermove = cursor.onblur = cursor.onpointerleave = null;
    cursor.max = cursor.value = 0;
    set("noData",current ? "这个窗口没有流量读数" : onRouter ? "暂无内核流量读数" : "打开采样文件后可查看曲线");
    return;
  }
  const w = chart.clientWidth, h = chart.clientHeight, bottom = h - 34;
  const peak = Math.max(0.01,...values);
  const unit = 10 ** Math.floor(Math.log10(peak/4));
  const step = [1,1.5,2,2.5,3,4,5,6,8,10].find(n=>n*unit*4 >= peak)*unit;
  const label = n => n>=100000 ? n.toExponential(1) : String(+n.toPrecision(4));
  const left = Math.max(42,...[1,2,3,4].map(n=>label(n*step).length*8+12));
  const right = w - 6, end = data.at(-1).at;
  const range = Math.max(2000,end - data[0].at);
  const x = p => right-(end-p.at)/range*(right-left);
  const y = v => bottom - v/(step*4)*(bottom-12);
  for (let n=0;n<=4;n++) {
    const y1 = y(n*step);
    svg("line",{x1:left,x2:right,y1,y2:y1,stroke:"var(--line)"});
    svg("text",{x:left-10,y:y1+4,"text-anchor":"end"},label(n*step));
  }
  const markers = data.length === 1 ? 0 : Math.min(data.length-1, w<440 ? 2 : 4);
  for(let n=0;n<=markers;n++) {
    const p = data[markers ? Math.round((data.length-1)*n/markers) : 0];
    const prev = data[markers && n ? Math.round((data.length-1)*(n-1)/markers) : 0];
    if (n && n!==markers && (x(p)-x(prev)<64 || right-x(p)<86)) continue;
    svg("text",{x:x(p),y:h-7,"text-anchor": n===markers ? "end" : n===0 ? "start" : "middle"},local(p.at));
  }
  for(const key of ["down","up"]) {
    const color = key==="down" ? "var(--teal)" : "var(--blue)";
    let segment=[];
    function flush() {
      if (!segment.length) return;
      const coords=segment.map(p=>x(p)+","+y(p[key])).join(" ");
      if (key==="down") {
        svg("polygon",{points:x(segment[0])+","+bottom+" "+coords+" "+x(segment.at(-1))+","+bottom, fill:color,opacity:.09});
      }
      svg("polyline",{points:coords, fill:"none",stroke:color,"stroke-width":2.3});
      const last=segment.at(-1);
      svg("circle",{cx:x(last),cy:y(last[key]),r:3.7,fill:color});
      segment=[];
    }
    for (const p of data) {
      if (p[key]==null || (segment.length && stale(segment.at(-1).at,p.at))) flush();
      if (p[key]!=null) segment.push(p);
    }
    flush();
  }
  const guide=svg("line",{y1:8,y2:bottom,stroke:"var(--sub)","stroke-dasharray":"4 3",opacity:0});
  cursor.max = data.length-1;
  cursor.value = cursor.max;
  cursor.style.left = left+"px";
  cursor.style.width = (right-left)+"px";
  cursor.hidden = false;
  const update = () => {
    const p = data[cursor.value];
    const desc = [local(p.at),el("rx").textContent+" "+displayRate(p.down),el("tx").textContent+" "+displayRate(p.up),el("unit").textContent].join("　");
    cursor.setAttribute("aria-valuetext",desc);
    tip.textContent=desc;
    tip.hidden=false;
    tip.style[x(p)>w/2?"right":"left"]="";
    tip.style[x(p)>w/2?"left":"right"]="0";
    guide.setAttribute("x1",x(p)); guide.setAttribute("x2",x(p)); guide.setAttribute("opacity",1);
  };
  const hide = () => { tip.hidden = true; guide.setAttribute("opacity",0); };
  cursor.oninput = cursor.onfocus = update;
  cursor.onpointermove = e => {
    const px = e.clientX - chart.getBoundingClientRect().left;
    cursor.value = data.reduce((best,p,i)=>Math.abs(x(p)-px)<Math.abs(x(data[best])-px)?i:best,0);
    update();
  };
  cursor.onblur = cursor.onpointerleave = hide;
  if (document.activeElement===cursor) update();
}

const panel=el("panel"), panelNotice=node("div"), body=node("div");
panelNotice.setAttribute("role","status");
el("panelBody").append(panelNotice,body);
function detail(rows) {
  const list=node("dl");
  pairs(list,rows);
  body.append(list);
}
function note(text) { body.append(node("p",text)); }
function inspectDevice(r) {
  const last=r.samples.at(-1), p=r.plugin;
  detail([["设备",r.model],["固件",r.firmware],["资源采样",local(last.at,true)],
    ["已用 / 总内存",last.used+" / "+last.total+" MB"],["空闲内存",last.free+" MB"],
    ...last.cpu.map((n,i)=>["核心 "+(i+1),n+"%"])]);
  if (p) {
    body.append(node("h3","Merlin Clash 2"));
    detail([["插件版本",p.version],["内核","Mihomo "+p.core],["主进程",p.running?"运行正常":"未确认运行"],
      ["守护进程",p.guard?"运行中":"未运行"],["第一次查看",local(p.before,true)],["第二次查看",local(p.at,true)],
      ["启动时间比对",p.sameStart?"相同":"有变化"]]);
    note("状态来自 MC2 页面。持续转发、节点选择与实际出口需要单独验证。");
  }
}
function inspectTransfers(a) {
  const w = a.exitWindow, list = node("dl",null,"transfers");
  body.append(node("h3",`出口收发 · ${w.elapsedMs / 1000} 秒`),
    node("small","连接列表读取于 "+local(w.readAtMs,true)+"，内核速率单独取样。"),list);
  for (const n of a.nodes) {
    const t = n.transfer, row = node("div"), title = node("dt",null,"spread");
    title.append(node("strong",n.source+" / "+n.name),node("small","编号 "+n.code));
    row.append(title,node("dd",`当前 ${n.count} 条 · ` + (t ? `可比 ${t.matched} 条 · 有收发 ${t.moving} 条` : "无法比较")));
    if (t) {
      const rates = node("dd",null,"spread");
      rates.append(node("span","下载均速 "+displayRate(t.down)+" Mbps"),node("span","上传均速 "+displayRate(t.up)+" Mbps"));
      row.append(rates);
    }
    list.append(row);
  }
  const partial = w.previousUnmatched || a.unresolved || w.matched < a.proxy;
  note((partial && w.matched ? "仅覆盖部分连接。" : "") +
    (w.previousUnmatched ? `上一帧有 ${w.previousUnmatched} 条代理连接未配对。` : "") +
    (w.matched ? "均速只统计两帧都能确认的代理连接，不能推算线路带宽。" : "两帧间没有可比较的代理连接。"));
}
function inspectActivity(a,at) {
  if (a.exitWindow) inspectTransfers(a);
  body.append(node("h3",a.exitWindow ? "连接汇总" : "节点与连接数"));
  const rows = a.exitWindow ? [] : a.nodes.map(n=>[n.source+" / "+n.name, n.count+" 条 · "+n.code]);
  detail([...rows,
    ["直连",a.direct+" 条"],["来源未知",a.unresolved+" 条"],["活动连接",a.total+" 条"]]);
  if (a.unresolvedReasons) {
    const {incompleteChain, unmatchedInventory, uncovered} = a.unresolvedReasons;
    note(`未知连接中，连接链信息不完整 ${incompleteChain} 条，来源清单无法唯一匹配 ${unmatchedInventory} 条` +
      (uncovered ? `，采样未覆盖 ${uncovered} 条。` : "。"));
  }
  if (!onRouter && !a.exitWindow) {
    note(a.readAtMs ? "连接列表读取于 "+local(a.readAtMs,true)+"。" :
      "采样完成于 "+local(at,true)+"，连接列表读取时刻未知。");
  }
  const when = onRouter ? "取自 "+local(at,true)+" 的活动连接。" : "";
  note(when+"连接数含空闲长连接。节点序号按对应来源中的配置顺序排列。短编号仅用于本次采集。");
  note("配置内节点由当前配置直接定义，无法据此判断原始订阅。");
}
function inspectPast(p,from) {
  const table=[...body.children], before=panel.scrollTop;
  const back=node("button","返回流量明细","link");
  set("panelTitle","历史出口");
  body.replaceChildren(back);
  detail([["采样时间",local(p.at,true)],
    ["内核下载 / 上传",p.down == null ? "—" : displayRate(p.down)+" / "+displayRate(p.up)+" Mbps"],
    ["活动出口",exitTitle(p.exits)]]);
  if (!p.exits.exitWindow) note("本帧只有连接计数，没有可比较的收发窗口。");
  inspectActivity(p.exits,p.at);
  panel.scrollTop=0;
  back.onclick=()=>{
    set("panelTitle",el("chartTitle").textContent);
    body.replaceChildren(...table);
    panel.scrollTop=before;
    from.focus({preventScroll:true});
  };
  back.focus({preventScroll:true});
}
function inspectKernel(v) {
  const exit = ["活动出口",exitTitle(v.active)];
  detail(privatePage ? [exit] : [["内核",v.version ?? "不可用"],["模式",v.mode ?? "未知"],exit,["公网 IP","未探测"]]);
  if (v.active) inspectActivity(v.active,v.at);
  if (privatePage) return;
  body.append(node("h3","节点来源"));
  detail(v.providers?.length ? v.providers.map((n,i)=>["来源 "+(i+1),n === null ? "未知" : n+" 个节点"]) :
    [["来源数量",v.providers ? "0" : "未知"]]);
  body.append(node("h3","策略组"));
  detail(v.groups?.length ? v.groups.map((g,i)=>["组 "+(i+1)+"　"+g.kind,g.members+" 个成员　/　"+g.choice]) :
    [["策略组数",v.groups ? "0" : "未知"]]);
  note("序号只在本次采样中有效。组内选择可能指向另一组。重名或缺少来源时保留未知。");
}

function showPanel(name,refresh=false) {
  if (privatePage && !["details","series","about"].includes(name)) return;
  // A queued close event can arrive after the next dialog has started reading.
  if (!refresh && el("once").disabled) generation++;
  const v=current ?? empty, d=v.device;
  const before=panel.scrollTop;
  panel.dataset.view=name;
  el("fileButtons").hidden = name!=="open";
  body.replaceChildren();
  if (name==="open") {
    set("panelTitle","打开本地采样");
    note("选择华硕网络地图或 RoutePanel snapshot 生成的 JSONL 文件。每轮采样请新建文件，每个文件最多 30 行、8 MiB。文件只在此页读取。");
    note("只接受脱敏采样。请勿选择订阅、管理备份或原始配置。");
    el("follow").hidden = typeof window.showOpenFilePicker!=="function";
    if (!el("follow").hidden) note("跟随模式每 2 秒读取已换行的完整记录。离开页面时暂停，停止跟随后保留最后一帧。");
  } else if (name==="details") {
    set("panelTitle",d ? "设备详情" : (onRouter || v.active!==undefined) ? "连接与来源" : "策略与来源");
    if (d) inspectDevice(d);
    else inspectKernel(v);
  } else if (name==="series") {
    set("panelTitle",el("chartTitle").textContent);
    note(d ? "来自华硕网络地图。设备收发量包含管理流量，无法据此判断代理带宽。" : "仅统计 Mihomo 内核流量。换算使用十进制的兆比特每秒。");
    if (!d && !privatePage) detail([["累计下载",v.last.downTotal == null ? "未知" : amount(v.last.downTotal)+" B"],
                    ["累计上传",v.last.upTotal == null ? "未知" : amount(v.last.upTotal)+" B"]]);
    if (v.points.length) {
      const table=node("table");
      const tr=node("tr");
      const history=!onRouter && v.points.some(p=>p.exits);
      if (history && handle) note("停止跟随后，可按时间回看出口。");
      for (const s of ["本机时间",el("rx").textContent,el("tx").textContent]) tr.append(node("th",s));
      if (history && !handle) tr.append(node("th","出口"));
      table.append(tr);
      note("单位为 "+el("unit").textContent+"。空值用横线表示。");
      for (const p of v.points.slice().reverse()) {
        const row=node("tr");
        for (const s of [local(p.at),displayRate(p.down),displayRate(p.up)]) row.append(node("td",s));
        if (history && !handle) {
          const cell=node("td",p.exits ? null : "—");
          if (p.exits) {
            const button=node("button","回看","link");
            button.setAttribute("aria-label","回看 "+local(p.at)+" 的出口");
            button.onclick=()=>inspectPast(p,button);
            cell.append(button);
          }
          row.append(cell);
        }
        table.append(row);
      }
      body.append(table);
    } else note("没有取得可显示的流量样本。");
  } else if (name==="checks") {
    set("panelTitle","分流与隐私");
    detail([["规则集",v.rules ? v.rules.sets+" 组" : "未取得"],
      ["规则集条目总数",v.rules ? amount(v.rules.entries) : "未取得"],
      ["活动出口",exitTitle(v.active)],["公网 IP","未探测"],["DNS 泄漏","未检测"],["WebRTC 公网地址","未检测"]]);
    if (d?.terminal) {
      const t=d.terminal;
      body.append(node("h3","终端反馈"));
      detail([["反馈时间",local(t.at,true)],["国内网站",t.domestic?"可访问":"未能打开"],
        ["海外网站",t.overseas?"可访问":"未能打开"]]);
    }
    note("网站可以打开，仍需分别核对实际分流和终端隐私。这里不发起测速或泄漏检测。");
  } else if (privatePage) {
    set("panelTitle","采样说明");
    note("每次读取都要核对私网账号和查看凭证。离开页面时暂停更新，不探测公网地址。");
    note("只显示内核上下行速率和活动连接。来源按本轮连续读取中首次出现的顺序编号。");
  } else {
    set("panelTitle","采样说明");
    detail([["来源",d ? "华硕远程页面" : "RoutePanel 只读适配器"],["窗口读数",v.points.length],
      ["时间基准","本机显示时间"],["读取方式",onRouter ? "软件中心 · 按需采样" : handle ? "跟随本地文件" : "只读快照"]]);
    if (onRouter && v.usage) {
      detail([["采样进程峰值 RSS",(v.usage.rss/1024).toFixed(2)+" MiB"],["采样进程 CPU 用时",(v.usage.cpu/1000).toFixed(2)+" ms"]]);
      note("统计到本轮内核读取结束，未计入 MC2 和系统其他进程。");
    }
    note(d ? "流量和资源来自华硕网络地图。" + (d.plugin ? "内核状态来自另一个时间点的 MC2 页面。" : "当前文件无法判断内核状态。") + "打开本页不会重新访问路由器。" :
      "瞬时速率与累计字节分别显示。计数回退或长时间失联后重新记录。历史快照无法证明当前运行情况。");
    note(onRouter ? "本页仅访问当前路由器的管理接口。每两秒更新一次，离开页面暂停。不保存访问目标，不主动探测公网地址。" :
      "本页不联网，不保存浏览记录或订阅，也不提供切换节点和修改设置的操作。");
  }
  if (!refresh) panel.showModal();
  panel.scrollTop=refresh ? before : 0;
}
for (const button of document.querySelectorAll("[data-open]")) button.onclick=()=>showPanel(button.dataset.open);
el("close").onclick=()=>panel.close();
panel.addEventListener("close",()=>{
  if (!panel.open && panel.dataset.view==="series") body.replaceChildren();
});
panel.onclick=e=>{
  if (e.target!==panel) return;
  const r=panel.getBoundingClientRect();
  if (e.clientX<r.left || e.clientX>r.right || e.clientY<r.top || e.clientY>r.bottom) panel.close();
};

function notice(text = "") {
  if (text === el("notice").textContent) return;
  set("notice",text);
  el("notice").hidden = !text;
  panelNotice.replaceChildren(...(text ? [node("p",text)] : []));
}
function stopFollowing() {
  generation++;
  clearTimeout(timer);
  handle=null;
}
function fail(error) {
  const prefix = handle ? "跟随已停止。" : "";
  stopFollowing();
  const reason = error === sampleLimitError ? sampleLimitError.message : "未能读取采样。请检查文件格式、大小和读取权限，修复后重新选择文件。";
  notice(prefix + reason + "页面保留上次成功打开的内容。");
  render();
}

function canPoll(id) {
  if (!handle || id!==generation) return false;
  if (document.hidden) refreshBadge();
  return !document.hidden;
}
async function poll(id) {
  if (!canPoll(id)) return;
  try {
    const next=await readLocal(await handle.getFile(),true);
    if (!canPoll(id)) return;
    current=next;
    render();
    timer=setTimeout(()=>poll(id),2000);
  } catch (error) {
    if (canPoll(id)) fail(error);
  }
}

el("once").onclick=()=>el("file").click();
el("file").onchange=async e=>{
  const file=e.target.files[0];
  e.target.value="";
  if (!file) return;
  const wasFollowing=!!handle;
  stopFollowing();
  if (wasFollowing) render();
  const id=generation;
  el("once").disabled=el("follow").disabled=true;
  try {
    const next=await readLocal(file,false);
    if (id!==generation || !panel.open) return;
    current=next;
    notice();
    render();
  } catch (error) {
    if (id===generation && panel.open) {
      fail(error);
      panel.close();
    }
  } finally {
    el("once").disabled=el("follow").disabled=false;
    if (id===generation) panel.close();
  }
};
el("follow").onclick=async()=>{
  const id=generation;
  try {
    const [selected]=await window.showOpenFilePicker({multiple:false});
    if (id!==generation) return;
    panel.close();
    stopFollowing();
    handle=selected;
    notice();
    poll(generation);
  } catch(e) {
    if (e.name!=="AbortError" && id===generation) {
      panel.close();
      fail();
    }
  }
};
el("stop").onclick=()=>{ stopFollowing(); render(); };
el("back").onclick=()=>{ stopFollowing(); current=original; notice(); render(); };
document.addEventListener("visibilitychange",()=>{
  if (!handle) return;
  generation++;
  clearTimeout(timer);
  refreshBadge();
  if (!document.hidden) poll(generation);
});
window.addEventListener("pagehide",stopFollowing);
window.addEventListener("pageshow",e=>{ if (e.persisted) render(); });
new ResizeObserver(draw).observe(el("plot"));
render();
