// The notice on every page while the docs describe a release not yet out.
import { Banner } from 'fumadocs-ui/components/banner';
import { prerelease } from '@/lib/shared';

export function PrereleaseBanner() {
  if (!prerelease) return null;
  return (
    <Banner height="2.5rem" className="prerelease-banner">
      <span>
        These docs describe go-dicom {prerelease.docs}, in preparation. The latest release is{' '}
        <a href="https://github.com/amrshadid/go-dicom/releases/latest">v{prerelease.latest}</a>.
      </span>
    </Banner>
  );
}
