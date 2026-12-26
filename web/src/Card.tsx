import { notify } from "./Notices";
import { useLayoutEffect, useEffect, useRef, useState } from "react";
import { motion } from "motion/react";
import {
  active,
  attachment,
  endpoint,
  kinds,
  remaining,
  source,
  stamp,
  statuses,
  validate,
  printable,
  type Item,
  type Draft,
} from "./model";
import { Gallery } from "./Gallery";
import { Audit, Files, Diff } from "./Details";
export type Submission = {
  outcome: "sending" | "accepted" | "unknown" | "idle";
  progress?: number;
  error?: string;
};
type Props = {
  submission?: Submission;
  report: (id: string, value: Submission) => void;
  instant: boolean;
  sharedTitle: boolean;
  sending: Set<string>;
  r: Item;
  now: number;
  online: boolean;
  d: Draft;
  update: (v: Partial<Draft>) => void;
  refresh: () => void;
  single: boolean;
  next?: () => void;
};
function Ranking({ d, r, update }: Pick<Props, "d" | "r" | "update">) {
  const [announcement, say] = useState("");
  const [drag, start] = useState(-1);
  function move(from: number, to: number) {
    const selected = d.selected.slice();
    const [id] = selected.splice(from, 1);
    selected.splice(to, 0, id);
    const row = document.activeElement?.closest(".rank");
    const control = document.activeElement;
    update({ selected });
    requestAnimationFrame(() => {
      if (row?.isConnected && control instanceof HTMLElement) {
        const target = control.matches(":disabled")
          ? row.querySelector<HTMLElement>("button:not([draggable]):enabled")
          : control;
        target?.focus();
      }
    });
    say(
      "编号 " +
        id +
        "，当前第 " +
        (to + 1) +
        " 位，共 " +
        selected.length +
        " 项",
    );
  }
  return (
    <section>
      <h3>按优先级排序</h3>
      {d.selected.map((id, j) => (
        <div
          key={id}
          className="row rank"
          onDragOver={(e) => e.preventDefault()}
          onDrop={(e) => {
            e.preventDefault();
            if (drag >= 0) move(drag, j);
            start(-1);
          }}
        >
          <button
            draggable
            onDragStart={() => start(j)}
            onDragEnd={() => start(-1)}
            aria-label={"拖动编号 " + id}
          >
            ⠿
          </button>
          第 {j + 1} 位 · {id} · {r.options![id - 1]}
          <button disabled={!j} onClick={() => move(j, j - 1)}>
            上移
          </button>
          <button
            disabled={j === d.selected.length - 1}
            onClick={() => move(j, j + 1)}
          >
            下移
          </button>
          <select
            aria-label={"编号 " + id + " 位置"}
            value={j}
            onChange={(e) => move(j, +e.target.value)}
          >
            {d.selected.map((_, i) => (
              <option key={i} value={i}>
                第 {i + 1} 位
              </option>
            ))}
          </select>
        </div>
      ))}
      <small role="status">{announcement}</small>
    </section>
  );
}
function encode(file: File) {
  return new Promise<{ name: string; data: string }>((resolve, reject) => {
    const reader = new FileReader();
    reader.onload = () =>
      resolve({ name: file.name, data: String(reader.result).split(",")[1] });
    reader.onerror = reject;
    reader.readAsDataURL(file);
  });
}
function respond(r: Item, body: object, progress: (n: number) => void) {
  return new Promise<number>((resolve) => {
    const xhr = new XMLHttpRequest();
    xhr.open("POST", endpoint(r.id) + "/respond");
    xhr.timeout = 30000;
    xhr.setRequestHeader("Content-Type", "application/json");
    xhr.setRequestHeader("If-Match", r.updated_at);
    xhr.upload.onprogress = (e) => {
      if (e.lengthComputable) progress(e.loaded / e.total);
    };
    xhr.onloadend = () => resolve(xhr.status);
    xhr.send(JSON.stringify(body));
  });
}
export function Card({
  instant,
  sharedTitle,
  sending,
  submission,
  report,
  r,
  d,
  now,
  online,
  update,
  refresh,
  single,
  next,
}: Props) {
  const [selectionWarning, warn] = useState(""),
    [panel, setPanel] = useState(""),
    [duration, setDuration] = useState(30);
  useEffect(() => {
    setPanel("");
    warn("");
  }, [r.updated_at]);
  const trigger = useRef<HTMLButtonElement>(null),
    later = useRef<HTMLButtonElement>(null);
  function closePanel() {
    setPanel("");
    requestAnimationFrame(() =>
      (panel === "risk" ? trigger : later).current?.focus(),
    );
  }
  const [diffReady, ready] = useState(!r.diff_index);
  const { outcome = "idle", progress = 0 } = submission ?? {};
  const busy = outcome === "sending" || outcome === "accepted";
  const warning = selectionWarning || submission?.error || "";
  const result = useRef<HTMLHeadingElement>(null);
  const done = !active(r),
    can = r.channels.includes("local") && !done;
  const wasActive = useRef(active(r));
  const [hadDraft, rememberDraft] = useState(false);

  useEffect(() => {
    if (
      done &&
      wasActive.current &&
      (d.text || d.selected.length || d.files.length || d.boxes.length)
    )
      rememberDraft(true);
  }, [done]);
  const time = Date.parse(r.expires_at) - now;
  const { min, max, ordered, require_annotate } = r.selection_constraints;
  const { error, annotations } = validate(d, r);
  const count = d.selected.length;
  const previousCount = useRef(count);
  const digit = useRef<HTMLElement>(null);
  useLayoutEffect(() => {
    // Removing keyboard/reduced-motion overrides must not restart a finished roll.
    digit.current?.classList.toggle(
      "roll",
      !instant && previousCount.current !== count,
    );
    previousCount.current = count;
  }, [count, instant]);
  const review = r.kind === "review",
    confirm = r.kind === "confirm",
    upload = r.kind === "ask" || r.allow_file;
  const disabled = sending.has(r.id) || !online || busy || time <= 0;
  const via = r.answered_via === "bb" ? "BB" : r.answered_via;
  useEffect(() => {
    if (done && wasActive.current) result.current?.focus();
    wasActive.current = !done;
  }, [done]);
  function toggle(i: number) {
    const selected = d.selected;
    warn("");
    if (selected.includes(i))
      update({ selected: selected.filter((n) => n !== i) });
    else if (max === 1) update({ selected: [i] });
    else if (count >= max) warn("已选满 " + max + "，请先取消一项再选 " + i);
    else update({ selected: [...selected, i] });
  }
  async function send(action: string) {
    if (disabled || !can || sending.has(r.id)) return;
    sending.add(r.id);
    report(r.id, { outcome: "sending" });
    warn("");

    try {
      const body =
        action === "snooze"
          ? { action, duration: duration + "m" }
          : confirm
            ? { action }
            : r.options
              ? { action, selected: d.selected, annotations, note: d.text }
              : {
                  action,
                  text: d.text,
                  attachments: await Promise.all(d.files.map(encode)),
                };
      const status = await respond(r, body, (progress) =>
        report(r.id, { outcome: "sending", progress }),
      );
      setPanel("");
      if (status === 200) {
        report(r.id, { outcome: action === "snooze" ? "idle" : "accepted" });
        notify(r.short_id + (action === "snooze" ? " 已延迟" : " 已提交"));
      } else {
        const unknown = status === 0 || status >= 500;
        report(r.id, {
          outcome: unknown ? "unknown" : "idle",
          error: unknown
            ? "结果未知，正在核对，请勿重发"
            : status === 409
              ? "请求已变化，正在核对结果"
              : "未提交，请检查输入及文件",
        });
      }
      refresh();
    } catch {
      report(r.id, { outcome: "idle", error: "读取失败，请重新选择文件" });
    } finally {
      sending.delete(r.id);
    }
  }
  function addFiles(list: FileList | null) {
    if (list?.length) update({ files: [...d.files, ...list] });
  }

  const answer = {
    ...d,
    selected: r.response_json?.selected || [],
    boxes: r.response_json?.annotations || [],
  };
  const textProps = {
    value: d.text,
    onChange: (e: React.ChangeEvent<HTMLInputElement | HTMLTextAreaElement>) =>
      update({ text: e.target.value }),
  };
  return (
    <article className="panel stack">
      <div className="row">
        <code>{r.short_id}</code>
        <span className="badge">{kinds[r.kind]}</span>
        {!single && (
          <a
            className="end"
            href={"/r/" + r.id}
            target="_blank"
            rel="noreferrer"
          >
            独立打开 ↗
          </a>
        )}
      </div>
      <small>
        {source(r)} · 截止 {stamp(r.expires_at)}
      </small>
      {!done && (
        <strong className={time <= 300000 ? "urgent" : ""}>
          {r.status === "snoozed" ? "已延迟，仍待答复 · " : ""}
          {remaining(time)}
        </strong>
      )}
      {r.danger && <strong className="danger">高风险 · 请核对影响范围</strong>}
      <h2 tabIndex={-1}>
        <motion.span
          style={{ display: "block" }}
          layoutId={sharedTitle ? "title-" + r.id : undefined}
          transition={{ duration: 0.24 }}
        >
          {r.title}
        </motion.span>
      </h2>
      {r.body && <div className="body">{r.body}</div>}
      {done && (
        <section className="result">
          <h2 ref={result} tabIndex={-1}>
            {via ? "已通过 " + via + " 处理 · " : ""}
            {r.response_json?.action === "approve"
              ? "已批准"
              : statuses[r.status]}
          </h2>
          {hadDraft && outcome === "idle" && <p>本页草稿未提交</p>}
          {hadDraft && outcome === "unknown" && (
            <p>未确认本页提交，请核对以下结果</p>
          )}
          <p>
            {stamp(r.updated_at)} · 答复人 {r.answered_by || "未记录"}
          </p>
          {r.response_json ? (
            <pre>{printable(r.response_json)}</pre>
          ) : (
            "暂无返回"
          )}
          <Files r={r} files={r.response_json?.attachments} />
          {next && <button onClick={next}>下一条</button>}
        </section>
      )}
      {r.diff_index && (
        <Diff
          url={attachment(r, r.attachments![r.diff_index - 1])}
          ready={ready}
        />
      )}
      {(!review || done) && <Files r={r} files={r.attachments} />}
      {!can && !done && <p>请在指定通道答复 · {r.channels.join("、")}</p>}
      <fieldset disabled={busy && !done} className="stack">
        {r.options && (
          <strong>
            从 {r.options.length} {review ? "张" : "项"}选{" "}
            {min === max ? min : min + "–" + max} {review ? "张" : "项"}
            {require_annotate ? " · 必须批注" : ""}
          </strong>
        )}
        {review ? (
          <Gallery
            key={String(can)}
            {...{ r, update, toggle, instant }}
            d={can ? d : answer}
            readonly={!can}
          />
        ) : (
          r.options?.map((o, k) => (
            <label key={k} className="option">
              <input
                type={max === 1 ? "radio" : "checkbox"}
                name={r.id}
                checked={(can ? d : answer).selected.includes(k + 1)}
                disabled={!can}
                onChange={() => toggle(k + 1)}
              />
              {k + 1} · {o}
            </label>
          ))
        )}
        {can && ordered && <Ranking {...{ d, r, update }} />}
        {can && !confirm && (
          <label>
            {r.options ? "补充说明（可选）" : "你的答复"}
            {r.multiline || r.kind === "ask" || r.options ? (
              <textarea {...textProps} />
            ) : (
              <input {...textProps} />
            )}
          </label>
        )}
        {can && upload && (
          <div
            className="drop"
            onDragOver={(e) => e.preventDefault()}
            onDrop={(e) => {
              e.preventDefault();
              if (!busy) addFiles(e.dataTransfer.files);
            }}
          >
            <label>
              选择文件或拖入 · 合计 ≤ 8 MiB
              <input
                type="file"
                multiple
                onChange={(e) => {
                  addFiles(e.target.files);
                  e.target.value = "";
                }}
              />
            </label>
            {d.files.map((f, i) => (
              <p key={i}>
                {f.name} · {f.size} B{" "}
                <button
                  onClick={() =>
                    update({ files: d.files.filter((_, j) => i !== j) })
                  }
                >
                  移除
                </button>
              </p>
            ))}
          </div>
        )}
      </fieldset>
      {can && (
        <footer className="stack">
          {r.options && (
            <div aria-live="polite">
              已选{" "}
              <b
                ref={digit}
                key={count}
                className="digit"
                onAnimationEnd={(e) => e.currentTarget.classList.remove("roll")}
              >
                {count}
              </b>
              /{max}{" "}
              {count > 0 &&
                " · " + (review ? "图 " : "") + d.selected.join("、")}
              {!!d.boxes.length &&
                " · " +
                  annotations.length +
                  " 条批注，排除 " +
                  (d.boxes.length - annotations.length) +
                  " 条"}
            </div>
          )}
          <strong role="alert">
            {!online
              ? "等待重新同步"
              : (warning.includes("正在核对")
                  ? "已重新核对，仍待答复，请确认后再提交"
                  : warning) ||
                error ||
                (!diffReady ? "读取差异后可批准或提交" : "")}
          </strong>
          {busy ? (
            <button disabled className="loading">
              提交中
              {d.files.length > 0 && (
                <>
                  <span style={{ transform: "scaleX(" + progress + ")" }} />
                  {Math.round(progress * 100)}%
                </>
              )}
            </button>
          ) : confirm ? (
            <div
              className="row"
              onKeyDown={(e) => {
                if (e.key === "Escape" && panel) closePanel();
              }}
            >
              {!panel ? (
                <>
                  <button
                    ref={trigger}
                    aria-expanded={r.danger ? false : undefined}
                    className="primary"
                    disabled={disabled || !diffReady}
                    onClick={() =>
                      r.danger ? setPanel("risk") : send("approve")
                    }
                  >
                    批准
                  </button>
                  <button
                    className="danger"
                    disabled={disabled}
                    onClick={() => send("reject")}
                  >
                    拒绝
                  </button>
                  <button
                    ref={later}
                    aria-expanded={false}
                    disabled={disabled}
                    onClick={() => setPanel("later")}
                  >
                    稍后
                  </button>
                </>
              ) : (
                <motion.div
                  className="stack inset"
                  initial={instant ? false : { opacity: 0, scale: 0.98 }}
                  animate={{ opacity: 1, scale: 1 }}
                  transition={{ type: "spring", stiffness: 400, damping: 32 }}
                >
                  {panel === "later" ? (
                    <>
                      <select
                        autoFocus
                        aria-label="顺延时长"
                        value={duration}
                        onChange={(e) => setDuration(+e.target.value)}
                      >
                        <option value={30}>+30 分钟</option>
                        <option value={60}>+1 小时</option>
                      </select>
                      {stamp(r.expires_at)} →{" "}
                      {stamp(
                        new Date(
                          Date.parse(r.expires_at) + duration * 60000,
                        ).toISOString(),
                      )}
                    </>
                  ) : (
                    <strong>
                      {r.title} · {r.body || "请核对操作后果"}
                    </strong>
                  )}
                  <div className="row">
                    <button
                      className="primary"
                      disabled={disabled}
                      onClick={() =>
                        send(panel === "later" ? "snooze" : "approve")
                      }
                    >
                      {panel === "later"
                        ? "确认顺延"
                        : "批准「" + r.title + "」"}
                    </button>
                    <button autoFocus={panel === "risk"} onClick={closePanel}>
                      返回
                    </button>
                  </div>
                </motion.div>
              )}
            </div>
          ) : (
            <button
              className="primary"
              disabled={disabled || !!error || !diffReady}
              onClick={() => send("answer")}
            >
              {review
                ? "提交 " +
                  count +
                  " 张" +
                  (annotations.length
                    ? "及 " + annotations.length + " 条批注"
                    : "")
                : r.options
                  ? "提交选择"
                  : "提交答复"}
            </button>
          )}
        </footer>
      )}
      {done && <Audit r={r} refresh={refresh} />}
    </article>
  );
}
