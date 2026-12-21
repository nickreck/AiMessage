// Line icons drawn for this app in the spirit of Fluent's: 20 by 20, 1.5 stroke, round joins.
// Names follow what they stand for in the Mac app (its SF Symbols).

const paths: Record<string, string> = {
  clipboard: "M7 3.5h6M7.5 2.5h5a1 1 0 0 1 1 1V4.5h-7V3.5a1 1 0 0 1 1-1ZM6.5 4H5a1.5 1.5 0 0 0-1.5 1.5v11A1.5 1.5 0 0 0 5 18h10a1.5 1.5 0 0 0 1.5-1.5v-11A1.5 1.5 0 0 0 15 4h-1.5M7 9h6M7 12h6M7 15h4",
  bolt: "M11 2 4.5 11H10l-1 7 6.5-9H10l1-7Z",
  bandage: "m4.6 11.4 6.8-6.8a3 3 0 0 1 4.2 4.2l-6.8 6.8a3 3 0 0 1-4.2-4.2ZM8 8l4 4M9.5 10.5h.01M10.5 9.5h.01",
  ladybug: "M10 6v12M6 8.5a4 4 0 0 1 8 0v4a4 4 0 0 1-8 0v-4ZM7 5l-1.5-1.5M13 5l1.5-1.5M6 11H3M14 11h3M6 14.5l-2.5 1M14 14.5l2.5 1",
  plus: "M10 4v12M4 10h12",
  "chevron-left": "M12.5 4.5 7 10l5.5 5.5",
  "chevron-right": "M7.5 4.5 13 10l-5.5 5.5",
  "chevron-down": "M4.5 7.5 10 13l5.5-5.5",
  "chevron-up": "M4.5 12.5 10 7l5.5 5.5",
  grid: "M3.5 3.5h5v5h-5zM11.5 3.5h5v5h-5zM3.5 11.5h5v5h-5zM11.5 11.5h5v5h-5z",
  search: "M8.5 3a5.5 5.5 0 1 1 0 11 5.5 5.5 0 0 1 0-11ZM12.5 12.5 17 17",
  gear: "M10 7.5a2.5 2.5 0 1 1 0 5 2.5 2.5 0 0 1 0-5ZM8.6 2.5h2.8l.4 2 1.6.9 1.9-.7 1.4 2.4-1.5 1.3v1.8l1.5 1.3-1.4 2.4-1.9-.7-1.6.9-.4 2H8.6l-.4-2-1.6-.9-1.9.7-1.4-2.4 1.5-1.3V9.2L3.3 7.9l1.4-2.4 1.9.7 1.6-.9.4-2Z",
  chart: "M3 3v14h14M6 13l3.5-4 3 2.5L17 6",
  checklist: "M3.5 5.5l1.5 1.5 2.5-3M3.5 12.5l1.5 1.5 2.5-3M10 5.5h7M10 12.5h7",
  history: "M3.5 10a6.5 6.5 0 1 0 2-4.7M3 3v3.5h3.5M10 6.5V10l2.5 2",
  more: "M5 10h.01M10 10h.01M15 10h.01",
  chat: "M3.5 5a1.5 1.5 0 0 1 1.5-1.5h10A1.5 1.5 0 0 1 16.5 5v7a1.5 1.5 0 0 1-1.5 1.5H8l-4.5 3V5Z",
  terminal: "M2.5 4.5a1 1 0 0 1 1-1h13a1 1 0 0 1 1 1v11a1 1 0 0 1-1 1h-13a1 1 0 0 1-1-1v-11ZM5.5 8l2.5 2-2.5 2M10 12.5h4.5",
  hammer: "M11 5.5 15.5 10M12.5 3l4.5 4.5-2 2L10.5 5l2-2ZM10 6.5 3.5 13a1.4 1.4 0 0 0 2 2L12 8.5",
  brain: "M10 4v12M10 4a2.5 2.5 0 0 0-4.5 1.5A2.5 2.5 0 0 0 4 10a2.5 2.5 0 0 0 1.5 4.5A2.5 2.5 0 0 0 10 16M10 4a2.5 2.5 0 0 1 4.5 1.5A2.5 2.5 0 0 1 16 10a2.5 2.5 0 0 1-1.5 4.5A2.5 2.5 0 0 1 10 16",
  pull: "M6 4.5a1.5 1.5 0 1 1 0 .01M6 6v8M6 14a1.5 1.5 0 1 1 0 3 1.5 1.5 0 0 1 0-3ZM14 14a1.5 1.5 0 1 1 0 3 1.5 1.5 0 0 1 0-3ZM14 14V8a2 2 0 0 0-2-2H9.5M11 4.5 9.5 6 11 7.5",
  flag: "M5 17V3.5M5 4h9l-2 3 2 3H5",
  "x-octagon": "M7 2.5h6L17.5 7v6L13 17.5H7L2.5 13V7L7 2.5ZM7.5 7.5l5 5M12.5 7.5l-5 5",
  dots: "M10 3h.01M15 5h.01M17 10h.01M15 15h.01M10 17h.01M5 15h.01M3 10h.01M5 5h.01",
  check: "M4 10.5 8 14.5 16 6",
  "check-circle": "M10 2.5a7.5 7.5 0 1 1 0 15 7.5 7.5 0 0 1 0-15ZM6.5 10.5l2.5 2.5 4.5-5",
  "x-circle": "M10 2.5a7.5 7.5 0 1 1 0 15 7.5 7.5 0 0 1 0-15ZM7.5 7.5l5 5M12.5 7.5l-5 5",
  x: "M5 5l10 10M15 5 5 15",
  paperclip: "m15.5 9-6 6a3.5 3.5 0 0 1-5-5l6.5-6.5a2.3 2.3 0 0 1 3.3 3.3l-6.5 6.5a1.2 1.2 0 0 1-1.7-1.7L12 6",
  send: "M3 10 17 3l-4 14-3-6-7-1ZM10 11l7-8",
  stop: "M5.5 5.5h9v9h-9z",
  hand: "M7 10V4.5a1 1 0 0 1 2 0V9M9 9V3.5a1 1 0 0 1 2 0V9M11 9V4.5a1 1 0 0 1 2 0V10M13 10V7a1 1 0 0 1 2 0v4.5a6 6 0 0 1-6 6h-.5a5 5 0 0 1-4-2l-2-3a1 1 0 0 1 1.6-1.2L7 13",
  question: "M10 2.5a7.5 7.5 0 1 1 0 15 7.5 7.5 0 0 1 0-15ZM8 8a2 2 0 1 1 2.5 1.9c-.4.2-.5.5-.5.9V11.5M10 14h.01",
  filter: "M3 4.5h14l-5.5 6.5v5l-3-1.5v-3.5L3 4.5Z",
  external: "M11 3.5h5.5V9M16.5 3.5 9 11M14 11.5v4a1 1 0 0 1-1 1H4.5a1 1 0 0 1-1-1V7a1 1 0 0 1 1-1h4",
  copy: "M7 7h9v9.5H7zM4 13V3.5h9",
  branch: "M6 3.5v13M14 6.5a2 2 0 1 1 0 .01M6 16.5a2 2 0 1 0 0 .01M14 8.5c0 3-8 2-8 5.5",
  refresh: "M16 4v4h-4M4 16v-4h4M15 8a5.5 5.5 0 0 0-9.5-2M5 12a5.5 5.5 0 0 0 9.5 2",
  folder: "M2.5 5.5a1 1 0 0 1 1-1H8l1.5 2h7a1 1 0 0 1 1 1v8a1 1 0 0 1-1 1h-13a1 1 0 0 1-1-1v-10Z",
  pencil: "M13 3.5 16.5 7 7 16.5H3.5V13L13 3.5Z",
  trash: "M3.5 5.5h13M8 5.5V3.5h4v2M5 5.5l1 11h8l1-11",
  palette: "M10 2.5a7.5 7.5 0 0 0 0 15c1 0 1.5-.7 1.5-1.5s-.5-1.2-.5-2 .7-1.5 1.5-1.5h2a3 3 0 0 0 3-3c0-3.9-3.4-7-7.5-7ZM6 9h.01M8 6h.01M12 6h.01",
  person: "M10 3a3 3 0 1 1 0 6 3 3 0 0 1 0-6ZM4 17a6 6 0 0 1 12 0",
  list: "M7 5h10M7 10h10M7 15h10M3.5 5h.01M3.5 10h.01M3.5 15h.01",
  sidebar: "M3 4h14v12H3zM8 4v12",
  dollar: "M10 2.5v15M13.5 6a3 3 0 0 0-3-2h-1a2.5 2.5 0 0 0 0 5h1a2.5 2.5 0 0 1 0 5h-1a3 3 0 0 1-3-2",
  dot: "M10 7a3 3 0 1 1 0 6 3 3 0 0 1 0-6Z",
  keyboard: "M2.5 5.5h15v9h-15zM5 8h.01M8 8h.01M11 8h.01M14 8h.01M6 11.5h8",
};

export function Icon({ name, size = 16, className, title }: { name: string; size?: number; className?: string; title?: string }) {
  const d = paths[name] ?? paths.dots;
  const dotty = name === "more" || name === "dots";
  return (
    <svg className={"icon " + (className ?? "")} width={size} height={size} viewBox="0 0 20 20" fill="none" stroke="currentColor"
      strokeWidth={dotty ? 2.6 : 1.5} strokeLinecap="round" strokeLinejoin="round" aria-hidden={title ? undefined : true} role={title ? "img" : undefined}>
      {title && <title>{title}</title>}
      <path d={d} />
    </svg>
  );
}
