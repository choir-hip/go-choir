# Image Corpus has generated no images live: the gateway has no image model (2026-12-20)

Status: fixed-and-proved (2026-12-21: RED fix landed at `7a8b55388`, Main CI `50747615662`, proved live on Node B 2026-12-21T07:17Z with `chatgpt/gpt-6-luna` generating `img-90730fbb296f8d326e3a9bd81ec676ec3d37fbafd6763ed60b431f051fe7a03f` `1536x1024` `status=ready` and 0 duplicate `distribution_draft` attachments; claim `20261221T0630Z-image-corpus-gpt6-luna-live` settled true). Mutation class of this record: green (docs). Found while
advancing the campaign; read-only measurement, nothing was changed. The code
for K16 landed (`e026a36ac`, `2f82f7bbe`, `bc315984b`); the live pipeline has
produced nothing.

## Problem

Every Image Corpus generation attempt on staging fails, so no story, segment
or distribution draft has artwork, and the take/distribution desk has
published nothing.

## Evidence

Read-only on Node B, 2026-12-20, in the `graph` database and
`journalctl -u go-choir-corpusd`:

| table | measured |
| --- | --- |
| `image_attachments` | 443 `failed` (`error = "image generation unavailable"`), 0 `ready` |
| `image_corpus_items` | 0 |
| `vec_image_corpus` | 0 |
| `distribution_drafts` | 199 `pending_approval`, 0 `published` |
| `distribution_takes` | 0 |

Cause in code:

- `cmd/gateway/main.go:92` wires `OpenRouterImageProvider` only when
  `GATEWAY_IMAGE_MODEL` is set in the `go-choir-gateway` environment. With it
  unset the gateway starts with no image provider.
- `GATEWAY_IMAGE_MODEL` is set nowhere in the repository (`nix/choir-home.nix`
  and the deploy scripts do not mention it) and not on Node B.
- corpusd calls `HostImageGenerationPath` through `imageGateway.generate`
  (`internal/platform/image_corpus_gateway.go`); any non-200 answer maps to
  `errImageGatewayUnavailable` (`image_corpus_gateway.go:53`), which
  `internal/platform/image_corpus.go` records as the attachment error
  `image generation unavailable`.

The 199 pending drafts are a separate gate: `2f82f7bbe` makes publishing an
owner act on the tape, and no `DISTRIBUTION_*` channel credentials are
installed, so they would stay pending even with images.

## Belief

High confidence that the unset `GATEWAY_IMAGE_MODEL` is the whole reason for
0 `ready` rows: the failure string is the one the code writes for a non-200
gateway answer, and the provider is wired only behind the unset variable. I
did not read the gateway's response on the failing calls, so that link is
inferred from the code, not observed. The 443 failures are probably the same
refusal repeated rather than 443 distinct faults (not checked row by row).
Setting the variable is a host configuration change (and an
OpenRouter key and model choice that spend the owner's money), so it waits for
the owner; it is not a code fix.

## Remaining error

Not read: which OpenRouter image model the owner wants and its price; whether
the gateway's OpenRouter key is the one the code expects
(`NewOpenRouterImageProviderFromEnv`); whether any of the 443 failed rows
should be retried or aged out once an image model is set; whether the paid
budget (`internal/gateway/paid_budget.go`) covers image calls. No image has
ever been generated live, so the rights-clean corpus, the vector reuse path
and the Seam 2 artwork fields are proved by tests only.
