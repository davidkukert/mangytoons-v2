// Avisos neste aparelho: ligar, escolher e desligar.
const box = document.querySelector(".phone");
const text = box.querySelector("[data-text]");
const start = box.querySelector("[data-start]");
const choices = box.querySelector("form");
const iphone = /iPhone|iPad/.test(navigator.userAgent) || (navigator.platform === "MacIntel" && navigator.maxTouchPoints > 1);

const show = (state, message) => {
  box.hidden = false;
  start.hidden = state !== "off";
  choices.hidden = state !== "on";
  text.textContent = message;
};
const off = () => show("off", "Eles chegam mesmo com o site fechado.");
const on = () => show("on", "Ligados. Escolha o que quer receber.");
const blocked = () => show("", "O navegador está bloqueando os avisos deste site. Libere as notificações nas configurações dele e abra esta página de novo.");

const post = async (path, data) => {
  const res = await fetch(path, { method: "POST", body: new URLSearchParams(data) });
  if (!res.ok || res.redirected) throw Object.assign(new Error(), { status: res.status });
};
const save = (sub) => {
  const { endpoint, keys } = sub.toJSON();
  const data = new URLSearchParams(new FormData(choices));
  data.set("endereco", endpoint);
  data.set("chave", keys.p256dh);
  data.set("segredo", keys.auth);
  return post("/aparelho", data);
};
const current = async () => (await navigator.serviceWorker.getRegistration("/"))?.pushManager.getSubscription();

const turnOn = async () => {
  // A permissão vem primeiro: o iPhone só pergunta logo depois do toque.
  const permission = await Notification.requestPermission();
  if (permission === "denied") return blocked();
  if (permission !== "granted") return;
  await navigator.serviceWorker.register("/sw.js");
  const { pushManager } = await navigator.serviceWorker.ready;
  await (await pushManager.getSubscription())?.unsubscribe(); // pode ser de outra conta
  const key = Uint8Array.from(atob(box.dataset.key.replace(/-/g, "+").replace(/_/g, "/")), (c) => c.charCodeAt(0));
  await save(await pushManager.subscribe({ userVisibleOnly: true, applicationServerKey: key }));
  on();
};
const turnOff = async () => {
  await post("/aparelho/parar", {});
  off();
  await (await current())?.unsubscribe();
};
const busy = (work, failure) => async () => {
  start.disabled = true;
  try { await work(); } catch (e) { text.textContent = e.status === 400 ? "O site ainda não conhece o serviço de avisos deste navegador. Conte para a equipe qual navegador você usa." : failure; }
  start.disabled = false;
};

start.addEventListener("click", busy(turnOn, "Não foi possível ligar os avisos agora. Tente de novo."));
choices.querySelector("[data-stop]").addEventListener("click", busy(turnOff, "Não foi possível desligar agora. Tente de novo."));
choices.querySelector("[data-test]").addEventListener("click", busy(async () => {
  try { await post("/aparelho/teste", {}); } catch (e) {
    if (e.status !== 410) throw e;
    return show("off", "Os avisos deste aparelho foram desligados. Ligue de novo.");
  }
  text.textContent = "Teste enviado. Se não aparecer em um minuto, libere as notificações do navegador, ou do Mangytoons instalado, nas configurações do aparelho.";
}, "O teste não saiu. Desligue os avisos, ligue de novo e repita o teste."));
choices.addEventListener("change", busy(async () => {
  const sub = await current();
  if (!sub) return off();
  await save(sub);
  text.textContent = "Escolha guardada.";
}, "Não foi possível guardar a escolha. Tente de novo."));

if (!("serviceWorker" in navigator && "PushManager" in window && "Notification" in window)) {
  if (iphone) {
    show("", "No iPhone, os avisos funcionam com o site instalado na tela inicial, a partir do iOS 16.4. ");
    text.append(Object.assign(document.createElement("a"), { href: "/instalar#iphone", textContent: "Como instalar" }));
  }
} else if (Notification.permission === "denied") blocked();
else if ("on" in box.dataset && Notification.permission === "granted") {
  // O navegador pode ter trocado o endereço do aparelho desde a última visita.
  current().then((sub) => (sub ? (on(), save(sub)) : off())).catch(() => {});
} else off();
