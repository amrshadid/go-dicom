// Generates the reference pages from the code, so they cannot drift from it:
//   - cli/: a page per command. The written page in docs/cli/<command>.md,
//     when there is one, comes first (sync-docs.mjs copied it); the command's
//     complete -h output is appended as its options. An index lists every
//     command by group, as `go-dicom -h` does.
//   - packages/: an index of the public packages with their one-line
//     documentation, linking the written overview in docs/packages/ when
//     there is one, and pkg.go.dev.
// It builds the CLI from the repository, so Go must be installed.
import { execFileSync } from 'node:child_process';
import { existsSync } from 'node:fs';
import { mkdir, mkdtemp, readFile, rm, writeFile } from 'node:fs/promises';
import { tmpdir } from 'node:os';
import { dirname, join } from 'node:path';
import { fileURLToPath } from 'node:url';

const here = dirname(fileURLToPath(import.meta.url));
const repoRoot = join(here, '..', '..');
const out = join(here, '..', 'content', 'docs');
const module = 'github.com/amrshadid/go-dicom';
const pkgDev = `https://pkg.go.dev/${module}`;

const run = (cmd, args, opts = {}) =>
  execFileSync(cmd, args, { cwd: repoRoot, encoding: 'utf8', maxBuffer: 64 << 20, ...opts });

// --- The command line --------------------------------------------------------

const tmp = await mkdtemp(join(tmpdir(), 'go-dicom-docs-'));
const bin = join(tmp, 'go-dicom');
run('go', ['build', '-o', bin, '.']);

// `go-dicom -h` lists the commands in groups: "  FILE COMMANDS:" then
// "    show         Display DICOM file contents".
const groups = [];
for (const line of run(bin, ['-h']).split('\n')) {
  const group = line.match(/^ {2}([A-Z][A-Z ]+):$/);
  const command = line.match(/^ {4}([a-z][\w-]*)\s{2,}(.+)$/);
  if (group) groups.push({ name: group[1], commands: [] });
  else if (command && groups.length) groups.at(-1).commands.push({ name: command[1], summary: command[2].trim() });
}
const skip = new Set(['help', 'version']);
const groupTitle = { 'FILE COMMANDS': 'Files', 'NETWORK COMMANDS': 'Network', 'WEB COMMANDS': 'DICOMweb' };

function helpOf(name) {
  // A command prints its usage on -h; some exit non-zero after printing it.
  try {
    return run(bin, [name, '-h'], { stdio: ['ignore', 'pipe', 'pipe'] });
  } catch (err) {
    return `${err.stdout ?? ''}${err.stderr ?? ''}`;
  }
}

await mkdir(join(out, 'cli'), { recursive: true });
const cliPages = ['index'];
const index = [
  '---',
  'title: "Command line"',
  'description: "go-dicom is one static binary. Every command, with what it is for and every option it takes."',
  '---',
  '',
  'Run `go-dicom <command> -h` for the same options in a terminal. The [Examples](/docs/examples) page shows the common jobs from start to end.',
  '',
];
let commands = 0;
for (const group of groups) {
  const title = groupTitle[group.name];
  if (!title) continue;
  index.push(`## ${title}`, '', '| Command | What it does |', '|---|---|');
  cliPages.push(`---${title}---`);
  for (const { name, summary } of group.commands) {
    if (skip.has(name)) continue;
    const page = join(out, 'cli', `${name}.md`);
    const help = helpOf(name).replace(/\s+$/, '');
    const written = existsSync(page) ? await readFile(page, 'utf8') : null;
    const head = written
      ? written.replace(/\s+$/, '')
      : `---\ntitle: ${JSON.stringify(name)}\ndescription: ${JSON.stringify(summary)}\n---`;
    await writeFile(page, `${head}\n\n## Options\n\n\`\`\`text\n${help}\n\`\`\`\n`);
    index.push(`| [\`${name}\`](/docs/cli/${name}) | ${summary.replaceAll('|', '\\|')} |`);
    cliPages.push(name);
    commands++;
  }
  index.push('');
}
await writeFile(join(out, 'cli', 'index.md'), `${index.join('\n')}\n`);
await writeFile(join(out, 'cli', 'meta.json'), `${JSON.stringify({ title: 'Command line', pages: cliPages }, null, 2)}\n`);
await rm(tmp, { recursive: true, force: true });

// --- The packages ------------------------------------------------------------

const listed = run('go', ['list', '-f', '{{.ImportPath}}\t{{.Doc}}', './...'])
  .trim()
  .split('\n')
  .map((line) => line.split('\t'))
  .map(([path, doc]) => ({ path: path === module ? '' : path.slice(module.length + 1), doc: doc ?? '' }))
  .filter(({ path, doc }) => path && doc && !/^(cli|internal|scripts|examples|cmd)(\/|$)/.test(path) && !path.includes('/internal/'));

await mkdir(join(out, 'packages'), { recursive: true });
const pkgPages = ['index'];
const pkgIndex = [
  '---',
  'title: "Packages"',
  `description: "The library's public packages. Each links its overview here and its full API on pkg.go.dev."`,
  '---',
  '',
  '| Package | What it is for | API |',
  '|---|---|---|',
];
for (const { path, doc } of listed) {
  const slug = path.replaceAll('/', '-');
  const hasPage = existsSync(join(out, 'packages', `${slug}.md`));
  const name = hasPage ? `[\`${path}\`](/docs/packages/${slug})` : `\`${path}\``;
  // "Package x provides …" becomes "Provides …"; "Package x is a …" becomes "A …".
  const summary = doc
    .replace(/^Package \S+ is (an?) /, (_, article) => `${article} `)
    .replace(/^Package \S+ /, '')
    .replace(/^(\w)/, (c) => c.toUpperCase())
    .replaceAll('|', '\\|');
  pkgIndex.push(`| ${name} | ${summary} | [pkg.go.dev](${pkgDev}/${path}) |`);
  if (hasPage) pkgPages.push(slug);
}
await writeFile(join(out, 'packages', 'index.md'), `${pkgIndex.join('\n')}\n`);
await writeFile(join(out, 'packages', 'meta.json'), `${JSON.stringify({ title: 'Packages', pages: pkgPages }, null, 2)}\n`);

console.log(`gen-reference: ${commands} commands, ${listed.length} packages`);
