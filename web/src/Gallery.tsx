import {
  useRef,
  useState,
  useEffect,
  useLayoutEffect,
  type PointerEvent,
} from "react";
import { motion } from "motion/react";
import { attachment, type Item, type Box, type Draft } from "./model";
import { ZoomIn, Check } from "lucide-react";
type Props = {
  r: Item;
  d: Draft;
  update: (v: Partial<Draft>) => void;
  toggle: (i: number) => void;
  readonly: boolean;
  instant: boolean;
};
const clamp = (v: number, max = 1) => Math.max(0, Math.min(max, v));
const round = (v: number) => Math.round(v * 1e6) / 1e6;
type Point = { x: number; y: number };
export function rectangle(index: number, a: Point, b: Point): Box {
  const x = round(Math.min(a.x, b.x)),
    y = round(Math.min(a.y, b.y));
  return {
    index,
    x,
    y,
    width: round(Math.max(a.x, b.x) - x),
    height: round(Math.max(a.y, b.y) - y),
    note: "",
  };
}
function Picture({
  url,
  index,
  loaded,
}: {
  url: string;
  index: number;
  loaded?: (img: HTMLImageElement) => void;
}) {
  const [fail, error] = useState(false),
    [src, set] = useState("");
  useEffect(() => {
    if (fail) return;
    let stale = false,
      local = "";
    const controller = new AbortController();
    fetch(url, { signal: controller.signal })
      .then(async (res) => {
        if (!res.ok) throw res.status;
        const blob = await res.blob();
        if (stale) return;
        local = URL.createObjectURL(blob);
        set(local);
      })
      .catch(() => {
        if (!stale) error(true);
      });
    return () => {
      stale = true;
      controller.abort();
      if (local) URL.revokeObjectURL(local);
    };
  }, [url, fail]);
  return fail ? (
    <button
      onClick={() => {
        set("");
        error(false);
      }}
    >
      重试图 {index}
    </button>
  ) : src ? (
    <img
      draggable={false}
      src={src}
      alt={"图 " + index}
      onLoad={(e) => loaded?.(e.currentTarget)}
      onError={() => error(true)}
    />
  ) : (
    <small>载入中</small>
  );
}
export function Gallery(props: Props) {
  const { r, d, readonly, toggle } = props;
  const trigger = useRef<HTMLButtonElement>(null);
  const [open, setOpen] = useState(0);
  const [blocked, block] = useState(0);
  const max = r.selection_constraints.max;
  const warning = blocked
    ? "已选满 " + max + " 张，先取消一张再选图 " + blocked
    : "";
  function choose(i: number) {
    if (max > 1 && d.selected.length >= max && !d.selected.includes(i)) {
      block(i);
      return;
    }
    block(0);
    toggle(i);
  }
  useLayoutEffect(() => {
    if (blocked && !open)
      document
        .getElementById("limit-" + blocked)
        ?.scrollIntoView({ block: "nearest" });
  }, [blocked, open]);

  return (
    <>
      <div className="gallery">
        {r.attachments!.map((a, k) => {
          const i = k + 1,
            pos = d.selected.indexOf(i),
            count = d.boxes.filter((b) => b.index === i).length;
          return (
            <div key={a.id} className="stack tile">
              <div className="thumb">
                <Picture index={i} url={attachment(r, a)} />
                <button
                  aria-label={"放大图 " + i}
                  onClick={(e) => {
                    block(0);
                    trigger.current = e.currentTarget;
                    setOpen(i);
                  }}
                >
                  <span>{i}</span>
                  <ZoomIn />
                  {pos >= 0 && (
                    <b>
                      <Check />第 {pos + 1} 选
                    </b>
                  )}
                </button>
              </div>
              {!readonly && (
                <button
                  aria-describedby={blocked === i ? "limit-" + i : undefined}
                  aria-pressed={pos >= 0}
                  onClick={() => choose(i)}
                >
                  {pos >= 0 ? "✓ 已选图 " : "选图 "}
                  {i}
                </button>
              )}
              {blocked === i && !open && (
                <strong id={"limit-" + i} role="alert">
                  {warning}
                </strong>
              )}
              {!!count && (
                <small>
                  {count} 条批注{pos < 0 ? "暂存，重新选入才提交" : ""}
                </small>
              )}
            </div>
          );
        })}
      </div>
      {open > 0 && (
        <Studio
          {...props}
          start={open}
          toggle={choose}
          warning={warning}
          clear={() => block(0)}
          trigger={trigger.current}
          close={() => {
            block(0);
            setOpen(0);
            requestAnimationFrame(() =>
              trigger.current?.focus({ preventScroll: true }),
            );
          }}
        />
      )}
    </>
  );
}
type View = { scale: number; x: number; y: number };
const fit = { scale: 1, x: 0, y: 0 };
function Studio({
  r,
  d,
  toggle,
  update,
  readonly,
  start,
  trigger,
  close,
  warning,
  clear,
  instant,
}: Props & {
  warning: string;
  clear: () => void;
  trigger: HTMLButtonElement | null;
  start: number;
  close: () => void;
}) {
  const modal = useRef<HTMLDialogElement>(null);
  const limit = useRef<HTMLElement>(null);
  useLayoutEffect(() => {
    if (warning) limit.current?.scrollIntoView({ block: "nearest" });
  }, [warning]);
  const [index, show] = useState(start),
    [mode, tool] = useState("浏览"),
    [view, zoom] = useState(fit);
  const [pair, compare] = useState<number[]>([]),
    [side, setSide] = useState(0);
  const [msg, say] = useState(""),
    [focus, highlight] = useState(-1);
  const [past, undo] = useState<Box[][]>([]),
    [future, redo] = useState<Box[][]>([]);

  const selected = d.selected.includes(index),
    annotate = r.selection_constraints.allow_annotate && !readonly;
  const boxes = d.boxes.filter((b) => b.index === index);
  const [actual, size] = useState(1);
  const [narrow, compact] = useState(window.innerWidth < 900);
  useLayoutEffect(() => {
    const node = modal.current!;
    node.showModal();
    if (trigger && !instant) {
      const from = trigger.getBoundingClientRect(),
        to = node.getBoundingClientRect();
      const x = from.x + from.width / 2 - to.x - to.width / 2,
        y = from.y + from.height / 2 - to.y - to.height / 2;
      node.animate(
        [
          {
            transform:
              "translate(" +
              x +
              "px," +
              y +
              "px) scale(" +
              Math.max(0.35, from.width / to.width) +
              ")",
            opacity: 0,
          },
          { transform: "none", opacity: 1 },
        ],
        { duration: 350, easing: "cubic-bezier(.23,1,.32,1)" },
      );
    }
    const resize = () => compact(window.innerWidth < 900);
    window.addEventListener("resize", resize);
    return () => {
      node.close();
      window.removeEventListener("resize", resize);
    };
  }, []);
  function go(i: number) {
    clear();
    show(i);
    tool("浏览");
    highlight(-1);
    undo([]);
    redo([]);
    say("");
    if (pair.length !== 2) zoom(fit);
  }
  function save(next: Box[], record = true) {
    if (record) undo([...past.slice(-49), boxes]);
    redo([]);
    replace(next);
  }
  function replace(next: Box[]) {
    update({ boxes: [...d.boxes.filter((b) => b.index !== index), ...next] });
    say("");
  }
  function edit(k: number, box: Box) {
    save(boxes.map((b, j) => (j === k ? box : b)));
  }
  function locate(k: number) {
    highlight(k);
    requestAnimationFrame(() => document.getElementById("note" + k)?.focus());
  }
  function add(b: Box) {
    if (b.width <= 0 || b.height <= 0) return;
    save([...boxes, b]);
    locate(boxes.length);
  }
  useEffect(() => {
    if (!selected) tool("浏览");
  }, [selected]);
  const comparing = pair.length === 2;
  const images = comparing ? (narrow ? [pair[side]] : pair) : [index];
  function switchPair(next: number[]) {
    compare(next);
    setSide(0);
    tool("浏览");
    if (next.length === 2) go(next[0]);
  }
  return (
    <dialog
      ref={modal}
      aria-label="原图与批注"
      onCancel={(e) => {
        e.preventDefault();
        if (comparing) switchPair([]);
        else close();
      }}
    >
      <div className="row">
        <h2>
          图 {index} / {r.attachments!.length}
        </h2>
        {!comparing && (
          <>
            <button disabled={index === 1} onClick={() => go(index - 1)}>
              上一张
            </button>
            <button
              disabled={index === r.attachments!.length}
              onClick={() => go(index + 1)}
            >
              下一张
            </button>
          </>
        )}
        <button className="primary end" onClick={close}>
          {annotate ? "完成批注" : "返回画廊"}
        </button>
      </div>
      <div className="row">
        {annotate &&
          selected &&
          !comparing &&
          ["浏览", "框选", "圈选"].map((m) => (
            <button
              className="tool"
              key={m}
              aria-pressed={mode === m}
              onClick={() => tool(m)}
            >
              {mode === m && !instant && (
                <motion.span
                  layoutId="tool"
                  transition={{ type: "spring", stiffness: 400, damping: 32 }}
                />
              )}
              <i
                aria-hidden="true"
                style={{ visibility: mode === m ? "visible" : "hidden" }}
              >
                ✓
              </i>
              {m}
            </button>
          ))}
        <button onClick={() => zoom(fit)}>适应窗口</button>
        <button onClick={() => zoom({ ...fit, scale: actual })}>100%</button>
        <button
          aria-label="缩小"
          onClick={() =>
            zoom({ ...view, scale: Math.max(0.25, view.scale / 1.3) })
          }
        >
          −
        </button>
        <button
          aria-label="放大"
          onClick={() =>
            zoom({ ...view, scale: Math.min(16, view.scale * 1.3) })
          }
        >
          ＋
        </button>
        {comparing ? (
          <>
            <button onClick={() => switchPair([])}>退出对比</button>
            {pair.map((i, k) => (
              <button
                key={i}
                aria-pressed={index === i}
                onClick={() => {
                  setSide(k);
                  go(i);
                }}
              >
                {k ? "B" : "A"} · 图 {i}
              </button>
            ))}
          </>
        ) : (
          <button
            onClick={() =>
              switchPair(pair.includes(index) ? [] : [...pair, index])
            }
          >
            {pair.includes(index)
              ? "取消对比"
              : pair.length
                ? "与图 " + pair[0] + " 对比"
                : "加入对比"}
          </button>
        )}
        {!readonly && !comparing && (
          <button
            aria-pressed={selected}
            aria-describedby={warning ? "studio-limit" : undefined}
            onClick={() => {
              toggle(index);
              limit.current?.scrollIntoView({ block: "nearest" });
            }}
          >
            {selected ? "取消选择" : annotate ? "选入并批注" : "选入"}
          </button>
        )}
        {warning && (
          <strong id="studio-limit" ref={limit} role="alert">
            {warning}
          </strong>
        )}
      </div>
      <div className={"studio " + (comparing ? "compare" : "")}>
        {images.map((i) => (
          <Surface
            key={i}
            index={i}
            url={attachment(r, r.attachments![i - 1])}
            boxes={d.boxes.filter((b) => b.index === i)}
            mode={mode}
            {...{ view, zoom, add, say, edit, focus, locate }}
            size={i === index ? size : undefined}
            editable={!!annotate && selected && !comparing}
          />
        ))}
        {!comparing && ((annotate && selected) || boxes.length > 0) && (
          <aside>
            <b>图 {index} · 批注</b>
            {annotate && selected && (
              <>
                <p>在图上拖动框选或圈选，按外框提交。浏览模式可平移。</p>
                <div className="row">
                  <button
                    onClick={() =>
                      add({
                        index,
                        x: 0.2,
                        y: 0.2,
                        width: 0.3,
                        height: 0.3,
                        note: "",
                      })
                    }
                  >
                    添加区域
                  </button>
                  <button
                    disabled={!past.length}
                    onClick={() => {
                      redo([...future, boxes]);
                      replace(past.at(-1)!);
                      undo(past.slice(0, -1));
                    }}
                  >
                    撤销
                  </button>
                  <button
                    disabled={!future.length}
                    onClick={() => {
                      undo([...past, boxes]);
                      replace(future.at(-1)!);
                      redo(future.slice(0, -1));
                    }}
                  >
                    重做
                  </button>
                </div>
              </>
            )}
            {boxes.map((b, k) => (
              <section key={k} onFocus={() => highlight(k)}>
                <label>
                  图 {index} · 区域 {k + 1} 修改意见
                  <textarea
                    id={"note" + k}
                    required
                    readOnly={!annotate || !selected}
                    value={b.note}
                    onChange={(e) => edit(k, { ...b, note: e.target.value })}
                  />
                </label>
                {annotate && selected && (
                  <>
                    <div className="coords">
                      {(["x", "y", "width", "height"] as const).map(
                        (key, j) => (
                          <label key={key}>
                            {["左", "上", "宽", "高"][j]} %
                            <input
                              type="number"
                              step="0.1"
                              min={j < 2 ? 0 : 0.1}
                              max={100}
                              value={round(b[key] * 100)}
                              onChange={(e) => {
                                const limit =
                                  1 -
                                  b[
                                    (["width", "height", "x", "y"] as const)[j]
                                  ];
                                edit(k, {
                                  ...b,
                                  [key]: Math.min(
                                    limit,
                                    Math.max(
                                      j < 2 ? 0 : 0.001,
                                      Number(e.target.value) / 100,
                                    ),
                                  ),
                                });
                              }}
                            />
                          </label>
                        ),
                      )}
                    </div>
                    <button
                      onClick={() => save(boxes.filter((_, j) => j !== k))}
                    >
                      删除区域 {k + 1}
                    </button>
                  </>
                )}
              </section>
            ))}
          </aside>
        )}
      </div>
      <div role="alert">{msg}</div>
    </dialog>
  );
}
type SurfaceProps = {
  index: number;
  url: string;
  boxes: Box[];
  mode: string;
  view: View;
  zoom: (v: View) => void;
  add: (b: Box) => void;
  say: (m: string) => void;
  edit: (k: number, b: Box) => void;
  focus: number;
  locate: (k: number) => void;
  size?: (v: number) => void;
  editable: boolean;
};
function Surface({
  url,
  index,
  boxes,
  mode,
  view,
  zoom,
  add,
  say,
  edit,
  focus,
  locate,
  size,
  editable,
}: SurfaceProps) {
  const frame = useRef<HTMLDivElement>(null),
    photo = useRef<HTMLDivElement>(null);
  const [area, setArea] = useState([1, 1]),
    [img, load] = useState([1, 1]);
  const ratio = Math.min(area[0] / img[0], area[1] / img[1]);
  useEffect(() => {
    size?.(1 / ratio);
  }, [ratio, size]);
  const stroke = useRef<{
    id: number;
    from: Point;
    min: Point;
    max: Point;
    k: number;
    resize: boolean;
    view: View;
    origin: Point;
    box?: Box;
  } | null>(null);
  const touches = useRef(new Map<number, Point>()),
    pinch = useRef(0);
  const [preview, draw] = useState<Box>();
  function cancel() {
    stroke.current = null;
    touches.current.clear();
    draw(undefined);
  }
  useLayoutEffect(() => {
    const obs = new ResizeObserver(([entry]) => {
      cancel();
      setArea([entry.contentRect.width, entry.contentRect.height]);
    });
    obs.observe(frame.current!);
    function escape(e: KeyboardEvent) {
      if (e.key === "Escape" && stroke.current) {
        e.preventDefault();
        cancel();
      }
    }
    window.addEventListener("keydown", escape);
    window.addEventListener("blur", cancel);
    return () => {
      obs.disconnect();
      window.removeEventListener("keydown", escape);
      window.removeEventListener("blur", cancel);
    };
  }, []);
  function point(e: PointerEvent) {
    const rect = photo.current!.getBoundingClientRect();
    return {
      x: clamp((e.clientX - rect.left) / rect.width),
      y: clamp((e.clientY - rect.top) / rect.height),
    };
  }
  function distance() {
    const [a, b] = touches.current.values();
    return Math.hypot(a.x - b.x, a.y - b.y) || 1;
  }
  function start(e: PointerEvent<HTMLDivElement>) {
    if (e.button !== 0) return;
    const origin = { x: e.clientX, y: e.clientY };
    const target = e.target as HTMLElement;
    if (target.closest("button") || (img[0] === 1 && img[1] === 1)) return;
    e.currentTarget.setPointerCapture(e.pointerId);
    touches.current.set(e.pointerId, origin);
    if (touches.current.size > 1) {
      stroke.current = null;
      draw(undefined);
      pinch.current = distance();
      return;
    }
    const p = point(e);
    stroke.current = {
      from: p,
      min: { ...p },
      max: { ...p },
      origin,
      view,
      id: e.pointerId,
      k: editable ? Number(target.dataset.k ?? -1) : -1,
      resize: !!target.dataset.resize,
    };
  }
  function move(e: PointerEvent) {
    if (!touches.current.has(e.pointerId)) return;
    touches.current.set(e.pointerId, { x: e.clientX, y: e.clientY });
    if (touches.current.size === 2) {
      const dist = distance(),
        factor = dist / pinch.current;
      zoom({
        ...view,
        scale: Math.max(0.25, Math.min(16, view.scale * factor)),
      });
      pinch.current = dist;
      return;
    }
    const s = stroke.current;
    if (!s || s.id !== e.pointerId) return;
    const p = point(e),
      b = boxes[s.k];
    if (b) {
      const dx = p.x - s.from.x,
        dy = p.y - s.from.y;
      s.box = s.resize
        ? {
            ...b,
            width: clamp(b.width + dx, 1 - b.x),
            height: clamp(b.height + dy, 1 - b.y),
          }
        : {
            ...b,
            x: clamp(b.x + dx, 1 - b.width),
            y: clamp(b.y + dy, 1 - b.height),
          };
    } else if (mode === "浏览") {
      zoom({
        ...s.view,
        x: s.view.x + e.clientX - s.origin.x,
        y: s.view.y + e.clientY - s.origin.y,
      });
      return;
    } else {
      if (mode === "圈选") {
        for (const axis of ["x", "y"] as const) {
          s.min[axis] = Math.min(s.min[axis], p[axis]);
          s.max[axis] = Math.max(s.max[axis], p[axis]);
        }
        s.box = rectangle(index, s.min, s.max);
      } else s.box = rectangle(index, s.from, p);
    }
    draw(s.box);
  }
  function finish(e: PointerEvent) {
    move(e);
    touches.current.delete(e.pointerId);
    const s = stroke.current;
    if (!s || s.id !== e.pointerId) return;
    stroke.current = null;
    draw(undefined);
    if (!s.box) return;
    const rect = photo.current!.getBoundingClientRect();
    if (
      s.k >= 0 &&
      Math.hypot(e.clientX - s.origin.x, e.clientY - s.origin.y) < 3
    ) {
      locate(s.k);
      return;
    }
    if (s.box.width * rect.width < 8 || s.box.height * rect.height < 8) {
      say("框太小，请放大后再画");
      return;
    }
    if (s.k >= 0) edit(s.k, s.box);
    else add(s.box);
  }
  const list = preview ? [...boxes, preview] : boxes;
  return (
    <div ref={frame} className="frame">
      <b>图 {index}</b>
      <div
        className="surface"
        ref={photo}
        style={{
          width: img[0] * ratio,
          height: img[1] * ratio,
          transform:
            "translate(" +
            view.x +
            "px," +
            view.y +
            "px) scale(" +
            view.scale +
            ")",
          cursor: mode === "浏览" ? "grab" : "crosshair",
        }}
        onPointerDown={start}
        onPointerMove={move}
        onPointerUp={finish}
        onPointerCancel={cancel}
      >
        <Picture
          url={url}
          index={index}
          loaded={(el) => load([el.naturalWidth, el.naturalHeight])}
        />
        {list.map((b, k) => (
          <div
            key={k}
            className={"box " + (focus === k ? "focused" : "")}
            data-k={k}
            style={{
              left: b.x * 100 + "%",
              top: b.y * 100 + "%",
              width: b.width * 100 + "%",
              height: b.height * 100 + "%",
              pointerEvents: k === boxes.length ? "none" : undefined,
            }}
          >
            <span>{k + 1}</span>
            {editable && <i data-k={k} data-resize="yes" />}
          </div>
        ))}
      </div>
    </div>
  );
}
