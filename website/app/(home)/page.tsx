import Link from 'next/link';
import { ArrowRight } from 'lucide-react';
import { Mermaid } from '@/components/mdx/mermaid';
import { GoLogo } from '@/components/go-logo';
import { InstallTabs } from '@/components/install-tabs';
import { siteDescription, siteUrl } from '@/lib/shared';

// Structured data: what search engines read to describe go-dicom as software.
const jsonLd = {
  '@context': 'https://schema.org',
  '@graph': [
    {
      '@type': 'SoftwareSourceCode',
      name: 'go-dicom',
      description: siteDescription,
      url: `${siteUrl}/`,
      codeRepository: 'https://github.com/amrshadid/go-dicom',
      programmingLanguage: 'Go',
      license: 'https://opensource.org/licenses/MIT',
      keywords: 'DICOM, Go, medical imaging, PACS, DICOMweb, DIMSE, JPEG 2000, de-identification',
    },
    {
      '@type': 'SoftwareApplication',
      name: 'go-dicom',
      applicationCategory: 'DeveloperApplication',
      operatingSystem: 'macOS, Linux, Windows',
      description: siteDescription,
      url: `${siteUrl}/`,
      downloadUrl: 'https://github.com/amrshadid/go-dicom/releases/latest',
      license: 'https://opensource.org/licenses/MIT',
      offers: { '@type': 'Offer', price: '0', priceCurrency: 'USD' },
    },
  ],
};

// The landing page, drawn as a sheet of a manual, as shadid.dev and its games are.

const contents = [
  { title: 'Getting started', href: '/docs/getting-started', note: 'install, read a file, change it' },
  { title: 'Guides', href: '/docs', note: 'files, pixels, network, web' },
  { title: 'Command line', href: '/docs/cli', note: 'every command and option' },
  { title: 'Packages', href: '/docs/packages', note: 'every public package' },
  { title: 'Conformance', href: '/docs/reference/conformance', note: 'the DICOM statement' },
  { title: 'Contributing', href: '/docs/contributing', note: 'bugs, features, security' },
];

const features = [
  {
    n: '1',
    title: 'Files',
    href: '/docs/guides/reading-and-writing',
    text: 'Read and write every transfer syntax, with each element’s byte offsets. Bounded reads for untrusted input, DICOM JSON and XML.',
  },
  {
    n: '2',
    title: 'Pixel data',
    href: '/docs/guides/pixel-data',
    text: 'RLE, JPEG, JPEG-LS, JPEG 2000, HTJ2K and JPEG XL, decoded and encoded in pure Go. Transcoding never re-codes lossy pixels.',
  },
  {
    n: '3',
    title: 'Networking',
    href: '/docs/guides/network-concepts',
    text: 'SCU and SCP for C-ECHO, C-STORE, C-FIND, C-MOVE, C-GET and the N-services, over TLS, every PDU loggable.',
  },
  {
    n: '4',
    title: 'DICOMweb',
    href: '/docs/guides/dicomweb-client',
    text: 'A client and a server for QIDO-RS, WADO-RS and STOW-RS: metadata, frames, rendered images and bulk data.',
  },
  {
    n: '5',
    title: 'De-identification',
    href: '/docs/guides/deidentification',
    text: 'PS3.15 Annex E profiles and options, and text burned into the pixels blacked out, compressed images included.',
  },
  {
    n: '6',
    title: 'Validation',
    href: '/docs/guides/validation',
    text: 'An instance checked against what its SOP class requires: modules, attribute types and conditions, enumerated values.',
  },
];

const architecture = `flowchart LR
  F[("Files<br/>.dcm · DICOMDIR")] -->|filereader| D["dataset.Dataset"]
  D -->|filewriter| F
  D <-->|"compress"| P["Frames and<br/>rendered images"]
  D --> A["anonymize<br/>validate · sr"]
  N["network<br/>SCU · SCP"] <--> D
  W["dicomweb<br/>QIDO · WADO · STOW"] <--> D
  N <--> S[("dcmstore")]
  W <--> S
  R(["Remote PACS<br/>and modalities"]) <-->|"DIMSE · TLS"| N
  H(["Viewers and<br/>web services"]) <-->|HTTPS| W
  classDef core fill:#f3e9e6,stroke:#c8201a,stroke-width:2px,color:#141414
  class D core`;

export default function HomePage() {
  return (
    <main className="sheet-ground flex flex-1 flex-col px-3 py-6 sm:px-6">
      <script type="application/ld+json" dangerouslySetInnerHTML={{ __html: JSON.stringify(jsonLd) }} />
      <div className="sheet-label mx-auto mb-3 flex w-full max-w-6xl justify-between">
        <span>GO-DICOM(3)</span>
        <span className="hidden sm:inline">Library Manual · Sheet 1 of 1</span>
        <span>GO-DICOM(3)</span>
      </div>

      <div className="sheet mx-auto w-full max-w-6xl">
        {/* The title block. */}
        <section className="overflow-hidden border-b-2 rule px-5 pt-10 pb-8 sm:px-10">
          <h1 className="wordmark" aria-label="go-dicom">
            <span className="solid block" aria-hidden>
              go-dicom
            </span>
            <span className="cut" aria-hidden>
              go-dicom
            </span>
            <span className="section-line" aria-hidden />
          </h1>
          <div className="mt-8 flex flex-col justify-between gap-6 md:flex-row md:items-end">
            <p className="max-w-2xl text-2xl leading-snug font-semibold sm:text-3xl" style={{ fontStretch: '108%' }}>
              DICOM in pure Go,{' '}
              <span className="underline decoration-[var(--red)] decoration-2 underline-offset-4">
                from the first byte to the network.
              </span>
            </p>
            <div className="flex max-w-xs flex-col gap-3 md:items-end">
              <a href="https://go.dev" className="inline-flex items-center gap-2 border-2 rule bg-[var(--sheet)] px-3 py-1.5 font-mono text-sm font-medium" title="Written in Go">
                <GoLogo className="h-6 w-auto" />
                100% Go · no CGO
              </a>
            <p className="text-sm text-[var(--ink-2)] md:text-right">
              One static binary. Section line <b className="text-[var(--red)]">A–A</b>: the file above, the
              wire below.
            </p>
            </div>
          </div>
        </section>

        {/* Start here, and the contents. */}
        <section className="grid md:grid-cols-2">
          <div className="min-w-0 border-b-2 rule p-5 sm:p-10 md:border-r-2 md:border-b-0">
            <div className="mb-6 flex flex-wrap gap-3">
              <Link href="/docs/getting-started" className="btn btn-red text-lg">
                Get started <ArrowRight className="size-4" />
              </Link>
              <a href="https://pkg.go.dev/github.com/amrshadid/go-dicom" className="btn text-lg">
                API reference
              </a>
            </div>
            <h2 className="mb-3 text-lg font-bold">Install</h2>
            <InstallTabs />
          </div>
          <div className="p-5 sm:p-10">
            <h2 className="mb-3 border-b-2 rule pb-2 text-lg font-bold">Contents</h2>
            <ul className="space-y-3">
              {contents.map(({ title, href, note }) => (
                <li key={title}>
                  <Link href={href} className="leader group">
                    <span className="text-lg font-semibold group-hover:text-[var(--red)]">{title}</span>
                    <span className="text-sm text-[var(--ink-2)]">{note}</span>
                  </Link>
                </li>
              ))}
            </ul>
            <p className="mt-6 text-sm text-[var(--ink-2)]">
              The Go counterpart of pydicom and pynetdicom, with a command line for the jobs people use dcmtk for.
            </p>
          </div>
        </section>

        {/* What it covers. */}
        <section className="border-t-2 rule">
          <div className="sheet-label border-b-2 rule px-5 py-3 sm:px-10">What it covers</div>
          <div className="grid sm:grid-cols-2 lg:grid-cols-3">
            {features.map(({ n, title, href, text }, i) => (
              <Link
                key={title}
                href={href}
                className={`card-link group block border-b-2 rule p-5 sm:p-8 ${i % 3 !== 2 ? 'lg:border-r-2' : 'lg:border-r-0'} ${i % 2 === 0 ? 'sm:border-r-2' : ''}`}
              >
                <p className="sheet-label mb-2">§ {n}</p>
                <h3 className="mb-2 flex items-center gap-2 text-xl font-bold" style={{ fontStretch: '110%' }}>
                  {title}
                  <ArrowRight className="size-4 text-[var(--red)] opacity-0 transition-opacity group-hover:opacity-100" />
                </h3>
                <p className="text-sm text-[var(--ink-2)]">{text}</p>
              </Link>
            ))}
          </div>
        </section>

        {/* How it fits together. */}
        <section className="p-5 sm:p-10">
          <h2 className="mb-2 text-2xl font-bold">How it fits together</h2>
          <p className="mb-6 max-w-2xl text-[var(--ink-2)]">
            Everything meets in the data set. Files are read into it and written from it, pixel data is decoded and
            encoded through it, and the DIMSE and DICOMweb services send and receive it.
          </p>
          <div className="hatch border-2 rule p-1.5 sm:p-6">
            <div className="border-2 rule bg-[var(--sheet)] px-1.5 pb-4 sm:px-3">
              <Mermaid chart={architecture} />
            </div>
          </div>
          <div className="mt-3 flex flex-col justify-between gap-2 text-sm text-[var(--ink-2)] sm:flex-row">
            <p>Fig. 1. The packages around the data set. Red: where everything meets.</p>
            <Link
              href="/docs/packages"
              className="font-semibold text-[var(--ink)] underline decoration-[var(--red)] decoration-2 underline-offset-4"
            >
              Every package →
            </Link>
          </div>
        </section>

        {/* Built with go-dicom. */}
        <section className="border-t-2 rule">
          <div className="sheet-label border-b-2 rule px-5 py-3 sm:px-10">Built with go-dicom</div>
          <div className="grid md:grid-cols-[1.4fr_1fr]">
            <div className="min-w-0 border-b-2 rule p-5 sm:p-10 md:border-r-2 md:border-b-0">
              <p className="sheet-label mb-2">Use case · medical imaging archive</p>
              <h3 className="mb-3 text-3xl font-bold" style={{ fontStretch: '115%' }}>
                NoPACs
              </h3>
              <p className="mb-4 max-w-xl text-[var(--ink-2)]">
                An imaging archive in one Go module: it receives DICOM from scanners and PACS, de-identifies it by
                profile, archives each study to a directory or S3 with checksums, and serves it back over DIMSE and
                DICOMweb, as a core that research and clinical platforms are built on.
              </p>
              <ul className="mb-6 space-y-1.5 text-sm">
                {[
                  ['network', 'C-STORE, C-FIND, C-MOVE, C-GET, worklist, MPPS'],
                  ['dicomweb', 'QIDO-RS, WADO-RS, STOW-RS'],
                  ['anonymize', 'de-identification profiles'],
                  ['dataset · filereader', 'every header it reads and indexes'],
                ].map(([pkg, what]) => (
                  <li key={pkg} className="leader">
                    <code className="font-mono text-[0.8125rem] font-medium">{pkg}</code>
                    <span className="text-[var(--ink-2)]">{what}</span>
                  </li>
                ))}
              </ul>
              <div className="flex flex-wrap gap-3">
                <Link href="/docs/built-with" className="btn">
                  How it uses go-dicom <ArrowRight className="size-4" />
                </Link>
                <a href="https://github.com/amrshadid/nopacs" className="btn">
                  github.com/amrshadid/nopacs
                </a>
              </div>
            </div>
            <div className="hatch flex flex-col justify-between gap-6 p-5 sm:p-10">
              <div className="border-2 rule bg-[var(--sheet)] p-4 text-sm">
                <p className="sheet-label mb-2 text-[var(--red)]">Notice</p>
                <p className="text-[var(--ink-2)]">
                  NoPACs is in early development with no release yet, and is not a cleared medical device. Send it
                  only synthetic or public test data until you have checked a profile.
                </p>
              </div>
              <div className="border-2 rule bg-[var(--sheet)] p-4 text-sm">
                <p className="mb-1 font-semibold">Built something on go-dicom?</p>
                <p className="text-[var(--ink-2)]">
                  Share it in{' '}
                  <a
                    href="https://github.com/amrshadid/go-dicom/discussions"
                    className="underline decoration-[var(--red)] decoration-2 underline-offset-2"
                  >
                    Discussions
                  </a>{' '}
                  and it can be listed here.
                </p>
              </div>
            </div>
          </div>
        </section>

        {/* Open to contributors. */}
        <section className="border-t-2 rule p-5 sm:p-10">
          <h2 className="mb-2 text-2xl font-bold">Open to contributors</h2>
          <p className="mb-6 max-w-2xl text-[var(--ink-2)]">
            Bug reports, feature requests, fixes, tests and documentation are all welcome. Each kind of report has its
            place:
          </p>
          <div className="grid gap-0 border-2 rule sm:grid-cols-2 lg:grid-cols-4">
            {[
              {
                label: 'A bug',
                href: 'https://github.com/amrshadid/go-dicom/issues/new?template=bug_report.md',
                go: 'Open a bug report',
              },
              {
                label: 'A feature',
                href: 'https://github.com/amrshadid/go-dicom/issues/new?template=feature_request.md',
                go: 'Request a feature',
              },
              {
                label: 'A question',
                href: 'https://github.com/amrshadid/go-dicom/discussions',
                go: 'Start a discussion',
              },
              {
                label: 'A vulnerability',
                href: 'https://github.com/amrshadid/go-dicom/security/advisories/new',
                go: 'Report it privately',
                red: true,
              },
            ].map(({ label, href, go, red }, i) => (
              <a
                key={label}
                href={href}
                className={`card-link group block p-5 ${i > 0 ? 'border-t-2 sm:border-t-0' : ''} ${i % 2 === 1 ? 'sm:border-l-2' : ''} ${i > 1 ? 'sm:border-t-2 lg:border-t-0' : ''} ${i === 2 ? 'lg:border-l-2' : ''} rule`}
              >
                <p className={`sheet-label mb-2 ${red ? 'text-[var(--red)]' : ''}`}>{label}</p>
                <p className="flex items-center gap-1.5 font-semibold">
                  {go} <ArrowRight className="size-4 transition-transform group-hover:translate-x-0.5" />
                </p>
              </a>
            ))}
          </div>
          <p className="mt-4 text-sm text-[var(--ink-2)]">
            Never include real patient data in a report. Code changes go in a pull request against{' '}
            <code className="font-mono">develop</code>;{' '}
            <Link href="/docs/contributing" className="font-semibold text-[var(--ink)] underline decoration-[var(--red)] decoration-2 underline-offset-4">
              how to contribute →
            </Link>
          </p>
        </section>
      </div>

      <div className="sheet-label mx-auto mt-3 flex w-full max-w-6xl justify-between">
        <span>MIT License</span>
        <a href="https://github.com/amrshadid/go-dicom" className="hover:text-[var(--red)]">
          github.com/amrshadid/go-dicom
        </a>
      </div>
    </main>
  );
}
