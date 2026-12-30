// Menus: fecham com Esc ou com um clique fora.
const close = (keep) => document.querySelectorAll("details.menu[open]").forEach((d) => d.contains(keep) || (d.open = false));
document.addEventListener("click", (e) => close(e.target));
document.addEventListener("keydown", (e) => {
  if (e.key !== "Escape") return;
  document.querySelector("details.menu[open] summary")?.focus();
  close(null);
});

document.querySelector("[data-back]")?.addEventListener("click", (e) => {
  if (document.referrer.startsWith(location.origin) && history.length > 1) { e.preventDefault(); history.back(); }
});
document.querySelectorAll("[data-confirm]").forEach((f) => f.addEventListener("submit", (e) => { if (!confirm(f.dataset.confirm)) e.preventDefault(); }));

const form = document.querySelector("#comentar");
if (form) {
  const note = form.querySelector(".replying");
  const reply = (id, nick) => {
    form.elements.resposta.value = id;
    note.hidden = !id;
    note.querySelector("strong").textContent = nick;
    if (id) form.elements.texto.focus();
  };
  document.querySelectorAll("[data-reply]").forEach((b) => b.addEventListener("click", () => reply(b.dataset.reply, b.dataset.nick)));
  form.querySelector("[data-cancel]").addEventListener("click", () => reply("", ""));
}

// Instalar no celular: onde o navegador oferece, o botão instala na hora; nos outros, leva às instruções.
let offer;
const buttons = document.querySelectorAll("[data-install]");
const installed = matchMedia("(display-mode: standalone)").matches || navigator.standalone === true;
addEventListener("beforeinstallprompt", (e) => {
  e.preventDefault();
  offer = e;
  buttons.forEach((b) => (b.hidden = false));
});
buttons.forEach((b) => b.addEventListener("click", (e) => {
  if (!offer) return;
  e.preventDefault();
  offer.prompt();
  offer = null; // só vale uma vez
}));
document.querySelector("[data-installed]")?.toggleAttribute("hidden", !installed);
if (installed) document.querySelectorAll("a[data-browser]").forEach((b) => (b.hidden = true));

const invite = document.querySelector(".install");
if (invite) {
  let refused = null;
  try { refused = localStorage.getItem("sem-convite"); } catch {}
  invite.hidden = installed || refused !== null;
  const dismiss = () => {
    invite.hidden = true;
    try { localStorage.setItem("sem-convite", "1"); } catch {}
  };
  invite.querySelector("button").addEventListener("click", dismiss);
  addEventListener("appinstalled", dismiss);
}
