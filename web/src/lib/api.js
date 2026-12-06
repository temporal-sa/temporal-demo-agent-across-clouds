async function request(path, options = {}) {
  const res = await fetch(path, {
    credentials: "same-origin",
    headers: { "Content-Type": "application/json", ...(options.headers || {}) },
    ...options,
  });
  const text = await res.text();
  const data = text ? JSON.parse(text) : null;
  if (!res.ok) {
    const msg = data?.detail || data?.title || `Request failed (${res.status})`;
    throw new Error(msg);
  }
  return data;
}

export function fetchState() {
  return request("/api/state", { method: "GET" });
}

export function createInquiry(id, prompt) {
  return request("/api/inquiries", {
    method: "POST",
    body: JSON.stringify({ id, prompt }),
  });
}

export function submitApproval(inquiryId, decision) {
  return request(`/api/inquiries/${encodeURIComponent(inquiryId)}/approval`, {
    method: "POST",
    body: JSON.stringify(decision),
  });
}

export function setFaults(faultState) {
  return request("/api/faults", {
    method: "POST",
    body: JSON.stringify(faultState),
  });
}

export function resetSession() {
  return request("/api/reset", { method: "POST" });
}

export function subscribeEvents(onState, onStatus) {
  let source = null;
  let closed = false;

  function connect() {
    if (closed) return;
    source = new EventSource("/api/events");
    source.onopen = () => onStatus?.("connected");
    source.addEventListener("state", (ev) => {
      try {
        onState(JSON.parse(ev.data));
      } catch {
        // Ignore malformed frame and await next snapshot.
      }
    });
    source.onerror = () => onStatus?.("reconnecting");
  }

  connect();
  return () => {
    closed = true;
    source?.close();
  };
}

export function subscribeInquiryStream(inquiryId, onChunk) {
  const source = new EventSource(`/api/inquiries/${encodeURIComponent(inquiryId)}/stream`);
  source.addEventListener("chunk", (ev) => {
    try {
      onChunk(JSON.parse(ev.data));
    } catch {
      // Ignore malformed chunk.
    }
  });
  source.addEventListener("done", () => {
    source.close();
  });
  source.onerror = () => {
    source.close();
  };
  return () => source.close();
}

export function newRunToken() {
  const bytes = new Uint8Array(4);
  crypto.getRandomValues(bytes);
  return Array.from(bytes, (b) => b.toString(16).padStart(2, "0")).join("");
}
