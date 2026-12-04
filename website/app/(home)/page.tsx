import Link from 'next/link';

const features = [
  {
    title: 'Files',
    text: 'Read and write every transfer syntax, with every element’s byte offsets. Decode and encode RLE, JPEG, JPEG-LS, JPEG 2000, HTJ2K and JPEG XL in pure Go.',
  },
  {
    title: 'Networking',
    text: 'SCU and SCP for C-ECHO, C-STORE, C-FIND, C-MOVE, C-GET and the N-services, over TLS, with every PDU of an association logged as JSON lines.',
  },
  {
    title: 'DICOMweb',
    text: 'A client and a server for QIDO-RS, WADO-RS and STOW-RS: metadata, frames, rendered images, thumbnails and bulk data.',
  },
  {
    title: 'De-identification',
    text: 'PS3.15 Annex E profiles, and text burned into the pixels blacked out, compressed images included.',
  },
  {
    title: 'Validation',
    text: 'An instance checked against what its SOP class requires: modules, attribute types and their conditions, enumerated values, functional groups.',
  },
  {
    title: 'One static binary',
    text: '32 commands, from show and validate to storescu and qrscp. No CGO, nothing to install alongside it.',
  },
];

export default function HomePage() {
  return (
    <main className="flex flex-col flex-1 items-center px-6 py-16">
      <div className="w-full max-w-4xl">
        <h1 className="text-4xl font-bold tracking-tight mb-4">go-dicom</h1>
        <p className="text-lg text-fd-muted-foreground mb-8 max-w-2xl">
          A Go library and command line for reading, writing, rendering and networking DICOM data.
          The Go counterpart of pydicom and pynetdicom, with the jobs people use dcmtk for.
        </p>
        <div className="flex flex-wrap gap-3 mb-10">
          <Link
            href="/docs"
            className="rounded-lg bg-fd-primary px-4 py-2 font-medium text-fd-primary-foreground"
          >
            Read the guides
          </Link>
          <a
            href="https://pkg.go.dev/github.com/amrshadid/go-dicom"
            className="rounded-lg border px-4 py-2 font-medium"
          >
            API reference
          </a>
          <a
            href="https://github.com/amrshadid/go-dicom"
            className="rounded-lg border px-4 py-2 font-medium"
          >
            GitHub
          </a>
        </div>
        <div className="grid gap-4 mb-12 sm:grid-cols-2">
          <div className="rounded-lg border bg-fd-card p-4">
            <p className="text-sm font-medium mb-2">As a library</p>
            <pre className="text-sm overflow-x-auto">
              <code>go get github.com/amrshadid/go-dicom</code>
            </pre>
          </div>
          <div className="rounded-lg border bg-fd-card p-4">
            <p className="text-sm font-medium mb-2">As a command line</p>
            <pre className="text-sm overflow-x-auto">
              <code>curl -fsSL https://raw.githubusercontent.com/amrshadid/go-dicom/main/install.sh | sh</code>
            </pre>
          </div>
        </div>
        <div className="grid gap-4 sm:grid-cols-2 lg:grid-cols-3">
          {features.map((f) => (
            <div key={f.title} className="rounded-lg border p-4">
              <h2 className="font-semibold mb-1">{f.title}</h2>
              <p className="text-sm text-fd-muted-foreground">{f.text}</p>
            </div>
          ))}
        </div>
      </div>
    </main>
  );
}
