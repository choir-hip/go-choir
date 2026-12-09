# The owner's direction: the post-training research program (2026-12-08)

Standing: governing | kind: wanted | settled-by: the owner's verdict on the research report docs/research/posttraining-landscape-2026-12-08.md and on the decisions of the goal file draft docs/definitions/choir-posttraining-program-2026-12-08.md

The owner's words of 2026-12-08 (about 23:50Z) that start the program, whole
and unedited, then the lead's reading. The words are the authority; a reading
is the lead's and may be wrong.

## The words

> also, starting a new research program: fine tuning using tinker. thinking machines tinker api has a free tier. we have fine tuning to do. we will be fine tuning on our yaegi rlm harness, and on all of the graph learning that we do. and on writing style. i would like to be able to sell the service of tuning a model for a specific user, learning their style and generally learning a corpus (eg an org's knowledge). this is something id like to serve in february. we should look to start training probably in late dec to jan. for now we need to research the whole posttraining space, now that it is becoming financially accessible to me, and for me to provide. note that we dont yet have a good inference solution even after we do some posttraining with tinker on inkling-2-mini. but i expect this problem to be resolved by feb. we will ofc gain our own compute to train and serve from, and we will be focusing on small models (eg style transfer should be doable in a small model) that runs on device
>
> like, think, the autoradio desk running on a user's iphone. we should be able to posttrain this model to tune it so its good at writing code to script the autoradio on-device. probably in 2gb ram by february.
>
> and we can then ofcourse personalize the on-device models. and note that while cloud deployments usually have an economy-of-scale, personalized models reduces this advantage over edge deployments. if we can get style-guided models running on-device, we solve an inference challenge (running unique model per user)

## The lead's reading

- **A research program starts now; training starts in late December or
  January; a service is served in February.** Until training starts the work
  is reading and planning: no account, no key, no upload, no spending.
- **Three things to tune on:** the desk cell (the owner's "yaegi rlm harness":
  a desk's model writes a short Go program that a Yaegi interpreter runs,
  `internal/agentcore/rlm_reduce.go`, `internal/yaegikernel/`); the graph
  learning (forecasts and their scores, attribution, the dependability of
  sources, entities and claims,
  [learning-paper-edition-radio-2026-12-08.md](learning-paper-edition-radio-2026-12-08.md));
  and writing style.
- **A service to sell:** tuning a model for one user (their style) and for a
  corpus (an organisation's knowledge).
- **Tinker (Thinking Machines) is the named first tool, and its free tier is
  the reason it is affordable now.** The owner names a base model,
  "inkling-2-mini"; what that is, and whether it exists under that name, is a
  research question, not something to assume.
- **Inference is the known gap:** "we dont yet have a good inference solution
  even after we do some posttraining with tinker". The owner expects it
  resolved by February, by our own compute and by small models on the device.
- **The target on the phone:** the Autoradio desk running on the user's
  iPhone, tuned to write code that scripts Autoradio on the device, in about
  2 GB of memory by February; then personalised per user.
- **The edge argument:** the cloud's economy of scale is weaker when every
  user has their own model, so a style-tuned model on the device answers the
  problem of serving one unique model per user. The report tests this against
  numbers; it is the owner's argument, not a finding.

What the research found, the recommendation and the questions it could not
settle are in the report; this file holds only the words and their reading.
