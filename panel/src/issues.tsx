import { api, type Issue } from "./api";
import { Link, Loading, useAction, useData } from "./ui";

const kinds: Record<Issue["kind"], string> = { faltando: "Página faltando", ordem: "Páginas fora de ordem", imagem: "Imagem ruim ou que não abre", trocado: "Capítulo errado", outro: "Outro problema" };
const day = new Intl.DateTimeFormat("pt-BR", { day: "numeric", month: "short", hour: "2-digit", minute: "2-digit" });

// Issues mostra os erros avisados pelos leitores, por capítulo.
export function Issues({ changed }: { changed: () => void }) {
  const { data, error, reload } = useData(() => api<Issue[]>("GET", "/erros"));
  const { busy, run, note } = useAction();
  const chapters = new Map<string, Issue[]>();
  for (const i of data ?? []) chapters.set(i.chapterId, [...(chapters.get(i.chapterId) ?? []), i]);
  const resolve = (id: string, seen: Issue[]) => run(async () => {
    await api("POST", `/capitulos/${id}/erros/resolver`, seen.map((i) => i.id));
    await reload();
    changed();
  }, "Marcado como resolvido.");
  return <><h1>Erros nos capítulos</h1>{note}
    {!data ? <Loading error={error} /> : data.length === 0 ? <p className="soft">Nenhum erro avisado pelos leitores.</p> :
      <ul className="reports">{[...chapters].map(([id, seen]) => <li key={id}>
        <p><strong>{seen[0]!.title}, capítulo {seen[0]!.number}</strong><span className="soft">{seen.length === 1 ? "1 aviso" : `${seen.length} avisos`}</span></p>
        <ul className="issues">{seen.map((i) => <li key={i.id}><b>{kinds[i.kind]}</b>{i.page && `, página ${i.page}`} <small className="soft">{day.format(new Date(i.createdAt))}</small>{i.note && <blockquote>{i.note}</blockquote>}</li>)}</ul>
        <div className="actions">
          <Link to={`capitulos/${id}`} className="button small">Corrigir páginas</Link>
          <button className="button quiet small" disabled={busy} onClick={() => resolve(id, seen)}>Resolvido</button>
        </div></li>)}</ul>}</>;
}
