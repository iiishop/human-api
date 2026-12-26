import { useEffect, useRef, useState } from "react";
import {
  api,
  attachment,
  endpoint,
  printable,
  stamp,
  statuses,
  type Item,
  type Asset,
} from "./model";
import { Copy as Icon } from "lucide-react";
export function Copy({ value }: { value: string }) {
  const [state, set] = useState("复制");
  const busy = useRef(false),
    timer = useRef<number>(0);
  useEffect(() => () => clearTimeout(timer.current), []);
  async function copy() {
    if (busy.current) return;
    busy.current = true;
    try {
      await navigator.clipboard.writeText(value);
      set("已复制");
    } catch {
      set("未复制，请手动选择");
    }
    timer.current = window.setTimeout(() => {
      set("复制");
      busy.current = false;
    }, 1500);
  }
  return (
    <button onClick={copy} aria-live="polite">
      <Icon />
      <span key={state} className="fade">
        {state}
      </span>
    </button>
  );
}
function download(url: string, name: string, onFail: () => void) {
  fetch(url)
    .then(async (res) => {
      if (!res.ok) throw res.status;
      const link = document.createElement("a");
      link.href = URL.createObjectURL(await res.blob());
      link.download = name;
      link.click();
      setTimeout(() => URL.revokeObjectURL(link.href), 30000);
    })
    .catch(onFail);
}
export function Files({ r, files }: { r: Item; files?: Asset[] }) {
  const [lost, set] = useState("");
  return files?.map((a) => (
    <div className="row" key={a.id}>
      <button
        onClick={() => download(attachment(r, a), a.name, () => set(a.id))}
      >
        下载 {a.name} · {a.size} B
      </button>
      {lost === a.id && "原文件不可用"}
    </div>
  ));
}
export function Diff({
  url,
  ready,
}: {
  url: string;
  ready: (ok: boolean) => void;
}) {
  const [lines, set] = useState<string[]>([]),
    [fail, error] = useState(false),
    [key, retry] = useState(0);
  useEffect(() => {
    let ignore = false;
    fetch(url)
      .then(async (res) => {
        if (!res.ok) throw res.status;
        const text = await res.text();
        if (!ignore) {
          set(text.split("\n"));
          ready(true);
        }
      })
      .catch(() => {
        if (!ignore) error(true);
      });
    return () => {
      ignore = true;
    };
  }, [url, key, ready]);
  if (fail)
    return (
      <button
        onClick={() => {
          error(false);
          retry(key + 1);
        }}
      >
        差异不可用 · 重载
      </button>
    );
  if (!lines.length) return <p>读取差异中</p>;
  return (
    <>
      <b>
        变更 +{lines.filter((l) => /^\+(?!\+\+)/.test(l)).length} −
        {lines.filter((l) => /^-(?!--)/.test(l)).length}
      </b>
      <pre>
        {lines.map((line, i) => (
          <span
            className={
              line.startsWith("+") ? "add" : line.startsWith("-") ? "del" : ""
            }
            key={i}
          >
            {i + 1}　{line}
            {"\n"}
          </span>
        ))}
      </pre>
    </>
  );
}
type Entry = {
  event: string;
  at: string;
  channel?: string;
  status?: string;
  expires_at?: string;
};
const names: Record<string, string> = {
  request: "创建",
  reminder: "顺延",
  resolution: "结束",
  delivered_request: "已投递",
  delivered_reminder: "提醒已投递",
  delivered_resolution: "回执已投递",
};
export function Audit({ r, refresh }: { r: Item; refresh: () => void }) {
  const [events, set] = useState<Entry[]>([]),
    [key, retry] = useState(0);
  useEffect(() => {
    let ignored = false;
    api<Entry[]>(endpoint(r.id) + "/audit")
      .then((rows) => {
        if (!ignored) set(rows);
      })
      .catch(() => {
        if (!ignored) set([]);
      });
    return () => {
      ignored = true;
    };
  }, [r.id, r.updated_at, key]);
  const { response_json, ...request } = r;
  return (
    <section>
      <div className="row">
        <h2>时间线</h2>
        <button
          onClick={() => {
            retry(key + 1);
            refresh();
          }}
        >
          刷新记录
        </button>
      </div>
      {!events.length && <p>暂无记录</p>}
      {events.map((e, i) => (
        <p key={i}>
          {names[e.event] || e.event} {e.channel} {statuses[e.status || ""]} ·{" "}
          {stamp(e.at)}
          {e.event === "reminder" &&
            e.expires_at &&
            " → " + stamp(e.expires_at)}
        </p>
      ))}
      {["请求 JSON", "返回 JSON"].map((label, i) => {
        const value = printable(i ? response_json : request);
        return (
          <details key={label}>
            <summary>{label}</summary>
            {value ? (
              <>
                <Copy value={value} />
                <pre>{value}</pre>
              </>
            ) : (
              "暂无返回"
            )}
          </details>
        );
      })}
    </section>
  );
}
