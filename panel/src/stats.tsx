import { useState } from "react";
import { api, type Stats as Data, type WorkStats } from "./api";
import { change, finished, scale, signed } from "./numbers";
import { Link, Loading, useData } from "./ui";

const count = new Intl.NumberFormat("pt-BR");
const short = new Intl.DateTimeFormat("pt-BR", { day: "numeric", month: "short", timeZone: "UTC" });
const date = (day: string) => short.format(new Date(day)).replace(".", "");
const reads = (n: number) => (n === 1 ? "1 leitura" : `${count.format(n)} leituras`);

// Stats mostra o que é mais lido e onde as pessoas param. Com id, os capítulos de uma obra.
export function Stats({ id }: { id?: string }) {
  const [days, setDays] = useState(30);
  return <>
    {id && <p className="crumbs"><Link to="estatisticas">Estatísticas</Link></p>}
    <div className="period" role="group" aria-label="Período">{[7, 30, 90].map((n) => <button key={n} className="button quiet small" aria-pressed={n === days} onClick={() => setDays(n)}>{n} dias</button>)}</div>
    {id ? <Work id={id} days={days} /> : <Site days={days} />}
  </>;
}

function Site({ days }: { days: number }) {
  const { data, error } = useData(() => api<Data>("GET", `/estatisticas?dias=${days}`), String(days));
  if (!data) return <><h1>Estatísticas</h1><Loading error={error} /></>;
  const total = data.days.reduce((n, d) => n + d.reads, 0);
  const finishes = data.works.reduce((n, w) => n + w.finishes, 0);
  const start = new Date(data.days[0]!.day).getTime();
  // Só compara quando a contagem já existia nos dias anteriores.
  const comparable = data.since !== null && new Date(data.since).getTime() <= start - days * 86400000;
  const growth = comparable ? change(data.before, total) : null;
  const rate = finished(total, finishes);
  const top = Math.max(1, ...data.works.map((w) => w.reads));
  return <><h1>Estatísticas</h1>
    {data.since === null ? <p className="soft">Ainda não há leituras contadas.</p> : <>
      <dl className="figures">
        <div><dt>Leituras</dt><dd>{count.format(total)}</dd>{growth !== null && <dd className="soft">{signed(growth)} sobre os {days} dias anteriores</dd>}</div>
        <div><dt>Chegaram ao fim do capítulo</dt><dd>{rate === null ? "–" : `${rate}%`}</dd></div>
      </dl>
      <Daily days={data.days} />
      {new Date(data.since).getTime() > start && <p className="soft">A contagem começou em {date(data.since)}.</p>}
      <h2>Obras mais lidas</h2>
      {data.works.length === 0 ? <p className="soft">Nenhuma leitura neste período.</p> :
        <table className="stats"><thead><tr><th>Obra</th><th>Leituras</th><th>Chegam ao fim</th></tr></thead><tbody>
          {data.works.map((w) => <tr key={w.id}><th scope="row"><Link to={`estatisticas/${w.id}`}>{w.title}</Link></th><Bar value={w.reads} top={top} /><Rate reads={w.reads} finishes={w.finishes} /></tr>)}
        </tbody></table>}</>}
  </>;
}

function Work({ id, days }: { id: string; days: number }) {
  const { data, error } = useData(() => api<WorkStats>("GET", `/estatisticas/${id}?dias=${days}`), `${id} ${days}`);
  if (!data) return <Loading error={error} />;
  const top = Math.max(1, ...data.chapters.map((c) => c.reads));
  return <><h1>{data.title}</h1>
    {data.chapters.length === 0 ? <p className="soft">Nenhum capítulo publicado.</p> : <>
      <table className="stats"><thead><tr><th>Capítulo</th><th>Leituras</th><th>Sobre o anterior</th><th>Chegam ao fim</th></tr></thead><tbody>
        {data.chapters.map((c) => {
          const drop = change(c.previous, c.reads);
          return <tr key={c.id}><th scope="row"><Link to={`capitulos/${c.id}`}>{c.number}{c.title && `: ${c.title}`}</Link>
            {/* Uma ou duas pessoas não mostram um ponto de parada. */}
            {c.there > 2 && <small className="soft">Param mais na página {c.page}: {c.there} de {c.stopped} pessoas</small>}</th>
            <Bar value={c.reads} top={top} /><td>{drop === null ? "–" : signed(drop)}</td><Rate reads={c.reads} finishes={c.finishes} /></tr>;
        })}</tbody></table>
      <p className="soft">O traço indica que ainda há poucas leituras para comparar. Um capítulo novo teve menos dias para ser lido que o anterior. A página em que as pessoas param vem só de quem entrou na conta e ficou um dia sem voltar ao capítulo.</p></>}
  </>;
}

const Bar = ({ value, top }: { value: number; top: number }) => <td className="amount"><span><i style={{ width: `${(value / top) * 100}%` }} /></span>{count.format(value)}</td>;

function Rate(p: { reads: number; finishes: number }) {
  const rate = finished(p.reads, p.finishes);
  return <td>{rate === null ? "–" : `${rate}%`}</td>;
}

// Daily é uma coluna por dia. O valor aparece ao passar o ponteiro, com as setas do teclado e na tabela.
function Daily({ days }: { days: Data["days"] }) {
  const [at, setAt] = useState<number | null>(null);
  const top = scale(Math.max(...days.map((d) => d.reads)));
  const seen = at === null ? undefined : days[at];
  const place = ((at ?? 0) + 0.5) / days.length * 100;
  const move = (step: number) => setAt((n) => Math.min(days.length - 1, Math.max(0, n === null ? days.length - 1 : n + step)));
  return <figure className="daily"><figcaption>Leituras por dia</figcaption>
    <div className="plot"><div className="grid-y" aria-hidden="true">{[top, top / 2, 0].map((n) => <span key={n}>{count.format(n)}</span>)}</div>
      <div className="columns" tabIndex={0} role="img" aria-label={seen ? `${date(seen.day)}: ${reads(seen.reads)}` : "Gráfico de leituras por dia. Use as setas para ver cada dia."}
        onPointerLeave={() => setAt(null)} onBlur={() => setAt(null)} onFocus={(e) => e.currentTarget.matches(":focus-visible") && move(0)}
        onKeyDown={(e) => { if (e.key === "ArrowLeft") move(-1); else if (e.key === "ArrowRight") move(1); else return; e.preventDefault(); }}>
        {days.map((d, i) => <div key={d.day} className={i === at ? "on" : undefined} onPointerEnter={() => setAt(i)} onPointerDown={() => setAt(i)}><i style={{ height: `${(d.reads / top) * 100}%` }} /></div>)}
        {seen && <p className="tip" style={{ left: `${place}%`, translate: `${-place}%` }}><strong>{reads(seen.reads)}</strong> {date(seen.day)}</p>}
      </div></div>
    <p className="axis" aria-hidden="true"><span>{date(days[0]!.day)}</span><span>Hoje</span></p>
    <details><summary>Ver em tabela</summary><table className="stats"><thead><tr><th>Dia</th><th>Leituras</th></tr></thead><tbody>{[...days].reverse().map((d) => <tr key={d.day}><th scope="row">{date(d.day)}</th><td>{count.format(d.reads)}</td></tr>)}</tbody></table></details>
  </figure>;
}
