// Copies the guides in ../docs into content/docs, where Fumadocs reads them.
//
// docs/ stays the one source: it reads as it is on GitHub, and this site is
// built from it. Each guide's first "# " heading becomes its page title,
// links between guides become page links (anchors kept), and links to the
// JSON schemas, which are not pages, point at the files on GitHub.
import { mkdir, readdir, readFile, rm, writeFile } from 'node:fs/promises';
import { dirname, join } from 'node:path';
import { fileURLToPath } from 'node:url';

const here = dirname(fileURLToPath(import.meta.url));
const from = join(here, '..', '..', 'docs');
const to = join(here, '..', 'content', 'docs');
const repo = 'https://github.com/amrshadid/go-dicom/blob/main/docs';

// The order of the sidebar.
const order = ['index', 'examples', 'coming-from-pydicom', 'coming-from-dcmtk', 'show-json', 'events'];

await rm(to, { recursive: true, force: true });
await mkdir(to, { recursive: true });

const names = (await readdir(from)).filter((n) => n.endsWith('.md')).map((n) => n.slice(0, -3));
for (const name of names) {
  const text = await readFile(join(from, `${name}.md`), 'utf8');
  const heading = text.match(/^# (.+)$/m);
  if (!heading) throw new Error(`docs/${name}.md has no "# " heading for its title`);
  const title = name === 'index' ? 'Introduction' : heading[1].replaceAll('`', '');
  const body = text
    .replace(heading[0], '')
    .replace(/\]\(([\w-]+\.schema\.json)\)/g, `](${repo}/$1)`)
    // A link to another guide, anchor or not, becomes a link to its page.
    .replace(/\]\(([\w-]+)\.md(#[\w-]+)?\)/g, (_, page, hash = '') =>
      `](/docs${page === 'index' ? '' : `/${page}`}${hash})`)
    .trimStart();
  await writeFile(join(to, `${name}.md`), `---\ntitle: ${JSON.stringify(title)}\n---\n\n${body}`);
}

const pages = [...order.filter((n) => names.includes(n)), ...names.filter((n) => !order.includes(n)).sort()];
await writeFile(join(to, 'meta.json'), `${JSON.stringify({ title: 'go-dicom', pages }, null, 2)}\n`);
console.log(`sync-docs: ${names.length} guides from docs/`);
