import type { ToolchainPhase } from "./api";

// Checks are what every language must provide; fixes are optional and run
// before the checks after a turn. See docs/commands.md.
const checks: ReadonlyArray<readonly [ToolchainPhase, string]> = [
  ["format_check", "Format check"],
  ["lint", "Lint"],
  ["types", "Types"],
  ["tests", "Tests"],
  ["types_fallback", "Types without tsconfig.json"],
];
const fixes: ReadonlyArray<readonly [ToolchainPhase, string]> = [
  ["format_write", "Autoformat"],
  ["lint_fix", "Lint fix"],
];

export interface PhaseGroup {
  label: "Checks" | "Fixes";
  required: boolean;
  phases: ReadonlyArray<readonly [ToolchainPhase, string]>;
}

export const toolchainGroups = (id: string): PhaseGroup[] => [
  {
    label: "Checks",
    required: true,
    phases: id === "typescript" ? checks : checks.filter(([phase]) => phase !== "types_fallback"),
  },
  { label: "Fixes", required: false, phases: fixes },
];

export const toolchainPhases = (id: string) => toolchainGroups(id).flatMap((g) => g.phases);
