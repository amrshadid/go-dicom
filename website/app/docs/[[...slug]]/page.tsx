import { source } from '@/lib/source';
import {
  DocsBody,
  DocsDescription,
  DocsPage,
  DocsTitle,
  MarkdownCopyButton,
  ViewOptionsPopover,
} from 'fumadocs-ui/layouts/docs/page';
import { notFound } from 'next/navigation';
import { getMDXComponents } from '@/components/mdx';
import type { Metadata } from 'next';
import { createRelativeLink } from 'fumadocs-ui/mdx';
import { basePath, gitConfig, siteUrl } from '@/lib/shared';

export default async function Page(props: PageProps<'/docs/[[...slug]]'>) {
  const params = await props.params;
  const page = source.getPage(params.slug);
  if (!page) notFound();

  const MDX = page.data.body;
  const markdownUrl = `${basePath}/llms.mdx${page.url}.md`;
  // Where the page comes from in the repository: docs/ for most pages; the
  // conformance statement and the generated indexes have other sources.
  const sourcePath =
    {
      'reference/conformance.md': 'CONFORMANCE.md',
      'cli/index.md': 'website/scripts/gen-reference.mjs',
      'packages/index.md': 'website/scripts/gen-reference.mjs',
    }[page.path] ?? `docs/${page.path}`;

  // Structured data for search engines: the page as a technical article, and
  // where it sits in the docs.
  const url = `${siteUrl}${page.url}/`;
  const summary = page.data.description ?? page.data.summary;
  const crumbs = [{ name: 'Docs', url: `${siteUrl}/docs/` }];
  for (let i = 1; i < page.slugs.length; i++) {
    const parent = source.getPage(page.slugs.slice(0, i));
    if (parent) crumbs.push({ name: parent.data.title, url: `${siteUrl}${parent.url}/` });
  }
  if (page.slugs.length > 0) crumbs.push({ name: page.data.title, url });
  const jsonLd = {
    '@context': 'https://schema.org',
    '@graph': [
      {
        '@type': 'TechArticle',
        headline: page.data.title,
        description: summary,
        url,
        inLanguage: 'en',
        isPartOf: { '@type': 'WebSite', name: 'go-dicom', url: `${siteUrl}/` },
        about: { '@type': 'SoftwareSourceCode', name: 'go-dicom', codeRepository: `https://github.com/${gitConfig.user}/${gitConfig.repo}` },
      },
      {
        '@type': 'BreadcrumbList',
        itemListElement: crumbs.map((c, i) => ({ '@type': 'ListItem', position: i + 1, name: c.name, item: c.url })),
      },
    ],
  };

  return (
    <DocsPage
      toc={page.data.toc}
      full={page.data.full}
      // A still marker on the one section being read (the top one in view, or
      // the one a search or a link jumped to), not a sliding thumb.
      tableOfContent={{ single: true, list: { thumbBox: false } }}
      tableOfContentPopover={{ list: { thumbBox: false } }}
    >
      <script type="application/ld+json" dangerouslySetInnerHTML={{ __html: JSON.stringify(jsonLd) }} />
      <DocsTitle>{page.data.title}</DocsTitle>
      <DocsDescription className="mb-0">{page.data.description}</DocsDescription>
      <div className="flex flex-row gap-2 items-center border-b pb-6">
        <MarkdownCopyButton markdownUrl={markdownUrl} />
        <ViewOptionsPopover
          markdownUrl={markdownUrl}
          githubUrl={`https://github.com/${gitConfig.user}/${gitConfig.repo}/blob/${gitConfig.branch}/${encodeURI(sourcePath)}`}
        />
      </div>
      <DocsBody>
        <MDX
          components={getMDXComponents({
            // this allows you to link to other pages with relative file paths
            a: createRelativeLink(source, page),
          })}
        />
      </DocsBody>
    </DocsPage>
  );
}

export async function generateStaticParams() {
  return source.generateParams();
}

export async function generateMetadata(props: PageProps<'/docs/[[...slug]]'>): Promise<Metadata> {
  const params = await props.params;
  const page = source.getPage(params.slug);
  if (!page) notFound();

  const url = `${siteUrl}${page.url}/`;
  const summary = page.data.description ?? page.data.summary;
  return {
    title: page.data.title,
    description: summary,
    // The canonical page, and its Markdown copy for AI readers.
    alternates: { canonical: url, types: { 'text/markdown': `${siteUrl}/llms.mdx${page.url}.md` } },
    openGraph: {
      type: 'article',
      url,
      title: `${page.data.title} · go-dicom`,
      description: summary,
      siteName: 'go-dicom',
      images: [{ url: `${siteUrl}/og.png`, width: 1200, height: 630 }],
    },
    twitter: { card: 'summary_large_image', title: `${page.data.title} · go-dicom`, description: summary },
  };
}
