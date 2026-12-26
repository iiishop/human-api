type Listener = (
  state: "open" | "poll" | "lost" | "change",
  id?: string,
) => void;

export function subscribe(listener: Listener) {
  let worker: SharedWorker | undefined;
  let timer: number | undefined;
  // A per-tab EventSource fallback would bring back connection starvation.
  function poll() {
    worker?.port.close();
    if (timer !== undefined) return;
    listener("poll");
    timer = window.setInterval(() => listener("poll"), 3000);
  }
  try {
    worker = new SharedWorker(new URL("./events.worker.ts", import.meta.url), {
      type: "module",
    });
    worker.port.onmessage = ({ data }) => listener(data.state, data.id);
    worker.onerror = poll;
  } catch {
    poll();
  }
  function disconnect() {
    window.removeEventListener("pagehide", disconnect);
    clearInterval(timer);
    if (worker) {
      worker.onerror = null;
      worker.port.postMessage("close");
      worker.port.close();
    }
  }
  window.addEventListener("pagehide", disconnect);
  return disconnect;
}
