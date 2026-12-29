import { useEffect, useState } from "react";
import { createRoot } from "react-dom/client";
import { api, type Me } from "./api";
import { ChapterPage } from "./chapter";
import { GroupPage, Groups } from "./groups";
import { Reports } from "./reports";
import { Link, Loading, useData } from "./ui";
import { WorkPage, Works } from "./works";

function Screen({ path, me }: { path: string; me: Me }) {
  const [area, id] = path.split("/");
  const catalog = me.edit || me.groups.length > 0;
  if (catalog && area === "obras" && id) return <WorkPage key={id} id={id} me={me} />;
  if (catalog && area === "capitulos" && id) return <ChapterPage key={id} id={id} me={me} />;
  if (me.edit && area === "grupos") return id ? <GroupPage key={id} id={id} /> : <Groups />;
  if (me.moderate && (area === "denuncias" || !catalog)) return <Reports />;
  return <Works me={me} />;
}

function App() {
  const [path, setPath] = useState(location.pathname);
  const { data: me, error } = useData(() => api<Me>("GET", "/eu"));
  useEffect(() => {
    const change = () => setPath(location.pathname);
    addEventListener("popstate", change);
    return () => removeEventListener("popstate", change);
  }, []);
  if (!me) return <main className="wrap"><Loading error={error} />{error && <p><a className="button" href={`/entrar?volta=${encodeURIComponent(path)}`}>Entrar</a></p>}</main>;
  const catalog = me.edit || me.groups.length > 0;
  if (!catalog && !me.moderate) return <main className="wrap"><h1>Sem acesso ao painel</h1><p>Sua conta não tem permissão aqui. Quem administra o Tifaages pode liberar.</p><p><a className="button quiet" href="/">Voltar ao site</a></p></main>;
  return <>
    <header className="top"><div className="wrap"><a className="brand" href="/"><img src="/static/favicon.svg" alt="" width="30" height="30" /><span>Mangytoons</span></a>
      <nav aria-label="Painel">{catalog && <Link to="">Obras</Link>}{me.edit && <Link to="grupos">Grupos</Link>}{me.moderate && <Link to="denuncias">Denúncias</Link>}</nav></div></header>
    <main className="wrap"><Screen path={path.replace(/^\/painel\/?/, "")} me={me} /></main>
  </>;
}

createRoot(document.getElementById("app")!).render(<App />);
