# go-dicom documentation site

The site at <https://amrshadid.github.io/go-dicom/>, built with
[Fumadocs](https://fumadocs.dev) on Next.js as a static export.

The pages are the guides in [`../docs`](../docs): `scripts/sync-docs.mjs`
copies them into `content/docs/` before every build, so edit them there, not
here. `content/docs/` is generated and not committed.

```bash
npm ci
npm run dev        # http://localhost:3000, served at the root
NEXT_PUBLIC_BASE_PATH=/go-dicom npm run build   # what GitHub Pages serves, in out/
```

Node 22.18 or later is needed. `.github/workflows/docs-site.yml` builds the
site for a pull request that touches it or the guides, and publishes it on
a push to `main`.
