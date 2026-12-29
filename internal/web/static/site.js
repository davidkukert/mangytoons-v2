document.querySelector("[data-theme-toggle]")?.addEventListener("click", () => {
  const theme = document.documentElement.dataset.theme === "dark" ? "light" : "dark";
  document.documentElement.dataset.theme = theme;
  try { localStorage.setItem("tema", theme); } catch {}
});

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
