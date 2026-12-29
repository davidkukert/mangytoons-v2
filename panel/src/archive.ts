// Lê os arquivos de capítulos no navegador. Nada é descompactado no servidor, então o limite de envio do
// Cloudflare vale por página, e não para o arquivo inteiro.
import { BlobReader, BlobWriter, configure, ZipReader } from "@zip.js/zip.js/index-native.js";
import type { Unpacked } from "./unpack";

configure({ useWebWorkers: false }); // o worker dele nasce de um blob, que a CSP do site recusa

export const accept = ".zip,.cbz,.rar,.cbr,.7z,.cb7,.tar,.cbt,.tgz";
export const maxPage = 20 << 20;
const maxUnpack = 1 << 30; // a libarchive põe o arquivo inteiro na memória
const page = /\.(jpe?g|jfif|png|webp)$/i;
const picture = /\.(gif|avif|jxl|bmp|tiff?|hei[cf]|svg|psd)$/i;
const archive = /\.(zip|cbz|rar|cbr|7z|cb7|tar|cbt|tgz|tar\.gz)$/i;
const junk = /(^|\/)(__MACOSX\/|\.)/;

type Entry = { path: string; size: number; get: () => Promise<Blob> };
export type Found = { source: string; number: string; pages: Entry[]; left: string[] };

const clean = (path: string) => path.replaceAll("\\", "/").replace(/^(\.?\/)+/, "");
const order = new Intl.Collator(undefined, { numeric: true }); // 2.jpg vem antes de 10.jpg

async function entries(file: Blob): Promise<Entry[]> {
  const head = new Uint8Array(await file.slice(0, 262).arrayBuffer());
  const text = String.fromCharCode(...head);
  if (text.startsWith("PK")) return zip(file);
  if (text.startsWith("%PDF")) throw new Error("PDF não é aceito; envie as páginas como imagens em um .zip ou .cbz");
  if (text.startsWith("Rar!") || text.startsWith("7z\xbc\xaf") || text.startsWith("\x1f\x8b") || text.slice(257) === "ustar") return unpack(file);
  throw new Error("não é um arquivo compactado que o site lê, ou está corrompido");
}

async function zip(file: Blob): Promise<Entry[]> {
  const all = await new ZipReader(new BlobReader(file)).getEntries().catch(() => { throw new Error("o arquivo está incompleto ou corrompido"); });
  const files = all.filter((e) => !e.directory);
  if (files.some((e) => e.encrypted)) throw new Error("o arquivo tem senha; envie sem ela");
  return files.map((e) => ({
    path: clean(e.filename), size: e.uncompressedSize,
    get: () => e.getData!(new BlobWriter(), { checkSignature: true }).catch(() => { throw new Error("está corrompida dentro do arquivo"); }),
  }));
}

function unpack(file: Blob): Promise<Entry[]> {
  if (file.size > maxUnpack) throw new Error("passa de 1 GB, o limite para .rar, .7z e .tar; em .zip ou .cbz não há esse limite");
  return new Promise((resolve, reject) => {
    const worker = new Worker("/static/unpack.js", { type: "module" });
    const out: Entry[] = [];
    const end = (finish: () => void) => { worker.terminate(); finish(); };
    worker.onerror = () => end(() => reject(new Error("não foi possível abrir o leitor de arquivos; recarregue a página")));
    worker.onmessage = ({ data: m }: MessageEvent<Unpacked>) => {
      if ("done" in m) return end(() => resolve(out));
      if ("error" in m) return end(() => reject(new Error(/senha|passphrase|encrypt/i.test(m.error) ? "o arquivo tem senha; envie sem ela" : "o arquivo está incompleto, corrompido, dividido em partes ou tem senha")));
      const blob = new Blob(m.data ? [m.data] : []); // o navegador passa os blobs grandes para o disco
      out.push({ path: clean(m.path), size: m.size, get: async () => blob });
    };
    worker.postMessage({ file, wanted: `${page.source}|${picture.source}|${archive.source}`, max: maxUnpack });
  });
}

const digits = String.raw`(\d{1,5}(?:[.,]\d{1,2})?)(?!\d)`;
const marked = new RegExp(String.raw`(?<!\p{L})(?:cap[ií]tulos?|cap|chapter|chap|ch|cp|epis[oó]dio|episode|ep|c|#)[\s._#-]*${digits}`, "iu");
const tidy = (n?: string) => n?.replace(",", ".").replace(/^0+(?=\d)/, "").replace(/\.0+$/, "") ?? "";
const chapterMark = (name: string) => tidy(marked.exec(name)?.[1]);

// loose tenta sem a palavra "capítulo": o número do começo ("12 - Título") ou o último ("Obra 12").
function loose(name: string) {
  const s = name.replace(/\[[^\]]*\]|\([^)]*\)/g, " ").replace(/(?<!\p{L})v(?:ol(?:ume)?)?[\s._-]*\d+/giu, " ").trim();
  const first = new RegExp(String.raw`^${digits}(?=\s*(?:$|[-_:]))`).exec(s)?.[1];
  return tidy(first ?? [...s.matchAll(new RegExp(String.raw`(?<![\d.,])${digits}`, "g"))].at(-1)?.[1]);
}

// guess recebe os nomes do mais confiável ao menos.
export function guess(names: string[]) {
  for (const read of [chapterMark, loose]) for (const n of names) { const found = read(n); if (found) return found; }
  return "";
}

// chapters separa o arquivo em capítulos: um por pasta com imagens e um por arquivo compactado lá dentro.
export async function chapters(file: Blob, name: string, inside = ""): Promise<Found[]> {
  const base = name.split("/").at(-1)!.replace(archive, "");
  const all = (await entries(file)).filter((e) => !junk.test(e.path)).sort((a, b) => order.compare(a.path, b.path));
  const out: Found[] = [];
  const folders = Map.groupBy(all.filter((e) => page.test(e.path) || picture.test(e.path)), (e) => e.path.split("/").slice(0, -1).join("/"));
  for (const [folder, files] of folders) {
    const up = folder.split("/").filter(Boolean).reverse();
    const ok = (e: Entry) => page.test(e.path) && e.size <= maxPage;
    out.push({
      source: [inside + name, folder].filter(Boolean).join("/"),
      number: guess(folders.size === 1 || !folder ? [base, ...up] : up),
      pages: files.filter(ok),
      left: files.filter((e) => !ok(e)).map((e) => `${e.path.split("/").at(-1)} (${page.test(e.path) ? "passa de 20 MB" : "formato não aceito"})`),
    });
  }
  if (!inside) for (const e of all.filter((e) => archive.test(e.path))) {
    try {
      out.push(...await chapters(await e.get(), e.path, `${name}/`));
    } catch (err) {
      out.push({ source: `${name}/${e.path}`, number: "", pages: [], left: [(err as Error).message] });
    }
  }
  return out;
}
