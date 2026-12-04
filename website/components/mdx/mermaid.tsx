'use client';
// Renders a ```mermaid code block of the docs as a diagram, in the site's
// light or dark theme. From the renderer Fumadocs documents
// (https://fumadocs.dev/docs/next/markdown/mermaid).
import { use, useId, useSyncExternalStore } from 'react';

export function Mermaid({ chart }: { chart: string }) {
  // false on the server and during hydration: the diagram is drawn in the browser.
  const isClient = useSyncExternalStore(
    () => () => {},
    () => true,
    () => false,
  );
  if (!isClient) return null;
  return <MermaidContent chart={chart} />;
}

const cache = new Map<string, Promise<unknown>>();
function cachePromise<T>(key: string, setPromise: () => Promise<T>): Promise<T> {
  const cached = cache.get(key);
  if (cached) return cached as Promise<T>;
  const promise = setPromise();
  cache.set(key, promise);
  return promise;
}

function subscribeTheme(onChange: () => void) {
  const observer = new MutationObserver(onChange);
  observer.observe(document.documentElement, { attributeFilter: ['class'] });
  return () => observer.disconnect();
}

const sheetLight = {
  background: '#fafaf7',
  primaryColor: '#fafaf7',
  primaryTextColor: '#141414',
  primaryBorderColor: '#141414',
  secondaryColor: '#f3e9e6',
  secondaryBorderColor: '#c8201a',
  secondaryTextColor: '#141414',
  tertiaryColor: '#eeeee9',
  tertiaryBorderColor: '#55554f',
  tertiaryTextColor: '#141414',
  lineColor: '#141414',
  textColor: '#141414',
  edgeLabelBackground: '#fafaf7',
  clusterBkg: '#eeeee9',
  clusterBorder: '#55554f',
  noteBkgColor: '#f3e9e6',
  noteBorderColor: '#c8201a',
  noteTextColor: '#141414',
  actorBkg: '#fafaf7',
  actorBorder: '#141414',
  actorTextColor: '#141414',
  actorLineColor: '#55554f',
  signalColor: '#141414',
  signalTextColor: '#141414',
  labelBoxBkgColor: '#fafaf7',
  labelBoxBorderColor: '#141414',
  labelTextColor: '#141414',
  loopTextColor: '#141414',
  activationBkgColor: '#e5e5df',
  activationBorderColor: '#141414',
  sequenceNumberColor: '#fafaf7',
};

const sheetDark = {
  background: '#1c1e1d',
  primaryColor: '#1c1e1d',
  primaryTextColor: '#eaeae4',
  primaryBorderColor: '#eaeae4',
  secondaryColor: '#3a2421',
  secondaryBorderColor: '#ff6a5c',
  secondaryTextColor: '#eaeae4',
  tertiaryColor: '#141514',
  tertiaryBorderColor: '#a3a39b',
  tertiaryTextColor: '#eaeae4',
  lineColor: '#eaeae4',
  textColor: '#eaeae4',
  edgeLabelBackground: '#1c1e1d',
  clusterBkg: '#141514',
  clusterBorder: '#a3a39b',
  noteBkgColor: '#3a2421',
  noteBorderColor: '#ff6a5c',
  noteTextColor: '#eaeae4',
  actorBkg: '#1c1e1d',
  actorBorder: '#eaeae4',
  actorTextColor: '#eaeae4',
  actorLineColor: '#a3a39b',
  signalColor: '#eaeae4',
  signalTextColor: '#eaeae4',
  labelBoxBkgColor: '#1c1e1d',
  labelBoxBorderColor: '#eaeae4',
  labelTextColor: '#eaeae4',
  loopTextColor: '#eaeae4',
  activationBkgColor: '#262928',
  activationBorderColor: '#eaeae4',
  sequenceNumberColor: '#141414',
};

// The widest a diagram may be drawn before it would shrink to fit the page's
// text column (about 840px) below roughly three quarters of its size.
const WIDE = 1100;
const leftToRight = /^(\s*(?:flowchart|graph)\s+)(LR|RL)\b/m;

type Mermaid = (typeof import('mermaid'))['default'];
type Rendered = Awaited<ReturnType<Mermaid['render']>>;

const naturalWidth = (svg: string) => Number(svg.match(/viewBox="[-\d.]+ [-\d.]+ ([\d.]+)/)?.[1] ?? 0);

// The site's addition to Mermaid's styles: no drop shadows.
const baseCSS = '.node rect, .node polygon, .node circle, .node path, .node ellipse { filter: none !important; }';

// The widest and tallest a label is shared at: a box with a longer label
// keeps its own size rather than grow every box of its diagram to it.
const MAX_LABEL_WIDTH = 240;
const MAX_LABEL_HEIGHT = 140;
const flowchart = /^\s*(?:flowchart|graph)\b/m;
// One line of label text, and the width boxes are widened to for long text.
const LINE = 24;
const ROOMY = 200;

type Box = { node: string; width: number; height: number };

// labelBoxes lists a drawn flowchart's rectangles: each node's id in the
// chart's source, and its label's size.
function labelBoxes(svgText: string): Box[] {
  // Parsed as HTML: the labels hold HTML (a <br>, say) that XML refuses.
  const svg = new DOMParser().parseFromString(svgText, 'text/html').querySelector('svg');
  if (!svg) return [];
  return [...svg.querySelectorAll('g.node')].flatMap((g) => {
    const node = g.id.match(/-flowchart-(.+)-\d+$/)?.[1];
    const fo = g.querySelector('foreignObject');
    if (!node || !fo || !g.querySelector(':scope > rect.label-container')) return [];
    return [{ node, width: Number(fo.getAttribute('width')), height: Number(fo.getAttribute('height')) }];
  });
}

// sized draws the chart with the listed nodes' labels at one size. The nodes
// get a class, and the class a size; Mermaid measures a label with the
// diagram's styles applied and lays the chart out with that size, so a box
// sized here is placed as such and nothing overlaps. The text wraps at the
// box's width and sits in its middle. (A directive's CSS is limited: an
// attribute selector in it is dropped, so the nodes are picked by class.)
function sized(chart: string, nodes: string[], width: number, height?: number): string {
  const css = `.gdbox .label foreignObject div { width: ${width}px !important; max-width: none !important; white-space: normal !important; display: flex !important; flex-direction: column; justify-content: center; align-items: center; text-align: center;${height ? ` min-height: ${height}px !important;` : ''} }`;
  return `%%{init: ${JSON.stringify({ themeCSS: `${baseCSS} ${css}` })}}%%\n${chart}\n  class ${nodes.join(',')} gdbox`;
}

// sameSizeBoxes draws a flowchart again with every rectangle the size of the
// largest, so the boxes of one diagram read as a set: once to give them one
// width (their text wraps differently then), and once more for one height.
// Diamonds and other shapes keep the size of their own label.
async function sameSizeBoxes(mermaid: Mermaid, id: string, chart: string, out: Rendered): Promise<Rendered> {
  if (!flowchart.test(chart)) return out;
  try {
    const first = labelBoxes(out.svg).filter((b) => b.width > 0 && b.width <= MAX_LABEL_WIDTH);
    if (first.length < 2) return out;
    const nodes = first.map((b) => b.node);
    let width = Math.ceil(Math.max(...first.map((b) => b.width)));
    let wide = await mermaid.render(`${id}w`, sized(chart, nodes, width));
    // Text that needs more than four lines at that width makes every box tall;
    // a wider box takes it in fewer.
    if (width < ROOMY && labelBoxes(wide.svg).some((b) => nodes.includes(b.node) && b.height > 4 * LINE)) {
      width = ROOMY;
      wide = await mermaid.render(`${id}r`, sized(chart, nodes, width));
    }
    const second = labelBoxes(wide.svg).filter((b) => nodes.includes(b.node) && b.height <= MAX_LABEL_HEIGHT);
    if (second.length < 2) return wide;
    const height = Math.ceil(Math.max(...second.map((b) => b.height)));
    if (second.every((b) => Math.ceil(b.height) >= height - 1)) return wide;
    return await mermaid.render(`${id}h`, sized(chart, nodes, width, height));
  } catch (err) {
    // The first drawing stands; the boxes keep their own sizes.
    console.warn('mermaid: same-size boxes:', err);
    return out;
  }
}

// sameSizeActors draws a sequence diagram again with every participant's box
// as wide as the widest: Mermaid draws them at sequence.width and widens one
// whose name is longer, so that setting at the widest width evens them out.
const sequence = /^\s*sequenceDiagram\b/m;
async function sameSizeActors(mermaid: Mermaid, id: string, chart: string, out: Rendered): Promise<Rendered> {
  if (!sequence.test(chart)) return out;
  const widths = [...out.svg.matchAll(/<rect[^>]*class="actor actor-top"[^>]*>/g)].map((m) => Number(m[0].match(/width="([\d.]+)"/)?.[1] ?? 0));
  if (widths.length < 2) return out;
  const widest = Math.ceil(Math.max(...widths));
  if (widths.every((w) => Math.ceil(w) >= widest - 1)) return out;
  try {
    return await mermaid.render(id, `%%{init: {"sequence": {"width": ${widest}}}}%%\n${chart}`);
  } catch (err) {
    console.warn('mermaid: same-size participants:', err);
    return out;
  }
}

// sameSizeClasses draws a class diagram again with every class's box as wide
// as the widest: a box is sized to its title, so the titles are given one
// width.
const classDiagram = /^\s*classDiagram\b/m;
async function sameSizeClasses(mermaid: Mermaid, id: string, chart: string, out: Rendered): Promise<Rendered> {
  if (!classDiagram.test(chart)) return out;
  const svg = new DOMParser().parseFromString(out.svg, 'text/html').querySelector('svg');
  const widths = [...(svg?.querySelectorAll('g.node .label-group foreignObject') ?? [])].map((fo) => Number(fo.getAttribute('width')));
  if (widths.length < 2) return out;
  const widest = Math.ceil(Math.max(...widths));
  if (widths.every((w) => Math.ceil(w) >= widest - 1)) return out;
  const css = `.label-group foreignObject div { width: ${widest}px !important; max-width: none !important; text-align: center !important; }`;
  try {
    return await mermaid.render(id, `%%{init: ${JSON.stringify({ themeCSS: `${baseCSS} ${css}` })}}%%\n${chart}`);
  } catch (err) {
    console.warn('mermaid: same-size classes:', err);
    return out;
  }
}

// renderReadable draws a chart so its text stays legible: a left-to-right
// flowchart too wide for the column is drawn top to bottom instead, and no
// diagram is scaled below 80% of its size (a narrow screen scrolls it).
async function renderReadable(mermaid: Mermaid, id: string, chart: string): Promise<Rendered | null> {
  let out: Rendered;
  try {
    out = await mermaid.render(id, chart);
  } catch (err) {
    // A chart that does not parse is shown as its source, not left to break the page.
    console.error('mermaid:', err);
    document.getElementById(`d${id}`)?.remove();
    return null;
  }
  out = await sameSizeBoxes(mermaid, `${id}-eq`, chart, out);
  out = await sameSizeActors(mermaid, `${id}-sq`, chart, out);
  out = await sameSizeClasses(mermaid, `${id}-cl`, chart, out);
  if (leftToRight.test(chart) && naturalWidth(out.svg) > WIDE) {
    chart = chart.replace(leftToRight, '$1TB');
    out = await mermaid.render(`${id}-tb`, chart);
    out = await sameSizeBoxes(mermaid, `${id}-tb-eq`, chart, out);
  }
  const width = naturalWidth(out.svg);
  if (width > 0) {
    out = {
      ...out,
      svg: out.svg.replace(/style="max-width: ([\d.]+)px;"/, (_, w) => `style="max-width: ${w}px; min-width: ${Math.round(width * 0.8)}px;"`),
    };
  }
  return out;
}

// The docs' classDef lines are written in the light sheet's colours, which
// Mermaid puts inline as !important; in the dark theme they become the dark
// sheet's, so a highlighted box is not a light patch with dark text.
const lightToDark: [RegExp, string][] = [
  [/#f3e9e6/gi, sheetDark.secondaryColor],
  [/#c8201a/gi, sheetDark.secondaryBorderColor],
  [/color:\s*(?:#141414|rgb\(20, 20, 20\))/gi, `color: ${sheetDark.textColor}`],
];
const forTheme = (svg: string, theme: 'dark' | 'default') =>
  theme === 'dark' ? lightToDark.reduce((s, [from, to]) => s.replace(from, to), svg) : svg;

function MermaidContent({ chart }: { chart: string }) {
  const id = useId();
  const theme = useSyncExternalStore<'dark' | 'default'>(
    subscribeTheme,
    () => (document.documentElement.classList.contains('dark') ? 'dark' : 'default'),
    () => 'default',
  );
  const { default: mermaid } = use(cachePromise('mermaid', () => import('mermaid')));
  mermaid.initialize({
    startOnLoad: false,
    securityLevel: 'strict',
    fontFamily: 'inherit',
    themeCSS: baseCSS,
    // Drawn as the sheets are: ink lines on paper, square boxes, red for
    // what is highlighted.
    theme: 'base',
    // The flat look: Mermaid 12's default 'neo' adds drop shadows and tinted edges.
    look: 'classic',
    themeVariables: theme === 'dark' ? sheetDark : sheetLight,
    flowchart: { curve: 'linear' },
  });
  const rendered = use(
    cachePromise(`${chart}-${theme}`, () => renderReadable(mermaid, id.replaceAll(':', ''), chart.replaceAll('\\n', '\n'))),
  );
  if (!rendered) {
    return (
      <pre className="my-6 overflow-x-auto border-2 border-[var(--red)] bg-[var(--ground)] p-3 font-mono text-[0.8125rem]">
        <code>{chart}</code>
      </pre>
    );
  }
  const { bindFunctions } = rendered;
  const svg = forTheme(rendered.svg, theme);
  return (
    <div
      className="mermaid-diagram my-6 flex justify-center-safe overflow-x-auto"
      ref={(container) => {
        if (container) bindFunctions?.(container);
      }}
      dangerouslySetInnerHTML={{ __html: svg }}
    />
  );
}
