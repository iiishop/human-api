import { test, expect, type Page } from "@playwright/test";
import { execFile, spawn, type ChildProcess } from "node:child_process";
import { createServer } from "node:http";
import { once } from "node:events";
import { promisify } from "node:util";
import { writeFileSync } from "node:fs";
import type { Item } from "../src/model";
const bin = "../human";
let service: ChildProcess,
  url: string,
  bb: string,
  quote = "",
  reply = false,
  n = 0;
const self = "10000001",
  peer = "10000002";
let delayed: { release?: () => void } = {};
const mock = createServer(async (req, res) => {
  const chunks: Buffer[] = [];
  for await (const chunk of req) chunks.push(chunk);
  const raw = Buffer.concat(chunks);
  function send(v: unknown) {
    res.end(JSON.stringify(v));
  }
  switch (req.url?.split("?")[0]) {
    case "/auth/login":
      return send({ account: self, token: "synthetic" });
    case "/media": {
      const file = (
        await new Response(new Uint8Array(raw), {
          headers: { "content-type": req.headers["content-type"]! },
        }).formData()
      ).get("file") as File;
      return send({ media_id: "sheet", byte_size: file.size });
    }
    case "/messages/attachments":
    case "/messages": {
      const body = req.url === "/messages";
      const id = String(++n);
      if (
        body &&
        JSON.parse(raw.toString()).content[0].text.includes("Proceed")
      )
        quote = id;
      return send({
        id,
        position: n,
        kind: body ? "body" : "attachment",
        sender_account: self,
        target_account: peer,
      });
    }
    case "/conversations/" + peer + "/messages":
      return send({
        items: reply
          ? [
              {
                id: "9000",
                position: 9000,
                kind: "body",
                sender_account: peer,
                target_account: self,
                reply_to: { message_id: quote, sender_account: self },
                content: [{ type: "text", text: "yes" }],
              },
            ]
          : [],
      });
    case "/delayed":
      if (JSON.parse(raw.toString()).event === "request")
        await new Promise<void>((resolve) => (delayed.release = resolve));
      return send({ ok: true });
    case "/hook":
      return send({ ok: true });
    default:
      res.writeHead(404);
      res.end();
  }
});
test.beforeEach(async ({}, info) => {
  n = 0;
  quote = "";
  reply = false;
  mock.listen(0, "127.0.0.1");
  await once(mock, "listening");
  bb = "http://127.0.0.1:" + (mock.address() as { port: number }).port;
  service = spawn(
    bin,
    [
      "serve",
      "--web-dir",
      "dist",
      "--listen",
      "127.0.0.1:0",
      "--db",
      info.outputPath("test.db"),
    ],
    {
      env: {
        PATH: process.env.PATH,
        HUMAN_BB_MODE: "server",
        HUMAN_BB_URL: bb,
        HUMAN_BB_ACCOUNT: self,
        HUMAN_BB_PEER: peer,
        HUMAN_BB_PASSWORD: "synthetic",
        HUMAN_WEBHOOK_TEAM: "test-only",
      },
    },
  );
  const [line] = await Promise.race([
    once(service.stdout!, "data"),
    once(service, "exit").then(() => {
      throw Error("serve failed");
    }),
  ]);
  url = JSON.parse(line.toString()).url;
});
test.afterEach(async () => {
  if (service.exitCode === null) {
    service.kill();
    await once(service, "exit");
  }
  mock.closeAllConnections();
  mock.close();
});
async function human(...args: string[]): Promise<Item> {
  const { stdout } = await promisify(execFile)(
    bin,
    [...args, "--server", url, "--output", "json", "--host-label", "studio-03"],
    { timeout: 25000 },
  );
  return JSON.parse(stdout);
}
const button = (p: Page, name: string) =>
  p.getByRole("button", { name, exact: true });
async function pending() {
  let found: Item | undefined;
  await expect
    .poll(async () => {
      const all: Item[] = await (await fetch(url + "/api/requests")).json();
      found = all?.find((r) => r.status === "pending");
      return !!found;
    })
    .toBe(true);
  return found!;
}
async function photos(page: Page) {
  const paths = [];
  for (const [i, color] of ["#145778", "#a63158", "#445a95"].entries()) {
    const path = test.info().outputPath("abc"[i] + ".png");
    const data = await page.evaluate(
      ({ color, i }) => {
        const canvas = document.createElement("canvas");
        canvas.width = 1200;
        canvas.height = 600;
        const ctx = canvas.getContext("2d")!;
        const sky = ctx.createLinearGradient(0, 0, 0, 600);
        sky.addColorStop(0, color);
        sky.addColorStop(1, "#ffe4bf");
        ctx.fillStyle = sky;
        ctx.fillRect(0, 0, 1200, 600);
        ctx.fillStyle = "#fff3cc";
        ctx.beginPath();
        ctx.arc(360 + 200 * i, 245, 95, 0, Math.PI * 2);
        ctx.fill();
        for (let j = 0; j < 4; j++) {
          ctx.fillStyle = color;
          ctx.globalAlpha = 0.4 + j * 0.15;
          ctx.beginPath();
          ctx.moveTo(0, 600);
          for (let x = 0; x <= 1200; x += 30)
            ctx.lineTo(x, 320 + j * 65 + 60 * Math.sin(x / 160 + j + i));
          ctx.lineTo(1200, 600);
          ctx.fill();
        }
        return canvas.toDataURL().split(",")[1];
      },
      { color, i },
    );
    writeFileSync(path, Buffer.from(data, "base64"));
    paths.push(path);
  }
  return paths;
}
test("review returns original selection and reverse drag coordinates, BB quote wins next request", async ({
  page,
}) => {
  await page.goto(url);
  const result = human(
    "review",
    ...(await photos(page)),
    "--select",
    "2",
    "--annotate",
  );
  const r = await pending();
  await expect(page.locator(".entry")).toContainText("Review");
  await page.goto(url + "/r/" + r.id);
  await button(page, "选图 3").click();
  await expect(button(page, "提交 1 张")).toBeDisabled();
  await button(page, "选图 1").click();
  await button(page, "选图 2").click();
  await expect(page.getByText(/已选满/)).toBeVisible();
  await button(page, "放大图 3").click();
  await button(page, "框选").click();
  const img = page.locator("dialog img");
  await expect(img).toHaveJSProperty("naturalWidth", 1200);
  await page
    .locator("dialog")
    .evaluate((el) => Promise.all(el.getAnimations().map((a) => a.finished)));
  const b = (await img.boundingBox())!;
  await page.mouse.move(b.x + b.width * 0.5, b.y + b.height * 0.6);
  await page.mouse.down();
  await page.mouse.move(b.x + b.width * 0.1, b.y + b.height * 0.2);
  await page.mouse.up();
  await page
    .getByLabel("图 3 · 区域 1 修改意见")
    .fill("加深左边缘", { timeout: 3000 });
  await button(page, "圈选").click();
  await page.mouse.move(b.x + b.width * 0.65, b.y + b.height * 0.3);
  await page.mouse.down();
  await page.mouse.move(b.x + b.width * 0.8, b.y + b.height * 0.5);
  await page.mouse.move(b.x + b.width * 0.7, b.y + b.height * 0.7);
  await page.mouse.move(b.x + b.width * 0.65, b.y + b.height * 0.3);
  await page.mouse.up();
  await expect(page.getByLabel("图 3 · 区域 2 修改意见")).toBeFocused();
  await button(page, "撤销").click();
  await button(page, "加入对比").click();
  await button(page, "上一张").click();
  await button(page, "与图 3 对比").click();
  await expect(page.locator("dialog img")).toHaveCount(2);
  await button(page, "放大").click();
  await page.keyboard.press("Escape");
  await expect(page.locator("dialog img")).toHaveCount(1);
  await button(page, "完成批注").click();
  await button(page, "提交 2 张及 1 条批注").click();
  expect((await result).response_json).toEqual({
    action: "answer",
    selected: [3, 1],
    annotations: [
      { index: 3, x: 0.1, y: 0.2, width: 0.4, height: 0.4, note: "加深左边缘" },
    ],
  });
  await expect(page.locator(".result")).toContainText("已答复");
  const confirm = human("confirm", "Proceed");
  const c = await pending();
  await page.goto(url + "/r/" + c.id);
  await expect(button(page, "批准")).toBeEnabled();
  await expect.poll(() => quote).not.toBe("");
  reply = true;
  await expect(page.locator(".result")).toContainText("已通过 BB 处理");
  expect((await confirm).answered_via).toBe("bb");
  await expect(button(page, "批准")).toHaveCount(0);
  const late = await page.request.post(
    url + "/api/requests/" + c.id + "/respond",
    { data: { action: "reject" } },
  );
  expect(late.status()).toBe(409);
});
test("rank, reconnect, independent tab wins delayed answer, audit and test delivery", async ({
  page,
  context,
}) => {
  const choice = await human(
    "choose",
    "按优先级排序",
    "--options",
    "山脊,湖面,日落",
    "--sort",
    "--async",
  );
  await page.goto(url + "/r/" + choice.id);
  await expect(page.getByRole("checkbox")).toHaveCount(3);
  for (const box of await page.getByRole("checkbox").all()) await box.check();
  await page.getByLabel("编号 3 位置").selectOption("0", { timeout: 4000 });
  await page.getByLabel("补充说明").fill("保留高光");
  await context.setOffline(true);
  await expect(button(page, "提交选择")).toBeDisabled();
  await context.setOffline(false);
  await expect(button(page, "提交选择")).toBeEnabled({ timeout: 7000 });
  await expect(page.getByLabel("补充说明")).toHaveValue("保留高光");
  await button(page, "提交选择").click();
  await expect(page.locator(".result")).toContainText("已答复");
  expect((await human("status", choice.id)).response_json?.selected).toEqual([
    3, 1, 2,
  ]);
  const r = await human("confirm", "继续生成？", "--danger", "--async");
  await page.goto(url + "/r/" + r.id);
  const other = await context.newPage();
  await other.goto(page.url());
  await button(page, "稍后").click();
  await button(page, "确认顺延").click();
  await expect(other.getByText(/已延迟，仍待答复/)).toBeVisible();
  let release!: () => void;
  const wait = new Promise<void>((ok) => (release = ok));
  let calls = 0;
  await page.route("**/respond", async (route) => {
    calls++;
    await wait;
    await route.continue();
  });
  await button(page, "拒绝").dblclick();
  await expect.poll(() => calls).toBe(1);
  await button(other, "批准").click();
  await button(other, "批准「继续生成？」").click();
  await expect(page.locator(".result")).toContainText("已批准");
  const late = page.waitForResponse((res) => res.url().endsWith("/respond"));
  release();
  expect((await late).status()).toBe(409);
  await expect(page.locator(".result")).toContainText("已批准");
  await page.goto(url + "/history");
  await page.getByText("返回 JSON").click();
  await expect(page.locator("details[open] pre")).toContainText("approve");
  await page.goto(url + "/channels");
  await button(page, "＋ 添加通道").click();
  await page.getByLabel("实例名").fill("team");
  await page.getByLabel("目标 URL").fill(bb + "/hook");
  await page.getByLabel("密钥操作").selectOption("replace");
  await page.getByLabel(/只填服务端/).fill("HUMAN_WEBHOOK_MISSING");
  await button(page, "保存配置").click();
  await expect(page.getByText(/密钥引用需重填/)).toBeVisible();
  await expect(page.getByLabel("实例名")).toHaveValue("team", { timeout: 700 });
  await expect(page.getByLabel("目标 URL")).toHaveValue(bb + "/hook");
  await page.getByLabel("密钥操作").selectOption("replace");
  await expect(page.getByLabel(/只填服务端/)).toHaveValue("");
  await page.getByLabel(/只填服务端/).fill("HUMAN_WEBHOOK_TEAM");
  await button(page, "保存配置").click();
  await expect(page.getByText("密钥 · 已配置")).toBeVisible();
  await button(page, "发测试卡").click();
  await page.getByRole("button", { name: /发送到/ }).click();
  await expect(page.getByText("测试卡已发送，未确认已读")).toBeVisible();
  await button(page, "停用").click();
  await button(page, "确认停用").click();
  await expect(button(page, "启用")).toBeEnabled();
});
test("newer result supersedes a stalled read and replacement files keep their content", async ({
  page,
}) => {
  const a = await human(
    "input",
    "补交记录",
    "--allow-file",
    "--multiline",
    "--async",
  );
  await page.goto(url + "/r/" + a.id);
  const input = page.locator("input[type=file]");
  for (const body of ["first", "second"]) {
    await input.setInputFiles({
      name: "a.txt",
      mimeType: "text/plain",
      buffer: Buffer.from(body),
    });
    if (body === "first") await button(page, "移除").click();
  }
  await page.getByLabel("你的答复").fill("第一行\n第二行");
  await button(page, "提交答复").click();
  await expect(page.locator(".result")).toContainText("已答复");
  const saved = (await human("status", a.id)).response_json!;
  expect(saved.text).toBe("第一行\n第二行");
  const asset = await page.request.get(
    url + "/api/requests/" + a.id + "/attachments/" + saved.attachments![0].id,
  );
  expect(await asset.text()).toBe("second");
  const ask = await human("ask", "标题", "--async");
  await page.goto(url + "/r/" + ask.id);
  await page.getByLabel("你的答复").fill("草稿");
  let release!: () => void;
  const wait = new Promise<void>((done) => (release = done));
  let captured = false;
  await page.route("**/api/requests/" + ask.id, async (route) => {
    const response = await route.fetch();
    if (!captured) {
      captured = true;
      await wait;
    }
    await route.fulfill({ response });
  });
  await page.evaluate(() =>
    document.dispatchEvent(new Event("visibilitychange")),
  );
  await expect.poll(() => captured).toBe(true);
  await human("respond", ask.id, "--text", "另一个窗口");
  await expect(page.locator(".result")).toContainText("另一个窗口");
  const delayed = page.waitForResponse((r) => r.url().endsWith(ask.id));
  release();
  await delayed;
  await expect(page.getByLabel("你的答复")).toHaveCount(0);
  await expect(page.locator(".result")).toContainText("另一个窗口");
});

test("responsive inbox, annotation, history and channel editor", async ({
  page,
}) => {
  test.setTimeout(60000);
  const review = await human(
    "review",
    ...(await photos(page)),
    "--select",
    "2",
    "--annotate",
    "--body",
    "选择两张封面，圈出需要调整的细节。",
    "--async",
  );
  await human("confirm", "是否保留上一次导出？", "--async");
  await human(
    "choose",
    "首屏使用哪种尺寸？",
    "--options",
    "横版,竖版,方形",
    "--async",
  );
  const ask = await human("ask", "这组作品叫什么？", "--async");
  await human("respond", ask.id, "--text", "暮色与山脊");
  async function shot(name: string) {
    await expect
      .poll(() =>
        page.evaluate(() => document.documentElement.scrollWidth <= innerWidth),
      )
      .toBe(true);
    if (process.env.CAPTURES)
      await page.screenshot({
        path: process.env.CAPTURES + "/" + name + ".png",
        fullPage: !name.endsWith("annotation"),
        animations: "disabled",
      });
  }
  const sizes = process.env.CAPTURES
    ? [
        [1440, 900],
        [1024, 768],
        [390, 844],
        [320, 640],
        [720, 450],
      ]
    : [[320, 640]];
  for (const [width, height] of sizes) {
    await page.setViewportSize({ width, height });
    if (width === 720) {
      const session = await page.context().newCDPSession(page);
      await session.send("Emulation.setDeviceMetricsOverride", {
        width,
        height,
        deviceScaleFactor: 2,
        mobile: false,
      });
    }
    await page.emulateMedia({
      reducedMotion: width <= 720 ? "reduce" : "no-preference",
    });
    await page.goto(url);
    await expect(page.locator(".entry")).toHaveCount(3);
    if (width >= 1024) await expect(page.locator("article img")).toHaveCount(3);
    await shot(width + "-inbox");
    await page.goto(url + "/r/" + review.id);
    await button(page, "选图 3").click();
    await button(page, "选图 1").click();
    await shot(width + "-gallery");
    await button(page, "放大图 3").click();
    await button(page, "添加区域").click();
    await page.getByLabel(/区域 1 修改意见/).fill("加深左边缘");
    await button(page, "圈选").click();
    await page.locator("dialog").evaluate((d) => (d.scrollTop = 0));
    await shot(width + "-annotation");
    await page.keyboard.press("Escape");
    await button(page, "放大图 3").click();
    await expect(page.getByLabel(/区域 1 修改意见/)).toHaveValue("加深左边缘");
    await button(page, "完成批注").click();
    await button(page, "✓ 已选图 3").click();
    await expect(page.getByText(/暂存/)).toBeVisible();
    await button(page, "选图 3").click();
    await expect(button(page, "提交 2 张及 1 条批注")).toBeEnabled();
    await page.goto(url + "/history");
    await page.locator(".entry").first().click();
    await page.getByText("返回 JSON").click();
    await shot(width + "-history");
    await page.goto(url + "/channels");
    await button(page, "＋ 添加通道").click();
    await page.getByLabel("实例名").fill("studio");
    await shot(width + "-channels");
  }
});
test("resolution closes open annotation editor and moves focus to the result", async ({
  page,
}) => {
  const r = await human(
    "review",
    ...(await photos(page)),
    "--select",
    "2",
    "--annotate",
    "--async",
  );
  await page.goto(url + "/r/" + r.id);
  await button(page, "选图 3").click();
  await button(page, "放大图 3").click();
  await button(page, "添加区域").click();
  await human("respond", r.id, "--select", "1,2");
  await expect(page.locator("dialog")).toHaveCount(0, { timeout: 1800 });
  await expect(page.locator(".result h2")).toBeFocused();
});

test("six tabs share capacity, recover and resolve the same and distinct cards", async ({
  context,
}) => {
  const pages = await Promise.all(
    Array.from({ length: 6 }, () => context.newPage()),
  );
  for (const same of [true, false]) {
    const ids: string[] = [];
    for (const p of pages) {
      const id =
        same && ids.length
          ? ids[0]
          : (
              await human(
                "confirm",
                "Proceed locally",
                "--async",
                "--channel",
                "local",
              )
            ).id;
      ids.push(id);
      await p.goto(url + "/r/" + id, { timeout: 4000 });
      await expect(button(p, "批准")).toBeEnabled({ timeout: 3500 });
      await expect(p.locator(".sync")).toContainText("实时同步");
    }
    await context.setOffline(true);
    await expect(button(pages[0], "批准")).toBeDisabled();
    await context.setOffline(false);
    for (const p of pages)
      await expect(button(p, "批准")).toBeEnabled({ timeout: 7000 });
    for (const p of same ? pages.slice(0, 1) : pages)
      await button(p, "批准").click();
    for (const [i, p] of pages.entries()) {
      await expect(p.locator(".result")).toContainText("已批准");
      expect((await human("status", ids[i])).status).toBe("answered");
    }
  }
});

for (const order of ["only SSE", "SSE before 409", "409 before SSE"]) {
  test("local draft " + order, async ({ page, context }) => {
    const r = await human("ask", "Name?", "--async", "--channel", "local");
    const other = await context.newPage();
    for (const [p, text] of [
      [page, "A"],
      [other, "B"],
    ] as const) {
      await p.goto(url + "/r/" + r.id);
      await p.getByLabel("你的答复").fill(text);
    }
    let release!: () => void;
    const gate = new Promise<void>((resolve) => (release = resolve));
    let held = false;
    if (order !== "only SSE") {
      await page.route("**/respond", async (route) => {
        held = true;
        await gate;
        await route.continue();
      });
      await button(page, "提交答复").click();
      await expect.poll(() => held).toBe(true);
    }
    // Hold the SSE-triggered read until the stale POST response is observed.
    const conflict = held
      ? page.waitForResponse((res) => res.url().endsWith("/respond"))
      : undefined;
    if (order === "409 before SSE") {
      await page.route("**/api/requests/" + r.id, async (route) => {
        await conflict;
        await route.continue();
      });
    }
    if (order === "only SSE") {
      // The winner also sees its own terminal event before receiving its HTTP receipt.
      await other.route("**/respond", async (route) => {
        const response = await route.fetch();
        await gate;
        await route.fulfill({ response });
      });
    }
    await button(other, "提交答复").click();
    await expect(other.locator(".result")).toContainText("B");
    await expect(other.getByText("本页草稿未提交")).toHaveCount(0);
    if (order !== "409 before SSE")
      await expect(page.locator(".result")).toContainText("B");
    release();
    if (conflict) expect((await conflict).status()).toBe(409);
    await expect(other.getByText("本页草稿未提交")).toHaveCount(0);
    await expect(page.locator(".result")).toContainText("B");
    await expect(page.getByText("本页草稿未提交")).toBeVisible({
      timeout: 1500,
    });
  });
}

test("audit refresh includes late delivery in open channel filter", async ({
  page,
  request,
}) => {
  delayed = {};
  expect(
    (
      await request.put(url + "/api/channels/team", {
        data: { type: "webhook", enabled: true, url: bb + "/delayed" },
      })
    ).ok(),
  ).toBe(true);
  const r = await human("ask", "Delayed", "--async", "--channel", "local,team");
  await expect.poll(() => !!delayed.release).toBe(true);
  await human("respond", r.id, "--text", "local first");
  await page.goto(url + "/history");
  await page.getByText("投递通道").click();
  await expect(page.getByLabel("local", { exact: true })).toBeVisible();
  await expect(page.getByLabel("team")).toHaveCount(0);
  delayed.release!();
  await expect
    .poll(
      async () =>
        (await (await request.get(url + "/api/deliveries")).json())[r.id],
    )
    .toContain("team");
  await button(page, "刷新记录").click();
  await expect(page.getByText(/已投递 team/).first()).toBeVisible();
  await expect(page.getByLabel("team")).toBeVisible({ timeout: 1500 });
});

test("rank keyboard focus follows the moved option at both ends", async ({
  page,
}) => {
  const r = await human(
    "choose",
    "Rank",
    "--options",
    "A,B,C",
    "--sort",
    "--async",
  );
  await page.goto(url + "/r/" + r.id);
  await expect(page.getByRole("checkbox")).toHaveCount(3);
  for (const box of await page.getByRole("checkbox").all()) await box.check();
  const row = page
    .locator(".rank")
    .filter({ has: page.getByLabel("编号 2 位置") });
  await row.getByText("上移").press("Enter");
  await expect(row.locator(":focus:enabled")).toHaveCount(1, { timeout: 600 });
  await row.getByText("下移").press("Enter");
  await row.getByText("下移").press("Enter");
  await expect(row.locator(":focus:enabled")).toHaveCount(1);
});
async function openGallery(page: Page) {
  const r = await human(
    "review",
    ...(await photos(page)),
    "--select",
    "2",
    "--annotate",
    "--async",
  );
  await page.goto(url + "/r/" + r.id);
  await expect(page.locator(".tile")).toHaveCount(3);
}
test("gallery keyboard focus ring and instant interactions", async ({
  page,
}) => {
  await openGallery(page);
  await page.keyboard.press("Tab");
  const first = button(page, "放大图 1");
  await expect(first).toBeFocused();
  const ring = () =>
    first.evaluate((b) => {
      const parent = getComputedStyle(b.parentElement!);
      return (
        parseFloat(parent.outlineWidth) >= 3 ||
        (parent.overflow === "visible" &&
          parseFloat(getComputedStyle(b).outlineWidth) >= 3)
      );
    });
  expect.soft(await ring()).toBe(true);
  await page.keyboard.press("Enter");
  await expect(page.locator("dialog")).toBeVisible();
  expect
    .soft(
      await page.locator("dialog").evaluate((d) => d.getAnimations().length),
    )
    .toBe(0);
  await page.keyboard.press("Escape");
  await expect(first).toBeFocused();
  expect.soft(await ring()).toBe(true);
  await button(page, "选图 1").press("Space");
  expect(
    await page
      .locator(".digit")
      .evaluate((d) => getComputedStyle(d).animationName),
  ).toBe("none");
});
test("gallery motion stops on preference change and toolbar stays put", async ({
  page,
}) => {
  await openGallery(page);
  await button(page, "选图 1").click();
  await button(page, "放大图 1").click();
  const dialog = page.locator("dialog");
  const running = () =>
    dialog.evaluate(
      (d) => d.getAnimations().filter((a) => a.playState === "running").length,
    );
  expect(await running()).toBe(1);
  await page.emulateMedia({ reducedMotion: "reduce" });
  await page.waitForFunction(
    () => matchMedia("(prefers-reduced-motion: reduce)").matches,
  );
  await page.evaluate(
    () =>
      new Promise((resolve) =>
        requestAnimationFrame(() => requestAnimationFrame(resolve)),
      ),
  );
  expect.soft(await running()).toBe(0);
  await dialog.evaluate((d) =>
    Promise.all(d.getAnimations().map((a) => a.finished)),
  );
  const tools = page.locator(".tool");
  const positions = () =>
    tools.evaluateAll((nodes) =>
      nodes.map((n) => [
        n.getBoundingClientRect().x,
        n.getBoundingClientRect().y,
        n.clientWidth,
      ]),
    );
  const before = await positions();
  await button(page, "圈选").click();
  expect(await positions()).toEqual(before);
});
test("gallery adjacent limit warning, clear on navigation and large type", async ({
  page,
}) => {
  await page.setViewportSize({ width: 320, height: 640 });
  await openGallery(page);
  await button(page, "选图 3").click();
  await button(page, "选图 1").click();
  await button(page, "选图 2").click();
  const warning = page.locator(".tile").nth(1).getByRole("alert");
  await expect.soft(warning).toBeInViewport({ timeout: 600 });
  await button(page, "放大图 3").click();
  await expect.soft(page.getByText(/已选满/)).toHaveCount(0, { timeout: 600 });
  await page.keyboard.press("Escape");
  await page.setViewportSize({ width: 390, height: 844 });
  await page.evaluate(() => (document.documentElement.style.fontSize = "32px"));
  await expect(page.locator("html")).toHaveCSS("font-size", "32px");
  const tile = page.locator(".tile").first();
  expect((await tile.boundingBox())!.width).toBeGreaterThanOrEqual(288);
  const badge = (await tile.locator(".thumb b").boundingBox())!;
  expect(badge.y + badge.height).toBeLessThanOrEqual(
    (await tile.locator("img").boundingBox())!.y,
  );
  expect(
    await page.evaluate(() => document.documentElement.scrollWidth),
  ).toBeLessThanOrEqual(390);
});
test("narrow channel editor focuses and returns to its trigger", async ({
  page,
  request,
}) => {
  await page.setViewportSize({ width: 390, height: 844 });
  for (let i = 0; i < 4; i++)
    expect(
      (
        await request.put(url + "/api/channels/team" + i, {
          data: { type: "webhook", enabled: false, url: bb + "/hook" },
        })
      ).ok(),
    ).toBe(true);
  await page.goto(url + "/channels");
  for (const trigger of [
    button(page, "＋ 添加通道"),
    page.locator(".entry").last(),
  ]) {
    await trigger.click();
    await expect(page.locator("article :focus")).toBeInViewport({
      timeout: 900,
    });
    await button(page, "返回通道").click();
    await expect(trigger).toBeFocused();
    await expect(trigger).toBeInViewport();
  }
});

function barrier() {
  let resolve!: () => void;
  const promise = new Promise<void>((done) => {
    resolve = done;
  });
  return { resolve, promise };
}

for (const competing of [false, true]) {
  test(
    "switch cards during POST, winner " + (competing ? "other" : "here"),
    async ({ page, context }) => {
      const a = await human("ask", "甲", "--channel", "local", "--async");
      await human("ask", "乙", "--channel", "local", "--async");
      await page.goto(url);
      const row = (title: string) =>
        page.locator(".entry").filter({ hasText: title });
      await row("甲").click();
      const input = page.getByLabel("你的答复");
      await input.fill("本页内容");
      const gate = barrier();
      const held = barrier();
      await page.route("**/respond", async (route) => {
        held.resolve();
        await gate.promise;
        await route.continue();
      });
      await button(page, "提交答复").click();
      await held.promise;
      await row("乙").click();
      await input.fill("乙的草稿");
      await row("甲").click();
      await expect(input).toHaveValue("本页内容");
      await expect.soft(input).toBeDisabled({ timeout: 500 });
      await expect.soft(page.getByText("提交中")).toBeVisible({ timeout: 500 });
      if (competing) {
        const other = await context.newPage();
        await other.goto(url + "/r/" + a.id);
        await other.getByLabel("你的答复").fill("他窗内容");
        await button(other, "提交答复").click();
        await expect(page.locator(".result")).toContainText("他窗内容");
      }
      const receipt = page.waitForResponse((res) =>
        res.url().endsWith("/respond"),
      );
      gate.resolve();
      expect((await receipt).status()).toBe(competing ? 409 : 200);
      const winner = competing ? "他窗内容" : "本页内容";
      await expect(page.locator(".result")).toContainText(winner);
      expect((await human("status", a.id)).response_json?.text).toBe(winner);
      await expect(page.getByText("本页草稿未提交")).toHaveCount(
        competing ? 1 : 0,
        { timeout: 800 },
      );
      await row("乙").click();
      await expect(input).toHaveValue("乙的草稿");
    },
  );
}

test("slow fallback reads finish without starving and cannot roll back a winner", async ({
  page,
  context,
}) => {
  const r = await human("confirm", "Slow", "--channel", "local", "--async");
  await page.addInitScript(() => {
    Object.defineProperty(window, "SharedWorker", { value: undefined });
  });
  let reads = 0;
  const delayedRead = barrier();
  const release = barrier();
  await page.route("**/api/requests/" + r.id, async (route) => {
    const response = await route.fetch();
    const n = ++reads;
    if (n <= 2) await new Promise((done) => setTimeout(done, 3500));
    if (n === 3) {
      delayedRead.resolve();
      await release.promise;
    }
    await route.fulfill({ response });
  });
  await page.goto(url + "/r/" + r.id);
  await expect(button(page, "批准")).toBeEnabled({ timeout: 8100 });
  await expect(page.locator(".sync")).toContainText("定时同步");
  await delayedRead.promise;
  await expect(button(page, "批准")).toBeEnabled();
  await context.setOffline(true);
  await expect(button(page, "批准")).toBeDisabled();
  await human("respond", r.id, "--action", "approve");
  await context.setOffline(false);
  await expect(page.locator(".result")).toContainText("已批准");
  const stale = page.waitForResponse((response) =>
    response.url().endsWith(r.id),
  );
  release.resolve();
  await stale;
  await expect(page.locator(".result")).toContainText("已批准");
  await expect(button(page, "批准")).toHaveCount(0);
});

for (const [width, height] of [
  [390, 844],
  [320, 640],
]) {
  test("dialog limit at 32px root " + width, async ({ page }) => {
    await page.setViewportSize({ width, height });
    await openGallery(page);
    await page.evaluate(
      () => (document.documentElement.style.fontSize = "32px"),
    );
    for (const i of [3, 1]) await button(page, "选图 " + i).click();
    await button(page, "放大图 2").click();
    const add = button(page, "选入并批注");
    await add.click();
    const dialog = page.locator("dialog");
    const warning = dialog.getByText(/已选满 2 张/);
    await expect.soft(warning).toBeInViewport({ ratio: 1, timeout: 800 });
    const rect = (await warning.boundingBox())!;
    const btn = (await add.boundingBox())!;
    expect.soft(rect.y - btn.y - btn.height).toBeLessThanOrEqual(12);
    expect(rect.y).toBeGreaterThanOrEqual(btn.y + btn.height);
    if (process.env.CAPTURES)
      await page.screenshot({
        path: process.env.CAPTURES + "/" + width + "-dialog-limit.png",
      });
    await button(page, "下一张").click();
    await expect(dialog.getByText(/已选满/)).toHaveCount(0);
    await page.keyboard.press("Escape");
    await expect(page.locator("footer")).toContainText("图 3、1");
  });
}
test("digit rolls only on pointer count changes", async ({ page }) => {
  await page.setViewportSize({ width: 1440, height: 900 });
  await openGallery(page);
  const digit = page.locator(".digit");
  const finish = () =>
    digit.evaluate((el) =>
      Promise.all(el.getAnimations().map((a) => a.finished)),
    );
  await finish();
  await page.evaluate(() =>
    document.addEventListener("animationstart", (e) => {
      if (e.animationName === "roll")
        document.body.dataset.rolls = String(
          Number(document.body.dataset.rolls || 0) + 1,
        );
    }),
  );
  for (const i of [3, 1]) {
    await button(page, "选图 " + i).click();
    await finish();
  }
  await expect(page.locator("body")).toHaveAttribute("data-rolls", "2");
  await page.keyboard.press("Tab");
  await page.locator("article h2").first().click();
  await finish();
  await expect(page.locator("body")).toHaveAttribute("data-rolls", "2", {
    timeout: 500,
  });
  await button(page, "✓ 已选图 1").press("Space");
  await finish();
  await expect(page.locator("body")).toHaveAttribute("data-rolls", "2");
});
