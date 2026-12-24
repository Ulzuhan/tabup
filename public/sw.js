/**
 * TabUp service worker.
 *
 * Its whole job is that a trip stays readable without a connection — on a plane, on a
 * mountain, or on roaming you would rather not pay for.
 *
 * Three rules, and the split between them matters:
 *
 *   Static assets → cache first. Build output is content-hashed, so serving it
 *   instantly is free and always correct.
 *
 *   Pages → network first. What a page contains depends on who is asking: the front
 *   door is a landing for a stranger and the trip list for somebody signed in, so a
 *   shared cached copy would show one person another's view.
 *
 *   API reads → network first, cache only as a fallback. Balances are the reason this
 *   app exists; showing a stale figure as if it were current would be worse than
 *   showing nothing. The cached copy is a last resort and the UI says so.
 *
 * Writes never pass through here. Queuing and replaying them is the app's job, in
 * `lib/write-queue.ts`, where each one carries a client id the server recognises — a
 * retry that reaches a server which already applied it is the same write, not a second
 * charge. A service worker replaying blind POSTs could not make that promise.
 *
 * The cache is emptied when the session changes: it lives per browser, not per account,
 * and a phone gets handed around.
 */

// v5: the build moved from Next (/_next/static/) to Vite (/assets/). A new version is
// what makes `activate` drop the old caches, which only held paths that no longer exist.
const VERSION = "tabup-v5";
const SHELL = `${VERSION}-shell`;
const DATA = `${VERSION}-data`;

/** Enough to boot the app offline; everything else arrives through the fetch handler. */
const PRECACHE = ["/", "/manifest.webmanifest", "/icon-192.png", "/icon-512.png"];

self.addEventListener("install", (event) => {
  event.waitUntil(
    caches
      .open(SHELL)
      // A single missing entry must not fail the whole install, so they are added
      // individually and failures are tolerated.
      .then((cache) => Promise.allSettled(PRECACHE.map((url) => cache.add(url))))
      .then(() => self.skipWaiting())
  );
});

// Invitations may contain the invited person's balance. Receipts are
// participant-only photos. Payment instructions and downloaded reports
// also stay out of offline pages and cached API reads.
const privateView = url => url.pathname.startsWith("/join/") ||
  /^\/api\/account\/export\/?$/.test(url.pathname) ||
  /^\/api\/trips\/[^/]+\/(?:receipt|pay-to|export)\/?$/.test(url.pathname);
async function forgetPrivateViews() {
  for (const name of [SHELL,DATA]) {
    const cache=await caches.open(name);
    const entries=(await cache.keys()).filter(request=>privateView(new URL(request.url)));
    await Promise.all(entries.map(request=>cache.delete(request)));
  }
}

self.addEventListener("activate", (event) => {
  event.waitUntil(
    caches
      .keys()
      .then((names) =>
        Promise.all(names.filter((n) => !n.startsWith(VERSION)).map((n) => caches.delete(n)))
      )
      .then(forgetPrivateViews)
      .then(() => self.clients.claim())
  );
});

/**
 * Empties everything a session put here.
 *
 * The Cache API belongs to the browser, not to whoever is signed in, and nothing was
 * clearing it: one person's trips stayed on disk after they signed out, and the next
 * account on that device would be served them the moment the network failed — flagged
 * as offline data, which explains nothing about *whose* it is. The page shell goes too,
 * because it is rendered per session: signed in it is the trip list, signed out it is
 * the landing.
 */
self.addEventListener("message", (event) => {
  if (event.data?.type !== "tabup-session-changed") return;
  event.waitUntil(Promise.all([caches.delete(DATA), caches.delete(SHELL)]));
});

const isApiRead = (url) => url.pathname.startsWith("/api/") && !url.pathname.startsWith("/api/auth/");

/** Build output is content-hashed, so it can be cached hard. */
const isStatic = (url) =>
  url.pathname.startsWith("/assets/") ||
  url.pathname.endsWith(".png") ||
  url.pathname.endsWith(".svg") ||
  url.pathname.endsWith(".ico");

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
};

self.addEventListener("push", (event) => {
  if (!event.data) return;

  let notice;
  try {
    notice = event.data.json();
  } catch {
    return;
  }

  const lang = (self.navigator.language || "es").toLowerCase().startsWith("en") ? "en" : "es";
  const build = NOTICES[lang][notice.action] ?? NOTICES[lang].expense;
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
    })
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
    })
  );
});

self.addEventListener("fetch", (event) => {
  const { request } = event;
  if (request.method !== "GET") return;

  const url = new URL(request.url);
  if (url.origin !== self.location.origin || privateView(url)) return;

  // Session state must never come from a cache: a stale /api/auth/me would show the
  // wrong person as signed in.
  if (url.pathname.startsWith("/api/auth/")) return;

  if (isApiRead(url)) {
    event.respondWith(networkFirst(request));
    return;
  }

  if (request.mode === "navigate") {
    // Network first for pages, not cache first.
    //
    // What the page contains now depends on who is asking: the front door is a landing
    // for a stranger and the trip list for somebody signed in. Serving a cached copy
    // meant signing in and still being shown the landing, because the shell that was
    // stored belonged to a different session. The cache stays as the offline fallback.
    event.respondWith(networkFirstPage(request));
    return;
  }

  if (isStatic(url)) {
    event.respondWith(cacheFirst(request));
  }
});

async function networkFirst(request) {
  try {
    const response = await fetch(request);
    if (response.ok) {
      const cache = await caches.open(DATA);
      cache.put(request, response.clone());
    }
    return response;
  } catch {
    const cached = await caches.match(request);
    if (cached) {
      // Flagged so the page can say the figures are from the last time it had signal,
      // rather than passing them off as current.
      const headers = new Headers(cached.headers);
      headers.set("X-TabUp-Offline", "1");
      return new Response(cached.body, {
        status: cached.status,
        statusText: cached.statusText,
        headers,
      });
    }
    return new Response(JSON.stringify({ error: "Offline and nothing cached for this trip" }), {
      status: 503,
      headers: { "Content-Type": "application/json", "X-TabUp-Offline": "1" },
    });
  }
}

/**
 * Pages: the network decides, the cache catches a fall.
 *
 * Only successful responses are stored, so an error page never becomes the thing shown
 * offline forever.
 */
async function networkFirstPage(request) {
  try {
    const response = await fetch(request);
    if (response.ok) {
      const cache = await caches.open(SHELL);
      cache.put(request, response.clone());
    }
    return response;
  } catch {
    const cached = await caches.match(request);
    if (cached) return cached;

    // Tabs and selected expenses only change the query string. Reuse the
    // shell for this same group, never a different trip or a join page.
    if (/^\/trip\/[a-f0-9]{8,32}$/.test(new URL(request.url).pathname)) {
      const shell = await caches.open(SHELL);
      const sameGroup = await shell.match(request, { ignoreSearch: true });
      if (sameGroup) return sameGroup;
    }
    const root = await caches.match("/");
    if (root) return root;

    return new Response("Offline", { status: 503, headers: { "Content-Type": "text/plain" } });
  }
}

async function cacheFirst(request) {
  const cached = await caches.match(request);

  const update = fetch(request)
    .then(async (response) => {
      if (response.ok) {
        const cache = await caches.open(SHELL);
        cache.put(request, response.clone());
      }
      return response;
    })
    .catch(() => null);

  if (cached) return cached;

  const fresh = await update;
  if (fresh) return fresh;

  // A navigation with nothing cached at all: fall back to the app root, which is
  // precached, so the user gets the app instead of the browser's error page.
  if (request.mode === "navigate") {
    const shell = await caches.match("/");
    if (shell) return shell;
  }

  return new Response("Offline", { status: 503, headers: { "Content-Type": "text/plain" } });
}
