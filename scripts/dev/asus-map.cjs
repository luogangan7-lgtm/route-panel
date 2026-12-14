// Manual Mac-side reader. Only reads the visible network map in the selected Orca tab.
const {execFile} = require("node:child_process");
const {promisify} = require("node:util");
const {setTimeout: wait} = require("node:timers/promises");
const {mapSample} = require("../../internal/telemetry/adapters/dashboard/readings.js");
const cli = process.env.ORCA_CLI_COMMAND || "/Applications/Orca.app/Contents/Resources/bin/orca";

function visibleMap() {
  const frame = document.getElementById("statusframe");
  if (!frame?.offsetWidth || frame.contentWindow.location.origin !== location.origin ||
      !frame.contentWindow.location.pathname.endsWith("/router_status.asp")) return null;
  const read = (doc, id) => {
    const e = doc.getElementById(id);
    return e?.offsetWidth && e.offsetHeight ? e.innerText.trim() : "";
  };
  const model = read(document, "modelName_top"), firmware = read(document, "firmver");
  if (model !== "RT-AX82U" || firmware !== "3004.388.10_2") return null;
  const number = (id, pattern) => {
    const text = read(frame.contentDocument, id);
    return pattern.test(text) ? parseFloat(text) : null;
  };
  const cpu = [0,1,2].map(i => number("cpu"+i+"_quantification", /^\d{1,3}%$/));
  const [used,free,total] = ["used","free","total"].map(k => number("ram_"+k+"_info", /^\d{1,4} MB$/));
  const [rx,tx] = ["rx","tx"].map(k => number(k+"_quantification", /^\d{1,9}(\.\d{1,3})? KB\/s$/));
  return {source:"asus-map", model, firmware, at:Date.now(), cpu, used, free, total, rx, tx};
}

async function orca(...args) {
  const {stdout} = await promisify(execFile)(cli, [...args,"--json"],
    {timeout:4500, maxBuffer:16384});
  const r = JSON.parse(stdout);
  if (!r.ok) throw new Error();
  return r.result;
}

async function main() {
  const host = process.env.ROUTEPANEL_ASUS_HOST;
  if (process.platform !== "darwin" || !cli.startsWith("/") || !host || !/^[a-z0-9.-]{1,253}$/.test(host)) throw new Error();
  const page = process.env.ROUTEPANEL_ASUS_PAGE || (await orca("tab","current")).tab.browserPageId;
  if (typeof page !== "string" || !/^[a-zA-Z0-9][a-zA-Z0-9_-]{1,80}$/.test(page)) throw new Error();
  const expected = "https://"+host+"/index.asp";
  const args = ["eval","--page",page,"--expect-url",expected,
    "--expression","("+visibleMap.toString()+")()"];
  for (let n = 0; n < 30; n++) {
    if (n) await wait(2000);
    const {result:value, checkedUrl, browserPageId} = await orca(...args);
    if (checkedUrl !== expected || browserPageId !== page) throw new Error();
    const sample = mapSample(typeof value === "string" ? JSON.parse(value) : value);
    process.stdout.write(JSON.stringify(sample)+"\n");
  }
}

main().catch(() => {
  console.error("采样已停止。请检查指定 Orca 标签页是否为已登录的受支持华硕网络地图。");
  process.exitCode = 1;
});
