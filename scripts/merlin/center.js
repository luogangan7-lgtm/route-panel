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
    source_failed:"无法读取订阅或配置。请检查地址、网络和内容格式。当前配置没有更换。",
    feed_address:"订阅地址或指向不受支持。请检查地址格式、公网域名或 IPv4、端口和路径。当前配置没有更换。",
    feed_connect:"无法连接订阅服务或解析域名。请检查路由器网络后重试。当前配置没有更换。",
    feed_certificate:"订阅服务的 HTTPS 证书未通过校验。请检查服务商证书或改用受信任的 HTTPS 地址。当前配置没有更换。",
    feed_redirect:"订阅服务返回了跳转，路由器没有跟随。请改用跳转后的最终订阅地址。当前配置没有更换。",
    feed_denied:"订阅服务拒绝了本次读取。请检查订阅是否仍然有效，或联系服务商核对访问权限。当前配置没有更换。",
    feed_status:"订阅服务返回了非预期状态。请稍后重试，或核对订阅地址是否仍然有效。当前配置没有更换。",
    feed_size:"订阅内容超过 256 KiB 上限。请精简节点或更换订阅。当前配置没有更换。",
    feed_incomplete:"订阅响应不完整或校验不一致。请稍后重试，并避免在传输中断时切换。当前配置没有更换。",
    feed_encoding:"订阅响应的压缩编码不受支持或内容已损坏。请检查订阅服务返回的格式。当前配置没有更换。",
    feed_usage:"订阅服务返回的用量或到期信息无法识别。请稍后重试或联系服务商。当前配置没有更换。",
    feed_expired:"订阅已过期。请续订或更换订阅，并检查路由器时间后重试。当前配置没有更换。",
    feed_format:"订阅正文无法识别为节点配置。请确认返回 Clash/Mihomo YAML、Base64 或受支持的节点列表。当前配置没有更换。",
    feed_nodes:"订阅中没有当前支持的节点。请检查节点类型和传输参数，或更换订阅。当前配置没有更换。",
    engine_failed:"内核准备失败。请检查路由器可用内存和下载连接，稍后重试。",
    node_failed:"无法解析所选节点，请尝试其他节点。", unsupported:"当前节点参数暂不支持，请选其他节点。",
    check_failed:"内核未通过配置校验，请更换节点。", expired:"预览已过期，请重新预览。",
    restored:"新配置未生效，已恢复上一个版本。", canceled:"已放弃本次预览。",
    unchanged:"该节点与正在使用的配置相同，未保存更改。可以选择其他节点。",
    start_first:"请先启动已保存的代理，再预览更新。", save_failed:"订阅未保存，请检查路由器存储。",
    conflict:"状态已变化，请重新核对。", exited:"代理进程已退出，请先停止服务再启动。",
    recovered:"已恢复读回的版本。", busy:"已有操作正在进行，请重新核对状态。", unknown:"结果未确认。请重新核对状态，避免重复提交。"
  };
  function note(text, kind = "") {
    el("note").textContent = text || "";
    el("note").className = kind;
    el("note").hidden = !text;
  }
  function show(id, title, intro) {
    screen = id;
    for (const name of ["enroll","overview","edit","review","recovery"]) el(name).hidden = id !== name;
    nav.hidden = !state?.Known || !!state?.Preview || !!waiting;
    for (const b of ["home","subs"]) {
      if (b === (id === "overview" ? "home" : "subs")) el(b).setAttribute("aria-current","page");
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
    el("source").textContent = sourceName(state);
    el("details").textContent = state.Revision ? state.Count+" 个候选 · "+node(state.Selected,state.Protocol) : "";
    el("refresh").disabled = el("preview").disabled = !!state.Revision && !state.Running;
    if (el("preview").disabled) note(messages.start_first,"warn");
  }
  function overview() {
    show("overview","网络总览","查看路由器本机代理的运行状态和当前出口。");
    el("live").textContent = state.Running ? "运行中" : "已停止";
    el("local").textContent = state.Running ? "127.0.0.1 · 28741　仅路由器本机可用" : "未开启转发，家庭终端保持原有网络设置。";
    el("saved").textContent = state.Revision ? sourceName(state)+" · 版本 "+state.Revision : "未添加";
    el("method").textContent = state.Revision ? method(state) : "未设置";
    el("active").textContent = state.Revision ? node(state.Selected,state.Protocol) : "未选择";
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
    if (waiting && waiting !== v.Operation) return uncertain(messages[v.Code]);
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
    if (!v.Known) return uncertain(messages[v.Code]);
    state = v;
    el("read").hidden = false;
    badge(v.Running ? "本机代理运行中" : "已配对",true);
    note(messages[v.Code],["preview","canceled","started","applied","stopped","recovered"].includes(v.Code) ? "" : "warn");
    if (v.Preview) review(v.Preview);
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
        if (action==="import" && data.length>step && typeof CompressionStream==="function") {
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
  el("rollback").onclick = () => run("rollback");
  el("home").onclick = el("back").onclick = () => { note(""); overview(); };
  el("subs").onclick = el("manage").onclick = () => { note(""); edit(); };
  el("toggle").onclick = () => state.Ready ? run("stop") : state.Revision ? run("start") : edit();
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
  function pause() {
    clearTimeout(timer);
    active?.abort();
    clearInput();
    if (screen !== "enroll") uncertain("已暂停读取。请重新核对当前状态。");
  }
  addEventListener("pagehide",pause);
  document.addEventListener("visibilitychange",() => {
    if (document.hidden) pause();
    else if (!active && !screen) run("status");
  });
  run("status");
})();
