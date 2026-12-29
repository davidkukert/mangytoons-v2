import { useEffect, useRef, useState } from "react";
import { api, ApiError, type Chapter, type Group, type Me, type Page, type Work } from "./api";
import { accept, chapters as readChapters, type Found } from "./archive";
import { Check, Field, GroupField, leaving, Link, Loading, useData } from "./ui";

type Loaded = { work: Work; chapters: Chapter[]; groups: Group[] };
// on fica vazio até a pessoa mexer; antes disso vale a sugestão de plan.
type Row = Found & { key: number; on?: boolean; state: "" | "sending" | "done" | "failed"; notes: string[] };

// Marca o rascunho que ainda está sendo enviado, para refazê-lo se o envio parar no meio.
const mark = (id: string) => `envio-incompleto:${id}`;
const plain = (n: string) => n.trim().replace(",", ".").replace(/^0+(?=\d)/, "").replace(/(\.\d*?)0+$/, "$1").replace(/\.$/, "");
const count = (n: number, one: string, many: string) => `${n} ${n === 1 ? one : many}`;
const wait = (seconds: number) => new Promise((ok) => setTimeout(ok, seconds * 1000));

class Stop extends Error {}

// retry insiste quando a conexão cai ou o site reinicia, como em um deploy no meio do envio.
async function retry<T>(task: (again: boolean) => Promise<T>, stopped: () => boolean): Promise<T> {
  for (const pause of [2, 5, 10, 20, 30, 0]) {
    try {
      return await task(pause !== 2);
    } catch (e) {
      const status = e instanceof ApiError ? e.status : -1;
      if (status === 401 || status === 403) throw new Stop((e as Error).message);
      if (status !== 0 && status !== 429 && status < 500) throw e;
      if (!pause) throw new Stop((e as Error).message);
      await wait(pause);
      if (stopped()) throw new Stop("");
    }
  }
  throw new Stop("");
}

export function BulkPage({ id, me }: { id: string; me: Me }) {
  const { data, error, reload } = useData(() => api<Loaded>("GET", `/obras/${id}`), id);
  if (!data) return <Loading error={error} />;
  return <>
    <p className="crumbs"><Link to="">Obras</Link> / <Link to={`obras/${id}`}>{data.work.title}</Link></p>
    <h1>Enviar vários capítulos</h1>
    <Bulk data={data} me={me} reload={reload} />
  </>;
}

function Bulk({ data, me, reload }: { data: Loaded; me: Me; reload: () => Promise<void> }) {
  const { work, chapters, groups } = data;
  const [rows, setRows] = useState<Row[]>([]);
  const [groupId, setGroup] = useState(me.edit ? "" : groups[0]!.id);
  const [ai, setAI] = useState(false);
  const [publish, setPublish] = useState(false);
  const [reading, setReading] = useState("");
  const [failed, setFailed] = useState<string[]>([]);
  const [progress, setProgress] = useState<{ done: number; total: number; since: number; text: string } | null>(null);
  const [ending, setEnding] = useState("");
  const [over, setOver] = useState(false);
  const stop = useRef(false);
  const lastKey = useRef(0);
  const patch = (key: number, p: Partial<Row>) => setRows((all) => all.map((r) => r.key === key ? { ...r, ...p } : r));

  useEffect(() => {
    stop.current = false;
    return () => { stop.current = true; leaving.ask = ""; };
  }, []);
  useEffect(() => {
    if (!progress) return;
    const warn = (e: BeforeUnloadEvent) => e.preventDefault();
    addEventListener("beforeunload", warn);
    return () => removeEventListener("beforeunload", warn);
  }, [!progress]);

  const pick = async (list: FileList | null) => {
    const files = [...(list ?? [])];
    if (!files.length || reading || progress) return;
    const errors: string[] = [], found: Found[] = [];
    setFailed([]);
    setEnding("");
    for (const file of files) {
      setReading(file.name);
      try {
        const inFile = await readChapters(file, file.name);
        if (!inFile.length) throw new Error("não tem imagens dentro");
        found.push(...inFile);
      } catch (e) {
        errors.push(`${file.name}: ${(e as Error).message}`);
      }
    }
    found.sort((a, b) => (a.number ? Number(a.number) : Infinity) - (b.number ? Number(b.number) : Infinity) || 0);
    setRows((all) => [...all.filter((r) => r.state !== "done"), ...found.map((f) => ({ ...f, key: ++lastKey.current, state: "" as const, notes: [] }))]);
    setFailed(errors);
    setReading("");
  };

  // plan diz o que acontece com a linha: se pode ir, o aviso e se ela já vem marcada.
  const plan = (r: Row): { can: boolean; on: boolean; note: string; old?: Chapter } => {
    const no = (note: string) => ({ can: false, on: false, note });
    const number = plain(r.number);
    if (!r.pages.length) return no("Sem páginas que o site aceite.");
    if (r.pages.length > 500) return no("Passa de 500 páginas, o limite de um capítulo.");
    if (!/^\d{1,5}(\.\d{1,2})?$/.test(number)) return no("Informe o número, como 12 ou 12.5.");
    const old = chapters.find((c) => c.number === number);
    if (!old) return { can: true, on: true, note: "Capítulo novo." };
    if (!me.edit && !groups.some((g) => g.id === old.groupId)) return no("Já existe, enviado por outro grupo.");
    if (old.publishedAt) return no("Já está publicado ou agendado. Para trocar as páginas, abra o capítulo.");
    if (localStorage.getItem(mark(old.id))) return { can: true, on: true, old, note: "Ficou pela metade no último envio. Será refeito." };
    if (!old.pages) return { can: true, on: true, old, note: "O rascunho vazio que já existe será preenchido." };
    return { can: true, on: false, old, note: `Já existe um rascunho com ${count(old.pages, "página", "páginas")}. Marque para trocar as páginas dele.` };
  };
  const planned = rows.map((r) => {
    const p = plan(r);
    return { r, p, on: r.state !== "done" && p.can && (r.on ?? p.on) };
  });
  const queue = planned.filter((x) => x.on).sort((a, b) => Number(plain(a.r.number)) - Number(plain(b.r.number)));
  const twice = new Set(queue.filter((x, i) => i > 0 && plain(queue[i - 1]!.r.number) === plain(x.r.number)).map((x) => plain(x.r.number)));
  const total = queue.reduce((n, x) => n + x.r.pages.length, 0);

  const sendOne = async (r: Row, old: Chapter | undefined, step: (n: number) => void) => {
    const stopped = () => stop.current;
    const number = plain(r.number);
    const body = old ? { number, title: old.title, groupId: old.groupId, ai: old.ai } : { number, title: "", groupId: groupId || null, ai };
    const pagesOf = async (chapter: string) => (await retry(() => api<{ pages: Page[] }>("GET", `/capitulos/${chapter}`), stopped)).pages.map((p) => p.id);
    const chapter = old?.id ?? (await retry(() => api<{ id: string }>("POST", `/obras/${work.id}/capitulos`, { ...body, publishedAt: null }), stopped)).id;
    const redo = !!localStorage.getItem(mark(chapter));
    localStorage.setItem(mark(chapter), "1");
    const drop = async (ids: string[]) => {
      for (const p of ids) await retry(() => api("DELETE", `/paginas/${p}`).catch((e) => { if (e.status !== 404) throw e; }), stopped);
    };
    let before = old?.pages ? await pagesOf(chapter) : [];
    if (redo) { await drop(before); before = []; }

    const sent: string[] = [], errors: string[] = [];
    for (const [i, page] of r.pages.entries()) {
      if (stopped()) throw new Stop("");
      step(i);
      const name = page.path.split("/").at(-1)!;
      try {
        const file = await page.get();
        await retry(async (again) => {
          // Se a resposta se perdeu, a página pode ter entrado: confere antes de mandar de novo.
          const late = again ? (await api<{ pages: Page[] }>("GET", `/capitulos/${chapter}`)).pages.map((p) => p.id).filter((p) => !sent.includes(p) && !before.includes(p)) : [];
          sent.push(...late.length ? late : (await api<Page[]>("POST", `/capitulos/${chapter}/paginas`, file)).map((p) => p.id));
        }, stopped);
      } catch (e) {
        if (e instanceof Stop) throw e;
        errors.push(`${name}: ${(e as Error).message}`);
      }
    }
    // Com erro, um rascunho que já tinha páginas fica como estava.
    const keep = errors.length && before.length ? before : sent;
    await drop((await pagesOf(chapter)).filter((p) => !keep.includes(p)));
    localStorage.removeItem(mark(chapter));
    if (errors.length) {
      const what = keep === before ? "O rascunho ficou com as páginas de antes." : "O capítulo ficou em rascunho, sem estas páginas:";
      return [what, ...errors];
    }
    if (publish) await retry(() => api("PUT", `/capitulos/${chapter}`, { ...body, publishedAt: new Date().toISOString() }), stopped);
    return [];
  };

  const send = async () => {
    const jobs = queue.map(({ r, p }) => ({ r, old: p.old }));
    const since = Date.now();
    let done = 0, sent = 0, broken = 0, why = "";
    stop.current = false;
    leaving.ask = "O envio vai parar se você sair desta tela. Sair mesmo assim?";
    setEnding("");
    const lock = await navigator.wakeLock?.request("screen").catch(() => null); // o computador não dorme no meio
    for (const { r, old } of jobs) {
      const step = (i: number) => setProgress({ done: done + i, total, since, text: `Capítulo ${plain(r.number)}, página ${i + 1} de ${r.pages.length}` });
      step(0);
      patch(r.key, { state: "sending", notes: [] });
      try {
        const errors = await sendOne(r, old, step);
        patch(r.key, { state: errors.length ? "failed" : "done", notes: errors, on: errors.length ? false : undefined });
        if (errors.length) broken++; else sent++;
      } catch (e) {
        patch(r.key, { state: "failed", notes: [(e as Error).message || "O envio parou no meio deste capítulo."] });
        if (e instanceof Stop) { why = e.message || "Envio interrompido."; break; }
        broken++;
      }
      done += r.pages.length;
    }
    await lock?.release().catch(() => null);
    leaving.ask = "";
    await reload();
    setProgress(null);
    setEnding([why, `${count(sent, "capítulo enviado", "capítulos enviados")}${broken ? ` e ${broken} com problema` : ""}.`, why && "Para continuar, clique em enviar de novo; o que já entrou não se repete."].filter(Boolean).join(" "));
  };

  const busy = !!progress;
  const spent = progress && progress.done > 4 ? (Date.now() - progress.since) / progress.done * (progress.total - progress.done) / 60_000 : 0;
  return <>
    <label className={`drop${over ? " over" : ""}`} onDragOver={(e) => { if (e.dataTransfer.types.includes("Files")) { e.preventDefault(); setOver(true); } }} onDragLeave={() => setOver(false)}
      onDrop={(e) => { e.preventDefault(); setOver(false); pick(e.dataTransfer.files); }}>
      <strong>{reading ? `Lendo ${reading}…` : "Escolha os arquivos ou solte aqui"}</strong>
      <span className="soft">.zip, .cbz, .rar, .cbr, .7z, .cb7 ou .tar. Pode ser um arquivo por capítulo ou um só com uma pasta para cada capítulo.</span>
      <span className="soft">Você confere a lista antes de enviar.</span>
      <input className="sr" type="file" multiple accept={accept} disabled={!!reading || busy} onChange={(e) => { pick(e.target.files); e.target.value = ""; }} />
    </label>
    {failed.length > 0 && <div className="note error" role="alert"><p>{failed.length === 1 ? "Um arquivo não foi lido:" : `${failed.length} arquivos não foram lidos:`}</p><ul>{failed.map((f) => <li key={f}>{f}</li>)}</ul></div>}
    {rows.length > 0 && <section>
      <div className="row"><h2>Capítulos encontrados <span className="soft">{rows.length}</span></h2>{!busy && <button className="button quiet small" onClick={() => { setRows([]); setEnding(""); }}>Limpar lista</button>}</div>
      <ul className="bulk">{planned.map(({ r, p, on }) => <li key={r.key} className={r.state}>
        <input type="checkbox" aria-label={`Enviar ${r.source}`} checked={on} disabled={busy || !p.can || r.state === "done"} onChange={(e) => patch(r.key, { on: e.target.checked })} />
        <input inputMode="decimal" aria-label={`Número do capítulo de ${r.source}`} placeholder="Nº" value={r.number} disabled={busy || r.state === "done" || !r.pages.length} onChange={(e) => patch(r.key, { number: e.target.value, on: undefined })} />
        <div><strong>{r.source}</strong><small className="soft">{count(r.pages.length, "página", "páginas")}</small>
          {r.state === "done" ? <small>Enviado.</small> : r.state === "sending" ? <small>Enviando…</small> : <small className={p.can ? "soft" : "warn"}>{p.note}</small>}
          {on && twice.has(plain(r.number)) && !busy && <small className="warn">Há outra linha marcada com este número.</small>}
          {r.left.length > 0 && r.state !== "done" && <small className="warn">{r.pages.length ? `${count(r.left.length, "imagem fica", "imagens ficam")} de fora: ` : ""}{r.left.slice(0, 5).join(", ")}{r.left.length > 5 && ` e mais ${r.left.length - 5}`}</small>}
          {r.notes.map((n) => <small key={n} className="warn">{n}</small>)}</div>
      </li>)}</ul>
      <div className="cols">
        <GroupField label="Capítulos novos traduzidos por" groups={groups} edit={me.edit} value={groupId} disabled={busy} onChange={setGroup} />
        <Field label="Depois de enviar" hint={publish && !work.published ? "A obra ainda é um rascunho, então ninguém vê os capítulos." : undefined}><select value={publish ? "1" : ""} disabled={busy} onChange={(e) => setPublish(!!e.target.value)}>
          <option value="">Deixar em rascunho</option><option value="1">Publicar cada um quando terminar</option></select></Field>
      </div>
      <Check label="Capítulos novos traduzidos com IA" checked={ai} disabled={busy} onChange={setAI} />
      {progress && <div className="note" role="status"><p><strong>{progress.text}</strong>{spent >= 1 && ` · faltam cerca de ${spent < 90 ? `${Math.round(spent)} min` : `${Math.round(spent / 6) / 10} h`}`}</p>
        <progress max={progress.total} value={progress.done} /><p className="soft">Deixe esta aba aberta até o fim. Você pode usar outras abas.</p></div>}
      {ending && <p className="note" role="status">{ending}</p>}
      <div className="actions">{busy
        ? <button className="button quiet" onClick={() => { stop.current = true; setProgress((p) => p && { ...p, text: "Parando depois desta página…" }); }}>Parar envio</button>
        : <button className="button" disabled={!queue.length || twice.size > 0 || !!reading} onClick={send}>{queue.length ? `Enviar ${count(queue.length, "capítulo", "capítulos")} (${count(total, "página", "páginas")})` : "Enviar"}</button>}
      </div>
    </section>}
  </>;
}
