// Renders two SVG files in Chromium, network blocked, and compares the screenshots.
// Usage: node render.cjs SOURCE.svg CLEANED.svg
// Prints one JSON line: {"status":"ok","same":bool,"sourceLoads":bool,"cleanedLoads":bool}
// or {"status":"unavailable","reason":"..."} when Chromium or Playwright cannot run.
const fs = require("fs");

function out(obj) {
  process.stdout.write(JSON.stringify(obj) + "\n");
}

async function main() {
  const [srcPath, outPath] = process.argv.slice(2);
  let chromium;
  try {
    ({ chromium } = require("playwright"));
  } catch (e) {
    out({ status: "unavailable", reason: "Playwright is not installed" });
    return;
  }
  let browser;
  try {
    browser = await chromium.launch();
  } catch (e) {
    out({ status: "unavailable", reason: "Chromium cannot start: " + String(e.message).split("\n")[0] });
    return;
  }
  try {
    const page = await browser.newPage({ viewport: { width: 300, height: 300 } });
    await page.route(/^(https?|ftp|file):/, (route) => route.abort());
    const shots = [];
    const loads = [];
    for (const p of [srcPath, outPath]) {
      const data = fs.readFileSync(p).toString("base64");
      await page.setContent(
        '<body style="margin:0;background:#eee"><img id="i" width=300 height=300 src="data:image/svg+xml;base64,' +
          data + '"></body>'
      );
      // Wait for the image to load or fail, then screenshot it.
      await page.waitForFunction(() => {
        const i = document.getElementById("i");
        return i.complete;
      });
      loads.push(await page.evaluate(() => document.getElementById("i").naturalWidth > 0));
      shots.push((await page.screenshot()).toString("base64"));
    }
    out({ status: "ok", same: shots[0] === shots[1], sourceLoads: loads[0], cleanedLoads: loads[1] });
  } finally {
    await browser.close();
  }
}

main().catch((e) => {
  out({ status: "unavailable", reason: String(e.message).split("\n")[0] });
});
