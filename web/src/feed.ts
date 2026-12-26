import { subscribe } from "./events";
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
  const refresh = useRef<(background?: boolean) => void>(() => {});
  useEffect(() => {
    const interval = setInterval(() => tick(Date.now()), 1000);
    return () => clearInterval(interval);
  }, []);
  useEffect(() => {
    let disposed = false,
      seq = 0;
    setSync("同步中");
    let connected = false,
      polling = false;
    function clear() {
      setRows([]);
      setDelivery({});
      setSync("请重新核对访问权限");
    }
    // Periodic reads yield to the current snapshot. Explicit refreshes and events still supersede it.
    let reading = false;
    async function load(background = false) {
      if (background && reading) return;
      reading = true;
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
        if (connected && navigator.onLine)
          setSync(polling ? "定时同步" : "实时同步");
        if (!single)
          await api<Record<string, string[]>>("/api/deliveries")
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
      } finally {
        if (valid()) reading = false;
      }
    }
    refresh.current = load;
    const lost = () => {
      seq++;
      reading = false;
      setSync("连接中断，正在重连");
    };
    const disconnect = subscribe((state, id) => {
      if (disposed) return;
      if (state === "lost") {
        connected = false;
        lost();
        return;
      }
      if (state === "open" || state === "poll") {
        polling = state === "poll";
        connected = true;
        load(polling);
        return;
      }
      if (!single || single === id || single.toLowerCase().startsWith("h-"))
        load();
    });
    function restore(event: PageTransitionEvent) {
      if (event.persisted) retry((v) => v + 1);
    }
    window.addEventListener("pageshow", restore);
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
      disconnect();
      window.removeEventListener("pageshow", restore);
      document.removeEventListener("visibilitychange", resume);
      window.removeEventListener("offline", lost);
      window.removeEventListener("online", resume);
    };
  }, [single, current, version]);
  const expired = rows.some(
    (r) => active(r) && Date.parse(r.expires_at) <= now + offset,
  );
  const online = sync === "实时同步" || sync === "定时同步";
  useEffect(() => {
    if (expired && online) {
      const timer = setTimeout(() => refresh.current(true), 500);
      return () => clearTimeout(timer);
    }
  }, [expired, Math.floor(now / 2000), online]);
  return {
    rows,
    online,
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
