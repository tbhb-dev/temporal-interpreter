// Invoked by the disposable publication worker test with a loopback API.
const assert = require("node:assert/strict");
const { chromium } = require("playwright");
const [base, id, mode] = process.argv.slice(2);
const path = "/api/runs/" + id;
(async () => {
  const browser = await chromium.launch({ channel: "chrome" });
  const other =
    mode === "competing" ? await chromium.launch({ channel: "chrome" }) : null;
  try {
    const page = await browser.newPage({
      viewport: { width: 1440, height: 960 },
    });
    page.setDefaultTimeout(12000);
    const run = await (await page.request.get(base + path)).json();
    const url = base + path + "/reconcile";
    assert.equal(
      (await page.request.post(url, { data: { intent: "old" } })).status(),
      409,
    );
    let rejectedControl = !other;
    const intercept = async (route) => {
      const endpoint = new URL(route.request().url()).pathname;
      if (endpoint === path && rejectedControl)
        return route.fulfill({
          json: {
            ...run,
            publication: {
              intent: "rejected control",
              ids: [],
              rejected: true,
            },
          },
        });
      if (endpoint === "/api/example")
        return route.fulfill({ json: { definition: run.definition } });
      if (endpoint === "/api/events") return route.fulfill({ status: 204 });
      await route.fulfill({
        response: await route.fetch({ url: base + endpoint }),
      });
    };
    const open = async (tab) => {
      // Page interception does not cover SharedWorker requests. Keep the
      // fixture independent of a regular Studio server on port 8090.
      await tab.addInitScript(() => {
        Object.defineProperty(window, "SharedWorker", { value: undefined });
      });
      await tab.route("**/api/**", intercept);
      await tab.goto("http://127.0.0.1:5198/#run/" + id);
      return tab.getByRole("button", { name: "Check again without posting" });
    };
    const check = await open(page);
    if (other) {
      const second = await other.newPage();
      const competing = await open(second);
      await Promise.all([check.waitFor(), competing.waitFor()]);
      await Promise.all([check.click(), competing.click()]);
      for (const tab of [page, second]) {
        await tab
          .getByText("Review published · dismissed", { exact: true })
          .waitFor();
        assert.equal(
          await tab
            .getByRole("button", { name: "Check again without posting" })
            .count(),
          0,
        );
      }
      assert.ok(
        (
          await page.request.post(url, {
            data: { intent: run.publication.intent },
          })
        ).ok(),
      );
      for (const tab of [page, second]) {
        await tab.reload();
        await tab
          .getByText("Review published · dismissed", { exact: true })
          .waitFor();
        await tab.getByText("Review IDs · 1", { exact: true }).waitFor();
      }
      console.log("Both operators retained one dismissed review after replay");
      return;
    }
    await page.getByText("Publication failed · request rejected").waitFor();
    assert.equal(await check.count(), 0);
    rejectedControl = false;
    await page.reload();
    await page.getByText("Publication unconfirmed", { exact: true }).waitFor();
    await check.click();
    await page.getByText(/no matching review visible/).waitFor();
    assert.ok((await page.request.post(base + "/sync")).ok());
    await check.click();
    await page.getByText("Review published", { exact: true }).waitFor();
    assert.equal(await check.count(), 0);
    assert.ok(
      (
        await page.request.post(url, {
          data: { intent: run.publication.intent },
        })
      ).ok(),
    );
    await page.reload();
    await page.getByText("Review IDs · 1", { exact: true }).waitFor();
    const panel = page
      .locator(".recovery")
      .filter({ hasText: "Review published" });
    assert.ok(await panel.evaluate((el) => el.scrollWidth <= el.clientWidth));
    console.log(await panel.innerText());
  } finally {
    await other?.close();
    await browser.close();
  }
})().catch((e) => {
  console.error(e);
  process.exitCode = 1;
});
