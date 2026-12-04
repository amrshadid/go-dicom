import Link from 'next/link';
import type { Metadata } from 'next';
import { HomeLayout } from 'fumadocs-ui/layouts/home';
import { baseOptions } from '@/lib/layout.shared';
import { OldAddress } from '@/components/old-address';

export const metadata: Metadata = {
  title: 'Page not found',
  robots: { index: false },
};

const ways = [
  { title: 'Home', href: '/', note: 'what go-dicom is, and how to install it' },
  { title: 'Getting started', href: '/docs/getting-started', note: 'install, read a file, change it' },
  { title: 'Guides', href: '/docs', note: 'files, pixels, network, web' },
  { title: 'Command line', href: '/docs/cli', note: 'every command and option' },
  { title: 'Packages', href: '/docs/packages', note: 'every public package' },
];

// The page for an address the site does not have, drawn as a sheet of the
// manual like the landing page.
export default function NotFound() {
  return (
    <HomeLayout {...baseOptions()}>
      <OldAddress />
      <main className="sheet-ground flex flex-1 flex-col px-3 py-6 sm:px-6">
        <div className="sheet-label mx-auto mb-3 flex w-full max-w-3xl justify-between">
          <span>GO-DICOM(3)</span>
          <span className="hidden sm:inline">Errors · 404</span>
          <span>GO-DICOM(3)</span>
        </div>
        <div className="sheet mx-auto w-full max-w-3xl">
          <section className="border-b-2 rule px-5 pt-10 pb-8 sm:px-10">
            <p className="font-mono text-sm tracking-wide text-[var(--red)] uppercase">404 · Not found</p>
            <h1 className="mt-3 text-4xl font-extrabold sm:text-5xl" style={{ fontStretch: '118%' }}>
              No such page
            </h1>
            <p className="mt-4 max-w-xl text-lg text-[var(--ink-2)]">
              The address may be mistyped, or the page has moved. Search the docs with{' '}
              <kbd className="border rule px-1 font-mono text-sm">⌘K</kbd>, or start from one of these:
            </p>
          </section>
          <section className="px-5 py-8 sm:px-10">
            <ul className="space-y-3">
              {ways.map(({ title, href, note }) => (
                <li key={title}>
                  <Link href={href} className="leader group">
                    <span className="text-lg font-semibold group-hover:text-[var(--red)]">{title}</span>
                    <span className="text-sm text-[var(--ink-2)]">{note}</span>
                  </Link>
                </li>
              ))}
            </ul>
          </section>
        </div>
      </main>
    </HomeLayout>
  );
}
