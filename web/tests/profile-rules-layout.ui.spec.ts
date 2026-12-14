import { test, expect } from "@playwright/test";

test("rule editor keeps aligned columns, responsive controls and actual rule ordering", async ({ page }, info) => {
  const errors: string[] = [];
  page.on("pageerror", error => errors.push(error.message));
  await page.route("**/api/**", route => route.fulfill({ json: [] }));
  for (const theme of ["light", "dark"]) {
    for (const width of [1280, 1135, 900, 860, 320]) {
      await page.setViewportSize({ width, height: 1000 });
      await page.emulateMedia({ colorScheme: theme as "light" | "dark" });
      await page.goto("/tests/rules-sample/");
      await expect(page.locator("html")).toHaveClass(new RegExp(theme));
      await page.getByRole("tab", { name: "分流规则", exact: true }).click();
      const rules = page.locator(".rule-card");
      await expect(rules).toHaveCount(2);
      await rules.first().scrollIntoViewIfNeeded();
      const summaryRow = rules.first().locator(":scope > div").first();
      const layout = await summaryRow.evaluate(row => {
        const container = row.closest(".\\@container\\/rules") as HTMLElement;
        const boxes = [...row.children].map(child => {
          const { x, y, width, height } = child.getBoundingClientRect();
          return { x, y, width, height };
        });
        return {
          containerWidth: container.clientWidth,
          columns: getComputedStyle(row).gridTemplateColumns.split(" ").length,
          boxes,
        };
      });
      const wide = layout.containerWidth >= 860;
      expect(layout.columns).toBe(wide ? 5 : 1);
      if (wide) {
        expect(Math.abs(layout.boxes[3].y - layout.boxes[4].y)).toBeLessThan(2);
        const header = await rules.first().locator("..").locator(":scope > div").first().evaluate(el =>
          [...el.children].map(child => child.getBoundingClientRect().x));
        for (let col = 0; col < 5; col++) {
          expect(layout.boxes[col].x).toBeCloseTo(header[col], 0);
        }
      }
      if (layout.containerWidth >= 800) {
        const matchControls = await rules.first().locator(".match-scalar-line").evaluate(line =>
          [...line.children].map(child => ({ y: child.getBoundingClientRect().y, height: child.getBoundingClientRect().height })));
        expect(new Set(matchControls.map(box => Math.round(box.y))).size).toBe(1);
        expect(matchControls.every(box => Math.round(box.height) === 36)).toBe(true);
      }
      expect(await page.evaluate(() => document.documentElement.scrollWidth <= innerWidth + 1)).toBe(true);
      await page.screenshot({ path: info.outputPath(`rules-${theme}-${width}.png`), fullPage: true });
    }
  }
  await page.getByRole("button", { name: "下移规则 1", exact: true }).click();
  await expect(page.getByRole("textbox", { name: "规则匹配值" }).first()).toHaveValue("10.0.0.0/8");
  await page.getByRole("button", { name: "删除规则 1", exact: true }).click();
  await expect(page.locator(".rule-card")).toHaveCount(1);
  await expect(page.getByRole("textbox", { name: "规则匹配值" })).toHaveValue("example.com");
  expect(errors).toEqual([]);
});
