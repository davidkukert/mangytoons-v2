export type Group = { id: string; name: string; description: string; link: string; active: boolean; works: number; members: number };
export type Me = { name: string; edit: boolean; moderate: boolean; translate: boolean; groups: Group[]; issues: number };
export type Hit = { id: string; title: string; label: string; thumb: string; portuguese: boolean; workId: string };
export type Work = {
  id: string; slug: string; title: string; altTitles: string[]; synopsis: string; author: string; artist: string;
  kind: string; status: string; direction: string; adult: boolean; published: boolean; genres: string[];
  mangadex?: string; chapters: number; latest: string | null; coverUrl: string;
};
export type Chapter = { id: string; workId: string; groupId: string | null; groupName: string | null; number: string; title: string; ai: boolean; publishedAt: string | null; pages: number };
export type Page = { id: string; url: string; width: number; height: number };
export type Person = { id: string; name: string; email: string };
export type Reported = { kind: "comment" | "list"; id: string; userId: string; nick: string; muted: boolean; text: string; where: string; url: string; reports: number };

export type Issue = { id: string; chapterId: string; title: string; number: string; kind: "faltando" | "ordem" | "imagem" | "trocado" | "outro"; page: number | null; note: string; createdAt: string };

export type Stats = {
  since: string | null; before: number; days: { day: string; reads: number }[];
  works: { id: string; title: string; reads: number; finishes: number }[];
};
export type WorkStats = { title: string; chapters: { id: string; number: string; title: string; reads: number; finishes: number; previous: number | null; stopped: number; page: number | null; there: number }[] };

// status 0 é falta de conexão.
export class ApiError extends Error {
  constructor(message: string, readonly status: number) { super(message); }
}

export async function api<T = null>(method: string, path: string, body?: unknown): Promise<T> {
  let res: Response;
  try {
    res = await fetch(`/api/painel${path}`, {
      method,
      body: body === undefined || body instanceof Blob ? body : JSON.stringify(body),
      headers: body === undefined || body instanceof Blob ? {} : { "Content-Type": "application/json" },
    });
  } catch {
    throw new ApiError("Sem conexão com o servidor. Tente de novo.", 0);
  }
  const data = await res.json().catch(() => ({ error: `O servidor respondeu com erro ${res.status}.` }));
  if (!res.ok) throw new ApiError(data.error, res.status);
  return data;
}

export const labels: Record<string, string> = {
  manga: "Mangá", manhwa: "Manhwa", manhua: "Manhua", webtoon: "Webtoon", outro: "Outro",
  andamento: "Em andamento", completa: "Completa", hiato: "Em hiato", cancelada: "Cancelada",
  vertical: "Rolagem vertical", rtl: "Da direita para a esquerda", ltr: "Da esquerda para a direita",
};
