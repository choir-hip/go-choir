import {verifiedRevision} from './publication-route'

// Validate the edition once, independently of the changing programme index.
// Live rows omit revision_id. Mirror platform.publicationVersionID.
export function readableRows(rows: {
  route: {bare: string, permalink: string}, latest_revision: number,
  publication_id?: string | null, revision_id?: string | null
}[]): string[] {
  return rows.map(row => {
    if (!row?.route) return ''
    const pin = verifiedRevision(row.route.bare, row.route.permalink, row.latest_revision)
    return pin > 0 && !!row.publication_id &&
      (row.revision_id == null || row.revision_id === row.publication_id + '-v' + pin)
      ? row.route.permalink : ''
  })
}
