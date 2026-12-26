import { useEffect, useState, useRef } from "react";
import { active, api, endpoint, type Item } from "./model";

export function useFeed(single: string, current: string) {
  const [rows, setRows] = useState<Item[]>([]),
    [sync, setSync] = useState("同步中"),
    [last, setLast] = useState(""),
    [offset, setOffset] = useState(0),
    [version, retry] = useState(0);
  const [delivery, setDelivery] = useState<Record<string, string[]>>({});
  const [now, tick] = useState(Date.now);
  const refresh = useRef(() => {});
  useEffect(() => {
    const interval = setInterval(() => tick(Date.now()), 1000);
    return () => clearInterval(interval);
  }, []);
  useEffect(() => {
    let disposed = false,
      seq = 0;
    setSync("同步中");
    const stream = new EventSource("/api/events");
    function clear() {
      setRows([]);
      setDelivery({});
      setSync("请重新核对访问权限");
    }
    async function load() {
      const epoch = ++seq;
      const valid = () => !disposed && epoch === seq;
      try {
        const res = await fetch(single ? endpoint(single) : "/api/requests", {
          signal: AbortSignal.timeout(12000),
        });
        if (!res.ok) throw res.status;
        const delta =
          Date.parse(res.headers.get("X-Server-Time")!) - Date.now();
        const data = await res.json();
        let next: Item[] = single ? [data] : data || [];
        if (!valid()) return;
        if (!single && current && next.some((r) => r.id === current)) {
          const detail = await api<Item>(endpoint(current));
          next = next.map((r) => (r.id === current ? detail : r));
        }
        if (!valid()) return;
        setRows(next);
        setLast(new Date().toLocaleTimeString());
        setOffset(delta || 0);
        tick(Date.now());
        if (stream.readyState === 1 && navigator.onLine) setSync("实时同步");
        if (!single)
          api<Record<string, string[]>>("/api/deliveries")
            .then((d) => {
              if (valid()) setDelivery(d);
            })
            .catch(() => {
              if (valid()) setDelivery({});
            });
      } catch (e) {
        if (valid()) {
          if ([401, 403, 404].includes(Number(e))) clear();
          else setSync("无法读取，请重试");
        }
      }
    }
    refresh.current = load;
    const lost = () => {
      seq++;
      setSync("连接中断，正在重连");
    };
    stream.onerror = lost;
    stream.onopen = load;
    for (const event of ["request", "reminder", "resolution"])
      stream.addEventListener(event, (e) => {
        if (
          !single ||
          JSON.parse((e as MessageEvent).data).id === single ||
          single.toLowerCase().startsWith("h-")
        )
          load();
      });
    function resume() {
      if (!document.hidden) {
        setSync("同步中");
        load();
      }
    }
    document.addEventListener("visibilitychange", resume);
    window.addEventListener("offline", lost);
    window.addEventListener("online", resume);
    return () => {
      disposed = true;
      stream.close();
      document.removeEventListener("visibilitychange", resume);
      window.removeEventListener("offline", lost);
      window.removeEventListener("online", resume);
    };
  }, [single, current, version]);
  const expired = rows.some(
    (r) => active(r) && Date.parse(r.expires_at) <= now + offset,
  );
  useEffect(() => {
    if (expired && sync === "实时同步") {
      const timer = setTimeout(() => refresh.current(), 500);
      return () => clearTimeout(timer);
    }
  }, [expired, Math.floor(now / 2000), sync]);
  return {
    rows,
    sync,
    last,
    delivery,
    now: now + offset,
    refresh: () => {
      setSync("同步中");
      refresh.current();
    },
    retry: () => {
      setSync("同步中");
      retry((n) => n + 1);
    },
  };
}
