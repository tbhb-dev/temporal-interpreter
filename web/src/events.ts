// Status changes are booleans. Stream messages retain the server's JSON.
export function subscribe(receive: (value: boolean | string) => void) {
  if (typeof SharedWorker !== "undefined") {
    const worker = new SharedWorker(
      new URL("./events.worker.ts", import.meta.url),
      {
        type: "module",
      },
    );
    worker.port.onmessage = (event) => receive(event.data);
    worker.onerror = () => receive(false);
    // React cleanup handles switching runs. Closing a tab can skip it.
    function disconnect(event?: PageTransitionEvent) {
      if (event?.persisted) return;
      window.removeEventListener("pagehide", disconnect);
      worker.port.postMessage("disconnect");
      worker.port.close();
    }
    window.addEventListener("pagehide", disconnect);
    return () => disconnect();
  }

  // Browsers without shared workers only need a connection while visible.
  let feed: EventSource | undefined;
  function visibility() {
    if (document.hidden) {
      feed?.close();
      feed = undefined;
      receive(false);
    } else if (!feed) {
      feed = new EventSource("/api/events?studio=visible");
      feed.onopen = () => receive(true);
      feed.onerror = () => receive(false);
      feed.onmessage = (event) => receive(event.data);
    }
  }
  document.addEventListener("visibilitychange", visibility);
  visibility();
  return () => {
    document.removeEventListener("visibilitychange", visibility);
    feed?.close();
  };
}
