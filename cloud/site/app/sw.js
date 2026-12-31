// Shows messages from the person's computer. It keeps nothing and does not touch any request of the page.
self.addEventListener("install", () => self.skipWaiting());
self.addEventListener("activate", (e) => e.waitUntil(self.clients.claim()));
self.addEventListener("push", (e) => {
  let m = {};
  try { m = e.data.json(); } catch {}
  e.waitUntil(self.registration.showNotification(m.title || "Revlock", { body: m.text || "Something waits for you.", icon: "/apple-touch-icon.png", badge: "/apple-touch-icon.png", tag: m.at + m.text, data: /^[a-z]+$/.test(m.at) ? m.at : "" }));
});
self.addEventListener("notificationclick", (e) => {
  e.notification.close();
  const to = "/app/" + e.notification.data;
  e.waitUntil(self.clients.matchAll({ type: "window", includeUncontrolled: true }).then((l) => {
    const c = l.find((x) => new URL(x.url).pathname.startsWith("/app/"));
    return c ? (c.postMessage({ go: e.notification.data }), c.focus()) : self.clients.openWindow(to);
  }));
});
