import type { BaseLayoutProps } from 'fumadocs-ui/layouts/shared';
import { BookOpen, Package, SquareTerminal } from 'lucide-react';
import { appName, basePath, gitConfig } from './shared';

export function baseOptions(): BaseLayoutProps {
  return {
    nav: {
      title: (
        <span className="inline-flex items-center gap-2 font-mono text-sm font-semibold tracking-wide uppercase">
          {/* eslint-disable-next-line @next/next/no-img-element */}
          <img src={`${basePath}/logo.svg`} alt="" width={22} height={22} />
          {appName}(3)
        </span>
      ),
    },
    links: [
      { text: 'Guides', url: '/docs', icon: <BookOpen />, active: 'none' },
      { text: 'Command line', url: '/docs/cli', icon: <SquareTerminal />, active: 'nested-url' },
      { text: 'Packages', url: '/docs/packages', icon: <Package />, active: 'nested-url' },
    ],
    githubUrl: `https://github.com/${gitConfig.user}/${gitConfig.repo}`,
  };
}
