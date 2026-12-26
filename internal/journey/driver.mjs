// The browser half of a journey. It reads what to do as JSON on stdin and prints one JSON
// line for each thing it finds; run.go starts it and words the result.
import { readFileSync } from "node:fs";
import { createRequire } from "node:module";
import { chromium } from "playwright-core";

const job = JSON.parse(readFileSync(0, "utf8"));
const axe = readFileSync(createRequire(import.meta.url).resolve("axe-core/axe.min.js"), "utf8");
const WAIT = 5000; // how long a step may take
const print = (o) => process.stdout.write(JSON.stringify(o) + "\n");
const sleep = (ms) => new Promise((r) => setTimeout(r, ms));
const isLocal = (u) => /^(localhost|127\.0\.0\.1|\[::1\])$/.test(new URL(u).hostname) || !/^https?:$/.test(new URL(u).protocol);
const pathOf = (u) => new URL(u).pathname;
const firstLine = (s) => String(s).split("\n")[0].trim();

// ---------- finding things by what a person reads ----------

// Whole words: "1 item" isn't in "11 items", and "1" isn't in "1,299".
const words = (s) => {
  const body = s.trim().replace(/[.*+?^${}()|[\]\\/]/g, "\\$&").replace(/\s+/g, "\\s+");
  return new RegExp(`(?<![\\p{L}\\p{N}]|\\p{N}[.,])${body}(?![\\p{L}\\p{N}]|[.,]\\p{N})`, "u");
};
const texts = (page, s) => page.getByText(words(s)).filter({ visible: true });
const pressable = ["button", "link", "checkbox", "radio", "tab", "switch", "menuitem", "option"];

function control(page, name) {
  return pressable.map((r) => page.getByRole(r, { name, exact: true })).reduce((a, b) => a.or(b)).filter({ visible: true });
}

function field(page, name, tags) {
  const by = [page.getByLabel(name, { exact: true }), page.getByPlaceholder(name, { exact: true })];
  for (const r of ["textbox", "searchbox", "spinbutton", "combobox"]) by.push(page.getByRole(r, { name, exact: true }));
  return page.locator(tags).and(by.reduce((a, b) => a.or(b))).filter({ visible: true }).first();
}

// around finds the card, row or section an element that shows Y belongs to. It never goes
// further out than that, so a card without the wanted button isn't given its neighbour's.
function around(el) {
  const text = (e) => e.innerText?.trim() ?? "";
  const item = el.closest("li,tr,article,figure,[role=listitem],[role=row],[role=article]");
  if (item) return item;
  const region = el.closest("section,aside,form,fieldset,dialog,nav,details,[role=group],[role=region],[role=dialog],[role=alertdialog],[role=form]");
  const kind = (e) => e.tagName + "." + e.getAttribute("class");
  for (let e = el; e.parentElement && e !== region && e !== document.body; e = e.parentElement) {
    // One of several alike, with more in it than Y: a card made of plain divs.
    if (text(e) !== text(el) && [...e.parentElement.children].some((o) => o !== e && kind(o) === kind(e))) return e;
  }
  if (region) return region;
  let e = el;
  while (e.parentElement && e !== document.body && text(e) === text(el)) e = e.parentElement;
  return e;
}

async function boxes(page, y) {
  const named = page.locator("section,aside,form,article,li,dialog,nav,[role]").and(page.getByLabel(y, { exact: true })).filter({ visible: true });
  const out = await named.elementHandles();
  for (const h of await texts(page, y).elementHandles()) out.push((await h.evaluateHandle(around)).asElement());
  return out.filter(Boolean);
}

// boxShows reports whether the text is visible inside the box, also when it is split over
// elements or a style changes its case.
const boxShows = (box, s) => box.evaluate((root, [source, flags]) => {
  const re = new RegExp(source, flags);
  if (re.test(root.innerText)) return true;
  const shown = [];
  const w = document.createTreeWalker(root, NodeFilter.SHOW_TEXT);
  for (let n; (n = w.nextNode()); ) if (n.parentElement.checkVisibility({ opacityProperty: true, visibilityProperty: true })) shown.push(n);
  return [root, ...root.querySelectorAll("*")].some((e) => re.test(shown.filter((n) => e.contains(n)).map((n) => n.data).join("")));
}, [words(s).source, "u"]);

const clip = (s, n) => (s = s.replace(/\s+/g, " ").trim(), s.length > n ? s.slice(0, n - 1) + "…" : s);

// until repeats a check until it gives nothing to complain about, or the time is up.
async function until(check) {
  const end = Date.now() + WAIT;
  for (;;) {
    let why;
    try { why = await check(); } catch (e) { why = firstLine(e.message); } // the page moved on meanwhile
    if (!why) return;
    if (Date.now() > end) throw new Error(why);
    await sleep(100);
  }
}

// within gives up on a page whose own script never ends: such a page answers nothing at all.
class Frozen extends Error {}
function within(ms, work) {
  let timer;
  const late = new Promise((_, no) => { timer = setTimeout(() => no(new Frozen("the page stopped responding")), ms); });
  work.catch(() => {}); // it may still fail after we gave up
  return Promise.race([work, late]).finally(() => clearTimeout(timer));
}

// ---------- the steps ----------

async function doStep(page, s) {
  switch (s.do) {
    case "open":
      await page.goto(job.base + s.a, { timeout: 30000 });
      // A page that is drawn on the server takes clicks only once its scripts run.
      return page.waitForLoadState("networkidle", { timeout: 2000 }).catch(() => {});
    case "reload":
      await page.reload({ timeout: 30000 });
      return page.waitForLoadState("networkidle", { timeout: 2000 }).catch(() => {});
    case "width":
      return page.setViewportSize({ width: Number(s.a), height: 780 });
    case "press":
      return page.keyboard.press(s.a);
    case "type": {
      const f = field(page, s.b, "input,textarea,[contenteditable]");
      const plain = await f.evaluate((e) => e.tagName !== "INPUT" || /^(text|search|email|tel|url|password)$/.test(e.type));
      await f.fill(plain ? "" : s.a);
      return plain && s.a ? f.pressSequentially(s.a) : undefined; // key by key, as a person does
    }
    case "choose":
      return field(page, s.b, "select").selectOption({ label: s.a });
    case "click":
      if (!s.in) return control(page, s.a).first().click();
      return clickIn(page, s);
    case "see":
      if (!s.in) return until(async () => (await texts(page, s.a).count()) ? "" : `not on the page after ${WAIT / 1000} s`);
      return until(async () => {
        const bs = await boxes(page, s.in);
        if (!bs.length) return `"${s.in}" is not on the page`;
        for (const b of bs) if (await boxShows(b, s.a)) return "";
        return `not there after ${WAIT / 1000} s; around "${s.in}" it reads: ${clip(await bs[0].innerText(), 120)}`;
      });
    case "don't see": {
      const gone = async () => {
        if (!s.in) return (await texts(page, s.a).count()) ? "it is on the page" : "";
        const bs = await boxes(page, s.in);
        if (!bs.length) return `"${s.in}" is not on the page`;
        for (const b of bs) if (await boxShows(b, s.a)) return "it is there";
        return "";
      };
      // What an action brings up may take a moment, so it has to stay away a little.
      return until(async () => (await gone()) || (await sleep(300), gone()));
    }
    case "empty": {
      const f = field(page, s.a, "input,textarea,[contenteditable]");
      return until(async () => {
        if (!(await f.count())) return "it is not on the page";
        const v = await f.evaluate((e) => e.value ?? e.innerText);
        return v === "" ? "" : `it still reads "${clip(v, 60)}"`;
      });
    }
    case "before":
      return until(async () => {
        const at = [];
        for (const t of [s.a, s.b]) {
          if (!(await texts(page, t).count())) return `"${t}" is not on the page`;
          at.push(await texts(page, t).first().boundingBox());
        }
        const [a, b] = at;
        if (!a || !b) return "it moved away";
        const sameRow = Math.min(a.y + a.height, b.y + b.height) - Math.max(a.y, b.y) > Math.min(a.height, b.height) / 2;
        return (sameRow ? a.x < b.x : a.y < b.y) ? "" : `"${s.b}" comes first`;
      });
  }
  throw new Error("this browser script doesn't know the step");
}

async function clickIn(page, s) {
  const role = pressable.map((r) => `role=${r}[name=${JSON.stringify(s.a)}]`);
  let target;
  await until(async () => {
    const bs = await boxes(page, s.in);
    if (!bs.length) return `"${s.in}" is not on the page`;
    for (const b of bs) {
      for (const r of role) {
        for (const h of await b.$$(r)) if (await h.isVisible()) return (target = h), "";
      }
    }
    return `no "${s.a}" in the card, row or section that shows "${s.in}"`;
  });
  return target.click();
}

// why words what stopped a step, in the page's terms.
async function why(page, s, e) {
  const m = String(e.message);
  const over = m.match(/(<[^>]*>)[^\n]* intercepts pointer events/);
  if (over) return `something lies over it: ${clip(over[1], 80)}`;
  if (/element is not enabled/.test(m)) return "it is disabled";
  if (/did not find some options/.test(m)) return `there is no option "${s.a}"`;
  if (/Timeout \d+ms exceeded/.test(m)) {
    if (s.do === "open" || s.do === "reload") return "the page didn't load in 30 s";
    const names = await page.evaluate((sel) => [...document.querySelectorAll(sel)].filter((e) => e.checkVisibility()).map((e) => (e.getAttribute("aria-label") || [...(e.labels?.[0]?.childNodes ?? [])].map((n) => n.data ?? "").join("").trim() || e.innerText || e.placeholder || "").trim()),
      s.do === "click" ? "button,a,[role=button],[role=tab]" : "input,select,textarea").catch(() => []);
    const list = [...new Set(names.filter(Boolean).map((n) => `"${clip(n, 30)}"`))].slice(0, 8);
    return `it isn't there or can't be used after ${WAIT / 1000} s${list.length ? `; the page has ${list.join(", ")}` : ""}`;
  }
  return firstLine(m.replace(/^\w+(\.\w+)*: /, ""));
}

// ---------- the page checks ----------

// layout runs in the page. cut: cut off by the right edge of the page, out of anyone's
// reach. notes: what may be meant that way.
function layout() {
  const W = document.documentElement.clientWidth, seen = [], notes = [], cut = [];
  const visible = (e) => e.checkVisibility({ opacityProperty: true, visibilityProperty: true });
  // What of a rectangle is left after every box around it that hides or scrolls its overflow.
  // The page itself is left out: what it hides at its right edge is what we look for.
  const clipped = (e, r) => {
    let [l, t, x, b] = [r.left, r.top, r.right, r.bottom];
    for (let p = e; p && p !== document.body && p !== document.documentElement; p = p.parentElement) {
      const c = getComputedStyle(p);
      if (c.overflowX !== "visible" || c.overflowY !== "visible") {
        const q = p.getBoundingClientRect();
        [l, t, x, b] = [Math.max(l, q.left), Math.max(t, q.top), Math.min(x, q.right), Math.min(b, q.bottom)];
      }
      if (c.position === "fixed") break;
    }
    return x - l > 2 && b - t > 2 ? { left: l, top: t, right: x, bottom: b, height: b - t } : null;
  };
  const say = (s) => s.replace(/\s+/g, " ").trim().slice(0, 30);
  const beyond = (r) => r.left < W - 2 && r.right > W + 2;
  const walk = document.createTreeWalker(document.body, NodeFilter.SHOW_TEXT);
  for (let n; (n = walk.nextNode()); ) {
    const e = n.parentElement;
    if (!n.data.trim() || !visible(e) || e.closest("option,script,style,svg,noscript")) continue;
    const c = getComputedStyle(e);
    if (/hidden|clip/.test(c.overflowX) && c.textOverflow !== "ellipsis" && e.clientWidth > 4 && e.scrollWidth - e.clientWidth > 2) notes.push(`text is cut off: "${say(n.data)}"`);
    const range = document.createRange();
    range.selectNodeContents(n);
    for (const raw of range.getClientRects()) {
      const r = clipped(e, raw);
      if (r) seen.push({ e, r, s: say(n.data) });
    }
  }
  for (const { r, s } of seen) if (beyond(r)) cut.push(`"${s}"`);
  for (const e of document.querySelectorAll("button,input:not([type=hidden]),select,textarea,a")) {
    const r = visible(e) && clipped(e, e.getBoundingClientRect());
    if (!r || !beyond(r)) continue;
    const label = [...(e.labels?.[0]?.childNodes ?? [])].map((n) => n.data ?? "").join("").trim(); // without the options of a select in it
    cut.push(`"${say(e.getAttribute("aria-label") || label || e.innerText || e.placeholder || e.tagName.toLowerCase())}"`);
  }
  const some = seen.slice(0, 1500); // every pair is compared
  for (let i = 0; i < some.length; i++) {
    for (let j = i + 1; j < some.length; j++) {
      const { e: a, r: p, s } = some[i], { e: b, r: q, s: t } = some[j];
      if (a === b || a.contains(b) || b.contains(a)) continue;
      const x = Math.min(p.right, q.right) - Math.max(p.left, q.left), y = Math.min(p.bottom, q.bottom) - Math.max(p.top, q.top);
      if (x > 3 && y > Math.min(p.height, q.height) * 0.3) notes.push(`texts overlap: "${s}" and "${t}"`);
    }
  }
  const edge = seen.filter(({ r }) => (r.left < 8 && r.right > 0) || (W - r.right < 4 && r.left < W && !beyond(r)));
  if (edge.length) notes.push(`text touches the screen edge: "${edge[0].s}"${edge.length > 1 ? ` and ${edge.length - 1} more` : ""}`);
  return { cut: [...new Set(cut)].slice(0, 4), notes: [...new Set(notes)].slice(0, 5) };
}

const nameRules = ["button-name", "link-name", "label", "select-name", "input-button-name", "aria-toggle-field-name"];

async function checkPage(page, fail, note) {
  // Half-faded text would be measured as pale.
  await page.evaluate(() => Promise.race([
    Promise.allSettled([document.fonts.ready, ...document.getAnimations().filter((a) => a.effect?.getTiming().iterations !== Infinity).map((a) => a.finished)]),
    new Promise((r) => setTimeout(r, 1000))]).then(() => {}));
  const wide = await page.evaluate(() => {
    const html = document.documentElement, over = (e) => getComputedStyle(e).overflowX;
    // A page that hides its overflow can't be scrolled there: what is lost is in found.cut.
    const hides = /hidden|clip/.test(over(html) === "visible" ? over(document.body) : over(html));
    return hides ? 0 : html.scrollWidth - html.clientWidth;
  });
  const found = await page.evaluate(layout);
  if (wide > 1) fail(`the page scrolls sideways by ${wide} px`);
  else if (found.cut.length) fail(`cut off at the right edge of the page: ${found.cut.join(", ")}`);
  found.notes.forEach((n) => note(n));
  await page.evaluate(axe);
  const { violations } = await page.evaluate((rules) => window.axe.run({ runOnly: rules, resultTypes: ["violations"] }), ["color-contrast", ...nameRules]);
  for (const v of violations) {
    if (v.id !== "color-contrast") {
      fail(`${v.nodes.length > 1 ? `${v.nodes.length} controls have` : "a control has"} no name a screen reader can say: ${clip(v.nodes[0].html, 80)}`);
      continue;
    }
    // Below 3:1 text is hard to read for anyone. Between that and the guideline it may be
    // meant, as on a greyed-out card, so it is the owner's to judge.
    const at = (n) => n.any[0]?.data?.contrastRatio ?? 0;
    for (const [bad, tell] of [[(n) => at(n) < 3, fail], [(n) => at(n) >= 3, note]]) {
      const ns = v.nodes.filter(bad).sort((a, b) => at(a) - at(b));
      if (ns.length) tell(`${tell === fail ? "text is too pale to read" : "text is paler than the guideline"} (${at(ns[0])}:1, guideline ${ns[0].any[0]?.data?.expectedContrastRatio}): ${clip(ns[0].html.replace(/<[^>]*>/g, " ") || ns[0].html, 40)}${ns.length > 1 ? ` and ${ns.length - 1} more` : ""}`);
    }
  }
}

// ---------- one pass at one width ----------

async function pass(browser, width) {
  const context = await browser.newContext({ viewport: { width, height: 780 }, reducedMotion: "reduce" });
  const said = new Set();
  const tell = (kind) => (text, step) => {
    if (said.has(kind + text)) return;
    said.add(kind + text);
    print({ kind, width, step, text });
  };
  const fail = tell("fail"), note = tell("note");
  // A journey stays on this machine: a link to another site isn't followed.
  await context.route((u) => !isLocal(u.href), (route) => {
    const r = route.request();
    if (r.isNavigationRequest() && !r.frame().parentFrame()) {
      note(`a step leads to ${new URL(r.url()).host}, which SHIP doesn't open`);
      return route.abort();
    }
    note(`the page uses files from ${new URL(r.url()).host}`);
    return route.continue();
  });
  const page = await context.newPage();
  page.setDefaultTimeout(WAIT);
  context.on("page", () => note("a step opened a new tab, and SHIP stays in the first"));
  page.on("dialog", (d) => d.accept().catch(() => {}));
  page.on("pageerror", (e) => {
    const at = String(e.stack).match(/https?:\/\/[^/\s)]+(\/[^\s)?]*)[^\s):]*:(\d+):\d+/);
    fail(`script error: ${clip(firstLine(e.message), 160)}${at ? ` (${at[1]}:${at[2]})` : ""}`);
  });
  page.on("response", (r) => {
    if (r.status() < 400 || !isLocal(r.url()) || pathOf(r.url()) === "/favicon.ico") return;
    const type = r.request().resourceType(), what = `${r.status()} for ${clip(pathOf(r.url()), 80)}`;
    if (r.status() >= 500 || ["script", "stylesheet", "image", "font", "media"].includes(type)) fail(what);
    else if (type === "document") note(what); // it may be the app's own "not found" page
  });
  page.on("requestfailed", (r) => {
    if (isLocal(r.url()) && !/ERR_ABORTED/.test(r.failure()?.errorText ?? "")) fail(`couldn't load ${clip(pathOf(r.url()), 80)}`);
  });

  const id = Date.now().toString(36).slice(-5) + width.toString(36);
  const check = () => within(20000, checkPage(page, fail, note));
  let ok = true, frozen = false;
  for (const [i, raw] of job.steps.entries()) {
    const s = Object.fromEntries(Object.entries(raw).map(([k, v]) => [k, k === "do" ? v : v.replaceAll("{id}", id)]));
    try {
      if (s.do === "open" && i > 0) await check();
      await within(s.do === "open" || s.do === "reload" ? 40000 : 3 * WAIT, doStep(page, s));
    } catch (e) {
      // A frozen page can't say what is wrong with it either.
      const text = await within(WAIT, e instanceof Frozen ? Promise.reject(e) : why(page, s, e)).catch((f) => (frozen = f instanceof Frozen, firstLine(f.message)));
      fail(text, i + 1);
      ok = false;
      break;
    }
  }
  if (ok) {
    await check().catch((e) => {
      frozen = e instanceof Frozen;
      fail(`${firstLine(e.message)} (after the last step)`);
    });
  }
  if (frozen) {
    // It would hold up the next pass and even the closing. Leaving ends the browser too.
    print({ kind: "done" });
    process.exit(0);
  }
  if (job.shots) await shoot(page, `${job.shots}/${job.id}-${width}.jpg`);
  await context.close();
}

async function shoot(page, path) {
  // Pictures that load when they come into view would be blank.
  await page.evaluate(async () => {
    for (let i = 0; i < 10 && scrollY + innerHeight < document.documentElement.scrollHeight - 1; i++) {
      scrollBy(0, innerHeight);
      await new Promise((r) => setTimeout(r, 60));
    }
    scrollTo(0, 0);
  }).catch(() => {});
  await page.screenshot({ path, quality: 80, fullPage: true, animations: "disabled" }).catch((e) => print({ kind: "note", width: 0, text: `no screenshot: ${firstLine(e.message)}` }));
}

// ---------- the browser ----------

async function launch() {
  let first = "no browser was found";
  for (const [i, executablePath] of job.browsers.entries()) {
    try {
      return await chromium.launch({ executablePath, chromiumSandbox: job.sandbox });
    } catch (e) {
      const lines = String(e.message).split("\n").map((l) => l.replace(/^[\s-]*(\[[^\]]*\]\s*)*/, "").trim());
      if (i === 0) first = `the browser doesn't start: ${clip(lines.find((l) => /shared librar|usable sandbox|without --no-sandbox|cannot execute|not found/i.test(l)) ?? lines[0], 200)}`;
    }
  }
  print({ kind: "unavailable", text: first });
}

const browser = await launch();
if (browser) {
  try {
    for (const w of job.widths) await pass(browser, w);
    print({ kind: "done" });
  } finally {
    await browser.close();
  }
}
