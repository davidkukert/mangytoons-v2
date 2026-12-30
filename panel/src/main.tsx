import { useEffect, useState } from "react";
import { createRoot } from "react-dom/client";
import { api, type Me } from "./api";
import { BulkPage } from "./bulk";
import { ChapterPage } from "./chapter";
import { GroupPage, Groups } from "./groups";
import { Import } from "./import";
import { Issues } from "./issues";
import { Reports } from "./reports";
import { Stats } from "./stats";
import { Link, Loading, useData } from "./ui";
import { WorkPage, Works } from "./works";

function Screen({ path, me, reload }: { path: string; me: Me; reload: () => void }) {
  const [area, id, action] = path.split("/");
  const catalog = me.edit || me.groups.length > 0;
  if (me.edit && area === "importar") return <Import />;
  if (catalog && area === "obras" && id && action === "enviar") return <BulkPage key={id} id={id} me={me} />;
  if (catalog && area === "obras" && id) return <WorkPage key={id} id={id} me={me} info={action === "dados"} />;
  if (catalog && area === "capitulos" && id) return <ChapterPage key={id} id={id} me={me} />;
  if (catalog && area === "estatisticas") return <Stats id={id} />;
  if (catalog && area === "erros") return <Issues changed={reload} />;
  if (me.edit && area === "grupos") return id ? <GroupPage key={id} id={id} /> : <Groups />;
  if (me.moderate && (area === "denuncias" || !catalog)) return <Reports />;
  return <Works me={me} />;
}

function App() {
  const [path, setPath] = useState(location.pathname);
  const { data: me, error, reload } = useData(() => api<Me>("GET", "/eu"));
  useEffect(() => {
    const change = () => setPath(location.pathname);
    addEventListener("popstate", change);
    return () => removeEventListener("popstate", change);
  }, []);
  if (!me) return <main className="wrap"><Loading error={error} />{error && <p><a className="button" href={`/entrar?volta=${encodeURIComponent(path)}`}>Entrar</a></p>}</main>;
  const catalog = me.edit || me.groups.length > 0;
  if (!catalog && !me.moderate) return <main className="wrap"><h1>Sem acesso ao painel</h1><p>Sua conta não tem permissão aqui. Quem administra o Tifaages pode liberar.</p><p><a className="button quiet" href="/">Voltar ao site</a></p></main>;
  const area = path.replace(/^\/painel\/?/, "");
  const at = area.startsWith("grupos") ? "grupos" : catalog && area.startsWith("estatisticas") ? "estatisticas" : catalog && area.startsWith("erros") ? "erros" : area.startsWith("denuncias") || !catalog ? "denuncias" : "";
  const tab = (to: string, icon: string, label: string, count = 0) => <Link to={to} current={at === to}><svg viewBox="0 0 24 24" width="24" height="24" fill="none" stroke="currentColor" strokeWidth="2" strokeLinejoin="round" strokeLinecap="round" aria-hidden="true"><path d={icon} /></svg>{label}{count > 0 && <b className="badge">{count > 99 ? "99+" : count}<span className="sr"> capítulos com erro</span></b>}</Link>;
  return <>
    <header className="top"><Link to="" className="brand"><img src="/static/favicon.svg" alt="" width="34" height="34" /><span>Painel</span></Link><a className="button quiet small" href="/">Ver o site</a></header>
    <nav className="rail" aria-label="Painel">
      {catalog && tab("", "M4 4h7v10H4zM15 4h5v5h-5zM15 13h5v7h-5zM4 18h7v2H4z", "Obras")}
      {catalog && tab("estatisticas", "M4 20h16M6.5 16v-5M12 16V5M17.5 16V9", "Estatísticas")}
      {catalog && tab("erros", "M12 4 21 20H3zM12 10v4.5M12 17.3v.2", "Erros", me.issues)}
      {me.edit && tab("grupos", "M9 11a3.5 3.5 0 1 0 0-7 3.5 3.5 0 0 0 0 7ZM3 20c0-4 2.5-6 6-6s6 2 6 6M16 4.5a3.5 3.5 0 0 1 0 7M18 14.5c2 .8 3 2.7 3 5.5", "Grupos")}
      {me.moderate && tab("denuncias", "M5 21V4h13l-3 4.5 3 4.5H5", "Denúncias")}
    </nav>
    <main className="wrap"><Screen path={area} me={me} reload={reload} /></main>
  </>;
}

createRoot(document.getElementById("app")!).render(<App />);
