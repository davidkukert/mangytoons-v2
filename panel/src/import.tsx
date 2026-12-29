import { useState } from "react";
import { api, type Hit } from "./api";
import { Field, Link, submit, useAction } from "./ui";

export function Import() {
  const [q, setQ] = useState("");
  const [hits, setHits] = useState<Hit[] | null>(null);
  const { busy, run, note } = useAction();
  const search = () => run(async () => setHits(await api<Hit[]>("GET", `/importar?q=${encodeURIComponent(q)}`)));
  return <>
    <p className="crumbs"><Link to="">Obras</Link></p>
    <h1>Importar obra</h1>
    <p className="soft">Traz os dados e a capa do <a href="https://mangadex.org" target="_blank" rel="noopener">MangaDex</a> para um rascunho. Os capítulos continuam sendo enviados por você.</p>
    <form className="inline" onSubmit={submit(search)}>
      <Field label="Título ou link do MangaDex"><input type="search" required maxLength={300} value={q} onChange={(e) => setQ(e.target.value)} /></Field>
      <button className="button" disabled={busy}>{busy ? "Buscando…" : "Buscar"}</button>
    </form>{note}
    {hits && (hits.length === 0 ? <p className="soft">Nada encontrado. Tente o título em inglês ou o original.</p>
      : <ul className="items">{hits.map((h) => <Row key={h.id} hit={h} />)}</ul>)}
  </>;
}

function Row({ hit }: { hit: Hit }) {
  const [done, setDone] = useState<{ id: string; warnings: string[] } | null>(null);
  const { busy, run, note } = useAction();
  const add = () => run(async () => setDone(await api<{ id: string; warnings: string[] }>("POST", `/importar/${hit.id}`)));
  const work = done?.id || hit.workId;
  return <li><div>
    {hit.thumb ? <img src={hit.thumb} alt="" width="48" height="68" /> : <span className="nocover" />}
    <span><strong>{hit.title}</strong><small className="soft">{hit.label}{hit.portuguese && " · sinopse em português"}</small>
      {done && <small role="status">Importada como rascunho.</small>}</span>
    {work ? <Link to={`obras/${work}`} className="button quiet small">Abrir</Link>
      : <button className="button small" disabled={busy} onClick={add}>{busy ? "Importando…" : "Importar"}</button>}
  </div>{done && done.warnings.length > 0 && <p className="note" role="alert">{done.warnings.join(" ")}</p>}{note}</li>;
}
