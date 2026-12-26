import { useLayoutEffect, useEffect, useState, useRef } from "react";
import { api, stamp } from "./model";
type Adapter = {
  capabilities: string[];
  schema: Record<string, string>;
  multiple: boolean;
  managed: boolean;
  test: boolean;
};
type Instance = {
  type: string;
  enabled: boolean;
  target: string;
  revision: string;
  secret_configured: boolean;
  requires_reconfiguration: boolean;
  last_test?: { status: string; at: string };
};
type Catalog = {
  instances: Record<string, Instance>;
  types: Record<string, Adapter>;
};
const root = "/api/channels";
function testState(c: Instance) {
  const last = c.last_test;
  return last
    ? (last.status === "sent" ? "测试卡已发送" : "发送未确认") +
        " · " +
        stamp(last.at)
    : "未测试";
}
export function Channels() {
  const origin = useRef<HTMLButtonElement>(null);
  const editor = useRef<HTMLElement>(null);
  const [editing, enter] = useState(false);
  const scroll = useRef(0);
  function open(button: HTMLButtonElement) {
    origin.current = button;
    scroll.current = window.scrollY;
    enter(true);
  }
  useLayoutEffect(() => {
    if (!origin.current) return;
    if (editing) {
      const field =
        editor.current?.querySelector<HTMLElement>('input[name="name"]') ??
        editor.current?.querySelector("h2");
      field?.focus({ preventScroll: true });
      editor.current?.scrollIntoView({ block: "start" });
    } else {
      window.scrollTo(0, scroll.current);
      origin.current.focus({ preventScroll: true });
    }
  }, [editing]);
  const [data, set] = useState<Catalog>(),
    [name, choose] = useState(""),
    [kind, select] = useState("");
  const [notice, say] = useState(""),
    [busy, lock] = useState(false),
    [rev, reload] = useState(0);
  useEffect(() => {
    let stale = false;
    api<Catalog>(root)
      .then((v) => {
        if (!stale) {
          set(v);
          lock(false);
        }
      })
      .catch(() => {
        if (!stale) {
          set(undefined);
          say("无法读取通道，请重试");
          lock(false);
        }
      });
    return () => {
      stale = true;
    };
  }, [rev]);
  if (!data)
    return (
      <div className="panel">
        {notice || "读取通道中"}
        {notice && <button onClick={() => reload(rev + 1)}>重试</button>}
      </div>
    );
  const types = Object.keys(data.types).filter((t) => data.types[t].multiple);
  const current = data.instances[name],
    adapter = data.types[current?.type || kind];
  async function run(id: string, method: string, body?: object) {
    if (busy) return false;
    lock(true);
    say("");
    const test = method === "POST";
    try {
      await api(root + "/" + encodeURIComponent(id) + (test ? "/test" : ""), {
        method,
        signal: AbortSignal.timeout(35000),
        headers: {
          "Content-Type": "application/json",
          ...(current
            ? { "If-Match": current.revision }
            : { "If-None-Match": "*" }),
        },
        body: JSON.stringify(body),
      });
      say(test ? "测试卡已发送，未确认已读" : "已保存");
      choose(id);
    } catch (e) {
      say(
        e === 409
          ? "配置冲突，请核对实例名、最新配置和备用通道"
          : test
            ? "发送未确认，请先核对测试记录"
            : "未确认保存，请核对地址和服务环境变量，密钥引用需重填",
      );
      if (e === 400) {
        lock(false);
        return false;
      }
      reload((v) => v + 1);
      return false;
    }
    reload((v) => v + 1);
    return true;
  }
  return (
    <>
      <h1>通道</h1>
      <div className={"split channels " + (editing ? "editing" : "")}>
        <div className="panel stack">
          {!!types.length && (
            <button
              className="primary"
              disabled={busy}
              onClick={(event) => {
                open(event.currentTarget);
                choose("");
                select(types[0]);
                say("");
              }}
            >
              ＋ 添加通道
            </button>
          )}
          {Object.entries(data.instances).map(([id, c]) => (
            <button
              className="entry"
              key={id}
              disabled={busy}
              aria-pressed={id === name}
              onClick={(event) => {
                open(event.currentTarget);
                choose(id);
                say("");
              }}
            >
              <b>
                {id} · {c.type}
              </b>
              <span>
                {c.enabled ? "已启用" : "已停用"} {c.target}
              </span>
              <small>{testState(c)}</small>
            </button>
          ))}
        </div>
        <article ref={editor} className="panel stack">
          {editing && (
            <button
              className="back"
              disabled={busy}
              onClick={() => {
                choose("");
                select("");
                enter(false);
                say("");
              }}
            >
              返回通道
            </button>
          )}
          {notice && <strong role="status">{notice}</strong>}
          {!name && kind && (
            <label>
              通道类型
              <select
                value={kind}
                disabled={busy}
                onChange={(e) => select(e.target.value)}
              >
                {types.map((t) => (
                  <option key={t}>{t}</option>
                ))}
              </select>
            </label>
          )}
          {adapter ? (
            <Editor
              key={name + ":" + kind + ":" + current?.revision}
              {...{ adapter, current, name, kind, run, busy }}
            />
          ) : name ? (
            "适配器当前不可用"
          ) : (
            "选择实例查看配置与测试记录"
          )}
        </article>
      </div>
    </>
  );
}
type EditorProps = {
  adapter: Adapter;
  current?: Instance;
  name: string;
  kind: string;
  busy: boolean;
  run: (id: string, method: string, body?: object) => Promise<boolean>;
};
function Editor({ adapter, current, name, kind, run, busy }: EditorProps) {
  const [panel, show] = useState(""),
    [secret, set] = useState("keep"),
    [dirty, change] = useState(false);
  const [error, warn] = useState("");
  const form = useRef<HTMLFormElement>(null);
  const schema = Object.entries(adapter.schema).filter(
    ([key]) => key !== "enabled",
  );
  const sensitive = (key: string, t: string) =>
    ["environment", "secret", "password"].includes(t) ||
    /secret|password|token/i.test(key);
  const unknown = schema.some(
    ([k, t]) =>
      !sensitive(k, t) &&
      !["url", "integer", "boolean", "text", "string"].includes(t) &&
      !t.startsWith("enum:"),
  );
  const config = !adapter.managed && schema.length > 0;
  async function submit(e: React.FormEvent) {
    e.preventDefault();
    const values = new FormData(form.current!);
    const id = name || String(values.get("name"));
    const body: Record<string, unknown> = {
      type: current?.type || kind,
      enabled: current?.enabled ?? true,
    };
    const fields: Record<string, string> = {};
    for (const [key, t] of schema) {
      const v = String(values.get(key) || "");
      if (key === "url" && v) {
        if (!URL.canParse(v)) {
          warn("请填写有效的目标地址");
          return;
        }
        const u = new URL(v);
        if (
          u.username ||
          u.password ||
          /[?#]/.test(v) ||
          !["https:", "http:"].includes(u.protocol)
        ) {
          warn("地址仅支持 HTTP(S)，不得含凭据、查询或片段");
          return;
        }
        if (current?.secret_configured && secret === "keep") {
          warn("更换目标须替换或明确清除密钥");
          return;
        }
      }
      if (v || t === "boolean") {
        const value = t === "boolean" ? String(!!v) : v;
        if (["url", "secret_env"].includes(key)) body[key] = value;
        else fields[key] = value;
      }
    }
    if (Object.keys(fields).length) body.fields = fields;
    if (secret === "clear") body.clear_secret = true;
    warn("");
    set("keep");
    if (!(await run(id, "PUT", body))) return;
    change(false);
    form.current?.reset();
  }
  return (
    <fieldset disabled={busy} className="stack">
      <h2 tabIndex={-1}>{name || "添加实例"}</h2>
      {current && (
        <>
          <b>
            {current.enabled ? "已启用" : "已停用"} · {testState(current)}
          </b>
          <div>{current.target}</div>
          {current.requires_reconfiguration && (
            <strong>旧配置已隔离，需重新配置</strong>
          )}
        </>
      )}
      <small>支持 {adapter.capabilities.join(" · ")}</small>
      {adapter.managed && (
        <p>
          由服务环境绑定 · 凭据
          {current?.secret_configured ? "已配置" : "未配置"}
        </p>
      )}
      {config &&
        (unknown ? (
          <p>当前版本无法编辑此项</p>
        ) : (
          <form
            ref={form}
            className="stack"
            onChange={() => {
              change(true);
              show("");
            }}
            onSubmit={submit}
          >
            {!name && (
              <label>
                实例名
                <input name="name" required pattern={"[A-Za-z0-9_\\-]{1,64}"} />
              </label>
            )}
            {schema.map(([k, t]) =>
              sensitive(k, t) ? (
                <div key={k} className="stack">
                  <span>
                    密钥 · {current?.secret_configured ? "已配置" : "未配置"}
                  </span>
                  <select
                    aria-label="密钥操作"
                    value={secret}
                    onChange={(e) => set(e.target.value)}
                  >
                    <option value="keep">保留现状</option>
                    <option value="replace">替换密钥</option>
                    {current && <option value="clear">清除密钥</option>}
                  </select>
                  {secret === "replace" && (
                    <label>
                      {k} · 只填服务端环境变量名
                      <input
                        type="password"
                        name={k}
                        autoComplete="new-password"
                        required
                      />
                    </label>
                  )}
                  {secret === "clear" && (
                    <label>
                      <input type="checkbox" required />
                      确认后续投递不再使用原签名
                    </label>
                  )}
                </div>
              ) : (
                <label key={k}>
                  {k === "url" ? "目标 URL" + (name ? "（留空保留）" : "") : k}
                  {t.startsWith("enum:") ? (
                    <select name={k}>
                      {t
                        .slice(5)
                        .split(",")
                        .map((v) => (
                          <option key={v}>{v}</option>
                        ))}
                    </select>
                  ) : (
                    <input
                      name={k}
                      type={
                        t === "boolean"
                          ? "checkbox"
                          : t === "integer"
                            ? "number"
                            : t === "url"
                              ? "url"
                              : "text"
                      }
                      required={!name && t !== "boolean"}
                    />
                  )}
                </label>
              ),
            )}
            {error && <strong role="alert">{error}</strong>}
            <button className="primary">保存配置</button>
          </form>
        ))}
      {current && !current.requires_reconfiguration && (
        <>
          {dirty && <small>请先保存配置</small>}
          <div className="row">
            {adapter.schema.enabled && (
              <button
                disabled={dirty}
                onClick={() =>
                  current.enabled
                    ? show("disable")
                    : run(name, "PATCH", { enabled: true })
                }
              >
                {current.enabled ? "停用" : "启用"}
              </button>
            )}
            {adapter.test && current.enabled && (
              <button disabled={dirty} onClick={() => show("test")}>
                发测试卡
              </button>
            )}
          </div>
          {panel && (
            <div className="inset stack">
              {panel === "test" ? (
                <>
                  human-api 连接测试，无需回复
                  <button
                    onClick={() => {
                      show("");
                      run(name, "POST");
                    }}
                  >
                    发送到 {current.target || name}
                  </button>
                </>
              ) : (
                <>
                  新请求将不再发往此通道，已有投递保留原目标。请核对备用入口。
                  <button
                    onClick={() => {
                      show("");
                      run(name, "PATCH", { enabled: false });
                    }}
                  >
                    确认停用
                  </button>
                </>
              )}
              <button onClick={() => show("")}>返回</button>
            </div>
          )}
        </>
      )}
      {busy && <strong role="status">正在核对…</strong>}
    </fieldset>
  );
}
