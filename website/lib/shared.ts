export const appName = 'go-dicom';
export const docsRoute = '/docs';

export const gitConfig = {
  user: 'amrshadid',
  repo: 'go-dicom',
  branch: 'main',
};

// A path to serve the site under, if any (see next.config.mjs). The site is
// published at the root of its own domain, so this is empty there.
export const basePath = process.env.NEXT_PUBLIC_BASE_PATH ?? '';

// Where the site is published, for canonical URLs, the sitemap and link
// previews.
export const siteOrigin = 'https://go-dicom.shadid.dev';
export const siteUrl = siteOrigin;
export const siteDescription =
  'go-dicom: DICOM in pure Go. Read, write, render, de-identify, validate and network DICOM data: every transfer syntax, JPEG 2000, HTJ2K and JPEG XL codecs, DIMSE SCU and SCP, a DICOMweb client and server, and a command line. One static binary, no CGO.';

// The docs are written for the release being prepared, ahead of it. While
// that is so, every page says which release they describe and which is out;
// when it is released, set prerelease to undefined and the notice goes.
export const prerelease: { docs: string; latest: string } | undefined = undefined;
