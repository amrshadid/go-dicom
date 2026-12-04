import { createMDX } from 'fumadocs-mdx/next';

const withMDX = createMDX();

// The site is published at the root of go-dicom.shadid.dev. Set
// NEXT_PUBLIC_BASE_PATH only to serve a build under a path (a local preview).
const basePath = process.env.NEXT_PUBLIC_BASE_PATH ?? '';

/** @type {import('next').NextConfig} */
const config = {
  output: 'export',
  basePath,
  trailingSlash: true,
  images: { unoptimized: true },
  reactStrictMode: true,
};

export default withMDX(config);
