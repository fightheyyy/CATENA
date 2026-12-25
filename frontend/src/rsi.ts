export const methods = [
  { id: "gepa-pareto", name: "GEPA · Pareto", zh: "从前沿候选继续改进，优先质量，再比较用量与耗时。", en: "Refine a frontier candidate. Favor quality, then tokens and latency." },
  { id: "reflexion-multi-round", name: "Reflexion", zh: "逐轮复盘训练轨迹，在上一版基础上修改，保留最后一版。", en: "Reflect on each training run and keep the last revision." },
  { id: "single-shot", name: "Single-shot", zh: "从基线证据生成一次修改，适合快速验证。", en: "Propose one change from baseline evidence for a quick check." },
];

export function initialStrategy(allowed?: string[]) {
  if (!allowed || allowed.includes("gepa-pareto")) return "gepa-pareto";
  return allowed.length === 1 ? allowed[0] : "";
}
