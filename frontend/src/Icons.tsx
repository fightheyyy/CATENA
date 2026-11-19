import type { SVGProps } from "react";

export type IconName =
  | "home"
  | "assistant"
  | "history"
  | "outputs"
  | "agents"
  | "plug"
  | "settings"
  | "search"
  | "arrow"
  | "plus"
  | "refresh"
  | "book"
  | "graph"
  | "clock"
  | "close"
  | "copy"
  | "check"
  | "chevronRight"
  | "chevronDown"
  | "terminal"
  | "cpu"
  | "alert"
  | "shield"
  | "sparkles"
  | "layers"
  | "download"
  | "activity"
  | "fileCode";

const paths: Record<IconName, React.ReactNode> = {
  home: <><rect x="3" y="3" width="7" height="7" rx="1.5" /><rect x="14" y="3" width="7" height="7" rx="1.5" /><rect x="3" y="14" width="7" height="7" rx="1.5" /><rect x="14" y="14" width="7" height="7" rx="1.5" /></>,
  assistant: <><path d="M12 2.5 13.7 9l6.3 1.8-6.3 1.8-1.7 6.9-1.7-6.9L4 10.8 10.3 9 12 2.5Z" /><path d="m19 17 .6 1.5L21 19l-1.4.5L19 21l-.6-1.5L17 19l1.4-.5L19 17Z" /></>,
  history: <><path d="M3 6h6M3 12h11M3 18h18" /><circle cx="13" cy="6" r="2" /><circle cx="18" cy="12" r="2" /></>,
  outputs: <><path d="M9 12l2 2 4-4" /><rect x="3" y="4" width="18" height="16" rx="2.5" /><path d="M3 9h18" /></>,
  agents: <><rect x="4" y="5" width="16" height="14" rx="3" /><path d="M9 10v2m6-2v2M9 15h6" /></>,
  plug: <><path d="M9 3v5m6-5v5M6 8h12v3a6 6 0 0 1-6 6v4M9 21h6" /></>,
  settings: <><path d="M4 6h6m4 0h6M4 12h10m4 0h2M4 18h2m4 0h10" /><circle cx="12" cy="6" r="2" /><circle cx="16" cy="12" r="2" /><circle cx="8" cy="18" r="2" /></>,
  search: <><circle cx="10.5" cy="10.5" r="6.5" /><path d="m16 16 4.5 4.5" /></>,
  arrow: <path d="M5 12h14m-6-6 6 6-6 6" />,
  plus: <path d="M12 5v14M5 12h14" />,
  refresh: <><path d="M20 7v5h-5M4 17v-5h5M6 6a8 8 0 0 1 13 3M5 15a8 8 0 0 0 13 3" /></>,
  book: <><path d="M12 5v16M3 4c4-1 6-1 9 1 3-2 5-2 9-1v15c-4-1-6-1-9 2-3-3-5-3-9-2z" /></>,
  graph: <><path d="m6 6 12 3M6 6l5 12m7-9-7 9" /><circle cx="6" cy="6" r="3" /><circle cx="18" cy="9" r="3" /><circle cx="11" cy="18" r="3" /></>,
  clock: <><circle cx="12" cy="12" r="9" /><path d="M12 7v5l3 2" /></>,
  close: <path d="m6 6 12 12M6 18 18 6" />,
  copy: <><rect x="9" y="9" width="11" height="11" rx="2" /><path d="M5 15H4a2 2 0 0 1-2-2V4a2 2 0 0 1 2-2h9a2 2 0 0 1 2 2v1" /></>,
  check: <path d="M5 12.5 9.5 17 19 7.5" />,
  chevronRight: <path d="m9 6 6 6-6 6" />,
  chevronDown: <path d="m6 9 6 6 6-6" />,
  terminal: <><polyline points="4 17 10 11 4 5" /><line x1="12" y1="19" x2="20" y2="19" /></>,
  cpu: <><rect x="6" y="6" width="12" height="12" rx="2" /><path d="M9 2v4m6-4v4M9 18v4m6-4v4M2 9h4m-4 6h4m12-6h4m-4 6h4" /></>,
  alert: <><circle cx="12" cy="12" r="9" /><path d="M12 8v4m0 4h.01" /></>,
  shield: <path d="M12 3 5 6v6c0 4.5 3 7.5 7 9 4-1.5 7-4.5 7-9V6l-7-3Z" />,
  sparkles: <><path d="M12 3 13.8 8.8 19.5 10.5 13.8 12.2 12 18 10.2 12.2 4.5 10.5 10.2 8.8 12 3Z" /><path d="M19 16l.7 2 2 .7-2 .7-.7 2-.7-2-2-.7 2-.7.7-2Z" /></>,
  layers: <><polygon points="12 3 3 8 12 13 21 8 12 3" /><polyline points="3 12 12 17 21 12" /><polyline points="3 16 12 21 21 16" /></>,
  download: <><path d="M12 4v11m0 0-4-4m4 4 4-4M4 19h16" /></>,
  activity: <polyline points="22 12 18 12 15 20 9 4 6 12 2 12" />,
  fileCode: <><path d="M14 3H6a2 2 0 0 0-2 2v14a2 2 0 0 0 2 2h12a2 2 0 0 0 2-2V9l-6-6Z" /><path d="M14 3v6h6M10 13l-2 2 2 2m4-4 2 2-2 2" /></>,
};

export function Icon({ name, ...props }: SVGProps<SVGSVGElement> & { name: IconName }) {
  return (
    <svg
      width="16"
      height="16"
      viewBox="0 0 24 24"
      fill="none"
      stroke="currentColor"
      strokeWidth="1.75"
      strokeLinecap="round"
      strokeLinejoin="round"
      aria-hidden="true"
      {...props}
    >
      {paths[name]}
    </svg>
  );
}

export function CatenaMark({ className = "" }: { className?: string }) {
  return <span className={`catena-mark ${className}`.trim()} aria-hidden="true" />;
}
