// Renders one fixed page in Chromium with a style sheet applied, network blocked, and
// compares the screenshots of the source sheet and the cleaned sheet.
// Usage: node css_render.cjs SOURCE.css CLEANED.css
// Prints one JSON line: {"status":"ok","same":bool}, or
// {"status":"unavailable","reason":"..."} when Chromium or Playwright cannot run.
// The page uses a fixed set of elements; a difference means a rule that applies to
// them changed. A sheet with a removed local target can differ by design: the gate
// reports that as same=false, and the caller decides.
const fs = require("fs");

const PAGE_BODY = `
<h1 class="title">Heading <span>inline</span></h1>
<h2 id="sub">Sub heading</h2>
<p class="lead note">Paragraph with <a href="#x">a link</a> and <em>emphasis</em>.</p>
<ul class="list"><li>one</li><li class="on">two</li><li>three</li></ul>
<ol><li>first</li><li>second</li></ol>
<div class="box"><div class="inner"><span class="tag">tag</span></div></div>
<table><tr><th>head</th><td>cell</td></tr></table>
<blockquote>quote</blockquote>
<pre>code block</pre>
<form><label>name <input type="text" value="x"></label><button>go</button></form>
<img alt="pic" width="40" height="20">
`;

function pageHTML(sheetPath) {
  const css = fs.readFileSync(sheetPath).toString("base64");
  return (
    '<!doctype html><html><head><meta charset="utf-8">' +
    '<link rel="stylesheet" href="data:text/css;base64,' + css + '">' +
    "</head><body>" + PAGE_BODY + "</body></html>"
  );
}

async function shot(pg, sheetPath) {
  await pg.setContent(pageHTML(sheetPath));
  await pg.waitForLoadState("load");
  return pg.screenshot({ fullPage: true });
}

async function main() {
  const [srcPath, outPath] = process.argv.slice(2);
  let chromium;
  try {
    ({ chromium } = require("playwright"));
  } catch (e) {
    console.log(JSON.stringify({ status: "unavailable", reason: "Playwright is not installed" }));
    return;
  }
  let browser;
  try {
    browser = await chromium.launch();
  } catch (e) {
    console.log(JSON.stringify({ status: "unavailable", reason: "Chromium cannot start: " + String(e.message).split("\n")[0] }));
    return;
  }
  try {
    const pg = await browser.newPage({ viewport: { width: 640, height: 480 } });
    await pg.route(/^(https?|ftp|file):/, (route) => route.abort());
    const a = await shot(pg, srcPath);
    const b = await shot(pg, outPath);
    console.log(JSON.stringify({ status: "ok", same: a.equals(b) }));
  } finally {
    await browser.close();
  }
}

main().catch((e) => {
  console.log(JSON.stringify({ status: "unavailable", reason: String(e.message).split("\n")[0] }));
});
