import { useEffect, useRef, useState } from "react";
import { api, type Chapter, type Group, type Me, type Page, type Work } from "./api";
import { Field, go, Link, Loading, submit, useAction, useData } from "./ui";
import { when } from "./works";

type Loaded = { chapter: Chapter; groups: Group[]; work: Work; pages: Page[] };

export function ChapterPage({ id, me }: { id: string; me: Me }) {
  const { data, error, reload } = useData(() => api<Loaded>("GET", `/capitulos/${id}`), id);
  if (!data) return <Loading error={error} />;
  const { chapter: c, work } = data;
  const live = work.published && c.publishedAt && new Date(c.publishedAt) <= new Date() && data.pages.length > 0;
  return <>
    <p className="crumbs"><Link to="">Obras</Link> / <Link to={`obras/${work.id}`}>{work.title}</Link></p>
    <div className="row"><h1>Capítulo {c.number}</h1>{live && <a href={`/obras/${work.slug}/${c.number}`}>Ver no site</a>}</div>
    <Pages chapter={c} saved={data.pages} reload={reload} />
    <Settings key={JSON.stringify(c)} data={data} me={me} reload={reload} />
  </>;
}

const localTime = (iso: string) => {
  const d = new Date(iso);
  return new Date(d.getTime() - d.getTimezoneOffset() * 60_000).toISOString().slice(0, 16);
};

function Settings({ data, me, reload }: { data: Loaded; me: Me; reload: () => void }) {
  const { chapter, groups, pages, work } = data;
  const [c, setC] = useState(chapter);
  const [date, setDate] = useState(c.publishedAt ? localTime(c.publishedAt) : "");
  const { busy, run, note } = useAction();
  const save = (publishedAt: string | null, done: string) => run(async () => { await api("PUT", `/capitulos/${c.id}`, { ...c, publishedAt }); await reload(); }, done);
  // Sem mexer na data, ela volta igual; o campo só guarda minutos.
  const kept = chapter.publishedAt && date === localTime(chapter.publishedAt) ? chapter.publishedAt : date ? new Date(date).toISOString() : null;
  const remove = () => confirm(`Apagar o capítulo ${chapter.number} e suas páginas?`) && run(async () => { await api("DELETE", `/capitulos/${c.id}`); go(`obras/${work.id}`); });
  return <section><h2>Publicação</h2><p>{when(chapter)}{chapter.publishedAt && !work.published && ". A obra ainda é um rascunho, então ninguém vê."}</p>
    <form className="stack" onSubmit={submit(() => save(kept, "Capítulo salvo."))}>
      <div className="cols">
        <Field label="Número"><input required inputMode="decimal" value={c.number} onChange={(e) => setC({ ...c, number: e.target.value })} /></Field>
        <Field label="Título (opcional)"><input maxLength={200} value={c.title} onChange={(e) => setC({ ...c, title: e.target.value })} /></Field>
        {groups.length > 0 && <Field label="Grupo"><select value={c.groupId ?? ""} onChange={(e) => setC({ ...c, groupId: e.target.value || null })}>
          {me.edit && <option value="">Nenhum</option>}{groups.map((g) => <option key={g.id} value={g.id}>{g.name}</option>)}</select></Field>}
        <Field label="Data de publicação" hint="No futuro, o capítulo entra sozinho. Vazia, é rascunho."><input type="datetime-local" value={date} onChange={(e) => setDate(e.target.value)} /></Field>
      </div>{note}
      <div className="actions">
        {!chapter.publishedAt && <button type="button" className="button" disabled={busy || pages.length === 0} onClick={() => save(new Date().toISOString(), "Capítulo no ar.")}>Publicar agora</button>}
        <button className={chapter.publishedAt ? "button" : "button quiet"} disabled={busy}>Salvar</button>
        {chapter.publishedAt && <button type="button" className="button quiet" disabled={busy} onClick={() => save(null, "O capítulo voltou a ser rascunho.")}>Voltar para rascunho</button>}
        <button type="button" className="button danger" disabled={busy} onClick={remove}>Apagar capítulo</button>
      </div>
    </form></section>;
}

function Pages({ chapter, saved, reload }: { chapter: Chapter; saved: Page[]; reload: () => Promise<void> }) {
  const [pages, setPages] = useState(saved);
  const [sending, setSending] = useState<{ done: number; total: number } | null>(null);
  const [failed, setFailed] = useState<string[]>([]);
  const [over, setOver] = useState(false);
  const dragged = useRef<number | null>(null);
  const { busy, run, note } = useAction();
  useEffect(() => setPages(saved), [saved]);
  useEffect(() => {
    if (!sending) return;
    const warn = (e: BeforeUnloadEvent) => e.preventDefault();
    addEventListener("beforeunload", warn);
    return () => removeEventListener("beforeunload", warn);
  }, [sending]);

  const upload = async (list: FileList | null) => {
    // 2.png vem antes de 10.png, como nas pastas
    const files = [...(list ?? [])].sort((a, b) => a.name.localeCompare(b.name, undefined, { numeric: true }));
    if (!files.length || sending) return;
    const errors: string[] = [];
    setFailed([]);
    for (const [i, file] of files.entries()) {
      setSending({ done: i, total: files.length });
      try {
        if (file.size > 20 << 20) throw new Error("o arquivo passa de 20 MB");
        const added = await api<Page[]>("POST", `/capitulos/${chapter.id}/paginas`, file);
        setPages((p) => [...p, ...added]);
      } catch (e) {
        errors.push(`${file.name}: ${(e as Error).message}`);
      }
    }
    setFailed(errors);
    await reload();
    setSending(null);
  };
  const move = (from: number, to: number) => {
    if (to < 0 || to >= pages.length || from === to || busy || sending) return;
    const next = [...pages];
    next.splice(to, 0, ...next.splice(from, 1));
    setPages(next);
    run(async () => {
      try { await api("PUT", `/capitulos/${chapter.id}/paginas`, next.map((p) => p.id)); } catch (e) { setPages(pages); throw e; }
    });
  };
  const remove = (p: Page, n: number) => confirm(`Apagar a página ${n}?`) && run(async () => { await api("DELETE", `/paginas/${p.id}`); await reload(); });

  return <section><h2>Páginas <span className="soft">{pages.length}</span></h2>
    <label className={`drop${over ? " over" : ""}`} onDragOver={(e) => { if (e.dataTransfer.types.includes("Files")) { e.preventDefault(); setOver(true); } }} onDragLeave={() => setOver(false)}
      onDrop={(e) => { e.preventDefault(); setOver(false); upload(e.dataTransfer.files); }}>
      <strong>{sending ? `Enviando ${sending.done + 1} de ${sending.total}…` : "Escolha as páginas ou solte aqui"}</strong>
      <span className="soft">JPEG, PNG ou WebP, até 20 MB cada. O site converte para WebP e otimiza. Entram na ordem dos nomes dos arquivos.</span>
      {sending && <progress max={sending.total} value={sending.done} />}
      <input className="sr" type="file" multiple accept="image/jpeg,image/png,image/webp" disabled={!!sending} onChange={(e) => { upload(e.target.files); e.target.value = ""; }} />
    </label>
    {failed.length > 0 && <div className="note error" role="alert"><p>{failed.length === 1 ? "Um arquivo não entrou:" : `${failed.length} arquivos não entraram:`}</p><ul>{failed.map((f) => <li key={f}>{f}</li>)}</ul></div>}
    {note}
    <ol className="pagegrid">{pages.map((p, i) => <li key={p.id} draggable={!sending} onDragStart={(e) => { dragged.current = i; e.dataTransfer.effectAllowed = "move"; }} onDragOver={(e) => dragged.current !== null && e.preventDefault()}
      onDrop={(e) => { e.preventDefault(); if (dragged.current !== null) move(dragged.current, i); dragged.current = null; }} onDragEnd={() => { dragged.current = null; }}>
      <img src={p.url} alt={`Página ${i + 1}`} loading="lazy" draggable={false} />
      <div><button aria-label={`Mover a página ${i + 1} para antes`} disabled={i === 0 || busy || !!sending} onClick={() => move(i, i - 1)}>←</button><span>{i + 1}</span>
        <button aria-label={`Mover a página ${i + 1} para depois`} disabled={i === pages.length - 1 || busy || !!sending} onClick={() => move(i, i + 1)}>→</button>
        <button aria-label={`Apagar a página ${i + 1}`} disabled={busy || !!sending} onClick={() => remove(p, i + 1)}>×</button></div>
    </li>)}</ol>
  </section>;
}
