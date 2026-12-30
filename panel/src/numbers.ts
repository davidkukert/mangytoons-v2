// Com menos leituras que isto, uma porcentagem diz mais do acaso que do capítulo.
const enough = 5;

// finished é a parte das leituras que chegou à última página. A leitura só conta depois de 10 segundos,
// então um capítulo curto pode ter mais chegadas que leituras.
export const finished = (reads: number, finishes: number) => (reads < enough ? null : Math.min(100, Math.round((finishes / reads) * 100)));

// change é a diferença, em %, de um número para o seguinte.
export const change = (before: number | null, now: number) => (before === null || before < enough ? null : Math.round((now / before - 1) * 100));

export const signed = (n: number) => (n > 0 ? `+${n}%` : n < 0 ? `−${-n}%` : "0%");

// scale escolhe o topo do gráfico: um número redondo, com a metade também inteira.
export function scale(max: number) {
  if (max <= 2) return 2;
  const unit = 10 ** Math.floor(Math.log10(max));
  for (const step of [1, 2, 4, 5, 6, 8, 10]) if (step * unit >= max && (step * unit) % 2 === 0) return step * unit;
  return 10 * unit;
}
