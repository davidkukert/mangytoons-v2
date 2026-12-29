// Leitura em rolagem ou página a página, com o progresso guardado para quem entrou.
const reader = document.querySelector(".reader");
const pages = [...reader.querySelectorAll(".pages img")];
const { chapter, direction, track, next, prev } = reader.dataset;
const count = reader.querySelector(".count");
const meter = reader.querySelector(".meter i");
const modeButton = reader.querySelector("[data-mode]");
const store = { get: (k) => { try { return localStorage.getItem(k); } catch { return null; } }, set: (k, v) => { try { localStorage.setItem(k, v); } catch {} } };
const key = `leitura-${direction}`;
let paged = (store.get(key) || (direction === "vertical" ? "rolagem" : "paginas")) === "paginas";
let current = Number(reader.dataset.start);
let sent = 0;
let timer;

const save = () => {
  clearTimeout(timer);
  if (!track || sent === current) return;
  sent = current;
  fetch("/progresso", { method: "POST", keepalive: true, body: new URLSearchParams({ capitulo: chapter, pagina: current }) }).catch(() => { sent = 0; });
};
const mark = (n) => {
  current = n;
  count.textContent = `${n} de ${pages.length}`;
  meter.style.transform = `scaleX(${n / pages.length})`;
  clearTimeout(timer);
  timer = setTimeout(save, n === pages.length ? 0 : 1500);
};
document.addEventListener("visibilitychange", () => document.hidden && save());
addEventListener("pagehide", save);

const show = (n) => {
  if (n > pages.length) return next ? location.assign(next) : document.querySelector("#comentarios").scrollIntoView();
  if (n < 1) return prev && location.assign(prev);
  pages.forEach((p, i) => {
    p.hidden = i !== n - 1;
    if (Math.abs(i - n + 1) < 3) p.loading = "eager"; // as vizinhas já vêm
  });
  mark(n);
  reader.querySelector(".pages").scrollIntoView();
};

const apply = () => {
  reader.classList.toggle("paged", paged);
  modeButton.textContent = paged ? "Rolagem" : "Páginas";
  if (paged) return show(current);
  pages.forEach((p) => (p.hidden = false));
  if (current > 1) pages[current - 1].scrollIntoView();
  mark(current);
};
modeButton.hidden = count.hidden = false;
modeButton.addEventListener("click", () => { paged = !paged; store.set(key, paged ? "paginas" : "rolagem"); apply(); });

// Em rolagem, a página atual é a última que cruzou o meio da tela.
addEventListener("scroll", () => {
  if (paged) return;
  const middle = innerHeight / 2;
  let n = pages.findLastIndex((p) => p.getBoundingClientRect().top < middle) + 1;
  if (n && n !== current) mark(n);
}, { passive: true });

const forward = direction === "rtl" ? -1 : 1;
reader.querySelector(".pages").addEventListener("click", (e) => {
  if (!paged) return;
  const box = e.currentTarget.getBoundingClientRect();
  show(current + (e.clientX > box.left + box.width / 2 ? forward : -forward));
});
addEventListener("keydown", (e) => {
  if (e.target.closest("input, textarea, select") || e.ctrlKey || e.metaKey || e.altKey) return;
  const side = { ArrowRight: 1, ArrowLeft: -1 }[e.key];
  if (!side) return;
  if (paged) { e.preventDefault(); show(current + side * forward); }
});
reader.querySelector("[data-jump]").addEventListener("change", (e) => location.assign(e.target.value));
if (!location.hash) apply(); else { paged = false; modeButton.textContent = "Páginas"; count.hidden = true; }
