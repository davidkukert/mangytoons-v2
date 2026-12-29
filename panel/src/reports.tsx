import { api, type Person, type Reported } from "./api";
import { Loading, useAction, useData } from "./ui";

export function Reports() {
  const { data, error, reload } = useData(() => api<{ queue: Reported[]; muted: Person[] }>("GET", "/denuncias"));
  const { busy, run, note } = useAction();
  const act = (method: string, path: string) => run(async () => { await api(method, path); await reload(); });
  return <><h1>Denúncias</h1>{note}
    {!data ? <Loading error={error} /> : <>
      {data.queue.length === 0 ? <p className="soft">Nada esperando por você.</p> : <ul className="reports">{data.queue.map((r) => <li key={r.id}>
        <p><strong>{r.nick || "Conta apagada"}</strong> <a href={r.url}>{r.where}</a> <span className="soft">{r.reports === 1 ? "1 denúncia" : `${r.reports} denúncias`}</span></p>
        <blockquote>{r.text}</blockquote>
        <div className="actions">
          <button className="button quiet small" disabled={busy} onClick={() => act("POST", `/denuncias/${r.id}/manter`)}>Manter</button>
          {r.kind === "comment" ? <button className="button danger small" disabled={busy} onClick={() => act("DELETE", `/comentarios/${r.id}`)}>Apagar comentário</button>
            : <button className="button danger small" disabled={busy} onClick={() => act("POST", `/listas/${r.id}/ocultar`)}>Tirar lista do ar</button>}
          {!r.muted && <button className="button danger small" disabled={busy} onClick={() => confirm(`Impedir ${r.nick} de comentar e publicar listas?`) && act("POST", `/pessoas/${r.userId}/suspender`)}>Suspender {r.nick}</button>}
        </div></li>)}</ul>}
      {data.muted.length > 0 && <section><h2>Pessoas suspensas</h2><ul className="items">{data.muted.map((p) => <li key={p.id}><div><strong>{p.name}</strong><button className="link" disabled={busy} onClick={() => act("DELETE", `/pessoas/${p.id}/suspender`)}>Liberar</button></div></li>)}</ul></section>}
    </>}</>;
}
