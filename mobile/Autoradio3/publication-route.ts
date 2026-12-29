export const publicationRoute = /^\/pub\/texture\/[\p{L}\p{N}_-]+$/u;

// A front row is readable only if all three publication fields agree.
export function verifiedRevision(bare: string, permalink: string, revision: number): number {
  return Number.isSafeInteger(revision) && revision > 0 && publicationRoute.test(bare)
    && permalink === bare + '/v' + revision ? revision : 0;
}
