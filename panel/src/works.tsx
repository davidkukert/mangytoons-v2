import { useEffect, useRef, useState } from "react";
import { api, type Chapter, type Group, labels, type Me, type Work } from "./api";
import { Check, Field, go, GroupField, Link, Loading, splitLines, splitList, submit, useAction, useData } from "./ui";

export function Works({ me }: { me: Me }) {
  const [typed, setTyped] = useState("");
  const [{ q, n }, setAsk] = useState({ q: "", n: 100 });
  useEffect(() => {
    const wait = setTimeout(() => setAsk((now) => now.q === typed.trim() ? now : { q: typed.trim(), n: 100 }), 250);
    return () => clearTimeout(wait);
  }, [typed]);
  const { data, error } = useData(() => api<{ works: Work[]; more: boolean }>("GET", `/obras?${new URLSearchParams({ q, n: String(n) })}`), `${n} ${q}`);
  const last = useRef(data); // a lista anterior fica na tela enquanto a nova não chega
  if (data) last.current = data;
  const shown = error ? undefined : last.current;
  return <>
    <div className="row"><h1>Obras</h1>{me.edit && <div className="actions"><Link to="importar" className="button quiet">Importar</Link><Link to="obras/nova" className="button">Nova obra</Link></div>}</div>
    {!shown && !q ? <Loading error={error} /> : shown?.works.length === 0 && !q && !typed
      ? <p className="soft">{me.edit ? "Cadastre a primeira obra para começar." : "Seu grupo ainda não tem obras liberadas. Fale com quem administra o site."}</p>
      : <>
        <Field label="Buscar"><input type="search" value={typed} maxLength={100} onChange={(e) => setTyped(e.target.value)} /></Field>
        {!shown ? <Loading error={error} /> : <><ul className="items">{shown.works.map((w) => <li key={w.id}><Link to={`obras/${w.id}`}>
          {w.coverUrl ? <img src={w.coverUrl} alt="" width="48" height="68" loading="lazy" /> : <span className="nocover" />}
          <span><strong>{w.title}</strong><small className="soft">{labels[w.kind]} · {w.chapters === 1 ? "1 capítulo no ar" : `${w.chapters} capítulos no ar`}</small></span>
          {!w.published && <span className="tag">Rascunho</span>}
        </Link></li>)}</ul>
        {shown.works.length === 0 && <p className="soft">Nenhuma obra com este título.</p>}
        {shown.more && <button type="button" className="button quiet" disabled={!data} onClick={() => setAsk({ q, n: n + 100 })}>Mostrar mais</button>}</>}
      </>}
  </>;
}

const blank = { slug: "", title: "", altTitles: [], synopsis: "", author: "", artist: "", kind: "manhwa", status: "andamento", direction: "vertical", adult: false, published: false, genres: [] as string[] };

type Loaded = { work: Work; chapters: Chapter[]; groups: Group[]; allowed: string[] };

export function WorkPage({ id, me, info }: { id: string; me: Me; info: boolean }) {
  const isNew = id === "nova";
  const { data, error, reload } = useData<Loaded>(async () => isNew
    ? { work: { ...blank, id: "", chapters: 0, latest: null, coverUrl: "" }, chapters: [], groups: await api<Group[]>("GET", "/grupos"), allowed: [] }
    : api<Loaded>("GET", `/obras/${id}`), id);
  if (!data) return <Loading error={error} />;
  const { work } = data;
  return <>
    <p className="crumbs"><Link to="">Obras</Link></p>
    <div className="row"><h1>{isNew ? "Nova obra" : work.title}</h1>{work.published && <a href={`/obras/${work.slug}`}>Ver no site</a>}</div>
    {me.edit && !isNew && <nav className="tabs" aria-label="Partes da obra">
      <Link to={`obras/${id}`} current={!info}>Capítulos <span className="soft">{data.chapters.length}</span></Link>
      <Link to={`obras/${id}/dados`} current={info}>Dados da obra</Link>
    </nav>}
    {/* As duas partes ficam montadas, para a troca de aba não perder o que foi digitado. */}
    {!isNew && <div hidden={me.edit && info}><Chapters data={data} me={me} reload={reload} /></div>}
    {me.edit && <div hidden={!isNew && !info} className={isNew ? undefined : "wide-form"}>
      {!isNew && <Cover work={work} reload={reload} />}
      <Form data={data} reload={reload} translate={me.translate} />
      {!isNew && <Remove work={work} />}
    </div>}
  </>;
}

function Cover({ work, reload }: { work: Work; reload: () => void }) {
  const { busy, run, note } = useAction();
  const send = (file?: File) => file && run(async () => { await api("PUT", `/obras/${work.id}/capa`, file); await reload(); });
  const fetchCover = () => run(async () => { await api("POST", `/obras/${work.id}/capa/mangadex`); await reload(); }, "Capa atualizada.");
  return <aside><div className="coverbox">
    {work.coverUrl ? <img src={work.coverUrl} alt="Capa atual" width="320" /> : <span className="nocover big" />}
    <div><label className={`button quiet${busy ? " busy" : ""}`}>{busy ? "Enviando…" : work.coverUrl ? "Trocar capa" : "Enviar capa"}
      <input className="sr" type="file" accept="image/jpeg,image/png,image/webp" disabled={busy} onChange={(e) => { send(e.target.files?.[0]); e.target.value = ""; }} /></label>
      <p className="soft">JPEG, PNG ou WebP, em pé. O ideal é 1080 × 1539.</p>
      {work.mangadex && <p><button type="button" className="button quiet small" disabled={busy} onClick={fetchCover}>Buscar capa no MangaDex</button></p>}{note}</div>
  </div></aside>;
}

function Form({ data, reload, translate }: { data: Loaded; reload: () => void; translate: boolean }) {
  const [w, setW] = useState(data.work);
  const [alt, setAlt] = useState(w.altTitles.join("\n"));
  const [genres, setGenres] = useState(w.genres.join(", "));
  const [allowed, setAllowed] = useState(data.allowed);
  const { busy, run, note } = useAction();
  const translation = useAction();
  const toPortuguese = () => translation.run(async () => {
    const { text } = await api<{ text: string }>("POST", "/traduzir", { text: w.synopsis });
    setW((now) => ({ ...now, synopsis: text }));
  }, "Sinopse traduzida. Confira e salve a obra.");
  const naming = useAction();
  const titleToPortuguese = () => naming.run(async () => {
    const original = w.title.trim();
    const { text } = await api<{ text: string }>("POST", "/traduzir", { text: original, title: true });
    if (text === original) return;
    setW((now) => ({ ...now, title: text }));
    setAlt((now) => [original, ...splitLines(now).filter((t) => t !== original && t !== text)].join("\n"));
  }, "Confira o título e salve a obra. Se ele mudou, o anterior foi para Outros títulos.");
  const set = (patch: Partial<Work>) => setW({ ...w, ...patch });
  const save = () => run(async () => {
    const body = { ...w, altTitles: splitLines(alt), genres: splitList(genres), allowed };
    const saved = await api<{ id: string }>(w.id ? "PUT" : "POST", w.id ? `/obras/${w.id}` : "/obras", body);
    if (w.id) await reload(); else go(`obras/${saved.id}/dados`);
  }, "Obra salva.");
  const select = (key: "kind" | "status" | "direction", values: string[]) =>
    <select value={w[key]} onChange={(e) => set({ [key]: e.target.value })}>{values.map((v) => <option key={v} value={v}>{labels[v]}</option>)}</select>;
  return <section aria-label="Dados da obra"><form className="stack" onSubmit={submit(save)}>
    <Field label="Título"><input required maxLength={300} value={w.title} onChange={(e) => set({ title: e.target.value })} disabled={naming.busy} /></Field>
    {translate && <div className="actions"><button type="button" className="button quiet small" disabled={naming.busy || !w.title.trim()} onClick={titleToPortuguese}>{naming.busy ? "Traduzindo…" : "Traduzir título"}</button>{naming.note}</div>}
    <Field label="Outros títulos" hint="Um por linha."><textarea rows={3} value={alt} onChange={(e) => setAlt(e.target.value)} /></Field>
    <Field label="Sinopse"><textarea rows={5} value={w.synopsis} onChange={(e) => set({ synopsis: e.target.value })} disabled={translation.busy} /></Field>
    {translate && <div className="actions"><button type="button" className="button quiet small" disabled={translation.busy || !w.synopsis.trim()} onClick={toPortuguese}>{translation.busy ? "Traduzindo…" : "Traduzir sinopse"}</button>{translation.note}</div>}
    <div className="cols">
      <Field label="Roteiro"><input value={w.author} onChange={(e) => set({ author: e.target.value })} /></Field>
      <Field label="Arte"><input value={w.artist} onChange={(e) => set({ artist: e.target.value })} /></Field>
      <Field label="Tipo">{select("kind", ["manga", "manhwa", "manhua", "webtoon", "outro"])}</Field>
      <Field label="Situação">{select("status", ["andamento", "completa", "hiato", "cancelada"])}</Field>
      <Field label="Sentido de leitura">{select("direction", ["vertical", "rtl", "ltr"])}</Field>
      <Field label="Endereço" hint="Vazio: criado a partir do título."><input value={w.slug} onChange={(e) => set({ slug: e.target.value })} /></Field>
    </div>
    <Field label="Gêneros" hint="Separe com vírgulas. Um gênero novo é criado ao salvar."><input value={genres} onChange={(e) => setGenres(e.target.value)} /></Field>
    {data.groups.length > 0 && <fieldset><legend>Grupos que podem publicar capítulos</legend>
      {data.groups.map((g) => <Check key={g.id} label={g.name} checked={allowed.includes(g.id)} onChange={(on) => setAllowed(on ? [...allowed, g.id] : allowed.filter((x) => x !== g.id))} />)}</fieldset>}
    <Check label="Só para maiores de 18 anos" checked={w.adult} onChange={(adult) => set({ adult })} />
    <Check label="Publicada no site" checked={w.published} onChange={(published) => set({ published })} />
    {note}<button className="button" disabled={busy}>{busy ? "Salvando…" : "Salvar obra"}</button>
  </form></section>;
}

export function when(c: Chapter) {
  if (!c.publishedAt) return "Rascunho";
  const d = new Date(c.publishedAt);
  const text = d.toLocaleString("pt-BR", { dateStyle: "short", timeStyle: "short" });
  return d > new Date() ? `Agendado para ${text}` : `No ar desde ${text}`;
}

function Chapters({ data, me, reload }: { data: Loaded; me: Me; reload: () => Promise<void> }) {
  const { work, chapters, groups } = data;
  const last = chapters[0]?.number;
  const [number, setNumber] = useState(last ? String(Math.floor(Number(last)) + 1) : "1");
  const [groupId, setGroup] = useState(me.edit ? "" : groups[0]!.id);
  const [ai, setAI] = useState(false);
  const { busy, run, note } = useAction();
  const create = () => run(async () => {
    const c = await api<{ id: string }>("POST", `/obras/${work.id}/capitulos`, { number, title: "", publishedAt: null, groupId: groupId || null, ai });
    go(`capitulos/${c.id}`);
  });
  const mine = (c: Chapter) => me.edit || groups.some((g) => g.id === c.groupId);
  const [marked, setMarked] = useState<ReadonlySet<string>>(new Set());
  const [editing, setEditing] = useState(false);
  const [changed, setChanged] = useState("");
  const anchor = useRef("");
  const can = chapters.filter(mine);
  const picked = can.filter((c) => marked.has(c.id));
  // Com Shift, marca ou desmarca tudo desde o último clique.
  const mark = (id: string, on: boolean, range: boolean) => {
    const at = can.findIndex((c) => c.id === id), from = range ? can.findIndex((c) => c.id === anchor.current) : -1;
    const next = new Set(marked);
    for (const c of from < 0 ? [can[at]!] : can.slice(Math.min(at, from), Math.max(at, from) + 1)) if (on) next.add(c.id); else next.delete(c.id);
    anchor.current = id;
    setMarked(next);
    setChanged("");
  };
  return <section aria-label="Capítulos">
    <form className="inline" onSubmit={submit(create)}>
      <Field label="Número"><input required inputMode="decimal" pattern="\d{1,5}([.,]\d{1,2})?" value={number} onChange={(e) => setNumber(e.target.value)} /></Field>
      <GroupField groups={groups} edit={me.edit} value={groupId} onChange={setGroup} />
      <Check label="Traduzido com IA" checked={ai} onChange={setAI} />
      <button className="button" disabled={busy}>Criar capítulo</button>
      <Link to={`obras/${work.id}/enviar`} className="button quiet">Enviar vários por arquivo</Link>
    </form>{note}
    {chapters.length === 0 ? <p className="soft">Nenhum capítulo ainda.</p> : <>
      {can.length > 0 && <div className="pickbar">
        <label className="check"><input type="checkbox" checked={picked.length === can.length} ref={(el) => { if (el) el.indeterminate = picked.length > 0 && picked.length < can.length; }}
          onChange={() => { setMarked(new Set(picked.length === can.length ? [] : can.map((c) => c.id))); setChanged(""); }} />Selecionar todos</label>
        <span className="soft" role="status">{changed || (picked.length ? many(picked.length, "selecionado", "selecionados") : "Marque os capítulos para editar juntos. Com Shift, marca um intervalo.")}</span>
        <button type="button" className="button small" disabled={!picked.length} onClick={() => setEditing(true)}>Editar</button>
      </div>}
      {editing && <EditMany data={data} me={me} picked={picked} close={() => setEditing(false)} done={async () => {
        await reload();
        setChanged(many(picked.length, "capítulo alterado.", "capítulos alterados."));
        setMarked(new Set());
        setEditing(false);
      }} />}
      <ul className="items picks">{chapters.map((c) => {
      const body = <><span><strong>Capítulo {c.number}{c.title && `: ${c.title}`}</strong><small className="soft">{c.pages === 1 ? "1 página" : `${c.pages} páginas`}</small></span>{c.groupName && <em className="tag">{c.groupName}</em>}{c.ai && <em className="tag ai">IA</em>}<small>{when(c)}</small></>;
      return <li key={c.id}>
        {mine(c) ? <><label className="pick"><input type="checkbox" aria-label={`Selecionar o capítulo ${c.number}`} checked={marked.has(c.id)} onChange={(e) => mark(c.id, e.target.checked, (e.nativeEvent as MouseEvent).shiftKey)} /></label>
          <Link to={`capitulos/${c.id}`}>{body}</Link></> : <><span className="pick" /><div>{body}</div></>}
      </li>;
    })}</ul></>}
  </section>;
}

const many = (n: number, one: string, more: string) => `${n} ${n === 1 ? one : more}`;

// EditMany muda só os campos que saírem de "Não mudar".
function EditMany({ data, me, picked, close, done }: { data: Loaded; me: Me; picked: Chapter[]; close: () => void; done: () => Promise<void> }) {
  const [group, setGroup] = useState("keep");
  const [ai, setAI] = useState("keep");
  const [publish, setPublish] = useState("keep");
  const { busy, run, note } = useAction();
  const box = useRef<HTMLDialogElement>(null);
  useEffect(() => { box.current!.showModal(); }, []);
  const live = picked.filter((c) => c.publishedAt).length;
  const save = () => {
    if (publish === "no" && live && !confirm(`${many(live, "capítulo publicado ou agendado perde a data e volta", "capítulos publicados ou agendados perdem a data e voltam")} para rascunho. Continuar?`)) return;
    run(async () => {
      await api("PATCH", `/obras/${data.work.id}/capitulos`, {
        ids: picked.map((c) => c.id),
        ...group !== "keep" && { groupId: group },
        ...ai !== "keep" && { ai: ai === "yes" },
        ...publish !== "keep" && { publish: publish === "yes" },
      });
      await done();
    });
  };
  const keep = <option value="keep">Não mudar</option>;
  return <dialog ref={box} aria-labelledby="edit-many" onCancel={(e) => { if (busy) e.preventDefault(); }} onClose={close}>
    <form className="stack" onSubmit={submit(save)}>
      <h2 id="edit-many">Editar {many(picked.length, "capítulo", "capítulos")}</h2>
      {data.groups.length > 0
        ? <Field label="Traduzido por"><select value={group} onChange={(e) => setGroup(e.target.value)}>{keep}{me.edit && <option value="">Nenhum grupo</option>}{data.groups.map((g) => <option key={g.id} value={g.id}>{g.name}</option>)}</select></Field>
        : <GroupField groups={[]} edit={me.edit} value="" onChange={setGroup} />}
      <Field label="Traduzido com IA"><select value={ai} onChange={(e) => setAI(e.target.value)}>{keep}<option value="yes">Sim</option><option value="no">Não</option></select></Field>
      <Field label="Publicação" hint={publish === "yes" ? `Os que já estão no ar mantêm a data.${data.work.published ? "" : " A obra ainda é um rascunho, então ninguém vê."}` : undefined}>
        <select value={publish} onChange={(e) => setPublish(e.target.value)}>{keep}<option value="yes">Publicar agora</option><option value="no">Voltar para rascunho</option></select></Field>
      {note}
      <div className="actions"><button className="button" disabled={busy || [group, ai, publish].every((x) => x === "keep")}>{busy ? "Salvando…" : "Aplicar"}</button>
        <button type="button" className="button quiet" disabled={busy} onClick={close}>Cancelar</button></div>
    </form>
  </dialog>;
}

function Remove({ work }: { work: Work }) {
  const { busy, run, note } = useAction();
  const remove = () => prompt(`Isto apaga a obra, os capítulos e os comentários. Para confirmar, digite o título: ${work.title}`)?.trim() === work.title
    && run(async () => { await api("DELETE", `/obras/${work.id}`); go(""); });
  return <section>{note}<button className="button danger" disabled={busy} onClick={remove}>Apagar obra</button></section>;
}
