import type { MetadataRoute } from 'next';
import { source } from '@/lib/source';
import { siteUrl } from '@/lib/shared';

export const dynamic = 'force-static';

// Every page of the site, for search engines.
export default function sitemap(): MetadataRoute.Sitemap {
  return [
    { url: `${siteUrl}/`, changeFrequency: 'weekly', priority: 1 },
    ...source.getPages().map((page) => ({
      url: `${siteUrl}${page.url}/`,
      changeFrequency: 'weekly' as const,
      priority: page.url === '/docs' || page.url === '/docs/getting-started' ? 0.9 : 0.7,
    })),
  ];
}
