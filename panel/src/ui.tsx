import { type FormEvent, type MouseEvent, type ReactNode, useCallback, useEffect, useState } from "react";

// leaving guarda a pergunta feita antes de trocar de tela no meio de um envio longo.
export const leaving = { ask: "" };

export function go(to: string) {
  if (leaving.ask && !confirm(leaving.ask)) return;
  history.pushState(null, "", `/painel/${to}`);
  dispatchEvent(new PopStateEvent("popstate"));
  scrollTo(0, 0);
}

export function Link({ to, children, className, current }: { to: string; children: ReactNode; className?: string; current?: boolean }) {
  const click = (e: MouseEvent) => {
    if (e.ctrlKey || e.metaKey || e.shiftKey || e.button) return;
    e.preventDefault();
    go(to);
  };
  return <a href={`/painel/${to}`} onClick={click} className={className} aria-current={current ? "page" : undefined}>{children}</a>;
}

// useData busca ao abrir a tela e de novo quando a chave muda ou reload é chamado.
export function useData<T>(load: () => Promise<T>, key = "") {
  const [state, set] = useState<{ key: string; data?: T; error?: string }>({ key });
  const reload = useCallback(async () => {
    try { set({ key, data: await load() }); } catch (e) { set({ key, error: (e as Error).message }); }
  }, [key]);
  useEffect(() => { reload(); }, [reload]);
  return { ...(state.key === key ? state : { data: undefined, error: undefined }), reload };
}

// useAction roda uma tarefa por vez e guarda a mensagem para a tela.
export function useAction() {
  const [busy, setBusy] = useState(false);
  const [note, setNote] = useState<{ ok: boolean; text: string } | null>(null);
  const run = async (task: () => Promise<unknown>, done = "") => {
    if (busy) return;
    setBusy(true);
    setNote(null);
    try {
      await task();
      if (done) setNote({ ok: true, text: done });
    } catch (e) {
      setNote({ ok: false, text: (e as Error).message });
    }
    setBusy(false);
  };
  return { busy, run, note: note && <p className={note.ok ? "note" : "note error"} role={note.ok ? "status" : "alert"}>{note.text}</p> };
}

export const submit = (task: () => void) => (e: FormEvent) => { e.preventDefault(); task(); };

export function Loading({ error }: { error?: string }) {
  return error ? <p className="note error" role="alert">{error}</p> : <p className="soft">Carregando…</p>;
}

export function Field({ label, hint, children }: { label: string; hint?: string; children: ReactNode }) {
  return <label className="field"><span>{label}</span>{children}{hint && <small className="soft">{hint}</small>}</label>;
}

export function Check({ label, checked, onChange }: { label: string; checked: boolean; onChange: (v: boolean) => void }) {
  return <label className="check"><input type="checkbox" checked={checked} onChange={(e) => onChange(e.target.checked)} />{label}</label>;
}

export const splitLines = (s: string) => s.split("\n").map((x) => x.trim()).filter(Boolean);
export const splitList = (s: string) => s.split(",").map((x) => x.trim()).filter(Boolean);
