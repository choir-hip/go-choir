# Exact 3 reader loses cited sources

Seven pinned public resolve responses in the December 28 front comparison
contained external references. The clean reader labels its own permalink
SOURCE and never renders the references. Readers cannot inspect the
publisher evidence or compare two apparently identical stories.

Require article identity before showing any sources. Preserve citation order,
derive host labels from the actual destination, avoid duplicate links, and
refuse unsafe or credential-bearing URLs. Missing references must leave the
article readable. Test against the browser's actual href and target. No
change to the public API, production routing or article body.

Review found that reference order follows source entities, while
PublicationReference.CitationNumbers gives the actual reading order.
Filtering internal stories before numbering can shift every later citation.
Preserve gaps, combine numbers on duplicate pages and never invent a number
for a source without one. The seven observed versions are the positions in
docs/evidence/front-new-pairs-20261228.md, pinned reference check.
