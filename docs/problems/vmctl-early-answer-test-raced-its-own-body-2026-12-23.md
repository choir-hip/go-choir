# A vmctl test raced its own request body

Date: 2026-12-23. Status: fixed in the change that adds this file (yellow, test only).

**Problem.** `TestAForwardedAnswerThatStartsBeforeTheBodyEndsArrivesWhole` failed
main CI run 51493232115 on a docs commit: `answer went on "second": <nil>`, where
`first,second` was expected.

**Cause.** The test wrote `first,` from a goroutine and `second` from the test
itself once the answer began. The guest fixture answers before it reads any of
the body, so the answer can arrive before `first,` is written. A pipe does not
order two writers. When `second` went first, closing the pipe discarded
`first,`, and the guest was right to echo only `second`.

**Evidence.** 150 plain local runs passed. With the first write delayed by 200 ms
the old test failed 3 of 3 with CI's exact message, and the fixed test passed
5 of 5 under the same delay. The forward itself was not at fault.

**Fix.** The second write waits for the first to finish.
