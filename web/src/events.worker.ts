// One HTTP/1.1 stream per origin, leaving connections free for reads and replies.
// Only forward invalidations; every tab reads its own authoritative snapshot.
const ports = new Set<MessagePort>();
const events = new EventSource("/api/events");
function broadcast(state: string, id?: string) {
  for (const port of ports) port.postMessage({ state, id });
}
events.onopen = () => broadcast("open");
events.onerror = () => broadcast("lost");
for (const type of ["request", "reminder", "resolution"]) {
  events.addEventListener(type, (event) =>
    broadcast("change", JSON.parse((event as MessageEvent).data).id),
  );
}
self.addEventListener("connect", (e) => {
  const port = (e as MessageEvent).ports[0];
  ports.add(port);
  port.onmessage = () => {
    ports.delete(port);
    port.close();
  };
  if (events.readyState === EventSource.OPEN)
    port.postMessage({ state: "open" });
});
export {};
