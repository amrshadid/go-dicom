import { Archivo, IBM_Plex_Mono, IBM_Plex_Sans } from 'next/font/google';
import type { Metadata, Viewport } from 'next';
import { Provider } from '@/components/provider';
import { siteDescription, siteOrigin, siteUrl } from '@/lib/shared';
import './global.css';
import { PrereleaseBanner } from '@/components/prerelease-banner';

// The faces of shadid.dev and its games: Archivo (with its width axis, for
// the wide headings) and IBM Plex Mono for labels and code. Running text is
// IBM Plex Sans: Archivo is a display face and tires the eye in paragraphs.
const archivo = Archivo({
  subsets: ['latin'],
  axes: ['wdth'],
  variable: '--font-archivo',
});

const plexSans = IBM_Plex_Sans({
  subsets: ['latin'],
  weight: ['400', '500', '600', '700'],
  style: ['normal', 'italic'],
  variable: '--font-plex-sans',
});

const plexMono = IBM_Plex_Mono({
  subsets: ['latin'],
  weight: ['400', '500', '600'],
  variable: '--font-plex-mono',
});

export const metadata: Metadata = {
  metadataBase: new URL(siteOrigin),
  title: {
    default: 'go-dicom: DICOM in pure Go, from the first byte to the network',
    template: '%s · go-dicom',
  },
  description: siteDescription,
  applicationName: 'go-dicom',
  keywords: [
    'DICOM',
    'Go',
    'Golang',
    'DICOM library',
    'medical imaging',
    'PACS',
    'DICOMweb',
    'DIMSE',
    'C-STORE',
    'C-FIND',
    'C-MOVE',
    'JPEG 2000',
    'HTJ2K',
    'JPEG XL',
    'de-identification',
    'anonymize DICOM',
    'pydicom alternative',
    'dcmtk alternative',
  ],
  authors: [{ name: 'go-dicom contributors', url: 'https://github.com/amrshadid/go-dicom' }],
  alternates: { canonical: `${siteUrl}/` },
  openGraph: {
    type: 'website',
    siteName: 'go-dicom',
    url: `${siteUrl}/`,
    title: 'go-dicom: DICOM in pure Go',
    description: siteDescription,
    images: [{ url: `${siteUrl}/og.png`, width: 1200, height: 630, alt: 'go-dicom: DICOM in pure Go' }],
  },
  twitter: {
    card: 'summary_large_image',
    title: 'go-dicom: DICOM in pure Go',
    description: siteDescription,
    images: [`${siteUrl}/og.png`],
  },
  robots: { index: true, follow: true },
};

export const viewport: Viewport = {
  themeColor: [
    { media: '(prefers-color-scheme: light)', color: '#fafaf7' },
    { media: '(prefers-color-scheme: dark)', color: '#1c1e1d' },
  ],
};

export default function Layout({ children }: LayoutProps<'/'>) {
  return (
    <html lang="en" className={`${archivo.variable} ${plexSans.variable} ${plexMono.variable}`} suppressHydrationWarning>
      <body className="flex flex-col min-h-screen">
        <Provider>
          <PrereleaseBanner />
          {children}
        </Provider>
      </body>
    </html>
  );
}
