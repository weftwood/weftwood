// Calls Go functions marked //weft:server from islands.

export async function call(id, args, options) {
  const res = await fetch(location.pathname + location.search, {
    method: "POST",
    headers: { "Content-Type": "application/json", "Weft-Call": id },
    body: JSON.stringify(args),
    signal: options?.signal,
  });
  const to = res.redirected ? res.url : res.headers.get("Weft-Redirect");
  if (to) {
    location.assign(to);
    return new Promise(() => {}); // the page goes away
  }
  if (!res.ok) throw Object.assign(new Error(`${id.split("-")[0]} failed with HTTP ${res.status}`), { status: res.status });
  return res.status === 204 ? undefined : res.json();
}
