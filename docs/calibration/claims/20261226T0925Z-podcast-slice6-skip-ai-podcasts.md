---
id: 20261226T0925Z-podcast-slice6-skip-ai-podcasts
recorded: 2026-12-26T09:25Z
who: podcast slice 6 implementation sub-agent (Gemini Helium)
kind: correctness
p: 0.90
settle_by: 2026-12-29T09:25Z
evidence_source: staging/node-b podcast worker logs, PUT /api/platform/operator/podcasts/feeds/listed operator pass, and GET /api/platform/podcast-clips?limit=300 over the first 24 hours after Slice 6 deploys
status: open
---
In the first 24 hours after Podcast Slice 6 deploys and the post-deploy operator `listed: false` pass runs for the 83 removed AI-generated feeds:
1. `GET /api/platform/podcast-clips?limit=300` returns zero clips from any of the 83 removed AI-generated feed URLs (including `feeds.morningcrew.net/latin-america-crew.xml` and `feeds.morningcrew.net/breaking-news-crew.xml`);
2. human-hosted shows about AI (`TWIML`, `NVIDIA AI`, `Super Data Science`, `ThursdAI`, `Hard Fork`, `Latent Space`, `Practical AI`, `Cognitive Revolution`, `No Priors`, `Eye on AI`, `Lex Fridman`, `Dwarkesh`) remain listed and are never logged with `skipping ai-generated podcast feed`.

False if any removed AI feed still appears in top-300 public clips after the operator pass and deploy, or if any listed human-hosted show about AI is auto-unlisted; lapsed if Slice 6 does not deploy by the settle time.
