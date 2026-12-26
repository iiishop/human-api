import { useInstantMotion } from "./motion";
import { Notices } from "./Notices";
import { useState, useEffect, useRef } from "react";
import { createRoot } from "react-dom/client";
import { MotionConfig, motion } from "motion/react";
import { Hand, Inbox, History, Radio } from "lucide-react";
import {
  active,
  blank,
  kinds,
  remaining,
  source,
  stamp,
  statuses,
  type Draft,
  type Item,
} from "./model";
import { useFeed } from "./feed";
import { Card, type Submission } from "./Card";
import { Channels } from "./Channels";
import { Copy } from "./Details";
import "./style.css";

const single = location.pathname.match(/^\/r\/([^/]+)/)?.[1] || "";
const historyPage = location.pathname === "/history",
  channels = location.pathname === "/channels";
const example = 'human ask "预览版叫什么？"';
const wide = matchMedia("(min-width:63rem)");
function App() {
  // A submission outlives the keyed card. Keep only transport state here, never the reply body.
  const sending = useRef(new Set<string>());
  const [submissions, setSubmissions] = useState<Record<string, Submission>>(
    {},
  );
  function report(key: string, submission: Submission) {
    setSubmissions((prev) => ({ ...prev, [key]: submission }));
  }
  const [id, pick] = useState(single),
    [drafts, save] = useState<Record<string, Draft>>({});
  const { rows, online, now, delivery, sync, last, retry, refresh } = useFeed(
    single,
    id,
  );
  const [filters, filter] = useState<Record<string, string[]>>({});
  const [order, freeze] = useState<string[]>([]);
  const [desktop, resize] = useState(wide.matches);
  const initial = useRef(true),
    anchor = useRef(0);
  const reduced = useInstantMotion();

  const pending = rows.filter(active);
  const items = historyPage ? rows.filter((r) => !active(r)) : pending;
  const groups: Record<string, (r: Item) => string[]> = {
    状态: (r) => [statuses[r.status]],
    类型: (r) => [kinds[r.kind]],
    来源主机: (r) => [r.source_host || "未提供"],
    投递通道: (r) => delivery[r.id] || ["未记录"],
  };
  const sorted = items
    .filter((r) =>
      Object.entries(filters).every(
        ([k, v]) => !v.length || groups[k](r).some((x) => v.includes(x)),
      ),
    )
    .sort((a, b) =>
      historyPage
        ? Date.parse(b.updated_at) - Date.parse(a.updated_at)
        : Number(a.status === "snoozed") - Number(b.status === "snoozed") ||
          Date.parse(a.expires_at) - Date.parse(b.expires_at) ||
          Date.parse(a.created_at) - Date.parse(b.created_at),
    );
  const byId = new Map(sorted.map((r) => [r.id, r]));
  const list =
    order.length && !historyPage
      ? order
          .flatMap((key) => byId.get(key) ?? [])
          .sort(
            (a, b) =>
              Number(a.status === "snoozed") - Number(b.status === "snoozed"),
          )
      : sorted;
  const current = rows.find((r) => r.id === id || !!single);
  const additions = sorted.length - list.length;
  const next = sorted.find((r) => r.id !== id);
  function select(key: string) {
    anchor.current = scrollY;
    pick(key);
    freeze(sorted.map((r) => r.id));
    if (!wide.matches)
      requestAnimationFrame(() => {
        scrollTo(0, 0);
        document.querySelector<HTMLElement>("article h2")?.focus();
      });
  }
  useEffect(() => {
    const change = () => resize(wide.matches);
    wide.addEventListener("change", change);
    return () => wide.removeEventListener("change", change);
  }, []);
  useEffect(() => {
    if (!single && !channels && initial.current && sorted.length) {
      initial.current = false;
      if (desktop) select(sorted[0].id);
    }
    if (sync.includes("权限")) {
      save({});
      setSubmissions({});
      pick(single);
      freeze([]);
      initial.current = true;
    } else
      save((old) =>
        Object.fromEntries(
          Object.entries(old).filter(([key]) =>
            rows.some(
              (r) => r.id === key && active(r) && r.channels.includes("local"),
            ),
          ),
        ),
      );
  }, [rows]);
  useEffect(() => {
    const activeIds = new Set(rows.filter(active).map((r) => r.id));
    setSubmissions((prev) => {
      const keep = Object.entries(prev).filter(
        ([key, entry]) =>
          entry.outcome === "sending" ||
          key === current?.id ||
          activeIds.has(key),
      );
      return keep.length === Object.keys(prev).length
        ? prev
        : Object.fromEntries(keep);
    });
  }, [rows, current?.id]);
  useEffect(() => {
    function before(e: BeforeUnloadEvent) {
      e.preventDefault();
      e.returnValue = true;
    }
    if (Object.keys(drafts).length)
      window.addEventListener("beforeunload", before);
    return () => window.removeEventListener("beforeunload", before);
  }, [drafts]);
  function back() {
    pick("");
    freeze([]);
    requestAnimationFrame(() => {
      scrollTo(0, anchor.current);
      (
        document.getElementById("row" + id) ||
        document.querySelector<HTMLElement>("h1")
      )?.focus({ preventScroll: true });
    });
  }
  const state = (
    <div role="status" className={"row sync " + (online ? "ok" : "urgent")}>
      <span>● {sync}</span>
      {!online && (
        <>
          {last && "上次同步 " + last}
          <button onClick={retry}>重新连接</button>
        </>
      )}
    </div>
  );
  const details = current ? (
    <Card
      instant={reduced}
      sharedTitle={!desktop && !single && !reduced}
      sending={sending.current}
      submission={submissions[current.id]}
      report={report}
      key={id}
      r={current}
      now={now}
      online={online}
      refresh={refresh}
      single={!!single}
      next={!single && !historyPage && next ? () => select(next.id) : undefined}
      d={drafts[id] || blank()}
      update={(v) =>
        save((old) => ({ ...old, [id]: { ...(old[id] || blank()), ...v } }))
      }
    />
  ) : (
    <div className="panel">{online ? "选择请求查看详情" : sync}</div>
  );
  const brand = (
    <strong className="brand">
      <Hand />
      human-api
    </strong>
  );
  if (single)
    return (
      <main className={current?.kind === "review" ? "" : "compact"}>
        <header>
          {brand}
          {state}
        </header>
        {details}
      </main>
    );
  return (
    <main>
      <header>
        {brand}
        <nav>
          <a
            href="/"
            aria-current={!channels && !historyPage ? "page" : undefined}
          >
            <Inbox />
            待办 {pending.length}
          </a>
          <a href="/history" aria-current={historyPage ? "page" : undefined}>
            <History />
            历史
          </a>
          <a href="/channels" aria-current={channels ? "page" : undefined}>
            <Radio />
            通道
          </a>
        </nav>
        {state}
      </header>
      {channels ? (
        <Channels />
      ) : (
        <>
          {!desktop && current ? (
            <button onClick={back}>
              ← 返回{historyPage ? "历史" : "待办"}
            </button>
          ) : (
            <div className="row">
              <h1 tabIndex={-1}>{historyPage ? "历史审计" : "待办收件箱"}</h1>
              <small>{sorted.length} 条</small>
            </div>
          )}
          {historyPage && (desktop || !current) && (
            <div className="panel row filters">
              {Object.entries(groups).map(([k, get]) => (
                <details key={k}>
                  <summary>
                    {k} {filters[k]?.length || ""}
                  </summary>
                  {[
                    ...new Set(items.flatMap(get).concat(filters[k] || [])),
                  ].map((v) => (
                    <label key={v}>
                      <input
                        type="checkbox"
                        checked={filters[k]?.includes(v) || false}
                        onChange={(e) => {
                          filter({
                            ...filters,
                            [k]: e.target.checked
                              ? [...(filters[k] || []), v]
                              : filters[k].filter((x) => x !== v),
                          });
                          pick("");
                        }}
                      />
                      {v}
                    </label>
                  ))}
                </details>
              ))}
              <button onClick={() => filter({})}>清除筛选</button>
            </div>
          )}
          <div className="split">
            {(desktop || !current) && (
              <div className="panel stack queue">
                {additions > 0 && (
                  <button onClick={() => freeze(sorted.map((r) => r.id))}>
                    有 {additions} 条新待办 · 查看
                  </button>
                )}
                {!list.length && !additions && (
                  <>
                    {online ? (
                      <>
                        <h2>
                          {historyPage ? "没有匹配记录" : "没有待处理请求"}
                        </h2>
                        {!historyPage && (
                          <>
                            <a href="/history">查看历史</a>
                            <code>{example}</code>
                            <Copy value={example} />
                          </>
                        )}
                      </>
                    ) : (
                      sync
                    )}
                  </>
                )}
                {list.map((r, j) => {
                  const left = Date.parse(r.expires_at) - now;
                  return (
                    <div key={r.id}>
                      {r.status === "snoozed" &&
                        list[j - 1]?.status !== "snoozed" && <h3>稍后</h3>}
                      <button
                        id={"row" + r.id}
                        className="entry"
                        aria-pressed={id === r.id}
                        onClick={() => select(r.id)}
                      >
                        <span className="row">
                          <code>{r.short_id}</code>
                          {kinds[r.kind]}
                          <small
                            className={
                              !historyPage && left <= 300000 ? "urgent" : ""
                            }
                          >
                            {historyPage
                              ? statuses[r.status]
                              : (left <= 300000 ? "即将截止 · " : "") +
                                remaining(left)}
                          </small>
                        </span>
                        <motion.b
                          layoutId={
                            !desktop && !reduced ? "title-" + r.id : undefined
                          }
                          transition={{ duration: 0.24 }}
                        >
                          {r.title}
                        </motion.b>
                        <small>
                          {source(r)}
                          {r.danger ? " · 高风险" : ""}
                        </small>
                        {historyPage && (
                          <small>
                            答复来自 {r.answered_via || "未记录"} ·{" "}
                            {stamp(r.updated_at)}
                          </small>
                        )}
                      </button>
                    </div>
                  );
                })}
              </div>
            )}
            {(current || (desktop && sorted.length > 0)) && (
              <motion.div
                key={id}
                initial={desktop || reduced ? false : { opacity: 0, y: 8 }}
                animate={{ opacity: 1, y: 0 }}
                transition={{ duration: 0.24 }}
              >
                {details}
              </motion.div>
            )}
          </div>
        </>
      )}
    </main>
  );
}
createRoot(document.getElementById("root")!).render(
  <MotionConfig reducedMotion="user">
    <App />
    <Notices />
  </MotionConfig>,
);
