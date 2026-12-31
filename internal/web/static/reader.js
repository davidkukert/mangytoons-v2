// Leitura em rolagem ou página a página, com o progresso guardado na conta.
const reader = document.querySelector(".reader");
const pages = [...reader.querySelectorAll(".pages img")];
const { chapter, direction, next, prev } = reader.dataset;
const count = reader.querySelector(".count");
const meter = reader.querySelector(".meter i");
const modeButton = reader.querySelector("[data-mode]");
const store = { get: (k) => { try { return localStorage.getItem(k); } catch { return null; } }, set: (k, v) => { try { localStorage.setItem(k, v); } catch {} } };
const key = `leitura-${direction}`;
let paged = (store.get(key) || (direction === "vertical" ? "rolagem" : "paginas")) === "paginas";
let current = Number(reader.dataset.start);
let reading = !location.hash; // quem veio por um link de comentário só começa a ler ao voltar às páginas
let sent = 0;
let timer;

const save = () => {
  clearTimeout(timer);
  if (!reading || sent === current) return;
  sent = current;
  fetch("/progresso", { method: "POST", keepalive: true, body: new URLSearchParams({ capitulo: chapter, pagina: current }) }).catch(() => { sent = 0; });
};
const mark = (n) => {
  current = n;
  if (n === pages.length) finished = true;
  count.textContent = `${n} de ${pages.length}`;
  meter.style.transform = `scaleX(${n / pages.length})`;
  clearTimeout(timer);
  timer = setTimeout(save, n === pages.length ? 0 : 1500);
};
// Leituras do site, sem dizer quem leu: 10 segundos com o capítulo na tela contam uma leitura, e a última página,
// uma leitura completa. O navegador guarda o que já contou hoje, para não repetir.
let seconds = 0;
let finished = false;
let counted = 0; // 1: leitura, 2: leitura completa
const tally = () => {
  const goal = seconds < 10 ? 0 : finished ? 2 : 1;
  if (counted >= goal) return;
  const day = new Date().toDateString();
  let today = {};
  try { today = JSON.parse(store.get("contadas")) ?? {}; } catch {}
  if (today.day !== day) today = { day };
  for (counted = Math.max(counted, today[chapter] ?? 0); counted < goal; counted++) {
    fetch("/leitura", { method: "POST", keepalive: true, body: new URLSearchParams({ capitulo: chapter, fim: counted }) }).catch(() => {});
  }
  store.set("contadas", JSON.stringify({ ...today, [chapter]: counted }));
};
if (!location.hash) { // quem veio por um link de comentário não está lendo
  setInterval(() => { if (!document.hidden) { seconds++; tally(); } }, 1000);
  addEventListener("pagehide", tally);
}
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
modeButton.addEventListener("click", () => { reading = true; count.hidden = false; paged = !paged; store.set(key, paged ? "paginas" : "rolagem"); apply(); });

// Em rolagem, a página atual é a última que cruzou o meio da tela.
addEventListener("scroll", () => {
  if (paged) return;
  const middle = innerHeight / 2;
  let n = pages.findLastIndex((p) => p.getBoundingClientRect().top < middle) + 1;
  if (!reading && pages.at(-1).getBoundingClientRect().bottom > middle) { reading = true; count.hidden = false; }
  if (n && n !== current) mark(n);
}, { passive: true });

const forward = direction === "rtl" ? -1 : 1;
reader.querySelector(".pages").addEventListener("click", (e) => {
  if (!paged) return;
  const box = e.currentTarget.getBoundingClientRect();
  show(current + (e.clientX > box.left + box.width / 2 ? forward : -forward));
});
addEventListener("keydown", (e) => {
  if (e.target.closest("input, textarea, select, dialog") || e.ctrlKey || e.metaKey || e.altKey) return;
  const side = { ArrowRight: 1, ArrowLeft: -1 }[e.key];
  if (!side) return;
  if (paged) { e.preventDefault(); show(current + side * forward); }
});
reader.querySelector("[data-jump]").addEventListener("change", (e) => location.assign(e.target.value));
if (!location.hash) apply(); else { paged = false; modeButton.textContent = "Páginas"; count.hidden = true; }

// Avisar erro: a página vai preenchida quando dá para saber qual é.
const report = document.querySelector("#erro");
if (report) {
  const form = report.querySelector("form");
  const result = form.querySelector(".result");
  const send = form.querySelector("button");
  const say = (text) => { result.textContent = text; result.hidden = !text; };
  const opener = document.querySelector("[data-report]");
  opener.hidden = false;
  opener.addEventListener("click", () => {
    const broken = pages.findIndex((p) => p.complete && !p.naturalWidth) + 1;
    form.reset();
    form.elements.pagina.value = broken || (paged ? current : "");
    if (broken) form.elements.tipo.value = "imagem";
    say("");
    send.hidden = false;
    report.showModal();
  });
  form.querySelector("[data-close]").addEventListener("click", () => report.close());
  form.elements.tipo.addEventListener("change", (e) => { form.elements.detalhe.required = e.target.value === "outro"; });
  form.addEventListener("submit", async (e) => {
    e.preventDefault();
    send.disabled = true;
    try {
      const res = await fetch(form.getAttribute("action"), { method: "POST", body: new URLSearchParams(new FormData(form)) });
      if (res.status === 204) {
        say("Obrigado! A equipe já pode ver o aviso.");
        send.hidden = true;
      } else say(res.status === 429 ? "Você enviou muitos avisos na última hora. Tente de novo mais tarde." : "Não foi possível enviar. Recarregue a página e tente de novo.");
    } catch {
      say("Não foi possível enviar. Confira a conexão e se você ainda está na sua conta.");
    }
    send.disabled = false;
  });
}
