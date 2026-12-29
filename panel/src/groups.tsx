import { useState } from "react";
import { api, type Group, type Person } from "./api";
import { Check, Field, go, Link, Loading, submit, useAction, useData } from "./ui";

export function Groups() {
  const { data, error } = useData(() => api<Group[]>("GET", "/grupos"));
  return <>
    <div className="row"><h1>Grupos</h1><Link to="grupos/novo" className="button">Novo grupo</Link></div>
    <p className="soft">A equipe de um grupo publica capítulos nas obras que você liberar para ele.</p>
    {!data ? <Loading error={error} /> : data.length === 0 ? <p className="soft">Nenhum grupo ainda.</p>
      : <ul className="items">{data.map((g) => <li key={g.id}><Link to={`grupos/${g.id}`}><span><strong>{g.name}</strong>
        <small className="soft">{g.members === 1 ? "1 pessoa" : `${g.members} pessoas`} · {g.works === 1 ? "1 obra liberada" : `${g.works} obras liberadas`}</small></span>{!g.active && <span className="tag">Inativo</span>}</Link></li>)}</ul>}
  </>;
}

export function GroupPage({ id }: { id: string }) {
  const isNew = id === "novo";
  const { data, error, reload } = useData<{ group: Group; members: Person[] }>(async () => isNew
    ? { group: { id: "", name: "", description: "", link: "", active: true, works: 0, members: 0 }, members: [] } : api("GET", `/grupos/${id}`), id);
  if (!data) return <Loading error={error} />;
  return <><p className="crumbs"><Link to="grupos">Grupos</Link></p><h1>{isNew ? "Novo grupo" : data.group.name}</h1>
    {!isNew && <Members group={data.group} members={data.members} reload={reload} />}
    <Form key={id} group={data.group} reload={reload} /></>;
}

function Members({ group, members, reload }: { group: Group; members: Person[]; reload: () => void }) {
  const [email, setEmail] = useState("");
  const { busy, run, note } = useAction();
  const add = () => run(async () => { await api("POST", `/grupos/${group.id}/pessoas`, { email }); setEmail(""); await reload(); });
  const remove = (p: Person) => confirm(`Tirar ${p.name} do grupo?`) && run(async () => { await api("DELETE", `/grupos/${group.id}/pessoas/${p.id}`); await reload(); });
  return <section><h2>Equipe</h2>
    <form className="inline" onSubmit={submit(add)}><Field label="E-mail da pessoa"><input type="email" required value={email} onChange={(e) => setEmail(e.target.value)} /></Field><button className="button" disabled={busy}>Adicionar</button></form>
    {note}
    {members.length === 0 ? <p className="soft">Ninguém ainda. A pessoa precisa ter entrado no Mangytoons ao menos uma vez.</p>
      : <ul className="items">{members.map((p) => <li key={p.id}><div><span><strong>{p.name}</strong><small className="soft">{p.email}</small></span><button className="link danger" disabled={busy} onClick={() => remove(p)}>Tirar</button></div></li>)}</ul>}
  </section>;
}

function Form({ group, reload }: { group: Group; reload: () => void }) {
  const [g, setG] = useState(group);
  const { busy, run, note } = useAction();
  const save = () => run(async () => {
    const saved = await api<{ id: string }>(g.id ? "PUT" : "POST", g.id ? `/grupos/${g.id}` : "/grupos", g);
    if (g.id) await reload(); else go(`grupos/${saved.id}`);
  }, "Grupo salvo.");
  const remove = () => confirm(`Apagar o grupo ${group.name}? Os capítulos continuam no site, sem o crédito.`) && run(async () => { await api("DELETE", `/grupos/${g.id}`); go("grupos"); });
  return <section><h2>Dados do grupo</h2><form className="stack" onSubmit={submit(save)}>
    <Field label="Nome"><input required maxLength={80} value={g.name} onChange={(e) => setG({ ...g, name: e.target.value })} /></Field>
    <Field label="Descrição"><textarea rows={3} value={g.description} onChange={(e) => setG({ ...g, description: e.target.value })} /></Field>
    <Field label="Link" hint="Site ou Discord do grupo, com https://."><input type="url" value={g.link} onChange={(e) => setG({ ...g, link: e.target.value })} /></Field>
    <Check label="Ativo: a página aparece no site e a equipe usa o painel" checked={g.active} onChange={(active) => setG({ ...g, active })} />
    {note}<div className="actions"><button className="button" disabled={busy}>Salvar grupo</button>{g.id && <button type="button" className="button danger" disabled={busy} onClick={remove}>Apagar grupo</button>}</div>
  </form></section>;
}
