// Chrome queues ordinary HTTP/1.1 requests behind six long-lived streams.
// Keep one EventSource for this origin, even with many open Studio tabs.
const clients = new Set<MessagePort>();
const feed = new EventSource("/api/events?studio=shared");

function send(value: boolean | string) {
  for (const port of clients) port.postMessage(value);
}

feed.onopen = () => send(true);
feed.onerror = () => send(false);
feed.onmessage = (event) => send(event.data);

self.addEventListener("connect", (event) => {
  const [port] = (event as MessageEvent).ports;
  clients.add(port);
  port.onmessage = () => {
    clients.delete(port);
    port.close();
  };
  port.postMessage(feed.readyState === EventSource.OPEN);
});
