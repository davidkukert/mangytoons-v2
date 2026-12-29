export type Group = { id: string; name: string; description: string; link: string; active: boolean; works: number; members: number };
export type Me = { name: string; edit: boolean; moderate: boolean; translate: boolean; groups: Group[] };
export type Hit = { id: string; title: string; label: string; thumb: string; portuguese: boolean; workId: string };
export type Work = {
  id: string; slug: string; title: string; altTitles: string[]; synopsis: string; author: string; artist: string;
  kind: string; status: string; direction: string; adult: boolean; published: boolean; genres: string[];
  mangadex?: string; chapters: number; latest: string | null; coverUrl: string;
};
export type Chapter = { id: string; workId: string; groupId: string | null; groupName: string | null; number: string; title: string; publishedAt: string | null; pages: number };
export type Page = { id: string; url: string; width: number; height: number };
export type Person = { id: string; name: string; email: string };
export type Reported = { kind: "comment" | "list"; id: string; userId: string; nick: string; muted: boolean; text: string; where: string; url: string; reports: number };

export async function api<T = null>(method: string, path: string, body?: unknown): Promise<T> {
  let res: Response;
  try {
    res = await fetch(`/api/painel${path}`, {
      method,
      body: body === undefined || body instanceof Blob ? body : JSON.stringify(body),
      headers: body === undefined || body instanceof Blob ? {} : { "Content-Type": "application/json" },
    });
  } catch {
    throw new Error("Sem conexão com o servidor. Tente de novo.");
  }
  const data = await res.json().catch(() => ({ error: `O servidor respondeu com erro ${res.status}.` }));
  if (!res.ok) throw new Error(data.error);
  return data;
}

export const labels: Record<string, string> = {
  manga: "Mangá", manhwa: "Manhwa", manhua: "Manhua", webtoon: "Webtoon", outro: "Outro",
  andamento: "Em andamento", completa: "Completa", hiato: "Em hiato", cancelada: "Cancelada",
  vertical: "Rolagem vertical", rtl: "Da direita para a esquerda", ltr: "Da esquerda para a direita",
};
