let sequence = 0;

export function isSandboxedMiniApp(): boolean {
  return window.parent !== window && window.location.pathname.endsWith("/_frame");
}

export async function fetchMiniApp(
  path: string,
  request: RequestInit,
): Promise<Response> {
  if (!isSandboxedMiniApp()) {
    return fetch(path, request);
  }
  const parentOrigin = new URL(window.location.href).origin;
  const id = `mini-app-${++sequence}`;
  return new Promise((resolve, reject) => {
    const timer = window.setTimeout(() => {
      window.removeEventListener("message", onMessage);
      reject(new Error("Mini App request timed out"));
    }, 60_000);

    function onMessage(event: MessageEvent) {
      if (event.source !== window.parent || event.origin !== parentOrigin) return;
      const data = event.data;
      if (
        !data ||
        data.version !== 1 ||
        data.type !== "urmail.sandbox.response" ||
        data.id !== id ||
        !Number.isInteger(data.status) ||
        data.status < 200 ||
        data.status > 599 ||
        typeof data.body !== "string"
      ) {
        return;
      }
      window.clearTimeout(timer);
      window.removeEventListener("message", onMessage);
      const body = [204, 205, 304].includes(data.status) ? null : data.body;
      resolve(new Response(body, { status: data.status }));
    }

    window.addEventListener("message", onMessage);
    window.parent.postMessage(
      {
        version: 1,
        type: "urmail.sandbox.request",
        id,
        path,
        method: request.method ?? "GET",
        body: request.body,
      },
      parentOrigin,
    );
  });
}
