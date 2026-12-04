import { llms, loader } from 'fumadocs-core/source';
import { docsRoute, siteUrl } from './shared';
import { defineDocs } from 'fumadocs-mdx/macro';
import { metaSchema, pageSchema } from 'fumadocs-core/source/schema';
import { z } from 'zod';
import { applyMdxPreset } from 'fumadocs-mdx/config';
import { remarkMdxMermaid } from 'fumadocs-core/mdx-plugins/remark-mdx-mermaid';
import { remarkGithubAlerts } from './remark/github-alerts';

const docs = defineDocs({
  dir: 'content/docs',
  docs: {
    // summary: a plain-text description for search engines and link
    // previews, for a page whose lead paragraph stays in the body (it has
    // links, or is long) and so is not shown as the description.
    schema: pageSchema.extend({ summary: z.string().optional() }),
    // ```mermaid blocks become diagrams; GitHub's > [!NOTE] alerts, callouts.
    mdxOptions: applyMdxPreset({
      remarkPlugins: (defaults) => [remarkGithubAlerts, remarkMdxMermaid, ...defaults],
    }),
    postprocess: {
      includeProcessedMarkdown: true,
    },
  },
  meta: {
    schema: metaSchema,
  },
});

// See https://fumadocs.dev/docs/headless/source-api for more info
export const source = loader({
  baseUrl: docsRoute,
  source: docs.toFumadocsSource(),
  plugins: [],
});

// llms.txt and llms-full.txt, for AI tools. Links are absolute: a tool often
// fetches llms.txt on its own, with no page to resolve a relative link from.
export const docsLlms = llms(source, {
  renderPage: async (page) => `# ${page.data.title} (${siteUrl}${page.url}/)

${await page.data.getText('processed')}`,
  // link to the Markdown copy of each page, under `/llms.mdx`
  renderUrl: (item) =>
    /^\/.*\.(md|txt)$/.test(item.url) ? `${siteUrl}/llms.mdx${item.url}` : `${siteUrl}${item.url}`,
});
