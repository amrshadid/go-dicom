// Copies the guides in ../docs, and the conformance statement, into
// content/docs, where Fumadocs reads them.
//
// docs/ stays the one source: it reads as it is on GitHub, and this site is
// built from it. For each page:
//   - its first "# " heading becomes the page title;
//   - the paragraph right after it, when it is plain prose, becomes the page
//     description shown under the title;
//   - a link to another page becomes a link to that page on the site (anchors
//     kept), a link to CONFORMANCE.md becomes the conformance page, and a link
//     to any other file of the repository points at it on GitHub.
// gen-reference.mjs runs next and adds the generated reference pages.
import { mkdir, readdir, readFile, rm, writeFile } from 'node:fs/promises';
import { dirname, join, posix, relative } from 'node:path';
import { fileURLToPath } from 'node:url';

const here = dirname(fileURLToPath(import.meta.url));
const repoRoot = join(here, '..', '..');
const docsDir = join(repoRoot, 'docs');
const out = join(here, '..', 'content', 'docs');
const github = 'https://github.com/amrshadid/go-dicom/blob/main';

// The sidebar. A path that has no page yet is left out.
const sidebar = [
  'index',
  'getting-started',
  'examples',
  'built-with',
  '---Files and data---',
  'guides/reading-and-writing',
  'guides/pixel-data',
  'guides/rendering',
  'guides/deidentification',
  'guides/validation',
  'guides/structured-reports',
  'guides/media-and-dicomdir',
  'guides/character-sets',
  'guides/configuration-and-errors',
  '---Networking and web---',
  'guides/network-concepts',
  'guides/network-scu',
  'guides/network-scp',
  'guides/query-retrieve',
  'guides/workflow-services',
  'guides/dicomweb-client',
  'guides/dicomweb-server',
  'guides/tls-and-security',
  'guides/access-control',
  '---Coming from other tools---',
  'coming-from-pydicom',
  'coming-from-dcmtk',
  '---Reference---',
  'cli',
  'packages',
  'show-json',
  'events',
  'reference/conformance',
  '---Community---',
  'contributing',
];

async function walk(dir) {
  const found = [];
  for (const entry of await readdir(dir, { withFileTypes: true })) {
    const path = join(dir, entry.name);
    if (entry.isDirectory()) found.push(...(await walk(path)));
    else if (entry.name.endsWith('.md')) found.push(path);
  }
  return found;
}

// The site URL of a page, from its path under docs/ without ".md".
function pageURL(page) {
  const trimmed = page.replace(/(^|\/)index$/, '');
  return trimmed === '' ? '/docs' : `/docs/${trimmed}`;
}

// rewriteLinks resolves the relative links of a file at repoPath (a path
// from the repository root, posix style).
function rewriteLinks(text, repoPath) {
  return text.replace(/\]\((?!https?:|mailto:|#)([^)\s]+)\)/g, (whole, target) => {
    const [path, hash = ''] = target.split(/(?=#)/);
    const resolved = posix.normalize(posix.join(posix.dirname(repoPath), path));
    if (resolved === 'CONFORMANCE.md') return `](/docs/reference/conformance${hash})`;
    if (resolved.startsWith('docs/') && resolved.endsWith('.md')) {
      return `](${pageURL(resolved.slice('docs/'.length, -3))}${hash})`;
    }
    if (resolved.startsWith('..')) return whole;
    return `](${github}/${resolved}${hash})`;
  });
}

// keepTermsWhole joins DICOM terms such as N-CREATE, C-FIND or
// N-EVENT-REPORT with a non-breaking hyphen inside table rows, so a narrow
// column does not split them at the hyphen. Code spans are left as written.
function keepTermsWhole(text) {
  return text
    .split('\n')
    .map((line) =>
      line.startsWith('|')
        ? line
            .split(/(`[^`]*`)/)
            .map((part, i) => (i % 2 ? part : part.replace(/(?<=\b[A-Z0-9]{1,6})-(?=[A-Z]{2,}\b)/g, '\u2011')))
            .join('')
        : line,
    )
    .join('\n');
}

// summarize makes a lead paragraph into plain text of at most about 160
// characters, the length search engines show: whole sentences where they fit,
// otherwise cut at a word.
function summarize(lead) {
  const text = lead
    .replace(/\s*\n\s*/g, ' ')
    .replace(/!?\[([^\]]*)\]\([^)]*\)/g, '$1')
    .replace(/\*\*(.+?)\*\*|__(.+?)__/g, '$1$2')
    .replace(/(^|[^\w*])[*_]([^*_\s][^*_]*?)[*_](?![\w*])/g, '$1$2')
    .replace(/`([^`]+)`/g, '$1')
    .trim();
  if (text.length <= 160) return text;
  let out = '';
  // A sentence ends at . ! or ? followed by a space and a capital, or the end,
  // so the dot in a name such as network.SCU does not end one.
  for (const sentence of text.match(/.+?[.!?](?=\s+[A-Z(]|$)\s*/g) ?? []) {
    if ((out + sentence).trim().length > 160) break;
    out += sentence;
  }
  if (out.trim()) return out.trim();
  return `${text.slice(0, 157).replace(/\s+\S*$/, '')}…`;
}

// toPage turns a markdown file into a Fumadocs page: front matter from its
// heading and lead paragraph, links rewritten.
function toPage(text, repoPath, titleOverride) {
  const heading = text.match(/^# (.+)$/m);
  if (!heading) throw new Error(`${repoPath} has no "# " heading for its title`);
  let body = text.slice(text.indexOf(heading[0]) + heading[0].length).replace(/^\s+/, '');
  let description = '';
  const lead = body.match(/^([^\n]+(?:\n[^\n]+)*)\n(?:\n|$)/);
  // A lead paragraph of plain prose: no list, table, code, link or heading.
  if (lead && lead[1].length <= 400 && !/^[-*|>#`<]|\]\(|^\d+\./m.test(lead[1])) {
    // The description is shown as plain text: drop the markdown marks.
    description = lead[1]
      .replace(/\s*\n\s*/g, ' ')
      .replace(/\*\*(.+?)\*\*|__(.+?)__/g, '$1$2')
      .replace(/(^|[^\w*])[*_]([^*_\s][^*_]*?)[*_](?![\w*])/g, '$1$2')
      .replace(/`([^`]+)`/g, '$1');
    body = body.slice(lead[0].length).replace(/^\s+/, '');
  }
  const title = titleOverride ?? heading[1].replaceAll('`', '');
  const front = [`title: ${JSON.stringify(title)}`];
  if (description) front.push(`description: ${JSON.stringify(description)}`);
  // A lead that stays in the body (it has links, or is long) still gives the
  // page a summary for search engines and link previews.
  else if (lead && !/^([-*|>#<]|```|\d+\.)/.test(lead[1])) front.push(`summary: ${JSON.stringify(summarize(lead[1]))}`);
  return `---\n${front.join('\n')}\n---\n\n${keepTermsWhole(rewriteLinks(body, repoPath))}`;
}

await rm(out, { recursive: true, force: true });

const pages = new Set();
for (const file of await walk(docsDir)) {
  const page = relative(docsDir, file).split('\\').join('/').slice(0, -3);
  const text = await readFile(file, 'utf8');
  const target = join(out, `${page}.md`);
  await mkdir(dirname(target), { recursive: true });
  await writeFile(target, toPage(text, `docs/${page}.md`, page === 'index' ? 'Introduction' : undefined));
  pages.add(page);
}

const conformance = await readFile(join(repoRoot, 'CONFORMANCE.md'), 'utf8');
await mkdir(join(out, 'reference'), { recursive: true });
await writeFile(join(out, 'reference', 'conformance.md'), toPage(conformance, 'CONFORMANCE.md', 'Conformance statement'));
pages.add('reference/conformance');

// Folders the generator fills (cli, packages) always exist.
const folders = new Set(['cli', 'packages']);
const present = sidebar.filter((item) => item.startsWith('---') || pages.has(item) || folders.has(item));
// A section heading with no page under it yet is left out.
const listed = present.filter((item, i) => !item.startsWith('---') || (present[i + 1] && !present[i + 1].startsWith('---')));
const unlisted = [...pages].filter((p) => !sidebar.includes(p) && !p.includes('/')).sort();
await writeFile(
  join(out, 'meta.json'),
  `${JSON.stringify({ title: 'go-dicom', pages: [...listed.map((p) => (p.startsWith('---') ? p : `./${p}`)), ...unlisted] }, null, 2)}\n`,
);
console.log(`sync-docs: ${pages.size} pages from docs/ and CONFORMANCE.md`);
