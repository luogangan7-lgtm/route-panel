// Only live views include this script. The server selects the transport.
(() => {
  const button = el("choose"), picker = el("file");
  const tailnet = raw.tailnet === true;
  let viewer, selection = 0;
  if (!tailnet) {
    const back = node("a","返回软件中心");
    back.href = "/Module_Softcenter.asp";
    document.querySelector("nav").append(back);
  }
  let paused = false, run = 0, request, next, expiry, delay = 2000;
  const frames = [];
  const sources = new Map();

  function clearFrame() {
    frames.length = 0;
    sources.clear();
    current = null;
    render();
  }
  function halt() {
    run++;
    clearTimeout(next);
    clearTimeout(expiry);
    request?.abort();
    request = null;
  }
  function stop(label, why) {
    halt();
    paused = true;
    clearFrame();
    button.textContent = "继续更新";
    status("badge",label,"warn");
    notice(why);
  }
  function lock(label="等待授权", why="请选择本机的 RoutePanel 查看凭证。仅在本页使用，私钥不会上传。") {
    selection++;
    viewer = null;
    picker.value = "";
    stop(label,why);
    button.textContent = "选择查看凭证";
  }
  function resume() {
    if (!viewer) return;
    halt();
    clearFrame();
    if (paused || document.hidden) {
      status("badge","已暂停");
      return;
    }
    notice();
    status("badge","正在读取");
    pollController(run);
  }

  function loginPage(text) {
    return /<(html|body|title|h1)>\s*(?:log ?in|登录)\s*<\/\1>/i.test(text);
  }

  // The firmware can return an HTML login form with HTTP 200. Require this
  // build's protected page, not a public catalogue response, before signing.
  // Only an explicit login page is "login"; other HTML is not treated as passed.
  async function signedIn(signal) {
    const r = await fetch("/Module_routepanel.asp", {
      credentials: "same-origin", redirect: "error", cache:"no-store", signal, headers:{Range:"bytes=0-511"}
    });
    if (!r.ok || !r.body) return "unconfirmed";
    const tag = document.querySelector('meta[http-equiv="Content-Security-Policy"]').content;
    const reader = r.body.getReader(), decoder = new TextDecoder();
    let start = "", left = 512;
    try {
      while (left>0) {
        const {value,done} = await reader.read();
        if (done) break;
        start += decoder.decode(value.subarray(0,left),{stream:true});
        left -= value.length;
        if (start.includes(tag)) return "ok";
      }
    } finally { await reader.cancel(); }
    return loginPage(start) ? "login" : "unconfirmed";
  }

  async function rpc(signal, grant) {
    const id = crypto.getRandomValues(new Uint32Array(1))[0] % 90000000 + 10000000;
    const sec = String(Math.floor(Date.now()/1000));
    const message = grant ? "RoutePanel.v2.sample."+id+"."+sec+"."+grant : "RoutePanel.v2.prepare."+id+"."+sec;
    const payload = new TextEncoder().encode(message);
    const signed = await crypto.subtle.sign("Ed25519",viewer,payload);
    const proof = Array.from(new Uint8Array(signed),x=>x.toString(16).padStart(2,"0")).join("");
    signal.throwIfAborted();
    const r = await fetch("/_api/", {
      method:"POST", credentials: "same-origin", redirect: "error", cache:"no-store", signal,
      headers:{"Content-Type":"application/json"},
      body:JSON.stringify({id,method:"routepanel_read.sh",params:[grant ? "sample" : "prepare",sec,proof],fields:{}})
    });
    if (r.status===401 || r.status===403) return "denied";
    check(r.ok && r.body);
    const text = await boundedText(r,48*1024);
    if (text.trimStart().startsWith("<")) return loginPage(text) ? "login" : "unconfirmed";
    const data = JSON.parse(text);
    check(!data.error && (data.id == null || String(data.id)===String(id)));
    check(typeof data.result==="string" && data.result.startsWith("rp1."));
    return data.result.slice(4);
  }

  async function boundedText(r,limit) {
    const reader = r.body.getReader(), decoder = new TextDecoder();
    let text="", size=0;
    for (;;) {
      const {value,done} = await reader.read();
      if (done) break;
      size += value.byteLength;
      if (size > limit) { await reader.cancel(); throw new Error(); }
      text += decoder.decode(value,{stream:true});
    }
    return text+decoder.decode();
  }

  async function privateRead(signal) {
    const options = {method:"POST",mode:"same-origin",credentials:"omit",redirect:"error",cache:"no-store",signal};
    const challenge = await fetch("/challenge",options);
    if (challenge.status===403) return "denied";
    check(challenge.status===200 && challenge.body);
    const nonce = await boundedText(challenge,64);
    check(/^[0-9a-f]{64}$/.test(nonce));
    const data = new TextEncoder().encode("RoutePanel.tailnet.v1.read\n"+location.origin+"\n"+nonce);
    const signed = await crypto.subtle.sign("Ed25519",viewer,data);
    signal.throwIfAborted();
    const body = nonce + Array.from(new Uint8Array(signed),x=>x.toString(16).padStart(2,"0")).join("");
    const response = await fetch("/sample",{...options,headers:{"Content-Type":"text/plain"},body});
    if (response.status===401) return "viewer";
    if (response.status===403) return "denied";
    check(response.status===200 && response.body);
    const text = await boundedText(response,48*1024);
    check(text.startsWith("rp1."));
    return text.slice(4);
  }

  function privateView(f) {
    const at = integer(f.evidenceAtMs);
    check(Object.keys(f).every(k=>["bootId","evidenceAtMs","activeExits","kernelTraffic","limited"].includes(k)));
    check(f.activeExits !== undefined && f.kernelTraffic !== undefined && (f.limited === undefined || f.limited === true));
    const continuous = current?.boot === f.bootId && at > current.at && !stale(current.at,at);
    if (!continuous) sources.clear();
    const points = continuous ? current.points.filter(p=>at-p.at<60000).slice(-29) : [];
    const last = rates(at,f.kernelTraffic);
    points.push(last);
    const active = activeView(f.activeExits,id=>{
      check(typeof id === "string" && /^[a-f0-9]{24}$/.test(id));
      if (!sources.has(id)) {
        check(sources.size < 4096);
        sources.set(id,sources.size+1);
      }
      return sources.get(id);
    });
    return {at,points,last,active};
  }

  async function reply(signal) {
    if (tailnet) return privateRead(signal);
    const pageState = await signedIn(signal);
    if (pageState !== "ok") return pageState;
    const prepared = await rpc(signal,null);
    if (["viewer","denied","login","locked","unconfirmed"].includes(prepared)) return prepared;
    check(prepared==="ready");
    const r = await fetch("/user/routepanel-check.asp", {
      credentials: "same-origin", redirect: "error", cache:"no-store", signal
    });
    check(r.ok && r.body);
    const page = await boundedText(r,512);
    if (page.trimStart().startsWith("<") && loginPage(page)) return "login";
    check(/^rp2\.\d{10}\.[0-9a-f]{32}\n(?:rp2\.\d{10}\.[0-9a-f]{32}\n)?$/.test(page));
    return rpc(signal,page.slice(0,47));
  }

  async function pollController(id) {
    if (id!==run || paused || document.hidden) return;
    const ctl = new AbortController();
    request = ctl;
    const timeout = setTimeout(()=>ctl.abort(),5500);
    try {
      const message = await reply(ctl.signal);
      if (id!==run || document.hidden) return;
      if (message==="locked") return lock("读取已锁定","当前版本未开放内核读数。无需重新登录或更换查看凭证。");
      if (message==="login") return lock("需登录","请在华硕后台重新登录，再打开 RoutePanel。");
      if (message==="unconfirmed") return lock("授权未确认","已停止读取。请检查后台连接后重新选择查看凭证。");
      if (message==="viewer") return lock("查看凭证未通过",tailnet ? "请核对并重新选择本机的查看凭证。" : "请核对所选凭证及路由器与浏览器的时间。");
      if (message==="denied") return lock("读取被拒绝",tailnet ? "请确认当前私网账号和内核授权。已停止读取。" : "请检查后台会话和内核读取授权。不会自动重试。");
      const endRead = tailnet ? lock : stop;
      if (message==="version") return endRead("版本不匹配","仅支持已核对的 Mihomo v1.19.35。");
      if (message==="limit") return endRead("读数超限","本次摘要超出设备返回上限。");
      if (message==="busy") {
        status("badge","等待读数");
      } else if (message==="offline") {
        clearTimeout(expiry);
        clearFrame();
        delay = Math.min(delay*2,30000);
        status("badge","读取中断","warn");
        notice("暂时无法读取内核，将在 "+delay/1000+" 秒后重试。请检查内核运行状态。");
      } else {
        const line = atob(message), f = JSON.parse(line);
        check(typeof f.bootId==="string" && /^[0-9a-f]{24}$/.test(f.bootId));
        if (!tailnet) check(f.source==="mihomo" && observed(f.controllerVersion)==="v1.19.35");
        if (stale(f.evidenceAtMs, Date.now())) return endRead("读数已过期","请核对路由器与浏览器时间后继续更新。");
        // Each signed private read is independent, even if the clock repeats.
        if (tailnet || current?.at!==f.evidenceAtMs || current?.boot!==f.bootId) {
          if (tailnet) {
            current = privateView(f);
          } else {
            frames.push(line);
            if (frames.length>30) frames.shift();
            current = parseSamples(frames.join("\n"));
            if (f.collector) current.usage = {rss: integer(f.collector.peakRSSKiB), cpu: integer(f.collector.cpuUs)};
          }
          current.boot = f.bootId;
          render();
        }
        const limited = tailnet ? f.limited === true : [f.activeExits, f.proxyProviders, f.groups].some(v=>v?.reason==="too_large");
        const full = current.last.down!=null && current.active!=null && !limited;
        status("badge",full ? "实时更新" : "部分读数",full ? "good" : "warn");
        notice(limited ? "部分明细超过设备上限。速率和其他可用读数单独显示。" :
          full ? "" : "部分内核读数不可用。缺失值保留为空。");
        delay = full || limited && current.last.down!=null ? 2000 : Math.min(delay*2,30000);
        clearTimeout(expiry);
        expiry = setTimeout(()=>{
          clearFrame();
          status("badge","读数已过期","warn");
        }, Math.max(1,6001+f.evidenceAtMs-Date.now()));
      }
    } catch {
      if (id!==run || document.hidden) return;
      return lock("授权未确认",tailnet ? "请检查私网连接，恢复后重新选择查看凭证。" : "已停止读取。请检查后台连接后重新选择查看凭证。");
    } finally {
      clearTimeout(timeout);
      if (request===ctl) request=null;
    }
    if (id===run && !document.hidden) next = setTimeout(()=>pollController(id),delay);
  }

  if (location.protocol!=="https:" || location.pathname!==(tailnet ? "/" : "/Module_routepanel.asp") ||
      location.search || location.username || location.password || window!==window.top) {
    button.hidden = true;
    status("badge","未连接","warn");
    notice(tailnet ? "请从已授权的 HTTPS 私网入口打开 RoutePanel。" : "请从已登录的华硕 HTTPS 软件中心打开 RoutePanel。");
    return;
  }
  picker.accept = ".rpkey";
  picker.onchange = async () => {
    const file = picker.files[0], id = ++selection;
    picker.value = "";
    if (!file) return;
    try {
      check(file.size===48 && file.name.endsWith(".rpkey"));
      const bytes = new Uint8Array(await file.arrayBuffer());
      let key;
      try { key = await crypto.subtle.importKey("pkcs8",bytes,"Ed25519",false,["sign"]); }
      finally { bytes.fill(0); }
      if (id!==selection) return;
      viewer = key;
      paused = false;
      delay = 2000;
      button.textContent = "暂停更新";
      resume();
    } catch (e) {
      if (id===selection) lock("无法读取凭证",e.name==="NotSupportedError" ? "请使用支持 Ed25519 的浏览器。" : "请选择本机的 routepanel.rpkey 文件。");
    }
  };
  button.onclick = () => {
    if (!viewer) return picker.click();
    paused = !paused;
    button.textContent = paused ? "继续更新" : "暂停更新";
    delay = 2000;
    notice();
    resume();
  };
  document.addEventListener("visibilitychange",resume);
  window.addEventListener("pagehide",()=>lock());
  lock();
})();
