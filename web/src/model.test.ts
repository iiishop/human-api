import { expect, it } from "vitest";
import { blank, validate, printable, remaining, type Item } from "./model";
import { rectangle } from "./Gallery";
const review = {
  options: ["a", "b", "c"],
  kind: "review",
  selection_constraints: { min: 2, max: 2, require_annotate: true },
} as Item;
it("keeps original indices across reverse drag and deselection", () => {
  const b = rectangle(3, { x: 0.5, y: 0.6 }, { x: 0.1, y: 0.2 });
  expect(b).toEqual({
    index: 3,
    x: 0.1,
    y: 0.2,
    width: 0.4,
    height: 0.4,
    note: "",
  });
  const draft = { ...blank(), boxes: [b], selected: [3, 1] };
  expect(validate(draft, review).error).toMatch(/意见/);
  b.note = "边缘";
  expect(validate(draft, review).annotations).toEqual([b]);
  draft.selected = [1, 2];
  expect(validate(draft, review).annotations).toEqual([]);
  expect(validate(draft, review).error).toMatch(/至少/);
  draft.selected = [1];
  expect(validate(draft, review).error).toMatch(/还差/);
});
it("serializes only redacted audit copies", () => {
  const text = printable({
    access_token: "private",
    idempotency_key: "private",
    body: "https://admin:private@example.org/c?key=private",
    note: "Bearer private",
  });
  expect(text).not.toContain("private");
  expect(text).toContain("example.org");
});
it("stops at server deadline and handles fractional seconds", () => {
  expect(remaining(1)).toBe("剩 00:01");
  expect(remaining(0)).toContain("核对");
  expect(remaining(3600000)).toBe("剩 1 小时 00 分");
});
it("does not allow a partial upload", () => {
  const draft = { ...blank(), text: "notes", files: [new File([], "bad")] };
  expect(
    validate(draft, { kind: "ask", selection_constraints: {} } as Item).error,
  ).toContain("文件");
});
