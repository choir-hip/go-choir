---
date: 2026-12-19
title: Rights-cleared image corpus and Seam 2 publication artwork
class: red
---
What: Corpusd stores rights-cleared originals and JPEG derivatives by digest in Store B's image corpus. It looks for an eligible vector match at cosine 0.80 before requesting one abstract illustration per Autopaper version through the authenticated host gateway. Other public publications can reuse a match. Artwork carries attribution and an AI disclosure when generated. Front stories and resolved publication bundles have optional `image_url`, `image_alt` and `image_provenance` fields. HTML export has Open Graph, Twitter card and JSON-LD image metadata. Proxy rechecks the variant digest before setting immutable cache headers. Corpusd fails prior pending attachments at startup. The image corpus participates in GC reports.
Why: Publication readers and share cards need an identified source for artwork and reusable images with clear rights. [Autopaper media and rights research](../research/autopaper-media-and-rights-2026-10-14/README.md)
Proof: Local corpusd, gateway, proxy and publication tests. The lane CI claim is [20261219T0929Z-image-corpus-identical-query-reuses-artwork](../calibration/claims/20261219T0929Z-image-corpus-identical-query-reuses-artwork.md). Live provider generation and staging delivery await proof.
Replaced: Publication front, resolve and HTML export previously shipped without explicit editorial artwork fields.
Undo: Revert the change. The additive tables and image blobs can stay on disk. Existing publication manifests retain their original hashes.

Review findings on `d16ef478c`: Seat 1 found that the delayed vector worker left first-minute registrations unindexed and could make a lookup failure terminal. It also found that a canceled HNSW build left an invalid index. Seat 2 found that the vendor path differed from the OpenRouter Images API, inline output was not requested explicitly, and production did not configure an OpenRouter spend cap. Lane CI run `50473885091` flagged the missing guest floor package entry. The revision tests the startup window, vector repair and retry, the provider request contract, and the gateway's production budget wiring. Live generation and staging delivery remain unverified.
