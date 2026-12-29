// O site antigo, no mesmo domínio, instalou um service worker que guarda páginas e arquivos.
// O navegador procura a versão nova dele aqui: esta apaga o que ficou guardado e se remove.
self.addEventListener('install', () => self.skipWaiting())
self.addEventListener('activate', (event) => event.waitUntil((async () => {
  for (const key of await caches.keys()) if (key.startsWith('mt-')) await caches.delete(key)
  await self.registration.unregister()
})()))
