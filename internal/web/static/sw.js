// Mostra os avisos que chegam com o site fechado. Não guarda páginas.
addEventListener("install", () => skipWaiting());
// O site antigo guardava arquivos neste endereço.
addEventListener("activate", (e) => e.waitUntil(caches.keys().then((names) => Promise.all(names.filter((n) => n.startsWith("mt-")).map((n) => caches.delete(n))))));

addEventListener("push", (e) => {
  const { title, body, url } = e.data.json();
  // A mesma tag troca o aviso em vez de repetir, se ele chegar duas vezes.
  e.waitUntil(registration.showNotification(title, { body, tag: url, data: url, icon: "/static/icon-192.png", lang: "pt-BR" }));
});

addEventListener("notificationclick", (e) => {
  e.notification.close();
  e.waitUntil(clients.openWindow(e.notification.data));
});
