export type Asset = { name: string; id: string; size: number };
export type Box = {
  index: number;
  x: number;
  y: number;
  width: number;
  height: number;
  note: string;
};
export type Item = {
  id: string;
  short_id: string;
  title: string;
  body?: string;
  danger?: boolean;
  kind: string;
  source_host: string;
  source_app: string;
  status: string;
  channels: string[];
  expires_at: string;
  updated_at: string;
  created_at: string;
  answered_via?: string;
  answered_by?: string;
  response_json?: {
    action: string;
    attachments?: Asset[];
    annotations?: Box[];
    selected?: number[];
    text?: string;
    note?: string;
  };
  options?: string[];
  attachments?: Asset[];
  selection_constraints: {
    min: number;
    max: number;
    ordered?: boolean;
    allow_annotate?: boolean;
    require_annotate?: boolean;
  };
  multiline?: boolean;
  allow_file?: boolean;
  diff_index?: number;
};
export type Draft = {
  text: string;
  files: File[];
  selected: number[];
  boxes: Box[];
};
export const blank = (): Draft => ({
  text: "",
  files: [],
  selected: [],
  boxes: [],
});
export const kinds: Record<string, string> = {
  ask: "问答",
  input: "输入",
  review: "选图",
  confirm: "确认",
  choose: "选择",
};
export const statuses: Record<string, string> = {
  pending: "待答复",
  snoozed: "已延迟",
  answered: "已答复",
  rejected: "已拒绝",
  expired: "已过期",
  cancelled: "已取消",
};
export const active = (r: Item) => ["pending", "snoozed"].includes(r.status);
export const stamp = (t: string) =>
  new Date(t).toLocaleString("zh-CN", { timeZoneName: "short" });
export const source = (r: Item) =>
  [r.source_host, r.source_app].filter(Boolean).join(" / ") || "来源未提供";
export const endpoint = (id: string) =>
  "/api/requests/" + encodeURIComponent(id);
export const attachment = (r: Item, a: Asset) =>
  endpoint(r.id) + "/attachments/" + encodeURIComponent(a.id);
export function remaining(ms: number) {
  if (ms <= 0) return "正在核对是否过期";
  const sec = Math.ceil(ms / 1000),
    m = Math.floor(sec / 60);
  const pad = (i: number) => String(i).padStart(2, "0");
  return (
    "剩 " +
    (m >= 60
      ? Math.floor(m / 60) + " 小时 " + pad(m % 60) + " 分"
      : pad(m) + ":" + pad(sec % 60))
  );
}
export function validate(d: Draft, r: Item) {
  const { min, max, require_annotate } = r.selection_constraints;
  const annotations = d.boxes.filter((b) => d.selected.includes(b.index));
  let error = "";
  if (r.options) {
    if (d.selected.length < min)
      error =
        "还差 " +
        (min - d.selected.length) +
        (r.kind === "review" ? " 张" : " 项");
    else if (d.selected.length > max) error = "最多选 " + max;
    else if (require_annotate && !annotations.length)
      error = "至少添加一条批注";
    else if (annotations.some((b) => !b.note.trim()))
      error = "请补全批注意见或删除空框";
  } else if (r.kind !== "confirm") {
    if (
      d.files.some((f) => !f.size) ||
      d.files.reduce((s, f) => s + f.size, 0) > 8388608
    )
      error = "文件不能为空，合计不得超过 8 MiB";
    else if (!d.text.trim() && !d.files.length)
      error = "请填写答复或选择允许的附件";
  }
  return { annotations, error };
}
export function redact(text: string) {
  return text
    .replace(/(https?:\/\/)[^/\s@]+@/gi, "$1…@")
    .replace(/(https?:\/\/[^\s?#]+)[?#]\S+/gi, "$1?…")
    .replace(
      /((?:bearer|token|password|secret|signature|api[_-]?key)\s*[:= ]\s*)\S+/gi,
      "$1…",
    );
}
export function printable(value: unknown) {
  return JSON.stringify(
    value,
    (key, v) =>
      /password|token|secret|signature|idempotency_key|^data$/i.test(key)
        ? "…"
        : typeof v === "string"
          ? redact(v)
          : v,
    2,
  );
}
export async function api<T>(
  path: string,
  options: RequestInit = {},
): Promise<T> {
  const res = await fetch(path, {
    signal: AbortSignal.timeout(15000),
    ...options,
  });
  if (!res.ok) throw res.status;
  return res.json();
}
