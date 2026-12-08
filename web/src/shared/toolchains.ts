import type { ToolchainPhase } from "./api";

const phases: ReadonlyArray<readonly [ToolchainPhase, string]> = [
  ["format_check", "Format check"],
  ["format_write", "Autoformat"],
  ["lint", "Lint"],
  ["types", "Types"],
  ["tests", "Tests"],
  ["types_fallback", "Types without tsconfig.json"],
];

export const toolchainPhases = (id: string) =>
  id === "typescript" ? phases : phases.filter(([phase]) => phase !== "types_fallback");
