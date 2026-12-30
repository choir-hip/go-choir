export const publicationRoute = /^\/pub\/texture\/[\p{L}\p{N}_-]+$/u;

// A front row is readable only if all three publication fields agree.
export function verifiedRevision(bare: string, permalink: string, revision: number): number {
  return Number.isSafeInteger(revision) && revision > 0 && publicationRoute.test(bare)
    && permalink === bare + '/v' + revision ? revision : 0;
}

// Match the public producer's versionPermalink for a single canonical slug.
export function revisionLink(bare: string, permalink: string, revision: number): string {
  if (!verifiedRevision(bare, permalink, revision)) return '';
  return 'https://choir.news' + permalink;
}

export function previousRevision(bare: string, permalink: string, revision: number,
  nav?: {revision: number, prev: number} | null): string {
  if (!nav || nav.revision !== revision || nav.prev >= revision ||
      !revisionLink(bare, permalink, revision)) return '';
  return revisionLink(bare, bare + '/v' + nav.prev, nav.prev);
}
