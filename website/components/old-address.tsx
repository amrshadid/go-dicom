'use client';
// The site was first published under /go-dicom on amrshadid.github.io. An
// address that still carries that prefix goes to the same page at the root.
import { useEffect } from 'react';

export function OldAddress() {
  useEffect(() => {
    const { pathname, search, hash } = window.location;
    if (pathname === '/go-dicom' || pathname.startsWith('/go-dicom/')) {
      window.location.replace((pathname.slice('/go-dicom'.length) || '/') + search + hash);
    }
  }, []);
  return null;
}
