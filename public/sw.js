// Authenticated snapshots are disposable. Local creations live only in
// IndexedDB and are submitted by a visible, signed-in app, never by this worker.
const VERSION = "tabup-v6";
const SHELL = VERSION + "-shell";
const DATA = VERSION + "-data";
const READER = "/.tabup-reader";
const ACCOUNT = "X-TabUp-Account";
const OFFLINE = "X-TabUp-Offline";
const SAVED = "X-TabUp-Saved-At";
const STATIC = [
  "/manifest.webmanifest",
  "/icon-192.png",
  "/icon-512.png",
  "/icon-maskable-512.png",
  "/icon.svg",
  "/favicon.ico",
  "/apple-icon.png",
  "/kaicorp-mark.png",
];
const assets = (path) => path.startsWith("/assets/") || STATIC.includes(path);
const apiGroup = (path) => /^\/api\/trips\/([a-f0-9]{8,32})$/.exec(path)?.[1];
const pageGroup = (path) => /^\/trip\/([a-f0-9]{8,32})$/.exec(path)?.[1];
const safePage = (path) => path === "/" || path === "/recurring" || !!pageGroup(path);
const safeRead = (path) => path === "/api/groups" || path === "/api/recurring" || !!apiGroup(path);

self.addEventListener("install", (event) => {
  event.waitUntil(self.skipWaiting());
});
self.addEventListener("activate", (event) => {
  event.waitUntil(
    (async () => {
      const names = await caches.keys().catch(() => []);
      await Promise.allSettled(
        names
          .filter((n) => n.startsWith("tabup-") && n !== SHELL && n !== DATA)
          .map((n) => caches.delete(n)),
      );
      await self.clients.claim();
    })(),
  );
});

/**
 * Notifications.
 *
 * The server sends the pieces, not a sentence: it has no idea which language the person
 * holding this browser reads, and guessing would be worse than asking the browser, which
 * knows. The table is small on purpose — a notification is one line.
 */
const NOTICES = {
  es: {
    expense: (n) => [`${n.trip}`, `${n.actor} apuntó ${n.subject}`],
    payment: (n) => [`${n.trip}`, `${n.actor} apuntó un pago: ${n.subject}`],
    comment: (n) => [`${n.trip}`, `${n.actor} comentó en ${n.subject}`],
    joined: (n) => ["Te han metido en un grupo", `${n.actor} te ha añadido a ${n.trip}`],
  },
  en: {
    expense: (n) => [`${n.trip}`, `${n.actor} added ${n.subject}`],
    payment: (n) => [`${n.trip}`, `${n.actor} recorded a payment: ${n.subject}`],
    comment: (n) => [`${n.trip}`, `${n.actor} commented on ${n.subject}`],
    joined: (n) => ["You are in a new group", `${n.actor} added you to ${n.trip}`],
  },
  fr: {
    expense: (n) => [n.trip, `${n.actor} a ajouté ${n.subject}`],
    payment: (n) => [n.trip, `${n.actor} a enregistré un paiement de ${n.subject}`],
    comment: (n) => [n.trip, `${n.actor} a commenté ${n.subject}`],
    joined: (n) => ["Nouveau groupe", `${n.actor} vous a ajouté au groupe ${n.trip}`],
  },
  de: {
    expense: (n) => [n.trip, `${n.actor} hat „${n.subject}“ hinzugefügt`],
    payment: (n) => [n.trip, `${n.actor} hat eine Zahlung über ${n.subject} erfasst`],
    comment: (n) => [n.trip, `${n.actor} hat „${n.subject}“ kommentiert`],
    joined: (n) => ["Neue Gruppe", `${n.actor} hat dich zu „${n.trip}“ hinzugefügt`],
  },
};

self.addEventListener("push", (event) => {
  if (!event.data) return;

  let notice;
  try {
    notice = event.data.json();
  } catch {
    return;
  }

  const lang = (self.navigator.language || "es").toLowerCase().slice(0, 2);
  const words = NOTICES[lang] ?? NOTICES.en;
  const build = words[notice.action] ?? words.expense;
  const [title, body] = build(notice);

  event.waitUntil(
    self.registration.showNotification(title, {
      body,
      icon: "/icon-192.png",
      badge: "/icon-192.png",
      // One notification per trip rather than a stack of them: three expenses added
      // while somebody was away is one thing to look at, not three.
      tag: notice.url,
      renotify: true,
      data: { url: notice.url },
    }),
  );
});

/** Tapping it lands on the trip — in the tab that is already open, if there is one. */
self.addEventListener("notificationclick", (event) => {
  event.notification.close();
  const target = event.notification.data?.url || "/";

  event.waitUntil(
    self.clients.matchAll({ type: "window", includeUncontrolled: true }).then((windows) => {
      for (const client of windows) {
        if (client.url.includes(target) && "focus" in client) return client.focus();
      }
      return self.clients.openWindow(target);
    }),
  );
});

// Serialize cache mutations, not network requests. A response started
// before a session change or access denial must never repopulate the cache.
let epoch = 0,
  serial = Promise.resolve(),
  sequence = 0;
const latest = new Map();
function exclusive(work) {
  const result = serial.then(work);
  serial = result.catch(() => {});
  return result;
}
async function broadcast(type, account) {
  for (const client of await self.clients.matchAll({ type: "window" })) {
    client.postMessage({ type, account });
  }
}
async function reader(cache) {
  return (await cache.match(READER))?.headers.get(ACCOUNT) || "";
}
async function clear(account, expired = false) {
  const current = await reader(await caches.open(DATA));
  if (account && current && account !== current) return;
  epoch++;
  latest.clear();
  await caches.delete(DATA);
  if (expired && (account || current)) await broadcast("tabup-expired", account || current);
}
async function forget(cache, predicate) {
  for (const key of await cache.keys()) {
    const path = new URL(key.url).pathname;
    if (predicate(path, apiGroup(path) || pageGroup(path), key.url)) await cache.delete(key);
  }
}
async function revoke(cache, id) {
  epoch++;
  latest.clear();
  await forget(
    cache,
    (path, group) => id === group || path === "/api/groups" || path === "/api/recurring",
  );
}
const cleanPage = (url) => {
  const key = new URL(url);
  // Do not keep selections, prompt text, tracking or invitation parameters.
  for (const name of Array.from(key.searchParams.keys())) {
    if (!["lang", "kc_theme"].includes(name)) key.searchParams.delete(name);
  }
  return key.href;
};
const asResponse = (response, name, value) => {
  const headers = new Headers(response.headers);
  headers.set(name, value);
  headers.delete("Content-Encoding");
  headers.delete("Content-Length");
  return new Response(response.body, { status: 200, headers });
};

async function save(request, response, page, url) {
  // The common unchanged response carries no body or new cache state.
  if (response.status === 204) return;
  let cache = await caches.open(DATA);
  const path = url.pathname;
  const account = response.headers.get(ACCOUNT);
  const expected = request.headers.get(ACCOUNT);
  const current = await reader(cache);
  if (!page && current && expected && current !== expected) return;
  if (response.status === 401) {
    await clear(expected || current, true);
    return;
  }
  if (!page && (response.status === 403 || response.status === 404)) {
    const id = apiGroup(path);
    if (id) await revoke(cache, id);
    return;
  }
  // Only a complete, signed-in view can replace a saved copy. A 204
  // confirms the current in-memory page, which might differ from disk.
  if (
    response.status !== 200 ||
    response.redirected ||
    response.headers.has(OFFLINE) ||
    request.headers.has("X-TabUp-Fresh")
  )
    return;
  if (!account) {
    if (page && current) await clear(current, true);
    return;
  }
  if (expected && account !== expected) return;
  if (current && current !== account) {
    if (!page) return;
    await clear(current);
    cache = await caches.open(DATA);
    await broadcast("tabup-identity", account);
  }
  if (current !== account)
    await cache.put(READER, new Response("", { headers: { [ACCOUNT]: account } }));
  if (!page && path === "/api/groups") {
    const { groups } = await response.clone().json();
    if (!Array.isArray(groups)) return;
    const visible = new Set(groups.map((g) => g.id));
    let removed = false;
    await forget(cache, (_path, id) => {
      if (!id || visible.has(id)) return false;
      removed = true;
      return true;
    });
    if (removed) {
      epoch++;
      latest.clear();
      await cache.delete("/api/recurring");
    }
  }
  // Only one language/theme combination per path. Matching by path
  // offline lets people change tabs without requiring another download.
  const key = page ? cleanPage(url) : path;
  await cache.put(key, asResponse(response, SAVED, String(Date.now())));
  if (page) await forget(cache, (p, _id, href) => p === path && href !== key);
}
async function fallback(request, page, url) {
  const cache = await caches.open(DATA);
  const account = await reader(cache);
  const expected = request.headers.get(ACCOUNT);
  if (!account || (expected && account !== expected)) return;
  const saved = await cache.match(url.pathname, { ignoreSearch: true });
  if (saved && saved.headers.get(ACCOUNT) === account) return asResponse(saved, OFFLINE, "1");
}
function unavailable(request, page) {
  if (!page)
    return new Response("{}", {
      status: 503,
      headers: { [OFFLINE]: "1", "Content-Type": "application/json", "Cache-Control": "no-store" },
    });
  const lang = (
    new URL(request.url).searchParams.get("lang") ||
    request.headers.get("Accept-Language") ||
    self.navigator.language ||
    "en"
  ).slice(0, 2);
  const text = {
    en: ["No offline copy", "Connect to open this page.", "Retry"],
    es: ["Sin copia local", "Conéctate para abrir esta página.", "Reintentar"],
    fr: ["Aucune copie locale", "Reconnectez-vous pour ouvrir cette page.", "Réessayer"],
    de: [
      "Keine lokale Kopie",
      "Stelle zum Öffnen der Seite eine Verbindung her.",
      "Erneut versuchen",
    ],
  };
  const [title, hint, button] = text[lang] || text.en;
  return new Response(
    `<!doctype html><html lang="${Object.hasOwn(text, lang) ? lang : "en"}"><meta charset=utf-8><meta name=viewport content="width=device-width,initial-scale=1"><title>TabUp · ${title}</title><style>html{color-scheme:light dark;font:1rem system-ui}body{max-width:30rem;padding:10vh 6vw;margin:auto}h1{font-size:1.6rem}a{display:inline-block;padding:.75rem 1rem;background:#056a51;color:white;border-radius:.75rem;text-decoration:none;font-weight:650}</style><strong>TabUp</strong><h1>${title}</h1><p>${hint}</p><a href="">${button}</a></html>`,
    {
      status: 503,
      headers: {
        "Content-Type": "text/html;charset=utf-8",
        "Cache-Control": "no-store",
        [OFFLINE]: "1",
      },
    },
  );
}
// A deployed page can still be controlled by v5. It asks for a full
// response unless a compatible worker can keep the matching snapshot.
async function conditionalRead(request) {
  const revision = request.headers.get("X-TabUp-If-Saved");
  if (!revision) return request;
  const cached = await caches.match(request, { cacheName: DATA }).catch(() => null);
  if (
    !cached ||
    cached.headers.get(ACCOUNT) !== request.headers.get(ACCOUNT) ||
    cached.headers.get("X-TabUp-Revision") !== revision
  )
    return request;
  const headers = new Headers(request.headers);
  headers.delete("X-TabUp-If-Saved");
  headers.set("X-TabUp-Revision", revision);
  return new Request(request, { headers });
}

async function network(request, page) {
  const url = new URL(request.url);
  const start = epoch;
  const order = ++sequence;
  const fresh = request.headers.get("X-TabUp-Fresh") === "1";
  const cachedOnly = !page && !fresh && request.headers.get("X-TabUp-Cached-Only") === "1";
  let response;
  try {
    if (!cachedOnly) response = await fetch(page || fresh ? request : await conditionalRead(request));
  } catch {
    /* A real disconnect and a temporary gateway error can both use the saved view. */
  }
  if (!response || (!response.redirected && (response.status >= 500 || response.status === 408))) {
    if (!fresh && start === epoch) {
      const previous = await exclusive(() => start === epoch && fallback(request, page, url)).catch(
        () => null,
      );
      if (previous) return previous;
    }
    return response || unavailable(request, page);
  }
  // Cache storage is optional. A quota error must not turn an accepted
  // network response into a failure (or trigger a duplicate submission).
  if (start === epoch)
    await exclusive(async () => {
      if (start !== epoch || order < (latest.get(url.pathname) || 0)) return;
      latest.set(url.pathname, order);
      await save(request, response.clone(), page, url);
    }).catch(() => {});
  return response;
}

async function staticFile(request) {
  const cache = await caches.open(SHELL).catch(() => null);
  const previous = await cache?.match(request).catch(() => null);
  if (previous) return previous;
  const response = await fetch(request);
  if (response.status === 200 && !response.redirected)
    await cache?.put(request, response.clone()).catch(() => {});
  return response;
}

self.addEventListener("fetch", (event) => {
  const { request } = event;
  const url = new URL(request.url);
  if (request.method !== "GET" || url.origin !== self.location.origin) return;
  if (assets(url.pathname)) {
    event.respondWith(staticFile(request));
    return;
  }
  // No session, receipt, payment details, export, invite, comment, admin
  // or settings data is captured. Paginated activity needs a connection.
  if (request.mode === "navigate" && safePage(url.pathname))
    event.respondWith(network(request, true));
  else if (!url.search && safeRead(url.pathname)) event.respondWith(network(request, false));
});

// A new controller might already have taken over by the time the page
// starts. Fill gaps on first visit. During a handover the page can
// also signal a newer revision, but only a server read can populate it.
async function warmSnapshot(url, endpoint, account, revision) {
  const start = epoch;
  const page = cleanPage(url);
  const cache = await caches.open(DATA);
  const has = async (key) => (await cache.match(key))?.headers.get(ACCOUNT) === account;
  if (!(await has(page)) && start === epoch) {
    await network(new Request(page, { headers: { [ACCOUNT]: account } }), true);
  }
  const data = await cache.match(endpoint);
  const current =
    data?.headers.get(ACCOUNT) === account &&
    (revision === undefined || (revision && data.headers.get("X-TabUp-Revision") === revision));
  if (!current && start === epoch && (await reader(cache)) === account) {
    await network(
      new Request(endpoint, { headers: { [ACCOUNT]: account, "X-TabUp-Revision": "*" } }),
      false,
    );
  }
}

self.addEventListener("message", (event) => {
  if (event.data?.type === "tabup-session-changed") {
    event.waitUntil(
      exclusive(() => clear(event.data.account, event.data.expired === true)).catch(() => {}),
    );
    return;
  }
  const check = event.data?.type === "tabup-check-copy";
  if ((!check && event.data?.type !== "tabup-first-visit") || !event.source?.url) return;
  const url = new URL(event.source.url);
  if (url.origin !== self.location.origin || !safePage(url.pathname)) return;
  const id = pageGroup(url.pathname);
  const endpoint = id
    ? "/api/trips/" + id
    : url.pathname === "/"
      ? "/api/groups"
      : "/api/recurring";
  const account = event.data.account;
  if (typeof account !== "string" || !account) return;
  if (check) {
    if (typeof event.data.revision !== "string") return;
    event.waitUntil(warmSnapshot(url, endpoint, account, event.data.revision).catch(() => {}));
    return;
  }
  const paths = Array.from(new Set(event.data.paths || [])).filter(
    (p) =>
      typeof p === "string" &&
      assets(p) &&
      new URL(p, self.location.origin).origin === self.location.origin,
  );
  event.waitUntil(
    Promise.allSettled([
      // A page served by the previous worker can finish opening after
      // activation. Claim it now so its next reads update the saved copy.
      ...(event.data.reclaim === true && event.source.type === "window"
        ? [self.clients.claim()]
        : []),
      ...paths.map((path) => staticFile(new Request(path))),
      warmSnapshot(url, endpoint, account),
    ]),
  );
});
