import { expect, test } from "bun:test";
import { change, finished, scale, signed } from "./numbers";

test("porcentagens", () => {
  expect(finished(4, 4)).toBeNull();
  expect(finished(10, 7)).toBe(70);
  expect(finished(10, 12)).toBe(100);
  expect(change(null, 9)).toBeNull();
  expect(change(4, 9)).toBeNull();
  expect(change(10, 7)).toBe(-30);
  expect([12, -30, 0].map(signed)).toEqual(["+12%", "−30%", "0%"]);
});

test("topo do gráfico", () => {
  expect([0, 1, 2, 3, 9, 10, 11, 37, 60, 81, 450, 1200].map(scale)).toEqual([2, 2, 2, 4, 10, 10, 20, 40, 60, 100, 500, 2000]);
});
