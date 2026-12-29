// Worker que abre .rar, .7z e .tar com a libarchive em WebAssembly. Usa as peças internas do libarchive.js
// porque a API pronta dele trava com arquivo corrompido e põe tudo na memória antes de entregar.
// @ts-expect-error o pacote não traz os tipos desta parte
import { ArchiveReader } from "libarchive.js/src/webworker/archive-reader.js";
// @ts-expect-error idem
import { WasmModule } from "libarchive.js/src/webworker/wasm-module.js";
// @ts-expect-error idem
import libarchive from "libarchive.js/src/webworker/wasm-gen/libarchive.js";

export type Unpacked = { path: string; size: number; data?: ArrayBuffer } | { error: string } | { done: true };

onmessage = async (e: MessageEvent<{ file: Blob; wanted: string; max: number }>) => {
  const { file, wanted, max } = e.data;
  const send = (m: Unpacked, transfer: Transferable[] = []) => postMessage(m, { transfer });
  try {
    const wasm = Object.assign(new WasmModule(), { locateFile: () => "/static/libarchive.wasm", print() {}, printErr() {} });
    await libarchive(wasm);
    wasm.initFunctions();
    const run = wasm.runCode;
    const reader = new ArchiveReader(wasm);
    await reader.open(file);
    const archive = run.openArchive(reader._filePtr, reader._fileLength, null, "en_US.UTF-8");
    const want = new RegExp(wanted, "i");
    let seen = 0;
    for (let entry; (entry = run.getNextEntry(archive)) !== 0; seen++) {
      if (run.getEntryType(entry) !== 0o100000) continue;
      const path: string = run.getEntryName(entry) ?? "";
      const size: number = run.getEntrySize(entry);
      if (!want.test(path)) continue;
      if (run.entryIsEncrypted(entry) > 0) throw new Error("senha");
      if (size > max) { send({ path, size }); continue; }
      const at = run.getFileData(archive, size);
      if (at <= 0) throw new Error(run.getError(archive));
      const data: Uint8Array<ArrayBuffer> = wasm.HEAPU8.slice(at, at + size);
      wasm._free(at);
      send({ path, size, data: data.buffer }, [data.buffer]);
    }
    // O fim do arquivo e um erro no meio dele dão a mesma resposta; só a mensagem separa os dois.
    const problem = run.getError(archive);
    if (run.hasEncryptedEntries(archive) > 0) throw new Error("senha");
    if (problem || !seen) throw new Error(problem || "vazio");
    send({ done: true });
  } catch (err) {
    send({ error: String((err as Error)?.message || err) });
  }
};
