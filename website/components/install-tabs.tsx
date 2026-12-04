'use client';
// How to install, a tab per platform. The visitor's own platform is chosen
// on load; the others are a click away.
import { useEffect, useState } from 'react';
import { GoLogo } from '@/components/go-logo';

const releases = 'https://github.com/amrshadid/go-dicom/releases/latest';
const script = 'curl -fsSL https://raw.githubusercontent.com/amrshadid/go-dicom/main/install.sh | sh';

type Platform = 'macos' | 'linux' | 'windows' | 'go';

const tabs: { id: Platform; label: string }[] = [
  { id: 'macos', label: 'macOS' },
  { id: 'linux', label: 'Linux' },
  { id: 'windows', label: 'Windows' },
  { id: 'go', label: 'Go' },
];

function Code({ children }: { children: string }) {
  return (
    <pre className="border-2 rule bg-[var(--ground)] overflow-x-auto p-3 font-mono text-[0.8125rem] leading-relaxed whitespace-pre">
      {children}
    </pre>
  );
}

function Builds({ files }: { files: [string, string][] }) {
  return (
    <ul className="mt-3 space-y-1 text-sm">
      {files.map(([what, file]) => (
        <li key={file} className="leader">
          <span>{what}</span>
          <code className="font-mono text-xs text-[var(--ink-2)]">{file}</code>
        </li>
      ))}
    </ul>
  );
}

function Panel({ id }: { id: Platform }) {
  switch (id) {
    case 'macos':
      return (
        <>
          <p className="mb-2 text-sm">The script picks the build, checks it against the release’s SHA256SUMS, and puts it on your PATH:</p>
          <Code>{script}</Code>
          <Builds
            files={[
              ['Apple Silicon (M1 and later)', 'go-dicom-macos-arm64'],
              ['Intel', 'go-dicom-macos-amd64'],
            ]}
          />
          <p className="mt-3 text-xs text-[var(--ink-2)]">
            Downloaded through a browser instead? Clear the quarantine flag: <code className="font-mono">xattr -d com.apple.quarantine go-dicom</code>
          </p>
        </>
      );
    case 'linux':
      return (
        <>
          <p className="mb-2 text-sm">The same script, in POSIX sh, so it runs in a minimal container too. Statically linked, no CGO:</p>
          <Code>{script}</Code>
          <Builds
            files={[
              ['x86-64', 'go-dicom-linux-amd64'],
              ['ARM64 (Graviton, Raspberry Pi 4/5)', 'go-dicom-linux-arm64'],
              ['x86, 32-bit', 'go-dicom-linux-386'],
            ]}
          />
          <p className="mt-3 text-xs text-[var(--ink-2)]">
            <code className="font-mono">PREFIX=/usr/local/bin sh install.sh</code> chooses where it lands;{' '}
            <code className="font-mono">sh install.sh v1.12.0</code> installs a given release.
          </p>
        </>
      );
    case 'windows':
      return (
        <>
          <p className="mb-2 text-sm">In PowerShell: download the build and the checksums, and compare them before you run it.</p>
          <Code>
            {`$r = "${releases}/download"
Invoke-WebRequest "$r/go-dicom-windows-amd64.exe" -OutFile go-dicom.exe
Invoke-WebRequest "$r/SHA256SUMS" -OutFile SHA256SUMS
(Get-FileHash go-dicom.exe -Algorithm SHA256).Hash.ToLower()
Select-String go-dicom-windows-amd64.exe SHA256SUMS`}
          </Code>
          <p className="mt-3 text-sm">
            The two hashes must match. Then move <code className="font-mono">go-dicom.exe</code> to a folder on your PATH.
          </p>
          <Builds files={[['x86-64', 'go-dicom-windows-amd64.exe']]} />
        </>
      );
    case 'go':
      return (
        <>
          <p className="mb-2 text-sm">As a library, in a Go module (Go 1.25 or later):</p>
          <Code>go get github.com/amrshadid/go-dicom</Code>
          <p className="mt-4 mb-2 text-sm">Or build the command line from source, on any platform Go supports:</p>
          <Code>go install github.com/amrshadid/go-dicom@latest</Code>
        </>
      );
  }
}

function detect(): Platform {
  const ua = navigator.userAgent;
  if (/Windows/i.test(ua)) return 'windows';
  if (/Mac OS X|Macintosh/i.test(ua)) return 'macos';
  if (/Linux|X11/i.test(ua)) return 'linux';
  return 'macos';
}

export function InstallTabs() {
  const [active, setActive] = useState<Platform>('macos');
  useEffect(() => setActive(detect()), []);

  return (
    <div>
      <div role="tablist" aria-label="Install on" className="flex border-2 border-b-0 rule">
        {tabs.map(({ id, label }, i) => (
          <button
            key={id}
            role="tab"
            type="button"
            aria-selected={active === id}
            onClick={() => setActive(id)}
            className={`flex flex-1 items-center justify-center gap-1.5 px-2 py-2 font-mono text-xs font-medium tracking-wide uppercase ${
              i > 0 ? 'border-l-2 rule' : ''
            } ${active === id ? 'bg-[var(--ink)] text-[var(--sheet)]' : 'hover:bg-[var(--red-wash)]'}`}
          >
            {id === 'go' && <GoLogo className="h-3 w-auto" />}
            {label}
          </button>
        ))}
      </div>
      <div role="tabpanel" className="border-2 rule p-4">
        <Panel id={active} />
        <p className="mt-4 border-t-2 border-dotted pt-3 text-xs text-[var(--ink-2)]" style={{ borderColor: 'var(--ink-2)' }}>
          Every build is on the{' '}
          <a href={releases} className="underline decoration-[var(--red)] decoration-2 underline-offset-2">
            latest release
          </a>{' '}
          with its SHA256SUMS.
        </p>
      </div>
    </div>
  );
}
