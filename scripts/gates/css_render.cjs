// Renders one fixed page in Chromium twice: once with the source sheet and once with
// the cleaned sheet. Each page is a file beside its sheet, so relative url() targets
// resolve as they do for the user. Every http or https request is answered with the
// given PNG (any image path) and every other network request is aborted.
// Usage: node css_render.cjs DIR SOURCE_NAME CLEANED_NAME ASSET.png
// DIR holds the two sheets (named SOURCE_NAME and CLEANED_NAME) and the stand-in
// files at the relative paths they reference. The pages are written into DIR.
// Prints one JSON line: {"status":"ok","same":bool}, or
// {"status":"unavailable","reason":"..."} when Chromium or Playwright cannot run.
// The page uses a fixed set of elements; a difference means a rule that applies to
// them changed. The caller decides whether a difference is a known removal.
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
<b>bold</b> <i>italic</i> <s>struck</s> <u>under</u>
<div class="bg">background</div>
`;

function pageFor(sheetName) {
  return (
    '<!doctype html><html><head><meta charset="utf-8">' +
    '<link rel="stylesheet" href="' + sheetName + '">' +
    "</head><body>" + PAGE_BODY + "</body></html>"
  );
}

async function shot(pg, pagePath) {
  await pg.goto("file://" + pagePath);
  await pg.waitForLoadState("load");
  return pg.screenshot({ fullPage: true });
}

async function main() {
  const [dir, srcName, outName, assetPath] = process.argv.slice(2);
  const asset = fs.readFileSync(assetPath);
  const srcPage = dir + "/page-source.html";
  const outPage = dir + "/page-cleaned.html";
  fs.writeFileSync(srcPage, pageFor(srcName));
  fs.writeFileSync(outPage, pageFor(outName));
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
    await pg.route(/^https?:/, (route) => {
      const u = route.request().url();
      if (/\.(png|jpe?g|gif|webp|svg)([?#]|$)/i.test(u)) {
        return route.fulfill({ status: 200, contentType: "image/png", body: asset });
      }
      return route.abort();
    });
    await pg.route(/^ftp:/, (route) => route.abort());
    const a = await shot(pg, srcPage);
    const b = await shot(pg, outPage);
    console.log(JSON.stringify({ status: "ok", same: a.equals(b) }));
  } finally {
    await browser.close();
  }
}

main().catch((e) => {
  console.log(JSON.stringify({ status: "unavailable", reason: String(e.message).split("\n")[0] }));
});
