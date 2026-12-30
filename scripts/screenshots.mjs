// Opens every page of the panel in headless Chrome, at two widths, and saves pictures.
// Fails on script errors, failed requests and pages wider than the screen.
// Usage: node scripts/screenshots.mjs <address> <password> <folder>
import { spawn } from "node:child_process";
import { mkdirSync, mkdtempSync, rmSync, writeFileSync } from "node:fs";
import { createHmac } from "node:crypto";
import { tmpdir } from "node:os";
import { join } from "node:path";

const [base, password, out] = process.argv.slice(2);
const pages = ["", "devices", "usage", "activity", "tools", "internet", "limits", "interfaces", "networks", "start", "dns", "vpn", "firewall", "connect", "settings"];
const profile = mkdtempSync(join(tmpdir(), "panel-"));
mkdirSync(out, { recursive: true });
const chrome = spawn(process.env.CHROME ?? "google-chrome", ["--headless=new", "--no-sandbox", "--disable-gpu", "--disable-dev-shm-usage",
  "--no-first-run", "--hide-scrollbars", "--remote-debugging-port=0", `--user-data-dir=${profile}`, "about:blank"], { stdio: ["ignore", "ignore", "pipe"] });
const wait = (ms) => new Promise((r) => setTimeout(r, ms));
const url = await new Promise((ok, no) => {
  let s = "";
  chrome.stderr.on("data", (d) => { s += d; const m = /ws:\/\/\S+/.exec(s); if (m) ok(m[0]); });
  setTimeout(() => no(new Error("Chrome does not start: " + s)), 15000).unref();
});
const { host } = new URL(url);
const tab = (await (await fetch(`http://${host}/json/list`)).json()).find((t) => t.type === "page");
const ws = new WebSocket(tab.webSocketDebuggerUrl);
await new Promise((r) => (ws.onopen = r));
let id = 0, page = "login";
const open = new Map(), problems = [];
ws.onmessage = ({ data }) => {
  const m = JSON.parse(data);
  if (m.id) return open.get(m.id)?.(m.result);
  const p = m.params;
  if (m.method === "Runtime.exceptionThrown") problems.push(`${page}: ${p.exceptionDetails.exception?.description ?? p.exceptionDetails.text}`);
  if (m.method === "Runtime.consoleAPICalled" && p.type === "error") problems.push(`${page}: ${p.args.map((a) => a.value ?? a.description).join(" ")}`);
  if (m.method === "Network.responseReceived" && p.response.status >= 400 && !(page === "authenticator" && p.response.status === 401)) // signed out on purpose
    problems.push(`${page}: ${p.response.status} ${p.response.url}`);
};
const send = (method, params = {}) => new Promise((r) => { open.set(++id, r); ws.send(JSON.stringify({ id, method, params })); });
const run = async (expression) => (await send("Runtime.evaluate", { expression, awaitPromise: true, returnByValue: true })).result?.value;
const press = (text) => run(`[...document.querySelectorAll("button, a")].find((b) => b.textContent.trim() === ${JSON.stringify(text)})?.click()`);
const type = async (label, text) => {
  await run(`[...document.querySelectorAll("label")].find((l) => l.textContent.trim().startsWith(${JSON.stringify(label)}))?.control.focus()`);
  await send("Input.insertText", { text });
};
const picture = async (name) => writeFileSync(join(out, `${name}.png`), Buffer.from((await send("Page.captureScreenshot", { format: "png" })).data, "base64"));
for (const d of ["Page", "Runtime", "Network"]) await send(`${d}.enable`);
await send("Page.navigate", { url: base });
await wait(2000);
await run(`document.querySelector("input[type=password]").focus()`);
await send("Input.insertText", { text: password });
await run(`document.querySelector("form button[type=submit]").click()`);
await wait(2500);
for (const [name, width] of [["wide", 1280], ["phone", 390], ["dark", 1280]]) {
  await send("Emulation.setEmulatedMedia", { features: [{ name: "prefers-color-scheme", value: name === "dark" ? "dark" : "light" }] });
  await send("Emulation.setDeviceMetricsOverride", { width, height: 900, deviceScaleFactor: 1, mobile: width < 600 });
  for (const p of pages) {
    page = `${name} ${p || "overview"}`;
    await send("Page.navigate", { url: `${base}/${p}` });
    await wait(1200);
    const size = await run(`({ over: document.documentElement.scrollWidth - innerWidth, tall: document.documentElement.scrollHeight, title: document.querySelector("h1")?.textContent ?? "", unnamed: [...document.querySelectorAll("button,input,select")].filter(e => !e.closest("[aria-hidden=true]") && !e.hidden && !(e.textContent.trim() || e.ariaLabel || e.labels?.length || e.getAttribute("aria-labelledby") || e.type === "hidden")).map(e => e.outerHTML.slice(0, 120)) })`);
    if (!size.title) problems.push(`${page}: empty page`);
    if (size.over > 0) problems.push(`${page}: ${size.over}px too wide`);
    for (const u of size.unnamed) problems.push(`${page}: control without a name ${u}`);
    const { data } = await send("Page.captureScreenshot", { format: "png", captureBeyondViewport: true, clip: { x: 0, y: 0, width, height: Math.min(size.tall, 4000), scale: 1 } });
    writeFileSync(join(out, `${page.replace(" ", "-")}.png`), Buffer.from(data, "base64"));
  }
}
// Add a VPN device the way a person does, up to its QR code.
page = "vpn-code";
await send("Emulation.setDeviceMetricsOverride", { width: 1280, height: 900, deviceScaleFactor: 1, mobile: false });
await send("Emulation.setEmulatedMedia", { features: [{ name: "prefers-color-scheme", value: "light" }] });
await send("Page.navigate", { url: `${base}/vpn` });
await wait(1500);
await run(`document.querySelector("input[placeholder='My phone']").focus()`);
await send("Input.insertText", { text: "New phone" });
await run(`[...document.querySelectorAll("button")].find((b) => b.textContent === "Add device").click()`);
await wait(1200);
if (!(await run(`!!document.querySelector("[role=img] svg")`))) problems.push("vpn-code: no QR code");
await picture("vpn-code");
// What a device is connected to.
page = "device";
await send("Page.navigate", { url: `${base}/devices` });
await wait(1500);
await run(`[...document.querySelectorAll("tbody tr")].find((r) => r.textContent.includes("Laptop"))?.querySelector("button").focus()`);
for (const key of ["Enter", "Enter"]) { // open the menu, choose its first entry
  await send("Input.dispatchKeyEvent", { type: "keyDown", key, code: key, windowsVirtualKeyCode: 13, text: "\r" });
  await send("Input.dispatchKeyEvent", { type: "keyUp", key, code: key, windowsVirtualKeyCode: 13 });
  await wait(700);
}
await wait(1000);
if (!(await run(`!!document.querySelector("[aria-label='Connections now']")`))) problems.push("device: no connections in the sheet");
await picture("device");
// Protect the account with an authenticator app, sign out, and get in again.
page = "authenticator";
const code = (secret, step) => {
  const bits = [...secret].map((c) => "ABCDEFGHIJKLMNOPQRSTUVWXYZ234567".indexOf(c).toString(2).padStart(5, "0")).join("");
  const n = Buffer.alloc(8);
  n.writeBigUInt64BE(BigInt(Math.floor(Date.now() / 30000) + step));
  const h = createHmac("sha1", Buffer.from(bits.match(/.{8}/g).map((b) => parseInt(b, 2)))).update(n).digest();
  return String((h.readUInt32BE(h[19] & 15) & 0x7fffffff) % 1e6).padStart(6, "0");
};
await send("Page.navigate", { url: `${base}/settings` });
await wait(1500);
await press("Set up an authenticator app");
await wait(800);
const secret = await run(`[...document.querySelectorAll(".figures")].map((e) => e.textContent).find((t) => /^[A-Z2-7]{32}$/.test(t))`);
await type("Code from your", code(secret, 0));
await press("Switch on");
await wait(800);
await press("Sign out");
await wait(1500);
await type("Password", password);
await press("Sign in");
await wait(1500);
if (!(await run(`document.body.textContent.includes("Code from your authenticator app")`))) problems.push("authenticator: no code asked");
await picture("authenticator");
await type("Code from your", code(secret, 1)); // the code before was used already
await press("Sign in");
await wait(2000);
if (!(await run(`document.body.textContent.includes("Overview")`))) problems.push("authenticator: cannot sign in again");
ws.close(); chrome.kill(); await wait(500);
rmSync(profile, { recursive: true, force: true, maxRetries: 3 });
for (const p of new Set(problems)) console.log("PROBLEM", p);
console.log(`${pages.length * 3} pictures in ${out}, ${new Set(problems).size} problems`);
process.exit(problems.length ? 1 : 0);
