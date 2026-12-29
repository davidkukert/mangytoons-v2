import { expect, test } from "bun:test";
import { BlobReader, BlobWriter, TextReader, ZipWriter } from "@zip.js/zip.js/index-native.js";
import { chapters, guess } from "./archive";

test("número do capítulo pelo nome", () => {
  for (const [name, want] of Object.entries({
    "Capítulo 012": "12", "cap_7,5": "7.5", "Solo Max v02 c015 [Scan 2024]": "15", "Ch.10.0": "10", "Obra #3": "3", "EP05": "5",
    "12 - O Retorno de 3 Reis": "12", "One Piece 1100": "1100", "Vol. 3": "", "Obra 8 (2023)": "8", "0": "0", "Extras": "", "Epic 4": "4", "100 dias 05": "5",
    "20240101123": "",
  })) expect([name, guess([name])]).toEqual([name, want]);
  expect(guess(["Pack 2023", "Cap 5"])).toBe("5");
  expect(guess(["2", "Cap 3"])).toBe("3");
});

const pack = async (files: Record<string, string | Blob>) => {
  const w = new ZipWriter(new BlobWriter());
  for (const [name, body] of Object.entries(files)) await w.add(name, typeof body === "string" ? new TextReader(body) : new BlobReader(body));
  return w.close();
};
const plan = async (name: string, files: Record<string, string | Blob>) => (await chapters(await pack(files), name)).map((c) => [c.number, c.pages.map((p) => p.path.split("/").at(-1)).join(" "), c.left.length]);

test("um arquivo com um capítulo", async () => {
  expect(await plan("Obra - Cap 5.cbz", { "10.jpg": "x", "2.PNG": "x", "ComicInfo.xml": "x", "__MACOSX/2.PNG": "x", ".oculto.jpg": "x", "3.gif": "x" })).toEqual([["5", "2.PNG 10.jpg", 1]]);
});

test("pastas e arquivos dentro do pacote", async () => {
  const inner = await pack({ "1.webp": "x" });
  expect(await plan("Obra 1-20.zip", { "Obra/Cap 10/1.jpg": "x", "Obra/Cap 2/1.jpg": "x", "Obra/Cap 3.cbz": inner })).toEqual([["2", "1.jpg", 0], ["10", "1.jpg", 0], ["3", "1.webp", 0]]);
});

test("arquivos que não servem", async () => {
  expect(chapters(new Blob(["%PDF-1.7"]), "a.pdf")).rejects.toThrow("PDF");
  expect(chapters(new Blob(["oi"]), "a.zip")).rejects.toThrow("não é um arquivo");
  expect(chapters((await pack({ "1.jpg": "x" })).slice(0, 40), "a.zip")).rejects.toThrow("incompleto");
});
